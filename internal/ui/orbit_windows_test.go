//go:build windows

package ui

import (
	"fmt"
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"github.com/Samma3ll/corsair-lite/internal/config"
	"github.com/Samma3ll/corsair-lite/internal/corsair"
	"github.com/Samma3ll/corsair-lite/internal/engine"
	"github.com/Samma3ll/corsair-lite/internal/perf"
)

func sampleDashboard() (engine.State, *engine.History) {
	s := engine.State{Config: config.Default(), FanDriver: "Coolant"}
	s.Hardware = corsair.Snapshot{Connected: true, HasCoolant: true, CoolantTempC: 36.4, AIOType: "H150i ELITE CAPELLIX", Firmware: "2.11", TotalLEDs: 57}
	for i, rpm := range []int{2340, 1086, 1052, 1074} {
		duty := uint8(54)
		if i == 0 {
			duty = 72
		}
		s.Hardware.Fans = append(s.Hardware.Fans, corsair.FanChannel{Index: i, IsPump: i == 0, Connected: true, Name: fmt.Sprintf("Fan %d", i), RPM: rpm, TargetPct: duty})
		s.Hardware.LEDs = append(s.Hardware.LEDs, corsair.LEDChannel{Index: i, Connected: true, Name: fmt.Sprintf("Port %d", i)})
	}
	s.MSI.Connected, s.MSI.Product = true, "MSI Mystic Light"
	s.GPU.Available, s.GPU.Name, s.GPU.TempC = true, "NVIDIA GeForce RTX 4070", 62
	s.GPU.HasLoad, s.GPU.Load, s.GPU.MemoryTotal, s.GPU.MemoryUsed = true, 76, 12<<30, 8<<30
	s.GPU.HasClock, s.GPU.ClockMHz, s.GPU.HasPower, s.GPU.PowerW = true, 2145, true, 109
	s.CPU.Available, s.CPU.TempC = true, 73.6
	s.Perf = perf.Snapshot{CPUPercent: 37, HasCPU: true, RAMUsed: 21 << 30, RAMTotal: 32 << 30, Drives: []perf.Drive{{Index: 0, Model: "Samsung SSD 980 PRO 1TB", TempC: 42}}}
	s.PSU.Available, s.PSU.OutputW = true, 287
	var hist engine.History
	now := time.Now()
	for i := 200; i >= 0; i-- {
		rows := s.Readings()
		for j := range rows {
			a := float64(i)
			if i != 0 {
				scale := 1.4
				if rows[j].Key == "gpu" || rows[j].Key == "cpu" {
					scale = 6
				}
				if rows[j].Unit == "W" {
					scale = 22
				}
				rows[j].Value += (math.Sin(a*.06+float64(j)) + math.Cos(.17*a)*.4 + math.Sin(.41*a)*.25) * scale
			}
		}
		hist.Record(now.Add(-time.Duration(i)*1500*time.Millisecond), rows)
	}
	return s, &hist
}

func TestChartLabels(t *testing.T) {
	cursor := &sensorControl{hover: true, x: 99}
	for _, empty := range []engine.Trend{{}, {Span: time.Minute}, {Samples: 1}} {
		if period, status := chartLabels(empty, "W", cursor, 100); period != "" || status != "" {
			t.Errorf("empty history: %q, %q", period, status)
		}
	}
	trend := engine.Trend{Samples: 1, Span: time.Minute}
	trend.Bars[engine.BarCount-1], trend.Count[engine.BarCount-1] = 287, 1
	if period, status := chartLabels(trend, "W", cursor, 100); period != "−2s to now" || status != "Avg 287.0 W" {
		t.Errorf("latest bar: %q, %q", period, status)
	}
	cursor.x = 0
	if _, status := chartLabels(trend, "W", cursor, 100); status != "No sample" {
		t.Errorf("gap: %q", status)
	}
}

