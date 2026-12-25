// Package collector turns operating system readings into Sentinel metrics.
package collector

import (
	"context"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
	"github.com/shirou/gopsutil/v4/net"
)

// CPUTime is cumulative CPU time in seconds.
type CPUTime struct{ Busy, Total float64 }

// Memory is a physical memory reading in bytes.
type Memory struct{ Total, Available uint64 }

// Filesystem is one mounted filesystem.
type Filesystem struct{ Device, Mountpoint string }

// Usage is filesystem usage in bytes. Free excludes space reserved for root.
type Usage struct{ Used, Free uint64 }

// Interface holds cumulative counters of one network interface.
type Interface struct {
	Name                 string
	RxBytes, TxBytes     uint64
	RxPackets, TxPackets uint64
	RxErrors, TxErrors   uint64
}

// Source reads the operating system. Tests replace it with fixed values.
type Source interface {
	CPUTimes(ctx context.Context, perCore bool) ([]CPUTime, error)
	Memory(ctx context.Context) (Memory, error)
	Filesystems(ctx context.Context) ([]Filesystem, error)
	Usage(ctx context.Context, mountpoint string) (Usage, error)
	Interfaces(ctx context.Context) ([]Interface, error)
}

// System is the real Source, backed by gopsutil.
type System struct{}

// CPUTimes implements Source.
func (System) CPUTimes(ctx context.Context, perCore bool) ([]CPUTime, error) {
	ts, err := cpu.TimesWithContext(ctx, perCore)
	if err != nil {
		return nil, err
	}
	out := make([]CPUTime, len(ts))
	for i, t := range ts {
		// Guest time is already contained in user time on Linux.
		busy := t.User + t.System + t.Nice + t.Irq + t.Softirq + t.Steal
		out[i] = CPUTime{Busy: busy, Total: busy + t.Idle + t.Iowait}
	}
	return out, nil
}

// Memory implements Source.
func (System) Memory(ctx context.Context) (Memory, error) {
	v, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return Memory{}, err
	}
	return Memory{Total: v.Total, Available: v.Available}, nil
}

// Filesystems implements Source; it lists physical devices only.
func (System) Filesystems(ctx context.Context) ([]Filesystem, error) {
	ps, err := disk.PartitionsWithContext(ctx, false)
	out := make([]Filesystem, 0, len(ps))
	for _, p := range ps {
		out = append(out, Filesystem{Device: p.Device, Mountpoint: p.Mountpoint})
	}
	return out, err
}

// Usage implements Source.
func (System) Usage(ctx context.Context, mountpoint string) (Usage, error) {
	u, err := disk.UsageWithContext(ctx, mountpoint)
	if err != nil {
		return Usage{}, err
	}
	return Usage{Used: u.Used, Free: u.Free}, nil
}

// Interfaces implements Source.
func (System) Interfaces(ctx context.Context) ([]Interface, error) {
	cs, err := net.IOCountersWithContext(ctx, true)
	if err != nil {
		return nil, err
	}
	out := make([]Interface, len(cs))
	for i, c := range cs {
		out[i] = Interface{c.Name, c.BytesRecv, c.BytesSent, c.PacketsRecv, c.PacketsSent, c.Errin, c.Errout}
	}
	return out, nil
}
