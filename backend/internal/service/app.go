package service

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/alert"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/api/handlers"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/api/routes"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/auth"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/config"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/events"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/host"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/metrics"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/notification"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/settings"
)

// App is the assembled backend.
type App struct {
	Handler http.Handler
	Auth    *auth.Service
	Hub     *events.Hub
	Jobs    []Job
}

// Build wires every component together.
func Build(ctx context.Context, cfg *config.Config, pool *pgxpool.Pool, log *slog.Logger) (*App, error) {
	vault, err := notification.NewVault(cfg.EncryptionKey)
	if err != nil {
		return nil, err
	}
	authSvc, err := auth.NewService(ctx, pool, cfg.SessionTTL, cfg.SetupToken)
	if err != nil {
		return nil, err
	}
	hub := events.NewHub(cfg.MaxSSEClients, 5*time.Second)
	notify := notification.NewService(pool, vault, notification.NewDiscord(cfg.WebhookHosts, cfg.WebhookInsecure), log)
	hosts := host.NewService(pool, hub, notify.AnnounceHost)
	ingestor := metrics.NewIngestor(pool, metrics.Limits{
		MaxBatch: cfg.MaxBatchSize, MaxSeries: cfg.MaxSeriesPerHost, MaxAge: cfg.MaxSampleAge, MaxFutureSkew: cfg.MaxFutureSkew,
	})
	alerts := alert.NewService(pool, hub, notify, cfg.AlertStaleAfter)
	store := settings.NewStore(pool, cfg.RetentionDays)
	cleaner := metrics.NewCleaner(pool, ingestor)

	handler, err := routes.New(&handlers.Handlers{
		Config: cfg, Pool: pool, Auth: authSvc, Hosts: hosts, Ingestor: ingestor, Reader: metrics.NewReader(pool),
		Alerts: alerts, Notify: notify, Settings: store, Hub: hub, Started: time.Now(),
	}, log)
	if err != nil {
		return nil, err
	}
	// Nothing could report while the server was down, so silence only counts
	// once agents have had a full offline window to reconnect.
	graceUntil := time.Now().Add(cfg.HostOfflineAfter)
	alerts.IgnoreSilenceUntil(graceUntil)
	jobs := []Job{
		{Name: "host-monitor", Every: min(cfg.HostOfflineAfter/3, 5*time.Second), Timeout: 30 * time.Second, Run: func(ctx context.Context) error {
			if time.Now().Before(graceUntil) {
				return nil
			}
			n, err := hosts.MarkOffline(ctx, cfg.HostOfflineAfter)
			if n > 0 {
				log.Warn("hosts went offline", "count", n)
			}
			return err
		}},
		{Name: "alert-evaluator", Every: cfg.AlertEvalInterval, Timeout: time.Minute, Run: func(ctx context.Context) error {
			n, err := alerts.EvaluateAll(ctx)
			if n > 0 {
				log.Info("alert state changes", "count", n)
			}
			return err
		}},
		{Name: "notifier", Every: 2 * time.Second, Timeout: 5 * time.Minute, Run: func(ctx context.Context) error {
			for {
				if n, err := notify.DeliverDue(ctx); err != nil || n == 0 {
					return err
				}
			}
		}},
		{Name: "retention", Every: cfg.CleanupInterval, Timeout: time.Hour, Run: func(ctx context.Context) error {
			days, err := store.RetentionDays(ctx)
			if err != nil {
				return err
			}
			cutoff := time.Now().Add(-time.Duration(days) * 24 * time.Hour)
			res, err := cleaner.Run(ctx, cutoff)
			if res != (metrics.CleanupResult{}) {
				log.Info("retention cleanup", "cutoff", cutoff.UTC(), "points", res.Points, "series", res.Series, "hosts", res.Hosts)
			}
			return err
		}},
		{Name: "housekeeping", Every: 10 * time.Minute, Timeout: time.Minute, Run: func(ctx context.Context) error {
			if _, err := authSvc.PurgeExpired(ctx); err != nil {
				return err
			}
			_, err := notify.Purge(ctx)
			return err
		}},
	}
	return &App{Handler: handler, Auth: authSvc, Hub: hub, Jobs: jobs}, nil
}
