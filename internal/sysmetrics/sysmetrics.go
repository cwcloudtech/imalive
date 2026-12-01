// Package sysmetrics collects the node metrics (disk, memory, swap, cpu)
// with gopsutil, returning exactly the payload psutil produced in Python.
package sysmetrics

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"sync"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"

	"imalive/internal/utils"
)

// PyFloat is a float64 serialized like Python (5.0, not 5).
type PyFloat float64

func (f PyFloat) MarshalJSON() ([]byte, error) {
	v := float64(f)
	if math.IsNaN(v) || math.IsInf(v, 0) {
		v = 0
	}
	return []byte(utils.FormatPyFloat(v)), nil
}

func (f PyFloat) String() string { return utils.FormatPyFloat(float64(f)) }

type DiskUsage struct {
	Total   PyFloat `json:"total"`
	Used    PyFloat `json:"used"`
	Free    PyFloat `json:"free"`
	Percent PyFloat `json:"percent"`
}

type VirtualMemoryNumeric struct {
	Total     uint64 `json:"total"`
	Available uint64 `json:"available"`
	Used      uint64 `json:"used"`
}

type VirtualMemory struct {
	Total     string               `json:"total"`
	Used      string               `json:"used"`
	Available string               `json:"available"`
	Percent   PyFloat              `json:"percent"`
	Numeric   VirtualMemoryNumeric `json:"numeric"`
}

type SwapMemoryNumeric struct {
	Total uint64 `json:"total"`
	Used  uint64 `json:"used"`
	Free  uint64 `json:"free"`
}

type SwapMemory struct {
	Total   string            `json:"total"`
	Used    string            `json:"used"`
	Free    string            `json:"free"`
	Percent PyFloat           `json:"percent"`
	Numeric SwapMemoryNumeric `json:"numeric"`
}

type CPUPercent struct {
	All    PyFloat   `json:"all"`
	Percpu []PyFloat `json:"percpu"`
}

type CPUCount struct {
	All         *int `json:"all"`
	WithLogical *int `json:"with_logical"`
}

// CPUTimes are psutil's cpu_times as lists (user, nice, system, idle, iowait,
// irq, softirq, steal, guest, guest_nice on Linux).
type CPUTimes struct {
	All    []PyFloat   `json:"all"`
	Percpu [][]PyFloat `json:"percpu"`
}

type CPU struct {
	Percent CPUPercent `json:"percent"`
	Count   CPUCount   `json:"count"`
	Times   CPUTimes   `json:"times"`
}

// AllMetrics is the /v1/metrics payload, also published by the heartbit.
type AllMetrics struct {
	Status        string        `json:"status"`
	Type          string        `json:"type"`
	Name          string        `json:"name"`
	Time          string        `json:"time"`
	DiskUsage     DiskUsage     `json:"disk_usage"`
	VirtualMemory VirtualMemory `json:"virtual_memory"`
	SwapMemory    SwapMemory    `json:"swap_memory"`
	CPU           CPU           `json:"cpu"`
}

// Collect gathers every metric. It takes about one second, the cpu percent
// sampling interval (psutil.cpu_percent(interval=1)).
func Collect(ctx context.Context) AllMetrics {
	return AllMetrics{
		Status:        "ok",
		Type:          "heartbit",
		Name:          utils.GetEnv("IMALIVE_NODE_NAME", "anode"),
		Time:          utils.PyIsoNow(),
		DiskUsage:     diskUsage(ctx),
		VirtualMemory: virtualMemory(ctx),
		SwapMemory:    swapMemory(ctx),
		CPU:           cpuMetrics(ctx),
	}
}

func diskUsage(ctx context.Context) DiskUsage {
	d, err := disk.UsageWithContext(ctx, "/")
	if err != nil || d.Total == 0 {
		return DiskUsage{}
	}
	div := math.Pow(1024, 3)
	total, used, free := float64(d.Total)/div, float64(d.Used)/div, float64(d.Free)/div
	return DiskUsage{Total: PyFloat(total), Used: PyFloat(used), Free: PyFloat(free), Percent: PyFloat(used / total * 100)}
}

