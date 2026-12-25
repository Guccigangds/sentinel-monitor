package collector

import (
	"context"
	"errors"
	"math"
	"regexp"
	"strings"
	"testing"
	"time"
)

type fake struct {
	cpu, cores []CPUTime
	mem        Memory
	fs         []Filesystem
	usage      map[string]Usage
	ifs        []Interface
	err        map[string]error
}

func (f *fake) CPUTimes(_ context.Context, per bool) ([]CPUTime, error) {
	if per {
		return f.cores, f.err["cores"]
	}
	return f.cpu, f.err["cpu"]
}
func (f *fake) Memory(context.Context) (Memory, error)            { return f.mem, f.err["mem"] }
func (f *fake) Filesystems(context.Context) ([]Filesystem, error) { return f.fs, f.err["fs"] }
func (f *fake) Usage(_ context.Context, m string) (Usage, error) {
	u, ok := f.usage[m]
	if !ok {
		return u, errors.New("device not ready")
	}
	return u, nil
}
func (f *fake) Interfaces(context.Context) ([]Interface, error) { return f.ifs, f.err["net"] }

func healthy() *fake {
	return &fake{
		cpu: []CPUTime{{100, 1000}}, cores: []CPUTime{{50, 500}, {50, 500}}, mem: Memory{Total: 1000, Available: 250},
		fs: []Filesystem{{"sda1", "/"}}, usage: map[string]Usage{"/": {Used: 30, Free: 70}},
		ifs: []Interface{{Name: "eth0", RxBytes: 1000, TxBytes: 500}}, err: map[string]error{},
	}
}

func newTest(f *fake) (*Collector, *time.Time) {
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	c := New(f, now.Add(-time.Hour), true, regexp.MustCompile(`^lo$`), regexp.MustCompile(`^/snap/`))
	c.now = func() time.Time { return now }
	return c, &now
}

func find(ms []Metric, name string, attrs ...string) (float64, bool) {
next:
	for _, m := range ms {
		if m.Name != name {
			continue
		}
		for i := 0; i < len(attrs); i += 2 {
			if m.Attributes[attrs[i]] != attrs[i+1] {
				continue next
			}
		}
		return m.Value, true
	}
	return 0, false
}

func expect(t *testing.T, ms []Metric, want float64, name string, attrs ...string) {
	t.Helper()
	if v, ok := find(ms, name, attrs...); !ok || math.Abs(v-want) > 1e-9 {
		t.Errorf("%s%v = %v (present %v), want %v", name, attrs, v, ok, want)
	}
}

func TestCollect(t *testing.T) {
	f := healthy()
	c, now := newTest(f)
	_, ms, err := c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"system.cpu.utilization", "system.network.throughput"} {
		if _, ok := find(ms, n); ok {
			t.Errorf("%s needs two readings", n)
		}
	}
	expect(t, ms, 75, "system.memory.utilization")
	expect(t, ms, 750, "system.memory.usage", "state", "used")
	expect(t, ms, 30, "system.filesystem.utilization", "mountpoint", "/")
	expect(t, ms, 100, "system.filesystem.limit", "mountpoint", "/")
	expect(t, ms, 1000, "system.network.io", "device", "eth0", "direction", "receive")
	expect(t, ms, 3600, "system.uptime")

	*now = now.Add(5 * time.Second)
	f.cpu, f.cores = []CPUTime{{125, 1100}}, []CPUTime{{100, 550}, {50, 550}}
	f.ifs = []Interface{{Name: "eth0", RxBytes: 2000, TxBytes: 750}}
	_, ms, err = c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	expect(t, ms, 25, "system.cpu.utilization", "cpu", "total")
	expect(t, ms, 100, "system.cpu.utilization", "cpu", "0")
	expect(t, ms, 0, "system.cpu.utilization", "cpu", "1")
	expect(t, ms, 200, "system.network.throughput", "direction", "receive")
	expect(t, ms, 50, "system.network.throughput", "direction", "transmit")
}

func TestSubsystemsFailIndependently(t *testing.T) {
	f := healthy()
	f.err["cpu"], f.err["net"] = errors.New("cpu broken"), errors.New("net broken")
	f.fs = append(f.fs, Filesystem{"cdrom", "/media"})
	c, _ := newTest(f)
	_, ms, err := c.Collect(context.Background())
	if err == nil {
		t.Fatal("failures must be reported")
	}
	for _, s := range []string{"cpu broken", "net broken", "/media"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("%q missing from %v", s, err)
		}
	}
	expect(t, ms, 75, "system.memory.utilization")
	expect(t, ms, 30, "system.filesystem.utilization", "mountpoint", "/")
}

