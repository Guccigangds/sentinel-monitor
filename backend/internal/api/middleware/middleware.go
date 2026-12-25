// Package middleware holds the cross-cutting HTTP concerns.
package middleware

import (
	"context"
	"crypto/subtle"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/Guccigangds/sentinel-monitor/backend/internal/apierr"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/auth"
	"github.com/Guccigangds/sentinel-monitor/backend/internal/host"
)

const (
	requestIDKey = "request_id"
	sessionKey   = "session"
	agentKey     = "agent"
	// CSRFHeader carries the session-bound CSRF token.
	CSRFHeader = "X-CSRF-Token"
)

// Fail renders any error in the common format and stops the chain. Unexpected
// errors are logged in full and described to the client only generically.
func Fail(c *gin.Context, err error) {
	var e *apierr.Error
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &e):
	case errors.As(err, &tooBig):
		e = apierr.New(http.StatusRequestEntityTooLarge, "body_too_large", "The request body exceeds %d bytes.", tooBig.Limit)
	case errors.Is(err, context.Canceled) && c.Request.Context().Err() != nil:
		c.AbortWithStatus(499) // the client went away
		return
	default:
		slog.ErrorContext(c, "request failed", "request_id", c.GetString(requestIDKey), "method", c.Request.Method, "route", c.FullPath(), "error", err)
		e = apierr.New(http.StatusInternalServerError, "internal_error", "Something went wrong. The incident has been logged.")
		if errors.Is(err, context.DeadlineExceeded) {
			e = apierr.New(http.StatusServiceUnavailable, "timeout", "The request took too long. Try a shorter time range.")
		}
	}
	if e.RetryAfter > 0 {
		c.Header("Retry-After", strconv.Itoa(int(math.Ceil(e.RetryAfter.Seconds()))))
	}
	c.AbortWithStatusJSON(e.Status, gin.H{"error": gin.H{
		"code": e.Code, "message": e.Message, "fields": e.Fields, "request_id": c.GetString(requestIDKey),
	}})
}

// RequestID assigns every request an identifier.
func RequestID() gin.HandlerFunc {
	return func(c *gin.Context) {
		id := uuid.NewString()
		c.Set(requestIDKey, id)
		c.Header("X-Request-ID", id)
		c.Next()
	}
}

// Logger writes one structured line per request. Headers, bodies and query
// strings are never logged.
func Logger(log *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		status := c.Writer.Status()
		level := slog.LevelInfo
		switch {
		case status >= 500:
			level = slog.LevelError
		case strings.HasPrefix(c.FullPath(), "/health") || (strings.HasPrefix(c.FullPath(), "/api/v1/agent/") && status < 400):
			level = slog.LevelDebug // high volume
		}
		log.Log(c, level, "request", "request_id", c.GetString(requestIDKey), "method", c.Request.Method,
			"route", c.FullPath(), "status", status, "duration_ms", time.Since(start).Milliseconds(), "client_ip", c.ClientIP())
	}
}

// Recover turns a panic into a 500 without leaking the stack trace.
func Recover() gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if p := recover(); p != nil {
				if err, ok := p.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(p)
				}
				slog.ErrorContext(c, "panic", "request_id", c.GetString(requestIDKey), "panic", p, "stack", string(debug.Stack()))
				if !c.Writer.Written() {
					Fail(c, errors.New("panic"))
				}
			}
		}()
		c.Next()
	}
}

// SecurityHeaders hardens API responses.
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("X-Content-Type-Options", "nosniff")
		c.Header("X-Frame-Options", "DENY")
		c.Header("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'")
		c.Header("Referrer-Policy", "no-referrer")
		c.Header("Cache-Control", "no-store")
		c.Next()
	}
}

