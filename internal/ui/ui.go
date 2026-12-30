//go:build windows

package ui

import (
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Samma3ll/corsair-lite/internal/config"
	"github.com/Samma3ll/corsair-lite/internal/engine"
)

// Palette for compact dark native UI.
var (
	colBg        = color.NRGBA{R: 15, G: 18, B: 25, A: 255}
	colCard      = color.NRGBA{R: 23, G: 28, B: 39, A: 255}
	colCardAlt   = color.NRGBA{R: 30, G: 37, B: 52, A: 255}
	colBorder    = color.NRGBA{R: 45, G: 55, B: 75, A: 255}
	colAccent    = color.NRGBA{R: 0, G: 196, B: 255, A: 255}
	colAccentDim = color.NRGBA{R: 14, G: 78, B: 108, A: 255}
	colGreen     = color.NRGBA{R: 52, G: 211, B: 153, A: 255}
	colAmber     = color.NRGBA{R: 251, G: 191, B: 36, A: 255}
	colPurple    = color.NRGBA{R: 168, G: 85, B: 247, A: 255}
	colRed       = color.NRGBA{R: 248, G: 113, B: 113, A: 255}
	colText      = color.NRGBA{R: 235, G: 241, B: 250, A: 255}
	colMuted     = color.NRGBA{R: 145, G: 158, B: 182, A: 255}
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
	active int // 0 = Cooling, 1 = RGB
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
		app.Size(unit.Dp(540), unit.Dp(660)),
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
	tabCooling widget.Clickable
	tabRGB     widget.Clickable
	btnHide    widget.Clickable
	btnQuit    widget.Clickable
	chkStartMin widget.Bool

	presetBtns [4]widget.Clickable
	chkRampGPU widget.Bool
	syncFans   widget.Bool
	pumpSlider widget.Float
	fanSliders [6]widget.Float

	rgbModeBtns   [5]widget.Clickable
	brightSlider  widget.Float
	speedSlider   widget.Float
	rSlider       widget.Float
	gSlider       widget.Float
	bSlider       widget.Float
	swatchBtns    [10]widget.Clickable
	chkSyncMSI    widget.Bool
	chkSyncRAM    widget.Bool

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

	th := material.NewTheme()
	th.Palette = material.Palette{
		Bg:         colBg,
		Fg:         colText,
		ContrastBg: colAccent,
		ContrastFg: colBg,
	}

	vs := &viewState{}
	vs.scrollList.Axis = layout.Vertical

	var ops op.Ops
	for {
		switch e := w.Event().(type) {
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

	// Process click events
	if vs.tabCooling.Clicked(gtx) {
		m.mu.Lock()
		m.active = 0
		m.mu.Unlock()
	}
	if vs.tabRGB.Clicked(gtx) {
		m.mu.Lock()
		m.active = 1
		m.mu.Unlock()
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

	// Re-read latest state after any updates
	st = m.eng.State()
	m.mu.Lock()
	activeTab := m.active
	m.mu.Unlock()

	// Paint background
	paint.Fill(gtx.Ops, colBg)

	layout.UniformInset(unit.Dp(14)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			// Header
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.layoutHeader(gtx, th, st, vs)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			// Tabs
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.layoutTabs(gtx, th, vs, activeTab)
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			// Scrollable main body
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return material.List(th, &vs.scrollList).Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
					if activeTab == 0 {
						return m.layoutCoolingTab(gtx, th, st, vs)
					}
					return m.layoutRGBTab(gtx, th, st, vs)
				})
			}),
			layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
			// Footer
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return m.layoutFooter(gtx, th, vs)
			}),
		)
	})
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

