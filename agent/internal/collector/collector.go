package collector

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"time"
)

// Metric is one observation in the wire format of the ingestion API.
type Metric struct {
	Name       string            `json:"name"`
	Type       string            `json:"type"`
	Value      float64           `json:"value"`
	Unit       string            `json:"unit"`
	Attributes map[string]string `json:"attributes,omitempty"`
}

// Collector derives metrics from a Source. It remembers the previous counters,
// so it must not be used concurrently.
type Collector struct {
	src               Source
	boot              time.Time
	perCore           bool
	excludeInterfaces *regexp.Regexp
	excludeMounts     *regexp.Regexp
	now               func() time.Time

	prevCPU  []CPUTime
	prevCore []CPUTime
	prevNet  map[string]Interface
	prevAt   time.Time
}

// New creates a collector. A zero boot time omits uptime.
func New(src Source, boot time.Time, perCore bool, excludeInterfaces, excludeMounts *regexp.Regexp) *Collector {
	return &Collector{src: src, boot: boot, perCore: perCore, excludeInterfaces: excludeInterfaces, excludeMounts: excludeMounts, now: time.Now}
}

func gauge(name, unit string, v float64, attrs map[string]string) Metric {
	return Metric{Name: name, Type: "gauge", Unit: unit, Value: v, Attributes: attrs}
}

func counter(name, unit string, v uint64, device, direction string) Metric {
	return Metric{Name: name, Type: "counter", Unit: unit, Value: float64(v), Attributes: map[string]string{"device": device, "direction": direction}}
}

// Collect takes one reading. Subsystems fail independently: the metrics that
// could be read are returned together with an error describing the rest.
// Utilization and throughput need two readings, so the first call omits them.
func (c *Collector) Collect(ctx context.Context) (time.Time, []Metric, error) {
	at := c.now()
	var out []Metric
	var errs []error
	for _, part := range []struct {
		name string
		run  func(context.Context, time.Time) ([]Metric, error)
	}{{"cpu", c.cpu}, {"memory", c.memory}, {"disk", c.disk}, {"network", c.network}} {
		ms, err := part.run(ctx, at)
		out = append(out, ms...)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", part.name, err))
		}
	}
	if !c.boot.IsZero() && at.After(c.boot) {
		out = append(out, gauge("system.uptime", "s", math.Floor(at.Sub(c.boot).Seconds()), nil))
	}
	valid := out[:0]
	for _, m := range out {
		if problem := check(m); problem != "" {
			errs = append(errs, fmt.Errorf("%s: discarded %v: %s", m.Name, m.Value, problem))
			continue
		}
		valid = append(valid, m)
	}
	return at, valid, errors.Join(errs...)
}

// check guards against nonsensical driver or kernel readings.
func check(m Metric) string {
	switch {
	case math.IsNaN(m.Value) || math.IsInf(m.Value, 0):
		return "not a finite number"
	case m.Value < 0:
		return "negative"
	case m.Unit == "%" && m.Value > 100:
		return "above 100%"
	}
	return ""
}

// utilization returns the busy share between two readings. ok is false when no
// time passed or the counters went backwards (suspend, CPU hotplug).
func utilization(prev, cur CPUTime) (float64, bool) {
	total, busy := cur.Total-prev.Total, cur.Busy-prev.Busy
	if total <= 0 || busy < 0 {
		return 0, false
	}
	return min(100*busy/total, 100), true
}

func (c *Collector) cpu(ctx context.Context, _ time.Time) ([]Metric, error) {
	const name = "system.cpu.utilization"
	var out []Metric
	cur, err := c.src.CPUTimes(ctx, false)
	if err != nil {
		return nil, err
	}
	if len(cur) == 1 && len(c.prevCPU) == 1 {
		if v, ok := utilization(c.prevCPU[0], cur[0]); ok {
			out = append(out, gauge(name, "%", v, map[string]string{"cpu": "total"}))
		}
	}
	c.prevCPU = cur
	if !c.perCore {
		return out, nil
	}
	cores, err := c.src.CPUTimes(ctx, true)
	if err != nil {
		return out, err
	}
	if len(cores) == len(c.prevCore) { // a changed core count makes indexes incomparable
		for i := range cores {
			if v, ok := utilization(c.prevCore[i], cores[i]); ok {
				out = append(out, gauge(name, "%", v, map[string]string{"cpu": strconv.Itoa(i)}))
			}
		}
	}
	c.prevCore = cores
	return out, nil
}

