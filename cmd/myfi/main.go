// Command myfi serves the myFi web app and API.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/ReignBock/myfi/internal/admin"
	"github.com/ReignBock/myfi/internal/api"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/config"
	"github.com/ReignBock/myfi/internal/db"
	"github.com/ReignBock/myfi/internal/httpserver"
	"github.com/ReignBock/myfi/internal/splits"
	"github.com/ReignBock/myfi/internal/version"
	"github.com/ReignBock/myfi/web"
)

func main() {
	os.Exit(realMain())
}

func realMain() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	return run(ctx, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
}

// run is the testable body of main. It returns the process exit code.
func run(ctx context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	switch {
	case len(args) == 0:
		return serve(ctx, getenv, stdout)
	case len(args) == 1 && args[0] == "version":
		_, _ = fmt.Fprintln(stdout, version.Version)
		return 0
	default:
		_, _ = fmt.Fprintln(stderr, "usage: myfi [version]")
		return 2
	}
}

func serve(ctx context.Context, getenv func(string) string, stdout io.Writer) int {
	logger := slog.New(slog.NewJSONHandler(stdout, nil))
	cfg, err := config.Load(getenv, os.ReadFile)
	if err != nil {
		logger.Error("load config", "error", err)
		return 1
	}
	logger = slog.New(slog.NewJSONHandler(stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))

	pool, err := db.Open(ctx, cfg.DatabaseURL)
	if err != nil {
		logger.Error("open database", "error", err)
		return 1
	}
	defer pool.Close()
	schema, err := db.Migrate(ctx, pool)
	if err != nil {
		logger.Error("migrate database", "error", err)
		return 1
	}
	logger.Info("database ready", "schema_version", schema)

	discoverCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	signIn, err := auth.New(discoverCtx, cfg, pool)
	cancel()
	if err != nil {
		logger.Error("load sign-in provider", "error", err)
		return 1
	}
	signIn.Logger = logger
	svc := splits.NewService(pool, cfg.TimeZone, time.Now).WithAccessGroups(cfg.OIDC.UserGroups, cfg.OIDC.AdminGroups).
		WithLogger(logger)
	// Expected bills are made now, every hour, and after any recurring bill
	// change (decision D5). The job stops with the server context.
	go svc.RunGenerator(ctx, time.Hour)
	pages, err := fs.Sub(web.Build, "build")
	if err != nil {
		logger.Error("open embedded pages", "error", err)
		return 1
	}
	if err := httpserver.CheckPages(pages); err != nil {
		logger.Warn("pages not built: run `npm run build` in web before building the server", "error", err)
	}
	apiHandler := signIn.Middleware(api.NewHandler(&api.Server{Splits: svc, Admin: admin.New(pool, auth.NewSessions(pool))}, logger))

	srv := &http.Server{
		Addr: cfg.ListenAddr,
		Handler: httpserver.New(httpserver.Deps{
			Config: cfg,
			DB:     pool,
			Logger: logger,
			API:    apiHandler,
			Auth:   signIn.Routes(),
			Pages:  pages,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	logger.Info("listening", "addr", cfg.ListenAddr, "version", version.Version)

	select {
	case err := <-errc:
		logger.Error("server stopped", "error", err)
		return 1
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		_ = srv.Close()
		logger.Error("shutdown", "error", err)
		return 1
	}
	return 0
}
