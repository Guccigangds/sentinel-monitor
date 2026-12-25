// Package config loads agent settings from an optional YAML file and the
// environment. Environment variables take precedence.
package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"
)

// Config is the validated agent configuration.
type Config struct {
	ServerURL         *url.URL
	Token             string
	Interval          time.Duration
	RequestTimeout    time.Duration
	Hostname          string
	InstanceID        string
	LogLevel          slog.Level
	CAFile            string
	BufferSize        int
	PerCoreCPU        bool
	ExcludeInterfaces *regexp.Regexp
	ExcludeMounts     *regexp.Regexp
}

// file mirrors the YAML document. Keys match the environment variables without
// the AGENT_ prefix.
type file struct {
	ServerURL         string `yaml:"server_url"`
	Token             string `yaml:"token"`
	TokenFile         string `yaml:"token_file"`
	Interval          string `yaml:"collection_interval"`
	RequestTimeout    string `yaml:"request_timeout"`
	Hostname          string `yaml:"hostname"`
	InstanceID        string `yaml:"instance_id"`
	LogLevel          string `yaml:"log_level"`
	CAFile            string `yaml:"ca_file"`
	BufferSize        int    `yaml:"buffer_size"`
	PerCoreCPU        *bool  `yaml:"per_core_cpu"`
	ExcludeInterfaces string `yaml:"exclude_interfaces"`
	ExcludeMounts     string `yaml:"exclude_mounts"`
}

// Virtual interfaces repeat traffic that a physical interface already counts.
const defaultExcludeInterfaces = `^(lo\d*|veth.*|br-.*|docker\d*|virbr.*|cni.*|flannel.*|cali.*|tunl\d*|Loopback.*)$`

// Bounds of the collection interval. The backend's offline and staleness
// limits assume agents report at least once a minute.
const (
	MinInterval = time.Second
	MaxInterval = time.Minute
)

// Load reads the file at path, if any, applies the environment and validates.
func Load(path string, lookup func(string) (string, bool)) (*Config, error) {
	perCore := true
	f := file{
		Interval: "5s", RequestTimeout: "10s", LogLevel: "info", BufferSize: 360, PerCoreCPU: &perCore,
		ExcludeInterfaces: defaultExcludeInterfaces, ExcludeMounts: `^(/snap/.*|/var/lib/docker/.*|/etc/(hosts|hostname|resolv\.conf))$`,
	}
	if path != "" {
		b, err := os.ReadFile(path) // #nosec G304 -- operator-supplied path
		if err != nil {
			return nil, fmt.Errorf("read config file: %w", err)
		}
		d := yaml.NewDecoder(bytes.NewReader(b))
		d.KnownFields(true)
		if err := d.Decode(&f); err != nil && !errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	env := func(key string, dst *string) {
		if v, ok := lookup(key); ok && v != "" {
			*dst = v
		}
	}
	env("AGENT_SERVER_URL", &f.ServerURL)
	env("AGENT_TOKEN_FILE", &f.TokenFile)
	env("AGENT_COLLECTION_INTERVAL", &f.Interval)
	env("AGENT_REQUEST_TIMEOUT", &f.RequestTimeout)
	env("AGENT_HOSTNAME", &f.Hostname)
	env("AGENT_INSTANCE_ID", &f.InstanceID)
	env("AGENT_LOG_LEVEL", &f.LogLevel)
	env("AGENT_CA_FILE", &f.CAFile)
	env("AGENT_EXCLUDE_INTERFACES", &f.ExcludeInterfaces)
	env("AGENT_EXCLUDE_MOUNTS", &f.ExcludeMounts)
	if v, ok := lookup("AGENT_PER_CORE_CPU"); ok && v != "" {
		on := v == "true"
		if !on && v != "false" {
			fail("AGENT_PER_CORE_CPU must be true or false")
		}
		f.PerCoreCPU = &on
	}
	if v, ok := lookup("AGENT_BUFFER_SIZE"); ok && v != "" {
		if _, err := fmt.Sscan(v, &f.BufferSize); err != nil {
			fail("AGENT_BUFFER_SIZE must be a number")
		}
	}
	envToken := ""
	env("AGENT_TOKEN", &envToken)
	switch {
	case envToken != "":
		f.Token = envToken
	case f.TokenFile != "":
		b, err := os.ReadFile(f.TokenFile)
		if err != nil {
			fail("read token file: %w", err)
		}
		f.Token = string(b)
	}

	c := &Config{
		Token: strings.TrimSpace(f.Token), Hostname: strings.TrimSpace(f.Hostname), InstanceID: strings.TrimSpace(f.InstanceID),
		CAFile: f.CAFile, BufferSize: f.BufferSize, PerCoreCPU: *f.PerCoreCPU,
	}
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(f.ServerURL), "/"))
	switch {
	case f.ServerURL == "":
		fail("AGENT_SERVER_URL is required, for example https://monitor.example.com")
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.RawQuery != "":
		fail("AGENT_SERVER_URL must look like https://monitor.example.com")
	}
	c.ServerURL = u
	switch {
	case c.Token == "":
		fail("AGENT_TOKEN is required: enroll the host in the dashboard to obtain one")
	case !strings.HasPrefix(c.Token, "snt_") || len(c.Token) != 68:
		fail("AGENT_TOKEN is malformed: expected the full token starting with snt_")
	}
	if c.Interval, err = time.ParseDuration(f.Interval); err != nil || c.Interval < MinInterval || c.Interval > MaxInterval {
		fail("AGENT_COLLECTION_INTERVAL must be a duration from %s to %s", MinInterval, MaxInterval)
	}
	if c.RequestTimeout, err = time.ParseDuration(f.RequestTimeout); err != nil || c.RequestTimeout < time.Second || c.RequestTimeout > time.Minute {
		fail("AGENT_REQUEST_TIMEOUT must be a duration from 1s to 1m")
	}
	if c.LogLevel.UnmarshalText([]byte(f.LogLevel)) != nil {
		fail("AGENT_LOG_LEVEL must be debug, info, warn or error")
	}
	if c.BufferSize < 1 || c.BufferSize > 10000 {
		fail("AGENT_BUFFER_SIZE must be from 1 to 10000 batches")
	}
	if c.ExcludeInterfaces, err = regexp.Compile(f.ExcludeInterfaces); err != nil {
		fail("AGENT_EXCLUDE_INTERFACES: %w", err)
	}
	if c.ExcludeMounts, err = regexp.Compile(f.ExcludeMounts); err != nil {
		fail("AGENT_EXCLUDE_MOUNTS: %w", err)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return c, nil
}

// Insecure reports whether the token would cross a network unencrypted.
func (c *Config) Insecure() bool {
	h := c.ServerURL.Hostname()
	return c.ServerURL.Scheme == "http" && h != "localhost" && h != "127.0.0.1" && h != "::1"
}
