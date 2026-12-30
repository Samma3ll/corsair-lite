//go:build windows

package ui

import (
	"math"
	"sync"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Samma3ll/corsair-lite/internal/config"
	"github.com/Samma3ll/corsair-lite/internal/engine"
)

var colorSwatches = []struct {
	name string
	col  config.ColorRGB
}{
	{"Ice Cyan", config.ColorRGB{R: 0, G: 195, B: 255}},
	{"Royal Blue", config.ColorRGB{R: 37, G: 99, B: 235}},
	{"Emerald", config.ColorRGB{R: 16, G: 185, B: 129}},
	{"Acid Lime", config.ColorRGB{R: 132, G: 204, B: 22}},
	{"Warm White", config.ColorRGB{R: 255, G: 238, B: 210}},
	{"Pure White", config.ColorRGB{R: 255, G: 255, B: 255}},
	{"Amber", config.ColorRGB{R: 245, G: 158, B: 11}},
	{"Coral", config.ColorRGB{R: 249, G: 115, B: 22}},
	{"Crimson", config.ColorRGB{R: 239, G: 68, B: 68}},
	{"Violet", config.ColorRGB{R: 168, G: 85, B: 247}},
}

// Manager controls opening, hiding, and refreshing the native Gio window from the tray or main thread.
type Manager struct {
	eng    *engine.Engine
	onQuit func()

	mu     sync.Mutex
	win    *app.Window
	open   bool
	active int // Dashboard, Cooling, RGB, Settings
}

// NewManager creates a UI Manager backed by the given engine.
func NewManager(eng *engine.Engine, onQuit func()) *Manager {
	return &Manager{
		eng:    eng,
		onQuit: onQuit,
	}
}

// IsOpen reports whether the native control panel window is currently visible.
func (m *Manager) IsOpen() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.open
}

// Invalidate triggers a redraw if the window is currently open.
func (m *Manager) Invalidate() {
	m.mu.Lock()
	w := m.win
	m.mu.Unlock()
	if w != nil {
		w.Invalidate()
	}
}

// Toggle opens the control panel if hidden, or closes it back to the system tray if open.
func (m *Manager) Toggle() {
	m.mu.Lock()
	if m.open && m.win != nil {
		w := m.win
		m.mu.Unlock()
		w.Perform(system.ActionClose)
		return
	}
	m.mu.Unlock()
	m.Show()
}

// Show opens the control panel window (or raises it if already open).
func (m *Manager) Show() {
	m.mu.Lock()
	if m.open && m.win != nil {
		w := m.win
		m.mu.Unlock()
		w.Perform(system.ActionRaise)
		return
	}
	m.open = true
	w := new(app.Window)
	w.Option(
		app.Title("Corsair Lite"),
		app.Decorated(false),
		app.Size(unit.Dp(740), unit.Dp(780)),
		app.MinSize(unit.Dp(480), unit.Dp(540)),
	)
	m.win = w
	m.mu.Unlock()

	go m.runWindow(w)
}

// CloseWindow closes any open window (used during application shutdown).
func (m *Manager) CloseWindow() {
	m.mu.Lock()
	w := m.win
	m.mu.Unlock()
	if w != nil {
		w.Perform(system.ActionClose)
	}
}

type viewState struct {
	nav                                           [4]widget.Clickable
	btnMin, btnMax, btnEdit, btnReset, btnProfile widget.Clickable
	ranges                                        [4]widget.Clickable
	edit                                          bool
	maximized                                     bool
	sensors                                       map[string]*sensorControl
	btnHide                                       widget.Clickable
	btnQuit                                       widget.Clickable
	chkStartMin                                   widget.Bool

	presetBtns [4]widget.Clickable
	chkRampGPU widget.Bool
	syncFans   widget.Bool
	pumpSlider widget.Float
	fanSliders [6]widget.Float

	rgbModeBtns  [5]widget.Clickable
	brightSlider widget.Float
	speedSlider  widget.Float
	rSlider      widget.Float
	gSlider      widget.Float
	bSlider      widget.Float
	swatchBtns   [10]widget.Clickable
	chkSyncMSI   widget.Bool
	chkSyncRAM   widget.Bool

	scrollList widget.List
	synced     bool
}

