package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var token = "snt_" + strings.Repeat("a", 64)

func load(path string, env map[string]string) (*Config, error) {
	return Load(path, func(k string) (string, bool) { v, ok := env[k]; return v, ok })
}

func write(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestEnvironmentOverridesFile(t *testing.T) {
	p := write(t, "server_url: https://file.example/\ntoken: "+token+"\ncollection_interval: 30s\nhostname: from-file\n")
	c, err := load(p, map[string]string{"AGENT_HOSTNAME": "from-env", "AGENT_LOG_LEVEL": "debug"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Hostname != "from-env" || c.Interval != 30*time.Second || c.ServerURL.String() != "https://file.example" || c.Insecure() {
		t.Errorf("%+v", c)
	}
	for name, excluded := range map[string]bool{"eth0": false, "Wi-Fi": false, "lo": true, "veth12ab": true, "docker0": true, "Loopback Pseudo-Interface 1": true, "local0": false} {
		if c.ExcludeInterfaces.MatchString(name) != excluded {
			t.Errorf("interface %s excluded = %v", name, !excluded)
		}
	}
}

func TestTokenFile(t *testing.T) {
	c, err := load("", map[string]string{"AGENT_SERVER_URL": "http://10.0.0.1:8090", "AGENT_TOKEN_FILE": write(t, token+"\n")})
	if err != nil || c.Token != token || !c.Insecure() {
		t.Errorf("%+v %v", c, err)
	}
}

func TestValidation(t *testing.T) {
	_, err := load("", nil)
	if err == nil || !strings.Contains(err.Error(), "AGENT_SERVER_URL is required") || !strings.Contains(err.Error(), "AGENT_TOKEN is required") {
		t.Errorf("%v", err)
	}
	for k, v := range map[string]string{
		"AGENT_SERVER_URL": "monitor:8080", "AGENT_TOKEN": "hunter2", "AGENT_COLLECTION_INTERVAL": "5", "AGENT_REQUEST_TIMEOUT": "0s",
		"AGENT_LOG_LEVEL": "loud", "AGENT_BUFFER_SIZE": "0", "AGENT_EXCLUDE_INTERFACES": "(", "AGENT_PER_CORE_CPU": "yes", "AGENT_TOKEN_FILE": "/nonexistent",
	} {
		env := map[string]string{"AGENT_SERVER_URL": "http://localhost", "AGENT_TOKEN": token}
		if k == "AGENT_TOKEN_FILE" {
			delete(env, "AGENT_TOKEN")
		}
		env[k] = v
		if _, err := load("", env); err == nil {
			t.Errorf("%s=%s accepted", k, v)
		} else if strings.Contains(err.Error(), "hunter2") {
			t.Error("error echoes the token")
		}
	}
	if _, err := load(write(t, "tokn: x\n"), nil); err == nil || !strings.Contains(err.Error(), "tokn") {
		t.Errorf("misspelt key: %v", err)
	}
	if _, err := load("/nonexistent.yaml", nil); err == nil {
		t.Error("missing file accepted")
	}
}
