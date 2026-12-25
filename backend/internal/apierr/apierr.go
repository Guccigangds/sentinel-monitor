// Package apierr defines the error type shared by services and the HTTP layer.
// Services return *Error for conditions a client can act on; anything else is
// treated as an internal failure and never described to the client.
package apierr

import (
	"fmt"
	"net/http"
	"time"
)

// Error is safe to serialise to API clients.
type Error struct {
	Status     int               `json:"-"`
	RetryAfter time.Duration     `json:"-"`
	Code       string            `json:"code"`
	Message    string            `json:"message"`
	Fields     map[string]string `json:"fields,omitempty"`
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }

// New builds an error with an explicit HTTP status.
func New(status int, code, format string, args ...any) *Error {
	return &Error{Status: status, Code: code, Message: fmt.Sprintf(format, args...)}
}

// Invalid reports a malformed request.
func Invalid(format string, args ...any) *Error {
	return New(http.StatusBadRequest, "invalid_request", format, args...)
}

// Validation reports per-field problems. It returns nil when there are none.
func Validation(fields map[string]string) error {
	if len(fields) == 0 {
		return nil
	}
	return &Error{
		Status: http.StatusUnprocessableEntity, Code: "validation_failed",
		Message: "One or more fields are invalid.", Fields: fields,
	}
}

// NotFound reports a missing resource.
func NotFound(what string) *Error {
	return New(http.StatusNotFound, "not_found", "%s not found.", what)
}

// Conflict reports a uniqueness or state conflict.
func Conflict(code, format string, args ...any) *Error {
	return New(http.StatusConflict, code, format, args...)
}

// Unauthorized reports missing or invalid credentials.
func Unauthorized(message string) *Error {
	return New(http.StatusUnauthorized, "unauthorized", "%s", message)
}

// Forbidden reports insufficient rights.
func Forbidden(code, message string) *Error {
	return New(http.StatusForbidden, code, "%s", message)
}

// RateLimited reports throttling.
func RateLimited(retryAfter time.Duration) *Error {
	return &Error{
		Status: http.StatusTooManyRequests, Code: "rate_limited",
		Message: "Too many requests. Try again shortly.", RetryAfter: retryAfter,
	}
}
