// Command agent collects system metrics and sends them to Sentinel.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/Guccigangds/sentinel-monitor/agent/internal/collector"
	"github.com/Guccigangds/sentinel-monitor/agent/internal/config"
	"github.com/Guccigangds/sentinel-monitor/agent/internal/identity"
	"github.com/Guccigangds/sentinel-monitor/agent/internal/sender"
	"github.com/Guccigangds/sentinel-monitor/agent/internal/service"
)

// version is set at build time.
var version = "dev"

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

func run() error {
	path := flag.String("config", os.Getenv("AGENT_CONFIG"), "path to a YAML configuration file")
	showVersion := flag.Bool("version", false, "print the version and exit")
	once := flag.Bool("print", false, "print one reading as JSON and exit; needs no server")
	flag.Parse()
	if *showVersion {
		fmt.Println(version)
		return nil
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	lookup := os.LookupEnv
	if *once { // stand-ins, so --print works before the host is enrolled
		lookup = func(k string) (string, bool) {
			v, ok := os.LookupEnv(k)
			if v == "" && k == "AGENT_SERVER_URL" {
				return "http://localhost", true
			}
			if k == "AGENT_TOKEN" {
				return "snt_" + fmt.Sprintf("%064d", 0), true
			}
			return v, ok
		}
	}
	cfg, err := config.Load(*path, lookup)
	if err != nil {
		return fmt.Errorf("invalid configuration:\n%w", err)
	}
	log := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogLevel}))

	info, err := identity.Detect(ctx, version, cfg.Hostname, cfg.InstanceID)
	if err != nil {
		return err
	}
	var boot time.Time
	if info.BootTime != nil {
		boot = *info.BootTime
	}
	col := collector.New(collector.System{}, boot, cfg.PerCoreCPU, cfg.ExcludeInterfaces, cfg.ExcludeMounts)
	if *once {
		return printOnce(ctx, col, info)
	}
	if cfg.Insecure() {
		log.Warn("the agent token is sent over plain HTTP; use HTTPS outside trusted networks")
	}
	client, err := sender.NewClient(cfg.ServerURL.String(), cfg.Token, cfg.CAFile, cfg.RequestTimeout)
	if err != nil {
		return err
	}
	log.Info("agent starting", "version", version, "server", cfg.ServerURL.String(), "hostname", info.Hostname, "interval", cfg.Interval.String())
	service.New(col, client, info, cfg.BufferSize, service.DefaultTiming(cfg.Interval), log).Run(ctx)
	log.Info("agent stopped")
	return nil
}

func printOnce(ctx context.Context, col *collector.Collector, info identity.Info) error {
	if _, _, err := col.Collect(ctx); err != nil { // baseline for rates
		fmt.Fprintln(os.Stderr, "warning:", err)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Second):
	}
	at, ms, _ := col.Collect(ctx)
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(map[string]any{"host": info, "collected_at": at.UTC(), "metrics": ms})
}
