package testdb

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

func TestWithDatabase(t *testing.T) {
	tests := []struct {
		name, raw, host string
		port            uint16
	}{
		{"url with socket host in the query", "postgres:///postgres?host=/run/pg", "/run/pg", 5432},
		{"url with host and port", "postgres://u@db.example:6543/postgres?sslmode=disable", "db.example", 6543},
		{"keyword dsn", "host=/run/pg user=postgres dbname=postgres", "/run/pg", 5432},
		{"keyword dsn without dbname", "host=db.example port=6543 sslmode=disable", "db.example", 6543},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := withDatabase(tt.raw, "myfi_test_ab")
			if err != nil {
				t.Fatal(err)
			}
			cfg, err := pgconn.ParseConfig(got)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Database != "myfi_test_ab" || cfg.Host != tt.host || cfg.Port != tt.port {
				t.Errorf("%q: database %q host %q port %d; want myfi_test_ab, %q, %d",
					got, cfg.Database, cfg.Host, cfg.Port, tt.host, tt.port)
			}
		})
	}
}

func TestWithDatabaseQuotesKeywordValue(t *testing.T) {
	got, err := withDatabase("host=/run/pg", `it's a\name`)
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := pgconn.ParseConfig(got)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Database != `it's a\name` {
		t.Errorf("database %q", cfg.Database)
	}
}

func TestWithDatabaseRejectsBadURL(t *testing.T) {
	if _, err := withDatabase("postgres://%zz", "x"); err == nil {
		t.Error("want an error")
	}
}

func TestQuote(t *testing.T) {
	if got, want := quote(`a"b`), `"a""b"`; got != want {
		t.Errorf("quote = %s; want %s", got, want)
	}
}

// fatalRecorder stops the goroutine on Fatalf, as testing.T does, and keeps
// the message so the test can check it.
type fatalRecorder struct {
	*testing.T
	mu     sync.Mutex
	fatals []string
}

func (r *fatalRecorder) Fatalf(format string, args ...any) {
	r.mu.Lock()
	r.fatals = append(r.fatals, fmt.Sprintf(format, args...))
	r.mu.Unlock()
	runtime.Goexit()
}

func TestCreateDropsDatabaseWhenConnectFails(t *testing.T) {
	adminURL(t) // skip without a database
	var name string
	openPool = func(_ context.Context, dbURL string) (*pgxpool.Pool, error) {
		cfg, err := pgconn.ParseConfig(dbURL)
		if err != nil {
			return nil, err
		}
		name = cfg.Database
		return nil, errors.New("connect refused by the test")
	}
	t.Cleanup(func() { openPool = pgxpool.New })

	r := &fatalRecorder{T: t}
	done := make(chan struct{})
	go func() {
		defer close(done)
		create(r, false)
	}()
	<-done
	openPool = pgxpool.New

	if len(r.fatals) != 1 {
		t.Fatalf("fatals = %q; want one", r.fatals)
	}
	if name == "" {
		t.Fatal("create never tried to connect")
	}
	pool := Empty(t)
	var exists bool
	if err := pool.QueryRow(context.Background(),
		"select exists (select 1 from pg_database where datname = $1)", name).Scan(&exists); err != nil {
		t.Fatal(err)
	}
	if exists {
		t.Errorf("database %s was not dropped", name)
	}
}
