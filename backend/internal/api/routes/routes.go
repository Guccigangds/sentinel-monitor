// Package routes assembles the HTTP router.
package routes

import (
	"log/slog"
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/api/handlers"
	mw "github.com/Guccigangds/sentinel-monitor/backend/internal/api/middleware"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
)

// userBodyLimit is ample for every user-facing request.
const userBodyLimit = 64 << 10

// New builds the router. Three audiences are kept apart: public endpoints,
// browser sessions and monitoring agents.
func New(h *handlers.Handlers, log *slog.Logger) (http.Handler, error) {
	gin.SetMode(gin.ReleaseMode)
	r := gin.New()
	r.HandleMethodNotAllowed = true
	r.ContextWithFallback = true
	if err := r.SetTrustedProxies(h.Config.TrustedProxies); err != nil {
		return nil, err
	}
	cfg := h.Config
	r.Use(mw.RequestID(), mw.Logger(log), mw.Recover(), mw.SecurityHeaders(), mw.CORS(cfg.AllowedOrigins))
	r.NoRoute(func(c *gin.Context) { mw.Fail(c, apierr.NotFound("Endpoint")) })
	r.NoMethod(func(c *gin.Context) {
		mw.Fail(c, apierr.New(http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed."))
	})
	timeout := mw.Timeout(cfg.QueryTimeout)

	r.GET("/health", h.Live)
	r.GET("/health/live", h.Live)
	r.GET("/health/ready", timeout, h.Ready)

	api := r.Group("/api/v1")
	perIP := mw.RateLimit(mw.NewLimiter(cfg.APIRatePerSecond, cfg.APIRateBurst), mw.ByIP)
	credentials := mw.RateLimit(mw.NewLimiter(cfg.LoginRatePerMinute/60, max(1, int(cfg.LoginRatePerMinute))), mw.ByIP)

	public := api.Group("", perIP, timeout, mw.BodyLimit(userBodyLimit))
	public.GET("/setup", h.SetupStatus)
	public.POST("/setup", credentials, h.Setup)
	public.POST("/auth/login", credentials, h.Login)

	session := mw.SessionAuth(h.Auth, h.CookieName())
	api.GET("/events/stream", perIP, session, h.Stream) // long-lived: no request timeout

	user := api.Group("", perIP, timeout, mw.BodyLimit(userBodyLimit), session)
	user.POST("/auth/logout", h.Logout)
	user.GET("/auth/me", h.Me)
	user.PUT("/auth/profile", h.UpdateProfile)
	user.POST("/auth/password", credentials, h.ChangePassword)
	user.GET("/hosts", h.ListHosts)
	user.GET("/hosts/:id", h.GetHost)
	user.GET("/hosts/:id/status", h.HostStatus)
	user.GET("/hosts/:id/metrics", h.HostMetrics)
	user.GET("/metrics/catalog", h.MetricCatalog)
	user.GET("/metrics/query", h.QueryMetrics)
	user.GET("/metrics/hosts/:id", h.HostSnapshot)
	user.GET("/metrics/summary", h.MetricSummary)
	user.GET("/metrics/availability", h.Availability)
	user.GET("/alerts", h.ListAlerts)
	user.GET("/alerts/rules", h.ListRules)
	user.GET("/alerts/events", h.ListAlertEvents)
	user.GET("/settings/retention", h.GetRetention)
	user.GET("/system/info", h.SystemInfo)

	admin := user.Group("", mw.RequireAdmin())
	admin.POST("/hosts/enroll", h.EnrollHost)
	admin.DELETE("/hosts/:id", h.DeleteHost)
	admin.POST("/hosts/:id/agent/rotate", h.RotateAgent)
	admin.POST("/hosts/:id/agent/revoke", h.RevokeAgent)
	admin.POST("/alerts/rules", h.CreateRule)
	admin.PUT("/alerts/rules/:id", h.UpdateRule)
	admin.DELETE("/alerts/rules/:id", h.DeleteRule)
	admin.POST("/alerts/events/:id/acknowledge", h.AcknowledgeEvent)
	admin.GET("/notifications/channels", h.ListChannels)
	admin.POST("/notifications/channels", h.CreateChannel)
	admin.PUT("/notifications/channels/:id", h.UpdateChannel)
	admin.DELETE("/notifications/channels/:id", h.DeleteChannel)
	admin.PUT("/settings/retention", h.SetRetention)
	admin.GET("/users", h.ListUsers)
	admin.POST("/users", h.CreateUser)
	admin.DELETE("/users/:id", h.DeleteUser)
	admin.GET("/audit-logs", h.AuditLog)
	// Waits on Discord, which may be slower than a query.
	api.POST("/notifications/channels/:id/test", perIP, mw.Timeout(cfg.QueryTimeout*2), session, mw.RequireAdmin(), h.TestChannel)

	agent := api.Group("/agent", timeout, mw.BodyLimit(cfg.MaxBodyBytes),
		mw.AgentAuth(h.Hosts, mw.NewLimiter(1, 20)),
		mw.RateLimit(mw.NewLimiter(cfg.AgentRatePerSecond, cfg.AgentRateBurst), mw.ByAgent))
	agent.POST("/register", h.RegisterAgent)
	agent.POST("/heartbeat", h.Heartbeat)
	agent.POST("/metrics", mw.Concurrency(cfg.MaxIngestWorkers), h.IngestMetrics)
	return r, nil
}