func (m *Manager) layoutHeader(gtx layout.Context, th *material.Theme, st engine.State, vs *viewState) layout.Dimensions {
	return drawCard(gtx, colCard, 10, func(gtx layout.Context) layout.Dimensions {
		return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							title := "Corsair Commander CORE"
							if st.Hardware.Connected && st.Hardware.AIOType != "" {
								title = st.Hardware.AIOType
							}
							lbl := material.Body1(th, title)
							lbl.Font.Weight = font.Bold
							lbl.TextSize = unit.Sp(15)
							return lbl.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(3)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							sub := "Searching for Commander CORE..."
							subCol := colAmber
							if st.Hardware.Connected {
								sub = fmt.Sprintf("Connected  •  FW %s  •  %d LEDs", st.Hardware.Firmware, st.Hardware.TotalLEDs)
								subCol = colGreen
							} else if st.Hardware.LastError != "" {
								sub = "Disconnected: " + st.Hardware.LastError
								subCol = colRed
							}
							lbl := material.Caption(th, sub)
							lbl.Color = subCol
							return lbl.Layout(gtx)
						}),
					)
				}),
				// GPU temp pill
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !st.GPU.Available {
						return layout.Dimensions{}
					}
					tempCol := colPurple
					if st.GPU.TempC >= 78 {
						tempCol = colRed
					} else if st.GPU.TempC >= 65 {
						tempCol = colAmber
					}
					return layout.Inset{Right: unit.Dp(6)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return drawCard(gtx, colCardAlt, 8, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										l := material.Caption(th, "GPU")
										l.TextSize = unit.Sp(9)
										l.Color = colMuted
										return l.Layout(gtx)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										l := material.Body1(th, fmt.Sprintf("%.0f°C", st.GPU.TempC))
										l.Font.Weight = font.Bold
										l.Color = tempCol
										return l.Layout(gtx)
									}),
								)
							})
						})
					})
				}),
				// Coolant temp pill
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if !st.Hardware.Connected || !st.Hardware.HasCoolant {
						return layout.Dimensions{}
					}
					tempCol := colAccent
					if st.Hardware.CoolantTempC >= 42 {
						tempCol = colRed
					} else if st.Hardware.CoolantTempC >= 37 {
						tempCol = colAmber
					}
					return drawCard(gtx, colCardAlt, 8, func(gtx layout.Context) layout.Dimensions {
						return layout.Inset{Top: unit.Dp(6), Bottom: unit.Dp(6), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := material.Caption(th, "COOLANT")
									l.TextSize = unit.Sp(9)
									l.Color = colMuted
									return l.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := material.Body1(th, fmt.Sprintf("%.1f°C", st.Hardware.CoolantTempC))
									l.Font.Weight = font.Bold
									l.Color = tempCol
									return l.Layout(gtx)
								}),
							)
						})
					})
				}),
				layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return pillButton(gtx, th, &vs.btnHide, "Tray", false)
				}),
			)
		})
	})
}

func (m *Manager) layoutTabs(gtx layout.Context, th *material.Theme, vs *viewState, activeTab int) layout.Dimensions {
	return layout.Flex{Spacing: layout.SpaceBetween}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return pillButton(gtx, th, &vs.tabCooling, "Cooling & Pump", activeTab == 0)
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return pillButton(gtx, th, &vs.tabRGB, "RGB Lighting", activeTab == 1)
		}),
	)
}

