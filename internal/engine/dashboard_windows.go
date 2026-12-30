//go:build windows

package engine

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/Samma3ll/corsair-lite/internal/config"
)

type Group int

const (
	Temperatures Group = iota
	Cooling
	Performance
	Power
	OtherTemps
)

type Reading struct {
	Key, Label, Unit, Detail string
	Group                    Group
	Value                    float64
	// A negative fill denotes a tachometer with no duty signal.
	Fill float64
}

// Readings only contains available sensors. A stopped fan or idle CPU is
// different from an absent device, and a disconnected hub can retain old data.
func (s State) Readings() []Reading {
	readings := make([]Reading, 0, 24)
	temp := func(key, label string, v float64, group Group) {
		readings = append(readings, Reading{Key: key, Label: label, Value: v, Unit: "°C", Group: group})
	}
	fan := func(key, label string, rpm int, duty float64) {
		readings = append(readings, Reading{Key: key, Label: label, Unit: "RPM", Group: Cooling, Value: float64(rpm), Fill: duty})
	}
	load := func(key, label string, v float64, detail string) {
		readings = append(readings, Reading{Key: key, Label: label, Unit: "%", Group: Performance, Value: v, Detail: detail, Fill: v})
	}
	memory := func(key, label string, used, total uint64) {
		if total > 0 {
			load(key, label, 100*float64(used)/float64(total), fmt.Sprintf("%.1f / %.1f GiB", float64(used)/(1<<30), float64(total)/(1<<30)))
		}
	}
	h, g, p := s.Hardware, s.GPU, s.PSU
	if h.Connected && h.HasCoolant {
		temp("coolant", "Coolant", h.CoolantTempC, Temperatures)
	}
	if s.CPU.Available {
		temp("cpu", "CPU", s.CPU.TempC, Temperatures)
	}
	if g.Available {
		temp("gpu", "GPU", g.TempC, Temperatures)
	}
	if h.Connected {
		for _, f := range h.Fans {
			if !f.Connected {
				continue
			}
			name := f.Name
			if f.IsPump {
				name = "Pump"
			}
			key := fmt.Sprintf("fan%d", h.FanSlot(f.Index)+1)
			if f.IsPump {
				key = "pump"
			}
			fan(key, name, f.RPM, float64(f.TargetPct))
		}
	}
	if g.Available && g.HasFanRPM {
		pct := -1.0
		if g.HasFanPercent {
			pct = float64(g.FanPercent)
		}
		fan("gpu-fan", "GPU fan", int(g.FanRPM), pct)
	}
	if p.Available && p.HasFan {
		fan("psu-fan", "PSU fan", p.FanRPM, -1)
	}
	if s.Perf.HasCPU {
		load("cpu-load", "CPU load", s.Perf.CPUPercent, "All cores")
	}
	if g.Available && g.HasLoad {
		detail := "Clock unavailable"
		if g.HasClock {
			detail = fmt.Sprintf("%d MHz", g.ClockMHz)
		}
		load("gpu-load", "GPU load", float64(g.Load), detail)
	}
	memory("ram", "Memory", s.Perf.RAMUsed, s.Perf.RAMTotal)
	if g.Available {
		memory("vram", "VRAM", g.MemoryUsed, g.MemoryTotal)
	}
	if p.Available {
		readings = append(readings, Reading{Key: "psu", Label: "PSU output", Unit: "W", Value: p.OutputW, Group: Power})
	}
	if g.Available && g.HasPower {
		readings = append(readings, Reading{Key: "gpu-w", Label: "GPU power", Unit: "W", Value: g.PowerW, Group: Power})
	}
	if h.Connected && h.HasProbe {
		temp("probe", "External probe", h.ProbeTempC, OtherTemps)
	}
	for _, d := range s.Perf.Drives {
		temp(fmt.Sprintf("disk%d", d.Index), fmt.Sprintf("NVMe %d", d.Index), d.TempC, OtherTemps)
		readings[len(readings)-1].Detail = d.Model
	}
	for i, ok := range s.CPU.HasCCD {
		if s.CPU.Available && ok {
			temp(fmt.Sprintf("ccd%d", i), fmt.Sprintf("CPU CCD%d", i+1), s.CPU.CCD[i], OtherTemps)
		}
	}
	for i, ok := range p.HasTemp {
		if p.Available && ok {
			temp(fmt.Sprintf("psu-temp%d", i), fmt.Sprintf("PSU sensor %d", i+1), p.TempC[i], OtherTemps)
		}
	}
	return readings
}

func Ordered(readings []Reading, prefs config.DashboardConfig, editing bool) []Reading {
	out := make([]Reading, 0, len(readings))
	for _, r := range readings {
		if editing || !slices.Contains(prefs.Hidden, r.Key) {
			out = append(out, r)
		}
	}
	rank := func(key string) int {
		i := slices.Index(prefs.Order, key)
		if i < 0 {
			return len(prefs.Order)
		}
		return i
	}
	slices.SortStableFunc(out, func(a, b Reading) int {
		if a.Group != b.Group {
			return int(a.Group - b.Group)
		}
		return rank(a.Key) - rank(b.Key)
	})
	return out
}

const BarCount = 36

type Trend struct {
	Min, Max float64
	Bars     [BarCount]float64
	Count    [BarCount]int
	Samples  int
	Span     time.Duration
}

type point struct {
	at    time.Time
	value float64
}
type series struct {
	points     [2401]point // one hour at the 1.5 s sample cadence
	next, size int
}
type History struct {
	mu     sync.RWMutex
	series map[string]*series
	latest time.Time
}

func (h *History) Record(at time.Time, readings []Reading) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.series == nil {
		h.series = make(map[string]*series)
	}
	h.latest = at
	for _, r := range readings {
		if r.Group == Cooling || r.Group == Performance {
			continue
		}
		s := h.series[r.Key]
		if s == nil {
			s = &series{}
			h.series[r.Key] = s
		}
		s.points[s.next] = point{at, r.Value}
		s.next = (s.next + 1) % len(s.points)
		s.size = min(s.size+1, len(s.points))
	}
	for key, s := range h.series {
		last := s.points[(s.next+len(s.points)-1)%len(s.points)]
		if at.Sub(last.at) > time.Hour {
			delete(h.series, key)
		}
	}
}

// Trend groups samples by elapsed time. Empty bins remain gaps, min/max
// reflect raw samples, and bars show the mean in each time bin.
func (h *History) Trend(key string, window time.Duration) Trend {
	h.mu.RLock()
	defer h.mu.RUnlock()
	s := h.series[key]
	if s == nil || s.size == 0 || window <= 0 {
		return Trend{}
	}
	oldest := s.points[(s.next+len(s.points)-s.size)%len(s.points)]
	t := Trend{Span: min(window, max(time.Minute, h.latest.Sub(oldest.at)))}
	for i := 0; i < s.size; i++ {
		p := s.points[(s.next+len(s.points)-1-i)%len(s.points)]
		age := h.latest.Sub(p.at)
		if age > t.Span {
			break
		}
		if age < 0 {
			continue
		}
		j := max(0, BarCount-1-int(age*BarCount/t.Span))
		if t.Samples == 0 || p.value < t.Min {
			t.Min = p.value
		}
		if t.Samples == 0 || p.value > t.Max {
			t.Max = p.value
		}
		t.Samples++
		t.Bars[j] += p.value
		t.Count[j]++
	}
	for i, n := range t.Count {
		if n > 0 {
			t.Bars[i] /= float64(n)
		}
	}
	return t
}

func (e *Engine) Trend(key string, window time.Duration) Trend { return e.history.Trend(key, window) }
