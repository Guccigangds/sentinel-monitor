// Package handlers translates HTTP requests into service calls. Business rules
// live in the services.
package handlers

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/alert"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/api/middleware"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/audit"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/auth"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/config"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/events"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/host"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/metrics"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/notification"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/settings"
)

// Version is set at build time.
var Version = "dev"

// Handlers holds the dependencies of every endpoint.
type Handlers struct {
	Config   *config.Config
	Pool     *pgxpool.Pool
	Auth     *auth.Service
	Hosts    *host.Service
	Ingestor *metrics.Ingestor
	Reader   *metrics.Reader
	Alerts   *alert.Service
	Notify   *notification.Service
	Settings *settings.Store
	Hub      *events.Hub
	Started  time.Time
}

// CookieName uses the __Host- prefix when the cookie is Secure, which stops
// sibling subdomains from overwriting it.
func (h *Handlers) CookieName() string {
	if h.Config.CookieSecure {
		return "__Host-sentinel_session"
	}
	return "sentinel_session"
}

func (h *Handlers) actor(c *gin.Context) audit.Actor {
	return middleware.Session(c).Actor(c.ClientIP())
}

// decode reads a JSON body. Requiring the JSON content type also means a
// cross-site HTML form can never produce an accepted request.
func decode(c *gin.Context, dst any, strict bool) bool {
	if mt, _, err := mime.ParseMediaType(c.GetHeader("Content-Type")); err != nil || mt != "application/json" {
		middleware.Fail(c, apierr.New(http.StatusUnsupportedMediaType, "unsupported_media_type", "Send the request body as application/json."))
		return false
	}
	d := json.NewDecoder(c.Request.Body)
	if strict {
		d.DisallowUnknownFields()
	}
	err := d.Decode(dst)
	if err == nil && d.Decode(&struct{}{}) != io.EOF {
		err = errors.New("trailing data")
	}
	if err == nil {
		return true
	}
	var tooBig *http.MaxBytesError
	var typeErr *json.UnmarshalTypeError
	switch {
	case errors.As(err, &tooBig):
	case errors.As(err, &typeErr):
		err = apierr.Invalid("Field %q has the wrong type.", typeErr.Field)
	case strings.HasPrefix(err.Error(), "json: unknown field"):
		err = apierr.Invalid("Unknown field %s.", strings.TrimPrefix(err.Error(), "json: unknown field "))
	default:
		err = apierr.Invalid("The request body is not valid JSON.")
	}
	middleware.Fail(c, err)
	return false
}

func pathID(c *gin.Context) (uuid.UUID, bool) {
	id, err := uuid.Parse(c.Param("id"))
	if err != nil {
		middleware.Fail(c, apierr.Invalid("The identifier is not a valid UUID."))
		return id, false
	}
	return id, true
}

// respond writes v, or the error.
func respond(c *gin.Context, status int, v any, err error) {
	switch {
	case err != nil:
		middleware.Fail(c, err)
	case v == nil:
		c.Status(status)
	default:
		c.JSON(status, v)
	}
}

type page struct {
	Page, Size int
}

func (p page) offset() int { return (p.Page - 1) * p.Size }

func (p page) wrap(items any, total int) gin.H {
	return gin.H{"items": items, "pagination": gin.H{"page": p.Page, "page_size": p.Size, "total": total}}
}

func intQuery(c *gin.Context, key string, def, lo, hi int) (int, error) {
	raw := c.Query(key)
	if raw == "" {
		return def, nil
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < lo || n > hi {
		return 0, apierr.Invalid("%s must be an integer from %d to %d.", key, lo, hi)
	}
	return n, nil
}

func pageQuery(c *gin.Context) (page, error) {
	n, err1 := intQuery(c, "page", 1, 1, 100000)
	size, err2 := intQuery(c, "page_size", 25, 1, 200)
	return page{n, size}, errors.Join(err1, err2)
}

func timeQuery(c *gin.Context, key string) (*time.Time, error) {
	raw := c.Query(key)
	if raw == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, apierr.Invalid("%s must be an RFC 3339 timestamp.", key)
	}
	return &t, nil
}

func uuidQuery(c *gin.Context, key string) (*uuid.UUID, error) {
	raw := c.Query(key)
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, apierr.Invalid("%s must be a UUID.", key)
	}
	return &id, nil
}

// rangeQuery defaults to the last hour.
func rangeQuery(c *gin.Context) (start, end time.Time, err error) {
	s, err1 := timeQuery(c, "start")
	e, err2 := timeQuery(c, "end")
	if err := errors.Join(err1, err2); err != nil {
		return start, end, err
	}
	end = time.Now()
	if e != nil {
		end = *e
	}
	start = end.Add(-time.Hour)
	if s != nil {
		start = *s
	}
	return start, end, nil
}

