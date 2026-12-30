//go:build windows

package ui

import (
	"fmt"
	"image"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Samma3ll/corsair-lite/internal/config"
	"github.com/Samma3ll/corsair-lite/internal/engine"
)

func options(th *material.Theme, buttons []widget.Clickable, labels, values []string, current string) W {
	var items []W
	for i, name := range labels {
		bg, border, fg := colBg, colLine, colMuted
		if values[i] == current {
			bg, border, fg = rgb(0x392f4e), colAccent, colAccent
		}
		b := &buttons[i]
		items = append(items, surface(11, bg, bg, border, pad(1, 1, button(b, ink{}, 10, pad(1, 10, center(label(th, name, 12, fg, font.Medium)))))))
	}
	return equal(6, items...)
}
func toggle(th *material.Theme, name, detail string, b *widget.Bool) W {
	left := body(th, name)
	if detail != "" {
		left = stack(4, left, caption(th, detail))
	}
	sw := material.Switch(th, b, name)
	sw.Color.Disabled = colMuted
	sw.Color.Track = colTrack
	return pair(left, pad(4, 4, sw.Layout))
}
func slider(th *material.Theme, name, value string, b *widget.Float, c ink) W {
	s := material.Slider(th, b)
	s.Color = c
	s.FingerSize = 30
	return row(layout.Rigid(width(95, body(th, name))), layout.Flexed(1, s.Layout), layout.Rigid(gap(10)), layout.Rigid(width(47, center(label(th, value, 13, c, font.Medium)))))
}
func percent(v uint8) string { return fmt.Sprintf("%d%%", v) }

func gpuRampDetail(manual, enabled, available bool) string {
	switch {
	case !enabled:
		return "GPU temperature does not affect fan speeds."
	case manual && !available:
		return "GPU sensor unavailable. Only the coolant safety limit applies."
	case !available:
		return "GPU sensor unavailable. Fans follow coolant temperature."
	case manual:
		return "The GPU safety limit still applies in manual mode."
	default:
		return "Fans follow the higher of the coolant and GPU curves."
	}
}

func coolingPage(th *material.Theme, st engine.State, v *viewState) W {
	cfg := st.Config
	h := st.Hardware
	manual := cfg.CoolingPreset == config.PresetManual
	controls := []W{title(th, "Cooling profile"), options(th, v.presetBtns[:], []string{"Quiet", "Balanced", "Performance", "Manual"}, []string{config.PresetQuiet, config.PresetBalanced, config.PresetPerformance, config.PresetManual}, cfg.CoolingPreset)}
	rampGPU := cfg.FanTempSource == config.FanSourceCoolantGPU
	driver := gpuRampDetail(manual, rampGPU, st.GPU.Available)
	controls = append(controls, toggle(th, "Ramp fans on GPU temperature", driver, &v.chkRampGPU))
	if !manual {
		curves := []W{curve(th, st, false)}
		if rampGPU {
			curves = append(curves, curve(th, st, true))
		}
		controls = append(controls, equal(10, curves...))
	}
	safety := "48°C coolant triggers full cooling."
	if rampGPU && st.GPU.Available {
		safety += " At 88°C GPU, fans run at full speed."
	}
	controls = append(controls, caption(th, safety))
	sections := []W{pair(heading(th, "Cooling & pump"), currentTemps(th, st)), panel(controls...)}
	if !h.Connected {
		return stack(16, append(sections, panel(body(th, "Commander CORE disconnected"), caption(th, h.LastError)))...)
	}
	var fans []W
	for _, f := range h.Fans {
		if !f.Connected {
			continue
		}
		rpm := fmt.Sprintf("%d RPM  ·  %d%%", f.RPM, f.TargetPct)
		if f.IsPump {
			pump := []W{pair(title(th, "AIO pump"), label(th, rpm, 13, colRose, font.Medium))}
			if manual {
				pump = append(pump, slider(th, "Pump duty", percent(cfg.PumpDuty), &v.pumpSlider, colRose))
			} else {
				pump = append(pump, meter(float64(f.TargetPct), colRose))
			}
			pump = append(pump, caption(th, "Minimum pump duty is 50%."))
			sections = append(sections, panel(pump...))
			continue
		}
		idx := h.FanSlot(f.Index)
		if manual && !cfg.SyncFans && idx >= 0 && idx < len(v.fanSliders) {
			fans = append(fans, stack(2, pair(body(th, f.Name), caption(th, rpm)), slider(th, "Fan duty", percent(cfg.FanDuties[idx]), &v.fanSliders[idx], colAccent)))
		} else {
			fans = append(fans, row(layout.Rigid(width(64, body(th, f.Name))), layout.Flexed(1, meter(float64(f.TargetPct), colAccent)), layout.Rigid(gap(15)), layout.Rigid(caption(th, rpm))))
		}
	}
	if len(fans) > 0 {
		control := []W{pair(title(th, "Connected fans"), caption(th, "Active source · "+st.FanDriver))}
		if manual {
			control = append(control, toggle(th, "Sync all fans", "", &v.syncFans))
			if cfg.SyncFans {
				control = append(control, slider(th, "All fans", percent(cfg.FanDuties[0]), &v.fanSliders[0], colAccent))
			}
		}
		sections = append(sections, panel(append(control, fans...)...))
	}
	return stack(16, sections...)
}