func TestImplausibleReadingsAreDiscarded(t *testing.T) {
	f := healthy()
	f.mem = Memory{Total: 10, Available: 20}
	c, _ := newTest(f)
	_, ms, err := c.Collect(context.Background())
	if _, ok := find(ms, "system.memory.usage"); ok || err == nil {
		t.Errorf("implausible memory accepted, err %v", err)
	}
	for want, m := range map[string]Metric{"finite": {Value: math.NaN()}, "negative": {Value: -1}, "above": {Value: 101, Unit: "%"}, "": {Value: 5}} {
		if got := check(m); (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("check(%v) = %q", m.Value, got)
		}
	}
}

func TestFilesystemFiltering(t *testing.T) {
	f := healthy()
	f.fs = []Filesystem{{"sda1", "/"}, {"sda1", "/bind"}, {"loop0", "/snap/core"}, {"proc", "/empty"}}
	f.usage["/bind"], f.usage["/snap/core"], f.usage["/empty"] = Usage{30, 70}, Usage{1, 0}, Usage{}
	c, _ := newTest(f)
	ms, err := c.disk(context.Background(), time.Time{})
	if err != nil || len(ms) != 4 {
		t.Errorf("got %d metrics, want the 4 of / only (%v)", len(ms), err)
	}
}

func TestUtilization(t *testing.T) {
	for _, tc := range []struct {
		name      string
		prev, cur CPUTime
		want      float64
		ok        bool
	}{
		{"normal", CPUTime{0, 0}, CPUTime{1, 4}, 25, true},
		{"no time passed", CPUTime{1, 4}, CPUTime{1, 4}, 0, false},
		{"counters reset", CPUTime{100, 400}, CPUTime{1, 4}, 0, false},
		{"rounding above total", CPUTime{0, 0}, CPUTime{4.0001, 4}, 100, true},
	} {
		if got, ok := utilization(tc.prev, tc.cur); got != tc.want || ok != tc.ok {
			t.Errorf("%s: %v %v", tc.name, got, ok)
		}
	}
}

func TestThroughput(t *testing.T) {
	m := func(is ...Interface) map[string]Interface {
		out := map[string]Interface{}
		for _, i := range is {
			out[i.Name] = i
		}
		return out
	}
	a := func(rx uint64) Interface { return Interface{Name: "a", RxBytes: rx} }
	b := func(rx uint64) Interface { return Interface{Name: "b", RxBytes: rx} }
	for _, tc := range []struct {
		name      string
		prev, cur map[string]Interface
		elapsed   time.Duration
		want      float64
		ok        bool
	}{
		{"steady", m(a(100)), m(a(600)), 5 * time.Second, 100, true},
		{"first reading", nil, m(a(600)), 5 * time.Second, 0, false},
		{"counter reset", m(a(1e9)), m(a(50)), 5 * time.Second, 10, true},
		{"interface disappears", m(a(0), b(1e9)), m(a(50)), 5 * time.Second, 10, true},
		{"interface appears", m(a(0)), m(a(50), b(1e9)), 5 * time.Second, 10, true},
		{"all replaced", m(a(0)), m(b(5)), 5 * time.Second, 0, false},
		{"clock did not advance", m(a(0)), m(a(5)), 0, 0, false},
	} {
		if rx, _, ok := throughput(tc.prev, tc.cur, tc.elapsed); rx != tc.want || ok != tc.ok {
			t.Errorf("%s: %v %v, want %v %v", tc.name, rx, ok, tc.want, tc.ok)
		}
	}
}

func TestInterfaceFiltering(t *testing.T) {
	f := healthy()
	f.ifs = append(f.ifs, Interface{Name: "lo", RxBytes: 9}, Interface{Name: "unused"})
	c, _ := newTest(f)
	ms, _ := c.network(context.Background(), time.Now())
	if len(ms) != 6 {
		t.Errorf("%d metrics, want 6 for eth0 only", len(ms))
	}
}

// Reads the machine running the tests.
func TestSystemSource(t *testing.T) {
	c := New(System{}, time.Time{}, true, regexp.MustCompile(`^$`), regexp.MustCompile(`^$`))
	_, _, _ = c.Collect(context.Background())
	time.Sleep(300 * time.Millisecond)
	_, ms, err := c.Collect(context.Background())
	if err != nil {
		t.Logf("partial: %v", err) // e.g. an empty optical drive
	}
	for _, n := range []string{"system.cpu.utilization", "system.memory.utilization"} {
		if v, ok := find(ms, n); !ok || v < 0 || v > 100 {
			t.Errorf("%s = %v, present %v", n, v, ok)
		}
	}
}