func virtualMemory(ctx context.Context) VirtualMemory {
	m, err := mem.VirtualMemoryWithContext(ctx)
	if err != nil {
		return VirtualMemory{Total: Bytes2Human(0), Used: Bytes2Human(0), Available: Bytes2Human(0)}
	}
	return VirtualMemory{
		Total:     Bytes2Human(m.Total),
		Used:      Bytes2Human(m.Used),
		Available: Bytes2Human(m.Available),
		Percent:   PyFloat(percent(m.Used, m.Total)),
		Numeric:   VirtualMemoryNumeric{Total: m.Total, Available: m.Available, Used: m.Used},
	}
}

func swapMemory(ctx context.Context) SwapMemory {
	s, err := mem.SwapMemoryWithContext(ctx)
	if err != nil {
		s = &mem.SwapMemoryStat{}
	}
	return SwapMemory{
		Total:   Bytes2Human(s.Total),
		Used:    Bytes2Human(s.Used),
		Free:    Bytes2Human(s.Free),
		Percent: PyFloat(round1(percent(s.Used, s.Total))),
		Numeric: SwapMemoryNumeric{Total: s.Total, Used: s.Used, Free: s.Free},
	}
}

func cpuMetrics(ctx context.Context) CPU {
	var (
		wg     sync.WaitGroup
		all    []float64
		percpu []float64
	)
	// Both samplings run in parallel over the same 1s interval.
	wg.Add(2)
	go func() { defer wg.Done(); all, _ = cpu.PercentWithContext(ctx, time.Second, false) }()
	go func() { defer wg.Done(); percpu, _ = cpu.PercentWithContext(ctx, time.Second, true) }()
	wg.Wait()

	c := CPU{Percent: CPUPercent{Percpu: []PyFloat{}}, Times: CPUTimes{All: []PyFloat{}, Percpu: [][]PyFloat{}}}
	if len(all) > 0 {
		c.Percent.All = PyFloat(round1(all[0]))
	}
	for _, p := range percpu {
		c.Percent.Percpu = append(c.Percent.Percpu, PyFloat(round1(p)))
	}
	if n, err := cpu.CountsWithContext(ctx, true); err == nil && n > 0 {
		c.Count.All = &n
	}
	if n, err := cpu.CountsWithContext(ctx, false); err == nil && n > 0 {
		c.Count.WithLogical = &n
	}
	if t, err := cpu.TimesWithContext(ctx, false); err == nil && len(t) > 0 {
		c.Times.All = timesList(t[0])
	}
	if ts, err := cpu.TimesWithContext(ctx, true); err == nil {
		for _, t := range ts {
			c.Times.Percpu = append(c.Times.Percpu, timesList(t))
		}
	}
	return c
}

func timesList(t cpu.TimesStat) []PyFloat {
	if runtime.GOOS != "linux" {
		return []PyFloat{PyFloat(t.User), PyFloat(t.Nice), PyFloat(t.System), PyFloat(t.Idle)}
	}
	return []PyFloat{
		PyFloat(t.User), PyFloat(t.Nice), PyFloat(t.System), PyFloat(t.Idle), PyFloat(t.Iowait),
		PyFloat(t.Irq), PyFloat(t.Softirq), PyFloat(t.Steal), PyFloat(t.Guest), PyFloat(t.GuestNice),
	}
}

func percent(used, total uint64) float64 {
	if total == 0 {
		return 0
	}
	return float64(used) / float64(total) * 100
}

func round1(f float64) float64 { return math.Round(f*10) / 10 }

var symbols = []string{"K", "M", "G", "T", "P", "E", "Z", "Y"}

// Bytes2Human is psutil's bytes2human ("%(value).1f%(symbol)s"): 1.9G, 530.9M, 0.0B.
func Bytes2Human(n uint64) string {
	for i := len(symbols) - 1; i >= 0; i-- {
		prefix := math.Pow(1024, float64(i+1))
		if float64(n) >= prefix {
			return fmt.Sprintf("%.1f%s", float64(n)/prefix, symbols[i])
		}
	}
	return fmt.Sprintf("%.1fB", float64(n))
}