func (c *Collector) memory(ctx context.Context, _ time.Time) ([]Metric, error) {
	m, err := c.src.Memory(ctx)
	if err != nil {
		return nil, err
	}
	if m.Total == 0 || m.Available > m.Total {
		return nil, fmt.Errorf("implausible reading: %d of %d bytes available", m.Available, m.Total)
	}
	used := m.Total - m.Available
	return []Metric{
		gauge("system.memory.limit", "By", float64(m.Total), nil),
		gauge("system.memory.usage", "By", float64(used), map[string]string{"state": "used"}),
		gauge("system.memory.usage", "By", float64(m.Available), map[string]string{"state": "available"}),
		gauge("system.memory.utilization", "%", 100*float64(used)/float64(m.Total), nil),
	}, nil
}

func (c *Collector) disk(ctx context.Context, _ time.Time) ([]Metric, error) {
	fss, err := c.src.Filesystems(ctx)
	if err != nil && len(fss) == 0 {
		return nil, err
	}
	var out []Metric
	var errs []error
	seen := map[string]bool{}
	for _, fs := range fss {
		// Bind mounts repeat a device; counting it twice would inflate capacity.
		if seen[fs.Device] || c.excludeMounts.MatchString(fs.Mountpoint) {
			continue
		}
		u, err := c.src.Usage(ctx, fs.Mountpoint)
		if err != nil { // an empty card reader or a stale network share, say
			errs = append(errs, fmt.Errorf("%s: %w", fs.Mountpoint, err))
			continue
		}
		total := u.Used + u.Free
		if total == 0 {
			continue
		}
		seen[fs.Device] = true
		at := func(state string) map[string]string {
			m := map[string]string{"mountpoint": fs.Mountpoint}
			if state != "" {
				m["state"] = state
			}
			return m
		}
		out = append(out,
			gauge("system.filesystem.limit", "By", float64(total), at("")),
			gauge("system.filesystem.usage", "By", float64(u.Used), at("used")),
			gauge("system.filesystem.usage", "By", float64(u.Free), at("free")),
			gauge("system.filesystem.utilization", "%", 100*float64(u.Used)/float64(total), at("")))
	}
	return out, errors.Join(errs...)
}

func (c *Collector) network(ctx context.Context, at time.Time) ([]Metric, error) {
	ifs, err := c.src.Interfaces(ctx)
	if err != nil {
		// Drop the baseline: a delta across the outage would be misdated.
		c.prevNet = nil
		return nil, err
	}
	cur := make(map[string]Interface, len(ifs))
	var out []Metric
	for _, i := range ifs {
		if c.excludeInterfaces.MatchString(i.Name) {
			continue
		}
		cur[i.Name] = i
		if (i == Interface{Name: i.Name}) {
			continue // never used; six all-zero series would only be noise
		}
		out = append(out,
			counter("system.network.io", "By", i.RxBytes, i.Name, "receive"), counter("system.network.io", "By", i.TxBytes, i.Name, "transmit"),
			counter("system.network.packets", "{packet}", i.RxPackets, i.Name, "receive"), counter("system.network.packets", "{packet}", i.TxPackets, i.Name, "transmit"),
			counter("system.network.errors", "{error}", i.RxErrors, i.Name, "receive"), counter("system.network.errors", "{error}", i.TxErrors, i.Name, "transmit"))
	}
	if rx, tx, ok := throughput(c.prevNet, cur, at.Sub(c.prevAt)); ok {
		out = append(out,
			gauge("system.network.throughput", "By/s", rx, map[string]string{"direction": "receive"}),
			gauge("system.network.throughput", "By/s", tx, map[string]string{"direction": "transmit"}))
	}
	c.prevNet, c.prevAt = cur, at
	return out, nil
}

// throughput sums counter increases over all interfaces present in both
// readings. An interface that appeared or vanished contributes nothing until it
// has two readings. A counter that went backwards restarted from zero, so its
// new value is the increase.
func throughput(prev, cur map[string]Interface, elapsed time.Duration) (rx, tx float64, ok bool) {
	if prev == nil || elapsed <= 0 {
		return 0, 0, false
	}
	delta := func(a, b uint64) float64 {
		if b < a {
			return float64(b)
		}
		return float64(b - a)
	}
	for name, now := range cur {
		if before, found := prev[name]; found {
			rx += delta(before.RxBytes, now.RxBytes)
			tx += delta(before.TxBytes, now.TxBytes)
			ok = true
		}
	}
	s := elapsed.Seconds()
	return rx / s, tx / s, ok
}