func (m *Manager) runWindow(w *app.Window) {
	defer func() {
		m.mu.Lock()
		if m.win == w {
			m.win = nil
			m.open = false
		}
		m.mu.Unlock()
	}()

	th := orbitTheme()

	vs := &viewState{sensors: make(map[string]*sensorControl)}
	vs.scrollList.Axis = layout.Vertical

	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.ConfigEvent:
			vs.maximized = e.Config.Mode == app.Maximized
		case app.DestroyEvent:
			return
		case app.FrameEvent:
			gtx := app.NewContext(&ops, e)
			m.renderFrame(gtx, th, vs, w)
			e.Frame(gtx.Ops)
		}
	}
}

func (m *Manager) renderFrame(gtx layout.Context, th *material.Theme, vs *viewState, w *app.Window) {
	st := m.eng.State()
	cfg := st.Config

	// Sync widget states from config on first frame or when not actively dragging
	if !vs.synced {
		vs.syncFromConfig(cfg)
		vs.synced = true
	} else {
		vs.chkRampGPU.Value = cfg.FanTempSource == config.FanSourceCoolantGPU
		vs.syncFans.Value = cfg.SyncFans
		vs.chkStartMin.Value = cfg.StartMinimized
		vs.chkSyncMSI.Value = cfg.RGB.SyncMSI
		vs.chkSyncRAM.Value = cfg.RGB.SyncRAM
		if !vs.pumpSlider.Dragging() {
			vs.pumpSlider.Value = float32(cfg.PumpDuty-50) / 50.0
		}
		for i := 0; i < 6; i++ {
			if !vs.fanSliders[i].Dragging() {
				vs.fanSliders[i].Value = float32(cfg.FanDuties[i]) / 100.0
			}
		}
		if !vs.brightSlider.Dragging() {
			vs.brightSlider.Value = float32(cfg.RGB.Brightness) / 100.0
		}
		if !vs.speedSlider.Dragging() {
			vs.speedSlider.Value = float32(cfg.RGB.Speed-5) / 95.0
		}
		if !vs.rSlider.Dragging() {
			vs.rSlider.Value = float32(cfg.RGB.Color.R) / 255.0
		}
		if !vs.gSlider.Dragging() {
			vs.gSlider.Value = float32(cfg.RGB.Color.G) / 255.0
		}
		if !vs.bSlider.Dragging() {
			vs.bSlider.Value = float32(cfg.RGB.Color.B) / 255.0
		}
	}

	m.navigation(gtx, vs, st)
	if vs.btnMin.Clicked(gtx) {
		w.Perform(system.ActionMinimize)
	}
	if vs.btnMax.Clicked(gtx) {
		if vs.maximized {
			w.Perform(system.ActionUnmaximize)
		} else {
			w.Perform(system.ActionMaximize)
		}
	}
	if vs.btnHide.Clicked(gtx) {
		w.Perform(system.ActionClose)
		return
	}
	if vs.btnQuit.Clicked(gtx) {
		if m.onQuit != nil {
			go m.onQuit()
		}
		return
	}
	if vs.chkStartMin.Update(gtx) {
		val := vs.chkStartMin.Value
		m.eng.UpdateConfig(func(c *config.Config) { c.StartMinimized = val })
	}

	presets := []string{config.PresetQuiet, config.PresetBalanced, config.PresetPerformance, config.PresetManual}
	for i, p := range presets {
		if vs.presetBtns[i].Clicked(gtx) {
			chosen := p
			m.eng.UpdateConfig(func(c *config.Config) { c.CoolingPreset = chosen })
		}
	}

	if vs.chkRampGPU.Update(gtx) {
		useGPU := vs.chkRampGPU.Value
		m.eng.UpdateConfig(func(c *config.Config) {
			if useGPU {
				c.FanTempSource = config.FanSourceCoolantGPU
			} else {
				c.FanTempSource = config.FanSourceCoolant
			}
		})
	}

	if vs.syncFans.Update(gtx) {
		val := vs.syncFans.Value
		m.eng.UpdateConfig(func(c *config.Config) {
			c.SyncFans = val
			if val {
				for j := 1; j < 6; j++ {
					c.FanDuties[j] = c.FanDuties[0]
				}
			}
		})
	}

	if vs.pumpSlider.Update(gtx) {
		duty := uint8(50 + math.Round(float64(vs.pumpSlider.Value)*50.0))
		m.eng.UpdateConfig(func(c *config.Config) {
			c.CoolingPreset = config.PresetManual
			c.PumpDuty = duty
		})
	}

	for i := 0; i < 6; i++ {
		if vs.fanSliders[i].Update(gtx) {
			duty := uint8(math.Round(float64(vs.fanSliders[i].Value) * 100.0))
			idx := i
			m.eng.UpdateConfig(func(c *config.Config) {
				c.CoolingPreset = config.PresetManual
				if c.SyncFans {
					for j := 0; j < 6; j++ {
						c.FanDuties[j] = duty
					}
				} else {
					c.FanDuties[idx] = duty
				}
			})
		}
	}

	rgbModes := []string{config.RGBModeStatic, config.RGBModeBreathing, config.RGBModeRainbow, config.RGBModeTemp, config.RGBModeOff}
	for i, mode := range rgbModes {
		if vs.rgbModeBtns[i].Clicked(gtx) {
			chosen := mode
			m.eng.UpdateConfig(func(c *config.Config) { c.RGB.Mode = chosen })
		}
	}

	if vs.brightSlider.Update(gtx) {
		val := uint8(math.Round(float64(vs.brightSlider.Value) * 100.0))
		m.eng.UpdateConfig(func(c *config.Config) { c.RGB.Brightness = val })
	}
	if vs.speedSlider.Update(gtx) {
		val := uint8(5 + math.Round(float64(vs.speedSlider.Value)*95.0))
		m.eng.UpdateConfig(func(c *config.Config) { c.RGB.Speed = val })
	}
	if vs.rSlider.Update(gtx) || vs.gSlider.Update(gtx) || vs.bSlider.Update(gtx) {
		rr := uint8(math.Round(float64(vs.rSlider.Value) * 255.0))
		gg := uint8(math.Round(float64(vs.gSlider.Value) * 255.0))
		bb := uint8(math.Round(float64(vs.bSlider.Value) * 255.0))
		m.eng.UpdateConfig(func(c *config.Config) {
			c.RGB.Color = config.ColorRGB{R: rr, G: gg, B: bb}
			if c.RGB.Mode == config.RGBModeOff || c.RGB.Mode == config.RGBModeRainbow || c.RGB.Mode == config.RGBModeTemp {
				c.RGB.Mode = config.RGBModeStatic
			}
		})
	}
	for i, sw := range colorSwatches {
		if vs.swatchBtns[i].Clicked(gtx) {
			col := sw.col
			m.eng.UpdateConfig(func(c *config.Config) {
				c.RGB.Color = col
				if c.RGB.Mode == config.RGBModeOff || c.RGB.Mode == config.RGBModeRainbow || c.RGB.Mode == config.RGBModeTemp {
					c.RGB.Mode = config.RGBModeStatic
				}
			})
		}
	}
	if vs.chkSyncMSI.Update(gtx) {
		val := vs.chkSyncMSI.Value
		m.eng.UpdateConfig(func(c *config.Config) { c.RGB.SyncMSI = val })
	}
	if vs.chkSyncRAM.Update(gtx) {
		val := vs.chkSyncRAM.Value
		m.eng.UpdateConfig(func(c *config.Config) { c.RGB.SyncRAM = val })
	}

	st = m.eng.State()
	m.mu.Lock()
	active := m.active
	m.mu.Unlock()
	layoutOrbit(gtx, th, st, vs, active, m.eng)
}