func curve(th *material.Theme, st engine.State, gpu bool) W {
	preset := st.Config.CoolingPreset
	points := config.FanCurve(preset)
	lo, hi := 20., 50.
	current, valid := st.Hardware.CoolantTempC, st.Hardware.Connected && st.Hardware.HasCoolant
	name, tone := "Coolant", colAccent
	if gpu {
		lo, hi = 30, 90
		name, tone = "GPU", colSky
		points = config.GPUFanCurve(preset)
		current, valid = st.GPU.TempC, st.GPU.Available
	}
	legend := inline(5, glyph("dot", 7, tone), caption(th, "Fans"))
	if !gpu {
		legend = inline(8, legend, inline(5, glyph("dot", 7, colRose), caption(th, "Pump")))
	}
	graph := func(g C) D {
		width, height := g.Constraints.Max.X, g.Dp(71)
		w, h := float32(width-4), float32(height-6)
		x := func(temp float64) float32 { return 2 + w*float32(max(0., min(1., (temp-lo)/(hi-lo)))) }
		y := func(pct uint8) float32 { return 3 + h*(1-float32(pct)/100) }
		for _, pct := range []uint8{0, 25, 50, 75, 100} {
			line := int(y(pct))
			paint.FillShape(g.Ops, colLine, clip.Rect(image.Rect(0, line, width, line+1)).Op())
		}
		plot := func(pts []config.CurvePoint, c ink) {
			var p clip.Path
			p.Begin(g.Ops)
			p.MoveTo(f32.Pt(x(lo), y(pts[0].Duty)))
			for _, pt := range pts {
				p.LineTo(f32.Pt(x(pt.TempC), y(pt.Duty)))
			}
			p.LineTo(f32.Pt(x(hi), y(pts[len(pts)-1].Duty)))
			paint.FillShape(g.Ops, c, clip.Stroke{Path: p.End(), Width: float32(g.Dp(2))}.Op())
			if valid {
				at := image.Pt(int(x(current)), int(y(config.EvaluateCurve(pts, current))))
				r := image.Pt(g.Dp(3), g.Dp(3))
				paint.FillShape(g.Ops, c, clip.Ellipse(image.Rectangle{Min: at.Sub(r), Max: at.Add(r)}).Op(g.Ops))
			}
		}
		if valid {
			px := int(x(current))
			paint.FillShape(g.Ops, colFaint, clip.Rect(image.Rect(px, 0, px+1, height)).Op())
		}
		if !gpu {
			plot(config.PumpCurve(preset), colRose)
		}
		plot(points, tone)
		return D{Size: image.Pt(width, height)}
	}
	return solid(13, rgb(0x1b1825), pad(12, 10, stack(7, pair(body(th, name), legend), graph, pair(caption(th, fmt.Sprintf("%.0f°C", lo)), caption(th, fmt.Sprintf("%.0f°C", hi))))))
}

func lightingPage(th *material.Theme, st engine.State, v *viewState) W {
	r := st.Config.RGB
	effects := []W{title(th, "Lighting effect"), options(th, v.rgbModeBtns[:], []string{"Static", "Breathe", "Rainbow", "Coolant", "Off"}, []string{config.RGBModeStatic, config.RGBModeBreathing, config.RGBModeRainbow, config.RGBModeTemp, config.RGBModeOff}, r.Mode), lightingPreview(st)}
	if r.Mode != config.RGBModeOff {
		effects = append(effects, slider(th, "Brightness", percent(r.Brightness), &v.brightSlider, colAccent))
	}
	if r.Mode == config.RGBModeBreathing || r.Mode == config.RGBModeRainbow {
		effects = append(effects, slider(th, "Speed", percent(r.Speed), &v.speedSlider, colAccent))
	}
	if r.Mode == config.RGBModeTemp {
		effects = append(effects, caption(th, "Color follows coolant temperature from blue at 26°C to red at 44°C."))
	}
	sections := []W{pair(heading(th, "RGB lighting"), currentTemps(th, st)), panel(effects...)}
	if r.Mode == config.RGBModeStatic || r.Mode == config.RGBModeBreathing {
		c := r.Color
		var colors []W
		for i, sw := range colorSwatches {
			col := ink{R: sw.col.R, G: sw.col.G, B: sw.col.B, A: 255}
			colors = append(colors, center(func(g C) D {
				return v.swatchBtns[i].Layout(g, func(g C) D {
					outline := colCard
					if sw.col == c {
						outline = colText
					} else if v.swatchBtns[i].Hovered() {
						outline = colMuted
					}
					return solid(20, outline, pad(2, 2, solid(18, colCard, pad(3, 3, glyph("dot", 24, col)))))(g)
				})
			}))
		}
		sections = append(sections, panel(pair(title(th, "Color"), caption(th, fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B))), equal(2, colors...), stack(1,
			slider(th, "Red", fmt.Sprint(c.R), &v.rSlider, colRose), slider(th, "Green", fmt.Sprint(c.G), &v.gSlider, colMint), slider(th, "Blue", fmt.Sprint(c.B), &v.bSlider, colSky))))
	}
	msi, ram := "Device unavailable", "Device unavailable"
	if st.MSI.Connected {
		msi = strings.TrimSpace(st.MSI.Product + "  " + st.MSI.Firmware)
		if len(st.MSI.Zones) > 0 {
			msi += "  ·  " + strings.Join(st.MSI.Zones, ", ")
		}
	} else if st.MSI.LastError != "" {
		msi = st.MSI.LastError
	}
	if st.RAM.Connected {
		ram = fmt.Sprintf("%d modules  ·  %d LEDs", len(st.RAM.Sticks), st.RAM.TotalLEDs)
	} else if st.RAM.LastError != "" {
		ram = st.RAM.LastError
	}
	sync := []W{title(th, "Device sync"), toggle(th, "MSI motherboard", msi, &v.chkSyncMSI), divider, toggle(th, "RGB memory", ram, &v.chkSyncRAM)}
	if st.Hardware.Connected {
		var ports []string
		for _, led := range st.Hardware.LEDs {
			if led.Connected {
				ports = append(ports, led.Name)
			}
		}
		sync = append(sync, divider, body(th, fmt.Sprintf("Commander CORE  ·  %d LEDs", st.Hardware.TotalLEDs)), caption(th, strings.Join(ports, "  ·  ")))
	}
	return stack(16, append(sections, panel(sync...))...)
}