func TestDisconnectedControls(t *testing.T) {
	if detail := gpuRampDetail(true, true, false); !strings.Contains(detail, "GPU sensor unavailable") {
		t.Errorf("manual mode with missing GPU: %q", detail)
	}
	s, _ := sampleDashboard()
	if got := previewIcons(s); !slices.Equal(got, []string{"pump", "fan", "fan", "fan"}) {
		t.Fatalf("all ports: %v", got)
	}
	s.Hardware.LEDs[0].Connected = false
	if got := previewIcons(s); !slices.Equal(got, []string{"fan", "fan", "fan"}) {
		t.Fatalf("disconnected cap: %v", got)
	}
}

func TestDashboardPreferences(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("AppData", dir)
	if !strings.HasPrefix(config.Path(), dir) {
		t.Fatal("expected isolated test settings")
	}
	st, _ := sampleDashboard()
	m := NewManager(engine.New(st.Config), nil)
	v := &viewState{sensors: make(map[string]*sensorControl)}
	g := C{Now: time.Now(), Ops: new(op.Ops)}
	update := func() {
		st.Config = m.eng.State().Config
		m.navigation(g, v, st)
		st.Config = m.eng.State().Config
	}
	v.ranges[3].Click()
	update()
	v.btnEdit.Click()
	update()
	dashboard(orbitTheme(), st, v, m.eng)
	v.sensors["cpu"].up.Click()
	update()
	v.sensors["gpu"].toggle.Click()
	update()
	d := config.Load().Dashboard
	if !v.edit || d.Minutes != 60 || !slices.Equal(d.Hidden, []string{"gpu"}) || len(d.Order) < 2 || d.Order[0] != "cpu" {
		t.Fatalf("preferences not saved: %+v", d)
	}
	v.btnReset.Click()
	update()
	if d := config.Load().Dashboard; d.Hidden != nil || d.Order != nil {
		t.Fatalf("reset failed: %+v", d)
	}
	v.nav[2].Click()
	update()
	if m.active != 2 || v.edit {
		t.Fatal("failed to leave editor")
	}
}

// Set ORBIT_RENDER_DIR to inspect the actual Gio render on a Windows GPU.
func TestOrbitLayouts(t *testing.T) {
	th := orbitTheme()
	s, h := sampleDashboard()
	dir := os.Getenv("ORBIT_RENDER_DIR")
	for _, size := range []image.Point{image.Pt(740, 780), image.Pt(480, 540)} {
		var win *headless.Window
		if dir != "" {
			var err error
			win, err = headless.NewWindow(size.X, size.Y)
			if err != nil {
				t.Fatal(err)
			}
			defer win.Release()
		}
		for _, page := range []string{"dashboard", "cooling", "lighting", "settings", "edit", "manual", "lower", "offline"} {
			st := s
			v := &viewState{sensors: make(map[string]*sensorControl)}
			v.scrollList.Axis = layout.Vertical
			active := 0
			switch page {
			case "cooling":
				active = 1
			case "lighting":
				active = 2
			case "settings":
				active = 3
			case "edit":
				v.edit = true
			case "manual":
				active = 1
				st.Config.CoolingPreset = config.PresetManual
				st.Config.SyncFans = false
			case "lower":
				v.scrollList.Position.Offset = 640
			case "offline":
				st = engine.State{Config: config.Default()}
			}
			v.syncFromConfig(st.Config)
			var ops op.Ops
			g := C{Ops: &ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Constraints: layout.Exact(size)}
			layoutOrbit(g, th, st, v, active, h)
			if v.scrollList.Position.Length <= 0 {
				t.Errorf("%s: empty layout", page)
			}
			if win == nil {
				continue
			}
			if err := win.Frame(&ops); err != nil {
				t.Fatal(err)
			}
			img := image.NewRGBA(image.Rectangle{Max: size})
			if err := win.Screenshot(img); err != nil {
				t.Fatal(err)
			}
			f, err := os.Create(filepath.Join(dir, fmt.Sprintf("%s-%d.png", page, size.X)))
			if err != nil {
				t.Fatal(err)
			}
			err = png.Encode(f, img)
			f.Close()
			if err != nil {
				t.Fatal(err)
			}
		}
	}
}