// CORS permits credentialed requests from an explicit allowlist only.
func CORS(origins []string) gin.HandlerFunc {
	return func(c *gin.Context) {
		origin := c.GetHeader("Origin")
		c.Writer.Header().Add("Vary", "Origin")
		if origin != "" && slices.Contains(origins, origin) {
			c.Header("Access-Control-Allow-Origin", origin)
			c.Header("Access-Control-Allow-Credentials", "true")
			if c.Request.Method == http.MethodOptions {
				c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE")
				c.Header("Access-Control-Allow-Headers", "Content-Type, "+CSRFHeader)
				c.Header("Access-Control-Max-Age", "600")
				c.AbortWithStatus(http.StatusNoContent)
				return
			}
		}
		c.Next()
	}
}

// Timeout bounds request processing; downstream queries inherit the deadline.
func Timeout(d time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), d)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}

// BodyLimit caps the request body.
func BodyLimit(n int64) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, n)
		c.Next()
	}
}

// Concurrency sheds load instead of queueing without bound.
func Concurrency(n int) gin.HandlerFunc {
	slots := make(chan struct{}, n)
	return func(c *gin.Context) {
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
			c.Next()
		default:
			e := apierr.New(http.StatusServiceUnavailable, "overloaded", "The server is busy. Retry shortly.")
			e.RetryAfter = time.Second
			Fail(c, e)
		}
	}
}

// RateLimit throttles by the key derived from each request.
func RateLimit(l *Limiter, key func(*gin.Context) string) gin.HandlerFunc {
	return func(c *gin.Context) {
		if wait := l.Take(key(c), time.Now()); wait > 0 {
			Fail(c, apierr.RateLimited(wait))
			return
		}
		c.Next()
	}
}

// ByIP keys a limiter on the client address.
func ByIP(c *gin.Context) string { return c.ClientIP() }

// ByAgent keys a limiter on the authenticated agent.
func ByAgent(c *gin.Context) string { return Agent(c).ID.String() }

// SessionAuth authenticates browser requests. Requests that change state must
// also present the session's CSRF token.
func SessionAuth(s *auth.Service, cookie string) gin.HandlerFunc {
	return func(c *gin.Context) {
		token, err := c.Cookie(cookie)
		if err != nil {
			Fail(c, apierr.Unauthorized("Sign in to continue."))
			return
		}
		sess, err := s.Authenticate(c.Request.Context(), token)
		if err != nil {
			Fail(c, err)
			return
		}
		switch c.Request.Method {
		case http.MethodGet, http.MethodHead, http.MethodOptions:
		default:
			if subtle.ConstantTimeCompare([]byte(c.GetHeader(CSRFHeader)), []byte(sess.CSRFToken)) != 1 {
				Fail(c, apierr.Forbidden("csrf_failed", "The request could not be verified. Reload the page and try again."))
				return
			}
		}
		c.Set(sessionKey, sess)
		c.Next()
	}
}

// RequireAdmin restricts a route to administrators.
func RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		if Session(c).User.Role != auth.RoleAdmin {
			Fail(c, apierr.Forbidden("admin_required", "This action requires an administrator."))
			return
		}
		c.Next()
	}
}

// Session returns the authenticated session; SessionAuth must have run.
func Session(c *gin.Context) *auth.Session { return c.MustGet(sessionKey).(*auth.Session) }

// AgentAuth authenticates agents by bearer token. Failures are throttled per
// address so the endpoint cannot be used to guess or to flood the database.
func AgentAuth(h *host.Service, failures *Limiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		if wait := failures.Wait(c.ClientIP(), time.Now()); wait > 0 {
			Fail(c, apierr.RateLimited(wait))
			return
		}
		token, ok := strings.CutPrefix(c.GetHeader("Authorization"), "Bearer ")
		if !ok {
			failures.Take(c.ClientIP(), time.Now())
			Fail(c, apierr.Unauthorized("Agent credentials are required."))
			return
		}
		a, err := h.AuthenticateAgent(c.Request.Context(), token)
		if err != nil {
			var e *apierr.Error
			if errors.As(err, &e) {
				failures.Take(c.ClientIP(), time.Now())
			}
			Fail(c, err)
			return
		}
		c.Set(agentKey, a)
		c.Next()
	}
}

// Agent returns the authenticated agent; AgentAuth must have run.
func Agent(c *gin.Context) *host.Agent { return c.MustGet(agentKey).(*host.Agent) }
