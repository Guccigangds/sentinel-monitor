// Package identity describes the machine the agent runs on.
package identity

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/host"
)

// Info is the registration payload.
type Info struct {
	MachineID       string     `json:"machine_id"`
	Hostname        string     `json:"hostname"`
	OperatingSystem string     `json:"operating_system"`
	PlatformVersion string     `json:"platform_version"`
	Architecture    string     `json:"architecture"`
	CPUCores        int        `json:"cpu_cores"`
	AgentVersion    string     `json:"agent_version"`
	BootTime        *time.Time `json:"boot_time,omitempty"`
}

// Detect gathers machine details. hostname and instanceID override detection.
func Detect(ctx context.Context, version, hostname, instanceID string) (Info, error) {
	i := Info{Hostname: hostname, Architecture: runtime.GOARCH, OperatingSystem: runtime.GOOS, AgentVersion: version, CPUCores: runtime.NumCPU()}
	if n, err := cpu.CountsWithContext(ctx, true); err == nil && n > 0 {
		i.CPUCores = n
	}
	if h, err := host.InfoWithContext(ctx); err == nil {
		if h.Platform != "" {
			i.OperatingSystem = h.Platform
		}
		i.PlatformVersion = h.PlatformVersion
		if h.BootTime > 0 {
			t := time.Unix(int64(h.BootTime), 0).UTC() // #nosec G115 -- seconds since 1970
			i.BootTime = &t
		}
		if instanceID == "" {
			instanceID = h.HostID
		}
	}
	if i.Hostname == "" {
		n, err := os.Hostname()
		if err != nil {
			return i, errors.New("cannot determine the hostname: set AGENT_HOSTNAME")
		}
		i.Hostname = n
	}
	if instanceID == "" {
		return i, errors.New("cannot determine a machine ID: set AGENT_INSTANCE_ID to a unique value")
	}
	i.MachineID = Fingerprint(instanceID)
	return i, nil
}

// Fingerprint hashes a machine ID. The raw value is confidential on Linux (see
// machine-id(5)) and is only needed to recognise the same machine again.
func Fingerprint(id string) string {
	sum := sha256.Sum256([]byte("sentinel:" + strings.ToLower(strings.TrimSpace(id))))
	return hex.EncodeToString(sum[:])
}
