// Package sender delivers metrics to the Sentinel backend.
package sender

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/Guccigangds/sentinel-monitor/agent/internal/collector"
	"github.com/Guccigangds/sentinel-monitor/agent/internal/identity"
)

// Batch is one collection cycle.
type Batch struct {
	HostID       string             `json:"host_id"`
	AgentVersion string             `json:"agent_version"`
	CollectedAt  time.Time          `json:"collected_at"`
	Metrics      []collector.Metric `json:"metrics"`
}

// Result is the backend's answer to a batch.
type Result struct {
	Accepted int `json:"accepted"`
	Rejected int `json:"rejected"`
	Errors   []struct {
		Name   string `json:"name"`
		Reason string `json:"reason"`
	} `json:"errors"`
}

// StatusError is a non-2xx answer.
type StatusError struct {
	Status     int
	Code       string
	Message    string
	RetryAfter time.Duration
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("server answered HTTP %d (%s): %s", e.Status, e.Code, e.Message)
}

// Unauthorized reports rejected credentials.
func (e *StatusError) Unauthorized() bool { return e.Status == http.StatusUnauthorized }

// Permanent reports that repeating the same request cannot succeed.
func (e *StatusError) Permanent() bool {
	switch e.Status {
	case http.StatusBadRequest, http.StatusForbidden, http.StatusConflict, http.StatusRequestEntityTooLarge, http.StatusUnprocessableEntity:
		return true
	}
	return false
}

// Client talks to the agent API.
type Client struct {
	base  string
	token string
	http  *http.Client
}

// NewClient creates a client with a hard per-request timeout. caFile adds a
// private certificate authority.
func NewClient(base, token, caFile string, timeout time.Duration) (*Client, error) {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.MaxIdleConnsPerHost = 2
	tr.TLSClientConfig = &tls.Config{MinVersion: tls.VersionTLS12}
	if caFile != "" {
		pem, err := os.ReadFile(caFile) // #nosec G304 -- operator-supplied path
		if err != nil {
			return nil, fmt.Errorf("read CA file: %w", err)
		}
		roots, err := x509.SystemCertPool()
		if err != nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pem) {
			return nil, errors.New("the CA file contains no certificate")
		}
		tr.TLSClientConfig.RootCAs = roots
	}
	return &Client{base: base + "/api/v1/agent", token: token, http: &http.Client{
		Transport: tr, Timeout: timeout,
		// Never replay the token to wherever a redirect points.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}, nil
}

func (c *Client) post(ctx context.Context, path string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = res.Body.Close() }()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 1<<20))
	if err != nil {
		return err
	}
	if res.StatusCode/100 != 2 {
		e := &StatusError{Status: res.StatusCode, Code: "unknown", Message: http.StatusText(res.StatusCode)}
		var doc struct {
			Error struct{ Code, Message string }
		}
		if json.Unmarshal(raw, &doc) == nil && doc.Error.Code != "" {
			e.Code, e.Message = doc.Error.Code, doc.Error.Message
		}
		if s, err := strconv.Atoi(res.Header.Get("Retry-After")); err == nil && s > 0 {
			e.RetryAfter = min(time.Duration(s)*time.Second, 5*time.Minute)
		}
		return e
	}
	return json.Unmarshal(raw, out)
}

// Register announces the machine and returns the host ID bound to the token.
func (c *Client) Register(ctx context.Context, i identity.Info) (string, error) {
	var out struct {
		HostID string `json:"host_id"`
	}
	if err := c.post(ctx, "/register", i, &out); err != nil {
		return "", err
	}
	if out.HostID == "" {
		return "", errors.New("the server did not return a host ID; is AGENT_SERVER_URL correct?")
	}
	return out.HostID, nil
}

// Heartbeat tells the backend the agent is alive.
func (c *Client) Heartbeat(ctx context.Context) error {
	return c.post(ctx, "/heartbeat", struct{}{}, &struct{}{})
}

// Send delivers a batch.
func (c *Client) Send(ctx context.Context, b Batch) (Result, error) {
	var r Result
	err := c.post(ctx, "/metrics", b, &r)
	return r, err
}