// --- Health -----------------------------------------------------------------

// Live reports that the process can serve requests.
func (h *Handlers) Live(c *gin.Context) { c.JSON(http.StatusOK, gin.H{"status": "ok"}) }

// Ready reports whether dependencies are usable. It deliberately gives no
// details: the endpoint is public.
func (h *Handlers) Ready(c *gin.Context) {
	if err := h.Pool.Ping(c.Request.Context()); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable", "checks": gin.H{"database": "unavailable"}})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "checks": gin.H{"database": "ok"}})
}

// --- Setup and authentication -------------------------------------------------

// SetupStatus tells the frontend whether to show first-run setup.
func (h *Handlers) SetupStatus(c *gin.Context) {
	required, err := h.Auth.SetupRequired(c.Request.Context())
	respond(c, http.StatusOK, gin.H{"setup_required": required}, err)
}

// Setup creates the first administrator.
func (h *Handlers) Setup(c *gin.Context) {
	var in struct {
		SetupToken  string `json:"setup_token"`
		Email       string `json:"email"`
		DisplayName string `json:"display_name"`
		Password    string `json:"password"`
	}
	if !decode(c, &in, true) {
		return
	}
	u, err := h.Auth.Setup(c.Request.Context(), in.SetupToken, auth.NewUser{Email: in.Email, DisplayName: in.DisplayName, Password: in.Password}, c.ClientIP())
	respond(c, http.StatusCreated, gin.H{"user": u}, err)
}

func sessionBody(s *auth.Session) gin.H {
	return gin.H{"user": s.User, "csrf_token": s.CSRFToken, "expires_at": s.ExpiresAt}
}

func (h *Handlers) setCookie(c *gin.Context, value string, maxAge int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: h.CookieName(), Value: value, Path: "/", MaxAge: maxAge,
		HttpOnly: true, Secure: h.Config.CookieSecure, SameSite: http.SameSiteStrictMode,
	})
}

