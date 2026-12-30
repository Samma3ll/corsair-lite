//go:build windows

package engine

import (
	"testing"
	"time"

	"github.com/Samma3ll/corsair-lite/internal/config"
	"github.com/Samma3ll/corsair-lite/internal/corsair"
	"github.com/Samma3ll/corsair-lite/internal/gpu"
)

func TestHistoryGapsAndTimeWindows(t *testing.T) {
	var h History
	now := time.Unix(1_000_000, 0)
	add := func(age time.Duration, value float64) {
		h.Record(now.Add(-age), []Reading{{Key: "cpu", Value: value}})
	}
	add(16*time.Minute, 101)
	add(7*time.Minute, 91)
	add(3*time.Minute, 81)
	add(time.Minute, 71)
	add(time.Second, 50)
	add(0, 60)
	for minutes, want := range map[int]float64{1: 71, 5: 81, 15: 91, 60: 101} {
		got := h.Trend("cpu", time.Duration(minutes)*time.Minute)
		if got.Min != 50 || got.Max != want || got.Bars[BarCount-1] != 55 || got.Count[BarCount-1] != 2 {
			t.Fatalf("%d minutes: %+v", minutes, got)
		}
		if got.Count[BarCount/2] != 0 {
			t.Fatal("gap was filled")
		}
	}
	h.Record(now.Add(2*time.Hour), nil)
	if h.Trend("cpu", time.Hour).Samples != 0 || len(h.series) != 0 {
		t.Fatal("retained expired device history")
	}
}

func TestBoundedHistory(t *testing.T) {
	var h History
	for i := 0; i <= 3000; i++ {
		h.Record(time.Unix(0, int64(i)*int64(1500*time.Millisecond)), []Reading{{Key: "psu", Group: Power, Value: float64(i)}})
	}
	got := h.Trend("psu", time.Hour)
	if got.Samples != 2401 || got.Min != 600 || got.Max != 3000 {
		t.Fatalf("window after wrap: %+v", got)
	}
}

func TestLoadDetails(t *testing.T) {
	var s State
	s.Perf.HasCPU = true
	s.GPU = gpu.Snapshot{Available: true, HasLoad: true, ClockMHz: 2120}
	for hasClock, want := range map[bool]string{false: "Clock unavailable", true: "2120 MHz"} {
		s.GPU.HasClock = hasClock
		details := make(map[string]string)
		for _, r := range s.Readings() {
			details[r.Key] = r.Detail
		}
		if details["cpu-load"] != "All cores" || details["gpu-load"] != want {
			t.Errorf("HasClock=%t: unexpected load details %v", hasClock, details)
		}
	}
}

func TestSensorVisibility(t *testing.T) {
	s := State{Hardware: sampleCorsairSnap(33)}
	s.GPU = gpu.Snapshot{Available: true, TempC: 59, HasFanRPM: true, FanRPM: 0}
	s.CPU.Available = true
	s.CPU.TempC = 65
	p := config.DashboardConfig{Order: []string{"gpu", "coolant"}, Hidden: []string{"cpu"}}
	rows := Ordered(s.Readings(), p, false)
	if len(rows) != 6 || rows[0].Key != "gpu" || rows[1].Key != "coolant" || rows[5].Key != "gpu-fan" || rows[5].Value != 0 {
		t.Fatalf("unexpected rows %+v", rows)
	}
	if edit := Ordered(s.Readings(), p, true); len(edit) != 7 || edit[2].Key != "cpu" {
		t.Fatal("hidden sensor missing in editor")
	}
	s.Hardware.Connected = false
	if got := Ordered(s.Readings(), p, false); len(got) != 2 {
		t.Fatalf("stale disconnected hub readings %+v", got)
	}
}

func TestManualFanSlotsWithoutPump(t *testing.T) {
	c := config.Default()
	c.CoolingPreset = config.PresetManual
	c.SyncFans = false
	c.FanDuties = [6]uint8{27, 35, 42, 55, 61, 73}
	h := corsair.Snapshot{Connected: true}
	for i := range c.FanDuties {
		h.Fans = append(h.Fans, corsair.FanChannel{Index: i, Connected: true})
	}
	got, _ := computeTargets(h, gpu.Snapshot{}, 0, c)
	for i, want := range c.FanDuties {
		if got[i] != want {
			t.Errorf("fan %d: got %d want %d", i, got[i], want)
		}
	}
}
