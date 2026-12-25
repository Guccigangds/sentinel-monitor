package notification

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"time"
)

// Message is a channel-independent notification, stored in the outbox.
type Message struct {
	Title  string    `json:"title"`
	Body   string    `json:"body"`
	Level  string    `json:"level"` // critical, warning, info or good
	Fields []Field   `json:"fields"`
	At     time.Time `json:"at"`
}

// Field is a labelled detail.
type Field struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// deliveryError carries retry information and a message free of secrets.
type deliveryError struct {
	msg        string
	permanent  bool
	retryAfter time.Duration
}

func (e *deliveryError) Error() string { return e.msg }

// Discord posts messages to Discord webhooks.
type Discord struct {
	client   *http.Client
	hosts    []string
	insecure []string
}

// NewDiscord restricts destinations to the given hosts, which prevents the
// server from being used to reach arbitrary internal addresses. Hosts listed
// in insecure may use plain HTTP and exist for tests.
func NewDiscord(hosts, insecure []string) *Discord {
	return &Discord{
		client: &http.Client{
			Timeout: 10 * time.Second,
			// A redirect could leave the allowlist.
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		hosts: hosts, insecure: insecure,
	}
}

var webhookPath = regexp.MustCompile(`^/api(/v\d+)?/webhooks/\d+/[A-Za-z0-9_-]+$`)

// ValidateURL returns a user-facing problem, or "".
func (d *Discord) ValidateURL(raw string) string {
	u, err := url.Parse(raw)
	const want = "Enter a Discord webhook URL such as https://discord.com/api/webhooks/<id>/<token>."
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" || !webhookPath.MatchString(u.Path) {
		return want
	}
	if (u.Scheme == "https" && slices.Contains(d.hosts, u.Host)) || (u.Scheme == "http" && slices.Contains(d.insecure, u.Host)) {
		return ""
	}
	return want
}

var levelColor = map[string]int{"critical": 0xDC3C3D, "warning": 0xFBB315, "info": 0x338CED, "good": 0x0AAC23}

func clip(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n-1]) + "…"
	}
	return s
}

// Send delivers one message. Errors never contain the webhook URL.
func (d *Discord) Send(ctx context.Context, webhookURL string, m Message) error {
	type field struct {
		Name   string `json:"name"`
		Value  string `json:"value"`
		Inline bool   `json:"inline"`
	}
	fields := make([]field, 0, len(m.Fields))
	for _, f := range m.Fields {
		fields = append(fields, field{clip(f.Name, 256), clip(f.Value, 1024), true})
	}
	body, err := json.Marshal(map[string]any{
		"username": "Sentinel",
		// Host names are user input; never let them ping anyone.
		"allowed_mentions": map[string]any{"parse": []string{}},
		"embeds": []any{map[string]any{
			"title": clip(m.Title, 256), "description": clip(m.Body, 4000), "color": levelColor[m.Level],
			"fields": fields, "timestamp": m.At.UTC().Format(time.RFC3339), "footer": map[string]string{"text": "Sentinel Observability"},
		}},
	})
	if err != nil {
		return &deliveryError{msg: "encode message", permanent: true}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, webhookURL, bytes.NewReader(body))
	if err != nil {
		return &deliveryError{msg: "invalid webhook URL", permanent: true}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "Sentinel-Observability")
	res, err := d.client.Do(req)
	if err != nil {
		// url.Error embeds the full URL, which is the credential: unwrap it.
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return &deliveryError{msg: "request failed: " + err.Error()}
	}
	defer func() { _ = res.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	switch {
	case res.StatusCode >= 200 && res.StatusCode < 300:
		return nil
	case res.StatusCode == http.StatusTooManyRequests:
		e := &deliveryError{msg: "rate limited by Discord"}
		if s, err := strconv.ParseFloat(res.Header.Get("Retry-After"), 64); err == nil && s > 0 && s < 3600 {
			e.retryAfter = time.Duration(s * float64(time.Second))
		}
		return e
	default:
		return &deliveryError{
			msg:       fmt.Sprintf("Discord responded with HTTP %d", res.StatusCode),
			permanent: res.StatusCode < 500 && res.StatusCode != http.StatusRequestTimeout,
		}
	}
}