func (m *Manager) layoutCoolingTab(gtx layout.Context, th *material.Theme, st engine.State, vs *viewState) layout.Dimensions {
	cfg := st.Config
	presetLabels := []struct {
		id, label string
	}{
		{config.PresetQuiet, "Quiet"},
		{config.PresetBalanced, "Balanced"},
		{config.PresetPerformance, "Performance"},
		{config.PresetManual, "Manual"},
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutTelemetry(gtx, th, st)
		}),
		// Preset Card
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawCard(gtx, colCard, 10, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Body2(th, "Cooling Profile")
							l.Font.Weight = font.SemiBold
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							children := make([]layout.FlexChild, 0, len(presetLabels)*2-1)
							for i, p := range presetLabels {
								idx := i
								pr := p
								children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return pillButton(gtx, th, &vs.presetBtns[idx], pr.label, cfg.CoolingPreset == pr.id)
								}))
								if i < len(presetLabels)-1 {
									children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
								}
							}
							return layout.Flex{}.Layout(gtx, children...)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						// GPU fan ramp toggle + active fan driver indicator
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									cb := material.CheckBox(th, &vs.chkRampGPU, "Also ramp fans on GPU temp")
									cb.Size = unit.Dp(18)
									cb.TextSize = unit.Sp(12)
									cb.Color = colText
									cb.IconColor = colPurple
									return cb.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									var status string
									col := colMuted
									if cfg.FanTempSource == config.FanSourceCoolantGPU && !st.GPU.Available {
										status = "GPU sensor N/A"
										col = colAmber
									} else if st.FanDriver != "" {
										status = "Active: " + st.FanDriver
										switch st.FanDriver {
										case "GPU":
											col = colPurple
										case "Emergency (Coolant)", "Emergency (GPU)":
											col = colRed
										case "Coolant":
											col = colAccent
										}
									}
									if status == "" {
										return layout.Dimensions{}
									}
									l := material.Caption(th, status)
									l.Color = col
									l.Font.Weight = font.SemiBold
									return l.Layout(gtx)
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						// Curve preview graph (for curve presets)
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if cfg.CoolingPreset == config.PresetManual {
								msg := "Manual mode active — use sliders below. Emergency 100% ramp triggers at 48°C coolant."
								if cfg.FanTempSource == config.FanSourceCoolantGPU {
									msg = "Manual mode active — use sliders below. Emergency 100% ramp at 48°C coolant or 88°C GPU."
								}
								l := material.Caption(th, msg)
								l.Color = colMuted
								return l.Layout(gtx)
							}
							if cfg.FanTempSource == config.FanSourceCoolantGPU {
								return layout.Flex{}.Layout(gtx,
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										return drawCurveGraph(gtx, th, cfg.CoolingPreset, st.Hardware.CoolantTempC, st.Hardware.HasCoolant)
									}),
									layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout),
									layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
										return drawGPUCurveGraph(gtx, th, cfg.CoolingPreset, st.GPU.TempC, st.GPU.Available)
									}),
								)
							}
							return drawCurveGraph(gtx, th, cfg.CoolingPreset, st.Hardware.CoolantTempC, st.Hardware.HasCoolant)
						}),
					)
				})
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),

		// Pump Card
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			pumpRPM := 0
			pumpTarget := cfg.PumpDuty
			for _, f := range st.Hardware.Fans {
				if f.IsPump {
					pumpRPM = f.RPM
					pumpTarget = f.TargetPct
					break
				}
			}
			return drawCard(gtx, colCard, 10, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									l := material.Body2(th, "AIO Pump (Min 50% safety floor)")
									l.Font.Weight = font.SemiBold
									return l.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := material.Body2(th, fmt.Sprintf("%d RPM  (%d%%)", pumpRPM, pumpTarget))
									l.Color = colAccent
									l.Font.Weight = font.Bold
									return l.Layout(gtx)
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							s := material.Slider(th, &vs.pumpSlider)
							s.Color = colAccent
							return s.Layout(gtx)
						}),
					)
				})
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),

		// Fans Card
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawCard(gtx, colCard, 10, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					rows := []layout.FlexChild{
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									l := material.Body2(th, "Connected Fans")
									l.Font.Weight = font.SemiBold
									return l.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									cb := material.CheckBox(th, &vs.syncFans, "Sync all fans")
									cb.Size = unit.Dp(18)
									cb.TextSize = unit.Sp(12)
									cb.Color = colText
									cb.IconColor = colAccent
									return cb.Layout(gtx)
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
					}

					if cfg.SyncFans {
						// Master fan slider
						targetPct := cfg.FanDuties[0]
						for _, f := range st.Hardware.Fans {
							if !f.IsPump && f.Connected {
								targetPct = f.TargetPct
								break
							}
						}
						rows = append(rows,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										l := material.Caption(th, fmt.Sprintf("All Fans Target: %d%%", targetPct))
										l.Color = colMuted
										return l.Layout(gtx)
									}),
								)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								s := material.Slider(th, &vs.fanSliders[0])
								s.Color = colAccent
								return s.Layout(gtx)
							}),
							layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
						)
					}

					foundFan := false
					for _, f := range st.Hardware.Fans {
						if f.IsPump || !f.Connected {
							continue
						}
						foundFan = true
						fan := f
						sliderIdx := fan.Index - 1
						if sliderIdx < 0 || sliderIdx >= 6 {
							sliderIdx = 0
						}
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(4), Bottom: unit.Dp(4)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
											layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
												l := material.Body2(th, fan.Name)
												return l.Layout(gtx)
											}),
											layout.Rigid(func(gtx layout.Context) layout.Dimensions {
												l := material.Body2(th, fmt.Sprintf("%d RPM  (%d%%)", fan.RPM, fan.TargetPct))
												l.Color = colMuted
												return l.Layout(gtx)
											}),
										)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										if cfg.SyncFans {
											return layout.Dimensions{}
										}
										s := material.Slider(th, &vs.fanSliders[sliderIdx])
										s.Color = colAccent
										return s.Layout(gtx)
									}),
								)
							})
						}))
					}

					if !foundFan {
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Caption(th, "No connected fans detected yet.")
							l.Color = colMuted
							return l.Layout(gtx)
						}))
					}

					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
				})
			})
		}),
	)
}

