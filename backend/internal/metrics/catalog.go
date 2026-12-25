// Package metrics defines the metric contract and implements ingestion,
// querying and retention of time-series data.
package metrics

import (
	"math"
	"regexp"
	"slices"
	"strings"
)

// Metric types.
const (
	Gauge   = "gauge"
	Counter = "counter"
)

// HeartbeatAge is a synthetic, alert-only metric: seconds since a host was last
// heard from. It is computed from hosts.last_seen_at and never stored.
const HeartbeatAge = "sentinel.host.heartbeat_age"

// Definition is one entry of the closed metric catalogue. Anything outside it
// is rejected, which is what bounds names and label cardinality.
type Definition struct {
	Name        string              `json:"name"`
	Type        string              `json:"type"`
	Unit        string              `json:"unit"`
	Description string              `json:"description"`
	Attributes  map[string][]string `json:"attributes"` // empty list: free-form but length-limited
	// DefaultFilter picks the series that represent the whole host when a
	// query aggregates across series or an alert rule is evaluated.
	DefaultFilter map[string]string `json:"default_filter"`
	Max           float64           `json:"-"`
	AlertOnly     bool              `json:"alert_only"`
	Alertable     bool              `json:"alertable"`
}

var (
	direction = []string{"receive", "transmit"}
	cpuID     = regexp.MustCompile(`^(total|\d{1,4})$`)
)

func def(name, typ, unit, desc string, attrs map[string][]string) Definition {
	d := Definition{
		Name: name, Type: typ, Unit: unit, Description: desc, Attributes: attrs,
		DefaultFilter: map[string]string{}, Max: math.MaxFloat64, Alertable: typ == Gauge,
	}
	if attrs == nil {
		d.Attributes = map[string][]string{}
	}
	if unit == "%" {
		d.Max = 100
	}
	return d
}

var catalog = func() []Definition {
	cpu := def("system.cpu.utilization", Gauge, "%", "CPU time spent busy, in total and per logical core", map[string][]string{"cpu": {}})
	cpu.DefaultFilter = map[string]string{"cpu": "total"}
	hb := def(HeartbeatAge, Gauge, "s", "Time since the host was last heard from", nil)
	hb.AlertOnly = true
	return []Definition{
		cpu,
		def("system.memory.utilization", Gauge, "%", "Share of physical memory in use", nil),
		def("system.memory.usage", Gauge, "By", "Physical memory by state", map[string][]string{"state": {"used", "available"}}),
		def("system.memory.limit", Gauge, "By", "Total physical memory", nil),
		def("system.filesystem.utilization", Gauge, "%", "Share of filesystem capacity in use", map[string][]string{"mountpoint": {}}),
		def("system.filesystem.usage", Gauge, "By", "Filesystem space by state", map[string][]string{"mountpoint": {}, "state": {"used", "free"}}),
		def("system.filesystem.limit", Gauge, "By", "Total filesystem capacity", map[string][]string{"mountpoint": {}}),
		def("system.network.throughput", Gauge, "By/s", "Network throughput across physical interfaces", map[string][]string{"direction": direction}),
		def("system.network.io", Counter, "By", "Bytes transferred per interface since boot", map[string][]string{"device": {}, "direction": direction}),
		def("system.network.packets", Counter, "{packet}", "Packets transferred per interface since boot", map[string][]string{"device": {}, "direction": direction}),
		def("system.network.errors", Counter, "{error}", "Interface errors since boot", map[string][]string{"device": {}, "direction": direction}),
		def("system.uptime", Gauge, "s", "Time since the host booted", nil),
		hb,
	}
}()

// Catalog returns every known metric.
func Catalog() []Definition { return slices.Clone(catalog) }

// Lookup finds a metric definition by name.
func Lookup(name string) (Definition, bool) {
	for _, d := range catalog {
		if d.Name == name {
			return d, true
		}
	}
	return Definition{}, false
}

const maxAttributeLength = 200

// checkAttribute returns a problem description, or "".
func (d Definition) checkAttribute(key, value string) string {
	allowed, ok := d.Attributes[key]
	switch {
	case !ok:
		return "unknown attribute"
	case len(allowed) > 0 && !slices.Contains(allowed, value):
		return "attribute " + key + " has an unsupported value"
	case value == "" || len(value) > maxAttributeLength || strings.ContainsFunc(value, func(r rune) bool { return r < 0x20 || r == 0x7f }):
		return "attribute " + key + " must be 1 to 200 printable bytes"
	case key == "cpu" && !cpuID.MatchString(value):
		return "attribute cpu must be total or a core index"
	}
	return ""
}
