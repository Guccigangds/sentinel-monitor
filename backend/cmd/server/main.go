// Command server runs the Sentinel backend.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/api/handlers"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/config"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/service"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/storage"
)

const usage = `Usage: server [command]

Commands:
  serve               run the server (default)
  migrate up          apply all pending migrations
  migrate down N      roll back N migrations
  healthcheck         exit 0 when a local server is ready
  version             print the version
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	cmd := "serve"
	if len(args) > 0 {
		cmd = args[0]
	}
	switch cmd {
	case "version":
		fmt.Println(handlers.Version)
		return nil
	case "healthcheck":
		return healthcheck()
	case "serve", "migrate":
	default:
		fmt.Fprint(os.Stderr, usage)
		return fmt.Errorf("unknown command %q", cmd)
	}
	cfg, err := config.Load(os.LookupEnv)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	log := newLogger(cfg)
	slog.SetDefault(log)
	if cmd == "migrate" {
		return migrate(cfg, args[1:])
	}
	return serve(cfg, log)
}

func newLogger(cfg *config.Config) *slog.Logger {
	opts := &slog.HandlerOptions{Level: cfg.LogLevel}
	if cfg.LogFormat == "text" {
		return slog.New(slog.NewTextHandler(os.Stdout, opts))
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, opts))
}

func migrate(cfg *config.Config, args []string) error {
	steps := 0
	switch {
	case len(args) == 1 && args[0] == "up":
	case len(args) == 2 && args[0] == "down":
		n, err := strconv.Atoi(args[1])
		if err != nil || n < 1 {
			return errors.New("migrate down needs a positive number of steps")
		}
		steps = -n
	default:
		return errors.New("use `migrate up` or `migrate down N`")
	}
	v, err := storage.Migrate(cfg.DatabaseURL, steps)
	if err == nil {
		fmt.Println("schema version:", v)
	}
	return err
}

// healthcheck lets a shell-less container check itself.
func healthcheck() error {
	addr := os.Getenv("SENTINEL_LISTEN_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		return err
	}
	client := &http.Client{Timeout: 4 * time.Second}
	res, err := client.Get("http://127.0.0.1:" + port + "/health/ready")
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("not ready: HTTP %d", res.StatusCode)
	}
	return nil
}

func serve(cfg *config.Config, log *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	pool, err := storage.Open(ctx, cfg.DatabaseURL, cfg.DBMaxConns, cfg.QueryTimeout, time.Minute)
	if err != nil {
		return err
	}
	defer pool.Close()
	if cfg.AutoMigrate {
		v, err := storage.Migrate(cfg.DatabaseURL, 0)
		if err != nil {
			return err
		}
		log.Info("database schema ready", "version", v)
	}
	app, err := service.Build(ctx, cfg, pool, log)
	if err != nil {
		return err
	}
	if !cfg.CookieSecure {
		log.Warn("session cookies are not marked Secure; set SENTINEL_COOKIE_SECURE=true when serving over HTTPS")
	}
	if required, err := app.Auth.SetupRequired(ctx); err != nil {
		return err
	} else if required {
		// Intentionally shown: whoever can read this log operates the server.
		// The token stops working as soon as the first account exists.
		fmt.Printf("\n  Sentinel first-run setup\n  Open the dashboard and enter this one-time setup token:\n\n      %s\n\n", app.Auth.SetupToken())
	}

	srv := &http.Server{
		Addr: cfg.ListenAddr, Handler: app.Handler,
		ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: cfg.QueryTimeout*2 + 10*time.Second, IdleTimeout: 2 * time.Minute, MaxHeaderBytes: 32 << 10,
		ErrorLog: slog.NewLogLogger(log.Handler(), slog.LevelWarn),
	}
	runner := service.Start(ctx, log, app.Jobs...)
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	log.Info("server listening", "addr", cfg.ListenAddr, "version", handlers.Version)

	select {
	case err = <-failed:
	case <-ctx.Done():
		log.Info("shutting down")
	}
	stop() // a second signal terminates immediately
	shutdown, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()
	app.Hub.Close() // ends event streams, which would otherwise block Shutdown
	if serr := srv.Shutdown(shutdown); serr != nil {
		err = errors.Join(err, fmt.Errorf("http shutdown: %w", serr))
	}
	if rerr := runner.Stop(shutdown); rerr != nil {
		err = errors.Join(err, fmt.Errorf("background shutdown: %w", rerr))
	}
	if err == nil {
		log.Info("shutdown complete")
	}
	return err
}