func (m *Manager) layoutRGBTab(gtx layout.Context, th *material.Theme, st engine.State, vs *viewState) layout.Dimensions {
	cfg := st.Config
	modes := []struct {
		id, label string
	}{
		{config.RGBModeStatic, "Static"},
		{config.RGBModeBreathing, "Breathe"},
		{config.RGBModeRainbow, "Rainbow"},
		{config.RGBModeTemp, "Temp"},
		{config.RGBModeOff, "Off"},
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		// Mode + Brightness + Speed Card
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawCard(gtx, colCard, 10, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Body2(th, "Lighting Mode")
							l.Font.Weight = font.SemiBold
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							children := make([]layout.FlexChild, 0, len(modes)*2-1)
							for i, md := range modes {
								idx := i
								mode := md
								children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									return pillButton(gtx, th, &vs.rgbModeBtns[idx], mode.label, cfg.RGB.Mode == mode.id)
								}))
								if i < len(modes)-1 {
									children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(5)}.Layout))
								}
							}
							return layout.Flex{}.Layout(gtx, children...)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(12)}.Layout),
						// Brightness slider
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return labeledSlider(gtx, th, fmt.Sprintf("Brightness: %d%%", cfg.RGB.Brightness), &vs.brightSlider, colAccent)
						}),
						// Animation speed slider
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if cfg.RGB.Mode != config.RGBModeBreathing && cfg.RGB.Mode != config.RGBModeRainbow {
								return layout.Dimensions{}
							}
							return layout.Inset{Top: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return labeledSlider(gtx, th, fmt.Sprintf("Effect Speed: %d%%", cfg.RGB.Speed), &vs.speedSlider, colAccent)
							})
						}),
					)
				})
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),

		// Color Picker Card
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			c := cfg.RGB.Color
			return drawCard(gtx, colCard, 10, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
									l := material.Body2(th, "Color")
									l.Font.Weight = font.SemiBold
									return l.Layout(gtx)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return drawColorPreview(gtx, th, c)
								}),
							)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
						// Swatch row 1 (0..4)
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layoutSwatchRow(gtx, vs, 0, 5)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(6)}.Layout),
						// Swatch row 2 (5..9)
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layoutSwatchRow(gtx, vs, 5, 10)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return labeledSlider(gtx, th, fmt.Sprintf("Red: %d", c.R), &vs.rSlider, color.NRGBA{R: 239, G: 68, B: 68, A: 255})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return labeledSlider(gtx, th, fmt.Sprintf("Green: %d", c.G), &vs.gSlider, color.NRGBA{R: 34, G: 197, B: 94, A: 255})
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return labeledSlider(gtx, th, fmt.Sprintf("Blue: %d", c.B), &vs.bSlider, color.NRGBA{R: 59, G: 130, B: 246, A: 255})
						}),
					)
				})
			})
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(10)}.Layout),

		// Synced RGB Devices Card
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return drawCard(gtx, colCard, 10, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					rows := []layout.FlexChild{
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Body2(th, "Synced RGB Devices")
							l.Font.Weight = font.SemiBold
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(8)}.Layout),

						// MSI Motherboard sync toggle + status
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							cb := material.CheckBox(th, &vs.chkSyncMSI, "Sync MSI Motherboard RGB")
							cb.Size = unit.Dp(18)
							cb.TextSize = unit.Sp(13)
							cb.Color = colText
							cb.IconColor = colAccent
							return cb.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							status := "Searching for MSI Mystic Light HID..."
							col := colMuted
							if st.MSI.Connected {
								fw := ""
								if st.MSI.Firmware != "" {
									fw = "  •  " + st.MSI.Firmware
								}
								status = fmt.Sprintf("%s%s  (%s)", st.MSI.Product, fw, strings.Join(st.MSI.Zones, ", "))
								if cfg.RGB.SyncMSI {
									col = colGreen
								}
							} else if st.MSI.LastError != "" {
								status = "Not detected: " + st.MSI.LastError
								col = colAmber
							}
							return layout.Inset{Left: unit.Dp(26), Top: unit.Dp(2), Bottom: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								l := material.Caption(th, status)
								l.Color = col
								return l.Layout(gtx)
							})
						}),

						// ENE RAM sync toggle + status
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							cb := material.CheckBox(th, &vs.chkSyncRAM, "Sync RAM Stick RGB (SMBus)")
							cb.Size = unit.Dp(18)
							cb.TextSize = unit.Sp(13)
							cb.Color = colText
							cb.IconColor = colAccent
							return cb.Layout(gtx)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							status := "Searching for ENE RGB RAM modules..."
							col := colMuted
							if st.RAM.Connected {
								addrs := make([]string, 0, len(st.RAM.Sticks))
								for _, s := range st.RAM.Sticks {
									addrs = append(addrs, fmt.Sprintf("0x%02X (%s, %d LEDs)", s.Address, s.Version, s.LEDCount))
								}
								status = fmt.Sprintf("ENE DRAM (%d LEDs): %s", st.RAM.TotalLEDs, strings.Join(addrs, ", "))
								if cfg.RGB.SyncRAM {
									col = colGreen
								}
							} else if st.RAM.LastError != "" {
								status = "Not detected: " + st.RAM.LastError
								col = colAmber
							}
							return layout.Inset{Left: unit.Dp(26), Top: unit.Dp(2), Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								l := material.Caption(th, status)
								l.Color = col
								return l.Layout(gtx)
							})
						}),

						// Corsair Commander CORE detected LEDs
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							l := material.Caption(th, fmt.Sprintf("Corsair Commander CORE (%d LEDs total)", st.Hardware.TotalLEDs))
							l.Font.Weight = font.SemiBold
							l.Color = colText
							return l.Layout(gtx)
						}),
						layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
					}
					for _, led := range st.Hardware.LEDs {
						if !led.Connected {
							continue
						}
						ch := led
						rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: unit.Dp(2), Bottom: unit.Dp(2)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								l := material.Caption(th, fmt.Sprintf("• %s", ch.Name))
								l.Color = colMuted
								return l.Layout(gtx)
							})
						}))
					}
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
				})
			})
		}),
	)
}