// Login opens a session. The token travels only in the HttpOnly cookie.
func (h *Handlers) Login(c *gin.Context) {
	var in struct {
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	if !decode(c, &in, true) {
		return
	}
	token, sess, err := h.Auth.Login(c.Request.Context(), in.Email, in.Password, c.ClientIP())
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	h.setCookie(c, token, int(time.Until(sess.ExpiresAt).Seconds()))
	c.JSON(http.StatusOK, sessionBody(sess))
}

// Logout ends the session on the server and clears the cookie.
func (h *Handlers) Logout(c *gin.Context) {
	if err := h.Auth.Logout(c.Request.Context(), middleware.Session(c), c.ClientIP()); err != nil {
		middleware.Fail(c, err)
		return
	}
	h.setCookie(c, "", -1)
	c.Status(http.StatusNoContent)
}

// Me returns the current session.
func (h *Handlers) Me(c *gin.Context) { c.JSON(http.StatusOK, sessionBody(middleware.Session(c))) }

// UpdateProfile changes the caller's display name.
func (h *Handlers) UpdateProfile(c *gin.Context) {
	var in struct {
		DisplayName string `json:"display_name"`
	}
	if !decode(c, &in, true) {
		return
	}
	u, err := h.Auth.UpdateProfile(c.Request.Context(), middleware.Session(c).User.ID, in.DisplayName)
	respond(c, http.StatusOK, gin.H{"user": u}, err)
}

// ChangePassword changes the caller's password.
func (h *Handlers) ChangePassword(c *gin.Context) {
	var in struct {
		Current string `json:"current_password"`
		New     string `json:"new_password"`
	}
	if !decode(c, &in, true) {
		return
	}
	respond(c, http.StatusNoContent, nil, h.Auth.ChangePassword(c.Request.Context(), middleware.Session(c), in.Current, in.New, c.ClientIP()))
}

// ListUsers returns all accounts.
func (h *Handlers) ListUsers(c *gin.Context) {
	users, err := h.Auth.ListUsers(c.Request.Context())
	respond(c, http.StatusOK, gin.H{"items": users}, err)
}

// CreateUser adds an account.
func (h *Handlers) CreateUser(c *gin.Context) {
	var in auth.NewUser
	if !decode(c, &in, true) {
		return
	}
	u, err := h.Auth.CreateUser(c.Request.Context(), in, h.actor(c))
	respond(c, http.StatusCreated, u, err)
}

// DeleteUser removes an account.
func (h *Handlers) DeleteUser(c *gin.Context) {
	if id, ok := pathID(c); ok {
		respond(c, http.StatusNoContent, nil, h.Auth.DeleteUser(c.Request.Context(), id, h.actor(c)))
	}
}

// --- Hosts --------------------------------------------------------------------

// ListHosts returns a filtered page of hosts.
func (h *Handlers) ListHosts(c *gin.Context) {
	p, err := pageQuery(c)
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	order := c.DefaultQuery("order", "asc")
	if order != "asc" && order != "desc" {
		middleware.Fail(c, apierr.Invalid("order must be asc or desc."))
		return
	}
	search := strings.TrimSpace(c.Query("search"))
	if len(search) > 200 {
		middleware.Fail(c, apierr.Invalid("search is too long."))
		return
	}
	items, total, err := h.Hosts.List(c.Request.Context(), host.Filter{
		Search: search, Status: c.Query("status"), Sort: c.DefaultQuery("sort", "name"),
		Desc: order == "desc", Limit: p.Size, Offset: p.offset(),
	})
	respond(c, http.StatusOK, p.wrap(items, total), err)
}

// GetHost returns one host.
func (h *Handlers) GetHost(c *gin.Context) {
	if id, ok := pathID(c); ok {
		v, err := h.Hosts.Get(c.Request.Context(), id)
		respond(c, http.StatusOK, v, err)
	}
}

// HostStatus returns a host's connectivity.
func (h *Handlers) HostStatus(c *gin.Context) {
	if id, ok := pathID(c); ok {
		v, err := h.Hosts.Status(c.Request.Context(), id)
		respond(c, http.StatusOK, v, err)
	}
}

// EnrollHost registers a host and returns its token once.
func (h *Handlers) EnrollHost(c *gin.Context) {
	var in struct {
		DisplayName string `json:"display_name"`
	}
	if !decode(c, &in, true) {
		return
	}
	v, err := h.Hosts.Enroll(c.Request.Context(), in.DisplayName, h.actor(c))
	respond(c, http.StatusCreated, v, err)
}

// RotateAgent replaces a host's credential.
func (h *Handlers) RotateAgent(c *gin.Context) {
	if id, ok := pathID(c); ok {
		v, err := h.Hosts.RotateToken(c.Request.Context(), id, h.actor(c))
		respond(c, http.StatusOK, v, err)
	}
}

// RevokeAgent disables a host's credential.
func (h *Handlers) RevokeAgent(c *gin.Context) {
	if id, ok := pathID(c); ok {
		respond(c, http.StatusNoContent, nil, h.Hosts.Revoke(c.Request.Context(), id, h.actor(c)))
	}
}

// DeleteHost removes a host.
func (h *Handlers) DeleteHost(c *gin.Context) {
	if id, ok := pathID(c); ok {
		respond(c, http.StatusNoContent, nil, h.Hosts.Delete(c.Request.Context(), id, h.actor(c)))
	}
}

// --- Metrics --------------------------------------------------------------------

// MetricCatalog lists the metric definitions.
func (h *Handlers) MetricCatalog(c *gin.Context) {
	c.JSON(http.StatusOK, gin.H{"items": metrics.Catalog()})
}

func (h *Handlers) query(c *gin.Context, hostID *uuid.UUID) {
	start, end, err := rangeQuery(c)
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	step, err := intQuery(c, "step", 0, 1, 86400)
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	res, err := h.Reader.Query(c.Request.Context(), metrics.Query{
		Metric: c.Query("metric"), HostID: hostID, Attributes: c.QueryMap("attr"),
		Start: start, End: end, Step: time.Duration(step) * time.Second, Agg: c.Query("agg"), GroupBy: c.Query("group_by"),
	})
	respond(c, http.StatusOK, res, err)
}

// QueryMetrics runs a range query across hosts.
func (h *Handlers) QueryMetrics(c *gin.Context) {
	id, err := uuidQuery(c, "host_id")
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	h.query(c, id)
}

// HostMetrics runs a range query for one host.
func (h *Handlers) HostMetrics(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := h.Hosts.Status(c.Request.Context(), id); err != nil {
		middleware.Fail(c, err)
		return
	}
	h.query(c, &id)
}

// HostSnapshot returns the latest value of every series of a host.
func (h *Handlers) HostSnapshot(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	if _, err := h.Hosts.Status(c.Request.Context(), id); err != nil {
		middleware.Fail(c, err)
		return
	}
	items, err := h.Reader.HostSnapshot(c.Request.Context(), id)
	respond(c, http.StatusOK, gin.H{"items": items}, err)
}

// MetricSummary returns the fleet overview.
func (h *Handlers) MetricSummary(c *gin.Context) {
	v, err := h.Reader.Summary(c.Request.Context())
	respond(c, http.StatusOK, v, err)
}

// Availability returns host availability over time.
func (h *Handlers) Availability(c *gin.Context) {
	start, end, err := rangeQuery(c)
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	points, step, err := h.Reader.Availability(c.Request.Context(), start, end)
	respond(c, http.StatusOK, gin.H{"start": start.UTC(), "end": end.UTC(), "step_seconds": int(step.Seconds()), "points": points}, err)
}

// --- Agent ------------------------------------------------------------------------

// RegisterAgent records machine details and tells the agent which host it is.
func (h *Handlers) RegisterAgent(c *gin.Context) {
	var in host.Info
	if !decode(c, &in, false) {
		return
	}
	a := middleware.Agent(c)
	err := h.Hosts.Register(c.Request.Context(), a, in)
	respond(c, http.StatusOK, gin.H{"host_id": a.HostID, "server_time": time.Now().UTC()}, err)
}

// Heartbeat keeps a host online between sparse metric batches.
func (h *Handlers) Heartbeat(c *gin.Context) {
	err := h.Hosts.Seen(c.Request.Context(), middleware.Agent(c).HostID, "")
	respond(c, http.StatusOK, gin.H{"server_time": time.Now().UTC()}, err)
}

// IngestMetrics stores a batch of samples.
func (h *Handlers) IngestMetrics(c *gin.Context) {
	var b metrics.Batch
	if !decode(c, &b, false) {
		return
	}
	a := middleware.Agent(c)
	res, err := h.Ingestor.Ingest(c.Request.Context(), a.HostID, &b)
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	if !res.Success {
		fields := map[string]string{}
		for _, r := range res.Errors {
			fields["metrics["+strconv.Itoa(r.Index)+"]"] = r.Reason
		}
		e := apierr.New(http.StatusUnprocessableEntity, "all_metrics_rejected", "No metric in the batch was valid.")
		e.Fields = fields
		middleware.Fail(c, e)
		return
	}
	if err := h.Hosts.Seen(c.Request.Context(), a.HostID, b.AgentVersion); err != nil {
		middleware.Fail(c, err)
		return
	}
	h.Hub.NotifyMetrics(time.Now())
	c.JSON(http.StatusOK, res)
}

// --- Alerts -------------------------------------------------------------------------

func (h *Handlers) listEvents(c *gin.Context, defaultStatus string) {
	p, err1 := pageQuery(c)
	hostID, err2 := uuidQuery(c, "host_id")
	start, err3 := timeQuery(c, "start")
	end, err4 := timeQuery(c, "end")
	if err := errors.Join(err1, err2, err3, err4); err != nil {
		middleware.Fail(c, err)
		return
	}
	items, total, err := h.Alerts.ListEvents(c.Request.Context(), alert.EventFilter{
		Status: c.DefaultQuery("status", defaultStatus), Severity: c.Query("severity"),
		HostID: hostID, Start: start, End: end, Limit: p.Size, Offset: p.offset(),
	})
	respond(c, http.StatusOK, p.wrap(items, total), err)
}

// ListAlerts returns firing alerts unless a status is requested.
func (h *Handlers) ListAlerts(c *gin.Context) { h.listEvents(c, "firing") }

// ListAlertEvents returns the alert history.
func (h *Handlers) ListAlertEvents(c *gin.Context) { h.listEvents(c, "") }

// AcknowledgeEvent acknowledges a firing alert.
func (h *Handlers) AcknowledgeEvent(c *gin.Context) {
	if id, ok := pathID(c); ok {
		v, err := h.Alerts.Acknowledge(c.Request.Context(), id, h.actor(c))
		respond(c, http.StatusOK, v, err)
	}
}

// ListRules returns all alert rules.
func (h *Handlers) ListRules(c *gin.Context) {
	v, err := h.Alerts.ListRules(c.Request.Context())
	respond(c, http.StatusOK, gin.H{"items": v}, err)
}

// CreateRule adds an alert rule.
func (h *Handlers) CreateRule(c *gin.Context) {
	var in alert.RuleInput
	if decode(c, &in, true) {
		v, err := h.Alerts.CreateRule(c.Request.Context(), in, h.actor(c))
		respond(c, http.StatusCreated, v, err)
	}
}

// UpdateRule replaces an alert rule.
func (h *Handlers) UpdateRule(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in alert.RuleInput
	if decode(c, &in, true) {
		v, err := h.Alerts.UpdateRule(c.Request.Context(), id, in, h.actor(c))
		respond(c, http.StatusOK, v, err)
	}
}

// DeleteRule removes an alert rule.
func (h *Handlers) DeleteRule(c *gin.Context) {
	if id, ok := pathID(c); ok {
		respond(c, http.StatusNoContent, nil, h.Alerts.DeleteRule(c.Request.Context(), id, h.actor(c)))
	}
}

// --- Notification channels --------------------------------------------------------------

// ListChannels returns channels without their secrets.
func (h *Handlers) ListChannels(c *gin.Context) {
	v, err := h.Notify.List(c.Request.Context())
	respond(c, http.StatusOK, gin.H{"items": v}, err)
}

// CreateChannel adds a channel.
func (h *Handlers) CreateChannel(c *gin.Context) {
	var in notification.Input
	if decode(c, &in, true) {
		v, err := h.Notify.Create(c.Request.Context(), in, h.actor(c))
		respond(c, http.StatusCreated, v, err)
	}
}

// UpdateChannel changes a channel.
func (h *Handlers) UpdateChannel(c *gin.Context) {
	id, ok := pathID(c)
	if !ok {
		return
	}
	var in notification.Input
	if decode(c, &in, true) {
		v, err := h.Notify.Update(c.Request.Context(), id, in, h.actor(c))
		respond(c, http.StatusOK, v, err)
	}
}

// DeleteChannel removes a channel.
func (h *Handlers) DeleteChannel(c *gin.Context) {
	if id, ok := pathID(c); ok {
		respond(c, http.StatusNoContent, nil, h.Notify.Delete(c.Request.Context(), id, h.actor(c)))
	}
}

// TestChannel sends a test message.
func (h *Handlers) TestChannel(c *gin.Context) {
	if id, ok := pathID(c); ok {
		respond(c, http.StatusNoContent, nil, h.Notify.Test(c.Request.Context(), id))
	}
}

// --- Settings ------------------------------------------------------------------------------

// GetRetention returns the retention policy.
func (h *Handlers) GetRetention(c *gin.Context) {
	days, err := h.Settings.RetentionDays(c.Request.Context())
	respond(c, http.StatusOK, gin.H{"raw_days": days}, err)
}

// SetRetention changes the retention policy.
func (h *Handlers) SetRetention(c *gin.Context) {
	var in struct {
		RawDays int `json:"raw_days"`
	}
	if !decode(c, &in, true) {
		return
	}
	err := h.Settings.SetRetentionDays(c.Request.Context(), in.RawDays, h.actor(c))
	respond(c, http.StatusOK, gin.H{"raw_days": in.RawDays}, err)
}

// SystemInfo describes the running installation. It contains no secrets,
// addresses or connection details.
func (h *Handlers) SystemInfo(c *gin.Context) {
	out := struct {
		Version           string  `json:"version"`
		UptimeSeconds     int     `json:"uptime_seconds"`
		DatabaseVersion   string  `json:"database_version"`
		DatabaseSizeBytes int64   `json:"database_size_bytes"`
		SeriesCount       int64   `json:"series_count"`
		ApproxPoints      float64 `json:"approx_points"`
		StreamClients     int     `json:"stream_clients"`
		AlertInterval     int     `json:"alert_interval_seconds"`
		OfflineAfter      int     `json:"host_offline_after_seconds"`
		StaleAfter        int     `json:"alert_stale_after_seconds"`
	}{
		Version: Version, UptimeSeconds: int(time.Since(h.Started).Seconds()), StreamClients: h.Hub.Count(),
		AlertInterval: int(h.Config.AlertEvalInterval.Seconds()), OfflineAfter: int(h.Config.HostOfflineAfter.Seconds()),
		StaleAfter: int(h.Config.AlertStaleAfter.Seconds()),
	}
	// Counting points exactly would scan the table; the planner estimate is enough.
	err := h.Pool.QueryRow(c.Request.Context(), `SELECT current_setting('server_version'), pg_database_size(current_database()),
		(SELECT count(*) FROM metric_series), (SELECT greatest(reltuples, 0)::float8 FROM pg_class WHERE oid = 'metric_points'::regclass)`).
		Scan(&out.DatabaseVersion, &out.DatabaseSizeBytes, &out.SeriesCount, &out.ApproxPoints)
	respond(c, http.StatusOK, out, err)
}

// AuditLog returns the audit trail.
func (h *Handlers) AuditLog(c *gin.Context) {
	p, err := pageQuery(c)
	if err != nil {
		middleware.Fail(c, err)
		return
	}
	items, total, err := audit.List(c.Request.Context(), h.Pool, p.Size, p.offset())
	respond(c, http.StatusOK, p.wrap(slices.Clip(items), total), err)
}