func previewIcons(st engine.State) []string {
	h := st.Hardware
	var icons []string
	for _, l := range h.LEDs {
		if !h.Connected || !l.Connected {
			continue
		}
		name := "fan"
		if l.Index == 0 && len(h.Fans) > 0 && h.Fans[0].IsPump {
			name = "pump"
		}
		icons = append(icons, name)
	}
	if len(icons) == 0 {
		return []string{"fan"}
	}
	return icons
}

func lightingPreview(st engine.State) W {
	return solid(13, rgb(0x16131e), pad(12, 11, func(g C) D {
		icons := previewIcons(st)
		palette := engine.Preview(st, len(icons), g.Now)
		var rotors []W
		for i, p := range palette {
			tone := ink{R: p.R, G: p.G, B: p.B, A: 255}
			rotors = append(rotors, center(func(g C) D {
				s := min(g.Dp(58), g.Constraints.Max.X)
				mid := f32.Pt(float32(s)/2, float32(s)/2)
				for j := 4; j > 0; j-- {
					arc(g, mid, float32(s)*.4, float32(g.Dp(unit.Dp(j*3))), 1, mix(rgb(0x16131e), tone, .25/float32(j)))
				}
				arc(g, mid, float32(s)*.4, float32(g.Dp(2)), 1, tone)
				g.Constraints = layout.Exact(image.Pt(s, s))
				return center(glyph(icons[i], unit.Dp(31), mix(colTrack, tone, .62)))(g)
			}))
		}
		if st.Config.RGB.Mode == config.RGBModeRainbow || st.Config.RGB.Mode == config.RGBModeBreathing {
			g.Execute(op.InvalidateCmd{At: g.Now.Add(time.Second / 15)})
		}
		return equal(5, rotors...)(g)
	}))
}

func settingsPage(th *material.Theme, st engine.State, v *viewState) W {
	hw := st.Hardware
	device := "Commander CORE disconnected"
	details := hw.LastError
	if hw.Connected {
		device = hw.AIOType
		if device == "" {
			device = "Commander CORE"
		}
		details = fmt.Sprintf("Firmware %s  ·  %d LEDs", hw.Firmware, hw.TotalLEDs)
	}
	devices := []W{title(th, "Connected hardware"), body(th, device), caption(th, details)}
	if st.GPU.Available {
		devices = append(devices, divider, body(th, st.GPU.Name))
	}
	if st.CPU.Available {
		devices = append(devices, divider, body(th, "AMD Ryzen  ·  Tctl/Tdie"))
	}
	if st.PSU.Available {
		devices = append(devices, divider, body(th, "Corsair RM650i  ·  DC output"))
	}
	for _, d := range st.Perf.Drives {
		devices = append(devices, divider, body(th, fmt.Sprintf("NVMe %d  ·  %s", d.Index, d.Model)))
	}
	return stack(16, heading(th, "Settings"), panel(toggle(th, "Start minimized to tray", "Closing the window keeps cooling and lighting active.", &v.chkStartMin)), panel(devices...),
		panel(title(th, "Exit Corsair Lite"), caption(th, "Quitting returns the Commander CORE to hardware control."), button(&v.btnQuit, rgb(0x472836), 12, pad(14, 11, center(label(th, "Quit and restore hardware mode", 13, colRose, font.Medium))))))
}