func (m *Manager) layoutFooter(gtx layout.Context, th *material.Theme, vs *viewState) layout.Dimensions {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			cb := material.CheckBox(th, &vs.chkStartMin, "Start minimized to tray")
			cb.Size = unit.Dp(18)
			cb.TextSize = unit.Sp(12)
			cb.Color = colMuted
			cb.IconColor = colAccent
			return cb.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return dangerButton(gtx, th, &vs.btnQuit, "Quit (HW Mode)")
		}),
	)
}

func layoutSwatchRow(gtx layout.Context, vs *viewState, start, end int) layout.Dimensions {
	children := make([]layout.FlexChild, 0, (end-start)*2)
	for i := start; i < end; i++ {
		idx := i
		sw := colorSwatches[idx].col
		children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return vs.swatchBtns[idx].Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(26))
				rr := clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(6))
				paint.FillShape(gtx.Ops, color.NRGBA{R: sw.R, G: sw.G, B: sw.B, A: 255}, rr.Op(gtx.Ops))
				return layout.Dimensions{Size: size}
			})
		}))
		if i < end-1 {
			children = append(children, layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout))
		}
	}
	return layout.Flex{}.Layout(gtx, children...)
}

func drawColorPreview(gtx layout.Context, th *material.Theme, c config.ColorRGB) layout.Dimensions {
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sz := image.Pt(gtx.Dp(20), gtx.Dp(20))
			rr := clip.UniformRRect(image.Rectangle{Max: sz}, gtx.Dp(5))
			paint.FillShape(gtx.Ops, color.NRGBA{R: c.R, G: c.G, B: c.B, A: 255}, rr.Op(gtx.Ops))
			return layout.Dimensions{Size: sz}
		}),
		layout.Rigid(layout.Spacer{Width: unit.Dp(6)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Caption(th, fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B))
			l.Color = colMuted
			return l.Layout(gtx)
		}),
	)
}

