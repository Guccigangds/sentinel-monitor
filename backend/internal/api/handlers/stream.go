package handlers

import (
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/api/middleware"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
)

const (
	streamHeartbeat    = 15 * time.Second
	streamWriteTimeout = 10 * time.Second
)

// Stream serves server-sent events until the client leaves, the session ends
// or the server shuts down.
func (h *Handlers) Stream(c *gin.Context) {
	sess := middleware.Session(c)
	client, err := h.Hub.Subscribe(sess.User.ID.String())
	if err != nil {
		e := apierr.New(http.StatusServiceUnavailable, "stream_unavailable", "Too many live connections. Falling back to polling.")
		e.RetryAfter = 30 * time.Second
		middleware.Fail(c, e)
		return
	}
	defer h.Hub.Unsubscribe(client)

	c.Header("Content-Type", "text/event-stream")
	c.Header("Cache-Control", "no-store")
	c.Header("X-Accel-Buffering", "no") // nginx: pass events through at once
	rc := http.NewResponseController(c.Writer)
	send := func(format string, args ...any) bool {
		// The server-wide write timeout would kill a long stream, so each
		// write gets its own deadline; a stalled client is dropped.
		if err := rc.SetWriteDeadline(time.Now().Add(streamWriteTimeout)); err != nil {
			return false
		}
		if _, err := fmt.Fprintf(io.Writer(c.Writer), format, args...); err != nil {
			return false
		}
		return rc.Flush() == nil
	}
	if !send("retry: 5000\nevent: ready\ndata: {}\n\n") {
		return
	}
	beat := time.NewTicker(streamHeartbeat)
	defer beat.Stop()
	ctx := c.Request.Context()
	for {
		select {
		case <-ctx.Done():
			return
		case e, ok := <-client.C:
			if !ok || !send("event: %s\ndata: %s\n\n", e.Type, e.Data) {
				return
			}
		case <-beat.C:
			// Logging out or expiring must also end open streams.
			if active, err := h.Auth.SessionActive(ctx, sess.ID); err != nil || !active {
				return
			}
			if !send(": heartbeat\n\n") {
				return
			}
		}
	}
}