func (vs *viewState) syncFromConfig(cfg config.Config) {
	vs.chkRampGPU.Value = cfg.FanTempSource == config.FanSourceCoolantGPU
	vs.syncFans.Value = cfg.SyncFans
	vs.chkStartMin.Value = cfg.StartMinimized
	vs.chkSyncMSI.Value = cfg.RGB.SyncMSI
	vs.chkSyncRAM.Value = cfg.RGB.SyncRAM
	vs.pumpSlider.Value = float32(cfg.PumpDuty-50) / 50.0
	for i := 0; i < 6; i++ {
		vs.fanSliders[i].Value = float32(cfg.FanDuties[i]) / 100.0
	}
	vs.brightSlider.Value = float32(cfg.RGB.Brightness) / 100.0
	vs.speedSlider.Value = float32(cfg.RGB.Speed-5) / 95.0
	vs.rSlider.Value = float32(cfg.RGB.Color.R) / 255.0
	vs.gSlider.Value = float32(cfg.RGB.Color.G) / 255.0
	vs.bSlider.Value = float32(cfg.RGB.Color.B) / 255.0
}

func orbitTheme() *material.Theme {
	th := material.NewTheme()
	th.Face = "Segoe UI"
	th.Palette = material.Palette{
		Bg:         colBg,
		Fg:         colText,
		ContrastBg: colAccent,
		ContrastFg: colBg,
	}

	return th
}