func labeledSlider(gtx layout.Context, th *material.Theme, label string, fl *widget.Float, col color.NRGBA) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Caption(th, label)
			l.Color = colMuted
			return l.Layout(gtx)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			s := material.Slider(th, fl)
			s.Color = col
			return s.Layout(gtx)
		}),
	)
}

func drawCurveGraph(gtx layout.Context, th *material.Theme, preset string, currentTemp float64, hasTemp bool) layout.Dimensions {
	h := gtx.Dp(96)
	w := gtx.Constraints.Max.X
	if w < 100 {
		w = gtx.Dp(400)
	}
	size := image.Pt(w, h)

	// Background box
	rr := clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(8))
	paint.FillShape(gtx.Ops, colCardAlt, rr.Op(gtx.Ops))

	padL, padR, padT, padB := float32(12), float32(12), float32(10), float32(14)
	plotW := float32(w) - padL - padR
	plotH := float32(h) - padT - padB

	mapPoint := func(tempC float64, duty uint8) f32.Point {
		tx := float32((tempC - 20.0) / 30.0) // 20°C..50°C
		if tx < 0 {
			tx = 0
		}
		if tx > 1 {
			tx = 1
		}
		ty := 1.0 - float32(duty)/100.0
		return f32.Pt(padL+tx*plotW, padT+ty*plotH)
	}

	// Horizontal grid lines (25%, 50%, 75%)
	for _, pct := range []uint8{25, 50, 75} {
		p0 := mapPoint(20, pct)
		p1 := mapPoint(50, pct)
		strokeLine(gtx.Ops, p0, p1, 1, colBorder)
	}

	// Draw Fan curve (cyan) and Pump curve (green)
	drawPoly := func(pts []config.CurvePoint, col color.NRGBA) {
		if len(pts) < 2 {
			return
		}
		var path clip.Path
		path.Begin(gtx.Ops)
		first := mapPoint(pts[0].TempC, pts[0].Duty)
		path.MoveTo(first)
		for _, p := range pts[1:] {
			path.LineTo(mapPoint(p.TempC, p.Duty))
		}
		paint.FillShape(gtx.Ops, col, clip.Stroke{Path: path.End(), Width: 2.2}.Op())
	}

	fanPts := config.FanCurve(preset)
	pumpPts := config.PumpCurve(preset)
	drawPoly(fanPts, colAccent)
	drawPoly(pumpPts, colGreen)

	// Live coolant temp marker
	if hasTemp {
		xPt := mapPoint(currentTemp, 0).X
		strokeLine(gtx.Ops, f32.Pt(xPt, padT), f32.Pt(xPt, padT+plotH), 1.5, colAmber)

		fanDuty := config.EvaluateCurve(fanPts, currentTemp)
		dot := mapPoint(currentTemp, fanDuty)
		r := float32(4.5)
		circle := clip.Ellipse{
			Min: image.Pt(int(dot.X-r), int(dot.Y-r)),
			Max: image.Pt(int(dot.X+r), int(dot.Y+r)),
		}
		paint.FillShape(gtx.Ops, colAmber, circle.Op(gtx.Ops))
	}

	// Legend caption underneath
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: size}
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Caption(th, "Coolant 20–50°C • Green=Pump • Cyan=Fans")
			l.TextSize = unit.Sp(10)
			l.Color = colMuted
			return l.Layout(gtx)
		}),
	)
}

