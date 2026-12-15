// Command myfi serves the myFi web app and API.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/ReignBock/myfi/internal/accounts"
	"github.com/ReignBock/myfi/internal/admin"
	"github.com/ReignBock/myfi/internal/api"
	"github.com/ReignBock/myfi/internal/auth"
	"github.com/ReignBock/myfi/internal/config"
	"github.com/ReignBock/myfi/internal/db"
	"github.com/ReignBock/myfi/internal/httpserver"
	"github.com/ReignBock/myfi/internal/mcp"
	"github.com/ReignBock/myfi/internal/secret"
	"github.com/ReignBock/myfi/internal/simplefin"
	"github.com/ReignBock/myfi/internal/splits"
	"github.com/ReignBock/myfi/internal/version"
	"github.com/ReignBock/myfi/web"
)

func main() {
	os.Exit(realMain())
}

func realMain() int {
	// The first SIGTERM or SIGINT ends ctx and starts a graceful shutdown.
	// A second one ends force, which cuts the shutdown drain short.
	sigs := make(chan os.Signal, 2)
	signal.Notify(sigs, syscall.SIGTERM, syscall.SIGINT)
	defer signal.Stop(sigs)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	force, forceNow := context.WithCancel(context.Background())
	defer forceNow()
	go relaySignals(sigs, cancel, forceNow, func() { signal.Stop(sigs) })
	return run(ctx, force, os.Args[1:], os.Getenv, os.Stdout, os.Stderr)
}

// relaySignals turns the first signal into cancel and the second into force.
// Before force it calls stop, which hands signals back to their default
// action, so a third signal kills the process at once.
func relaySignals(sigs <-chan os.Signal, cancel, force, stop func()) {
	<-sigs
	cancel()
	<-sigs
	stop()
	force()
}

// run is the testable body of main. It returns the process exit code. ctx ends
// on the first signal and force on the second.
func run(ctx, force context.Context, args []string, getenv func(string) string, stdout, stderr io.Writer) int {
	switch {
	case len(args) == 0:
		return serve(ctx, force, getenv, stdout)
	case len(args) == 1 && args[0] == "version":
		_, _ = fmt.Fprintln(stdout, version.Version)
		return 0
	default:
		_, _ = fmt.Fprintln(stderr, "usage: myfi [version]")
		return 2
	}
}

func serve(ctx, force context.Context, getenv func(string) string, stdout io.Writer) int {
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

	// Without an encryption key, bank sync is off and manual accounts still work.
	var box *secret.Box
	if cfg.EncryptionKey != nil {
		if box, err = secret.New(cfg.EncryptionKey); err != nil {
			logger.Error("load encryption key", "error", err)
			return 1
		}
	}
	accts := accounts.NewService(pool, box, &simplefin.Client{}, cfg.TimeZone, time.Now).WithLogger(logger).
		WithSplits(svc)
	// Bank sync: each connection's daily sync, and history backfill. The job
	// stops with the server context.
	go accts.RunScheduler(ctx, time.Minute)

	pages, err := fs.Sub(web.Build, "build")
	if err != nil {
		logger.Error("open embedded pages", "error", err)
		return 1
	}
	if err := httpserver.CheckPages(pages); err != nil {
		logger.Warn("pages not built: run `npm run build` in web before building the server", "error", err)
	}
	apiHandler := signIn.Middleware(api.NewHandler(&api.Server{Splits: svc, Admin: admin.New(pool, auth.NewSessions(pool)), Accounts: accts}, logger))
	mcpHandler := mcp.New(mcp.Deps{Auth: signIn, Splits: svc, Accounts: accts, PublicURL: cfg.PublicURL,
		Issuer: cfg.OIDC.Issuer, Log: logger})

	srv := &http.Server{
		Addr: cfg.ListenAddr,
		Handler: httpserver.New(httpserver.Deps{
			Config: cfg,
			DB:     pool,
			Logger: logger,
			API:    apiHandler,
			Auth:   signIn.Routes(),
			MCP:    mcpHandler,
			Pages:  pages,
		}),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	return listenAndServe(ctx, force, srv, logger)
}

// listenAndServe binds srv.Addr, logs "listening" with the bound address, and
// serves until ctx ends. It then drains open requests for up to 10 seconds;
// when force ends during the drain (a second signal), it closes every
// connection and returns at once.
func listenAndServe(ctx, force context.Context, srv *http.Server, logger *slog.Logger) int {
	// A signal before the bind is a clean stop, not a failure.
	if ctx.Err() != nil {
		return 0
	}
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", srv.Addr)
	if err != nil {
		if ctx.Err() != nil {
			return 0
		}
		logger.Error("listen", "error", err)
		return 1
	}
	logger.Info("listening", "addr", ln.Addr().String(), "version", version.Version)
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()

	select {
	case err := <-errc:
		logger.Error("server stopped", "error", err)
		return 1
	case <-ctx.Done():
	}
	logger.Info("shutting down")
	shutCtx, cancel := context.WithTimeout(force, 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil && !errors.Is(err, http.ErrServerClosed) {
		_ = srv.Close()
		logger.Error("shutdown", "error", err)
		return 1
	}
	return 0
}