func drawGPUCurveGraph(gtx layout.Context, th *material.Theme, preset string, currentTemp float64, hasTemp bool) layout.Dimensions {
	h := gtx.Dp(96)
	w := gtx.Constraints.Max.X
	if w < 100 {
		w = gtx.Dp(200)
	}
	size := image.Pt(w, h)

	// Background box
	rr := clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(8))
	paint.FillShape(gtx.Ops, colCardAlt, rr.Op(gtx.Ops))

	padL, padR, padT, padB := float32(12), float32(12), float32(10), float32(14)
	plotW := float32(w) - padL - padR
	plotH := float32(h) - padT - padB

	mapPoint := func(tempC float64, duty uint8) f32.Point {
		tx := float32((tempC - 30.0) / 60.0) // 30°C..90°C
		if tx < 0 {
			tx = 0
		}
		if tx > 1 {
			tx = 1
		}
		ty := 1.0 - float32(duty)/100.0
		return f32.Pt(padL+tx*plotW, padT+ty*plotH)
	}

	// Horizontal grid lines (25%, 50%, 75%)
	for _, pct := range []uint8{25, 50, 75} {
		p0 := mapPoint(30, pct)
		p1 := mapPoint(90, pct)
		strokeLine(gtx.Ops, p0, p1, 1, colBorder)
	}

	// Draw GPU Fan curve (purple)
	gpuPts := config.GPUFanCurve(preset)
	if len(gpuPts) >= 2 {
		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(mapPoint(gpuPts[0].TempC, gpuPts[0].Duty))
		for _, p := range gpuPts[1:] {
			path.LineTo(mapPoint(p.TempC, p.Duty))
		}
		paint.FillShape(gtx.Ops, colPurple, clip.Stroke{Path: path.End(), Width: 2.2}.Op())
	}

	// Live GPU temp marker
	if hasTemp {
		xPt := mapPoint(currentTemp, 0).X
		strokeLine(gtx.Ops, f32.Pt(xPt, padT), f32.Pt(xPt, padT+plotH), 1.5, colAmber)

		fanDuty := config.EvaluateCurve(gpuPts, currentTemp)
		dot := mapPoint(currentTemp, fanDuty)
		r := float32(4.5)
		circle := clip.Ellipse{
			Min: image.Pt(int(dot.X-r), int(dot.Y-r)),
			Max: image.Pt(int(dot.X+r), int(dot.Y+r)),
		}
		paint.FillShape(gtx.Ops, colAmber, circle.Op(gtx.Ops))
	}

	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: size}
		}),
		layout.Rigid(layout.Spacer{Height: unit.Dp(4)}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			l := material.Caption(th, "GPU 30–90°C • Purple=Fans (max wins)")
			l.TextSize = unit.Sp(10)
			l.Color = colMuted
			return l.Layout(gtx)
		}),
	)
}

func strokeLine(ops *op.Ops, p0, p1 f32.Point, width float32, col color.NRGBA) {
	var p clip.Path
	p.Begin(ops)
	p.MoveTo(p0)
	p.LineTo(p1)
	paint.FillShape(ops, col, clip.Stroke{Path: p.End(), Width: width}.Op())
}

func drawCard(gtx layout.Context, bg color.NRGBA, radiusDp int, w layout.Widget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := w(gtx)
	call := macro.Stop()

	rr := clip.UniformRRect(image.Rectangle{Max: dims.Size}, gtx.Dp(unit.Dp(radiusDp)))
	paint.FillShape(gtx.Ops, bg, rr.Op(gtx.Ops))
	call.Add(gtx.Ops)
	return dims
}

func pillButton(gtx layout.Context, th *material.Theme, clk *widget.Clickable, label string, active bool) layout.Dimensions {
	bg := colCardAlt
	fg := colText
	if active {
		bg = colAccent
		fg = colBg
	}
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return drawCard(gtx, bg, 8, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(8), Bottom: unit.Dp(8), Left: unit.Dp(10), Right: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Body2(th, label)
				l.Color = fg
				l.Alignment = text.Middle
				if active {
					l.Font.Weight = font.Bold
				}
				return l.Layout(gtx)
			})
		})
	})
}

func dangerButton(gtx layout.Context, th *material.Theme, clk *widget.Clickable, label string) layout.Dimensions {
	return clk.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return drawCard(gtx, color.NRGBA{R: 68, G: 28, B: 34, A: 255}, 8, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: unit.Dp(7), Bottom: unit.Dp(7), Left: unit.Dp(12), Right: unit.Dp(12)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				l := material.Caption(th, label)
				l.Color = colRed
				l.Font.Weight = font.SemiBold
				return l.Layout(gtx)
			})
		})
	})
}
