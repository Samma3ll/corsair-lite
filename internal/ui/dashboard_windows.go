//go:build windows

package ui

import (
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"time"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Samma3ll/corsair-lite/internal/config"
	"github.com/Samma3ll/corsair-lite/internal/engine"
)

var ranges = [...]int{1, 5, 15, 60}
var groups = [...]string{"Temperatures", "Cooling performance", "System usage", "Power", "Additional temperatures"}

type sensorControl struct {
	up, down, toggle widget.Clickable
	hover            bool
	x                float32
}

func (m *Manager) navigation(g C, v *viewState, st engine.State) {
	selectPage := func(i int) {
		m.mu.Lock()
		m.active = i
		m.mu.Unlock()
		v.edit = false
		v.scrollList.Position = layout.Position{}
	}
	for i := range v.nav {
		if v.nav[i].Clicked(g) {
			selectPage(i)
		}
	}
	if v.btnProfile.Clicked(g) {
		selectPage(1)
	}
	if v.btnEdit.Clicked(g) {
		v.edit = !v.edit
		v.scrollList.Position = layout.Position{}
	}
	for i, minutes := range ranges {
		if v.ranges[i].Clicked(g) {
			m.eng.UpdateDashboard(func(p *config.DashboardConfig) { p.Minutes = minutes })
		}
	}
	if !v.edit {
		return
	}
	if v.btnReset.Clicked(g) {
		m.eng.UpdateDashboard(func(p *config.DashboardConfig) { p.Order = nil; p.Hidden = nil })
		return
	}
	rows := engine.Ordered(st.Readings(), st.Config.Dashboard, true)
	for i, r := range rows {
		b := v.sensors[r.Key]
		if b == nil {
			continue
		}
		if b.toggle.Clicked(g) {
			m.eng.UpdateDashboard(func(p *config.DashboardConfig) {
				hidden := slices.Clone(p.Hidden)
				if idx := slices.Index(hidden, r.Key); idx >= 0 {
					p.Hidden = slices.Delete(hidden, idx, idx+1)
				} else {
					p.Hidden = append(hidden, r.Key)
				}
			})
		}
		j := i
		if b.up.Clicked(g) {
			j--
		}
		if b.down.Clicked(g) {
			j++
		}
		if i != j && j >= 0 && j < len(rows) && rows[j].Group == r.Group {
			m.eng.UpdateDashboard(func(p *config.DashboardConfig) {
				order := slices.Clone(p.Order)
				for _, row := range rows {
					if !slices.Contains(order, row.Key) {
						order = append(order, row.Key)
					}
				}
				a, b := slices.Index(order, r.Key), slices.Index(order, rows[j].Key)
				order[a], order[b] = order[b], order[a]
				p.Order = order
			})
		}
	}
}

type trendReader interface {
	Trend(string, time.Duration) engine.Trend
}

func dashboard(th *material.Theme, st engine.State, v *viewState, history trendReader) W {
	prefs := st.Config.Dashboard
	readings := engine.Ordered(st.Readings(), prefs, v.edit)
	for _, r := range readings {
		if v.sensors[r.Key] == nil {
			v.sensors[r.Key] = &sensorControl{}
		}
	}
	if v.edit {
		return editPage(th, v, prefs, readings)
	}
	var buttons []W
	for i, n := range ranges {
		buttons = append(buttons, chip(th, &v.ranges[i], fmt.Sprintf("%d min", n), n == prefs.Minutes))
	}
	edit := button(&v.btnEdit, colCard, 18, pad(9, 8, glyph("edit", 17, colAccent)))
	controls := inline(9, solid(20, colCard, pad(3, 3, inline(1, buttons...))), edit)
	blocks := []W{pair(heading(th, "Overview"), controls)}
	if len(readings) == 0 {
		msg := "Waiting for live readings…"
		if len(prefs.Hidden) > 0 {
			msg = "No visible sensors. Use the controls above to select readings."
		}
		blocks = append(blocks, panel(body(th, msg)))
	}
	for group, name := range groups {
		var data []engine.Reading
		for _, r := range readings {
			if int(r.Group) == group {
				data = append(data, r)
			}
		}
		if len(data) == 0 {
			continue
		}
		switch engine.Group(group) {
		case engine.Cooling:
			profile := button(&v.btnProfile, rgb(0x342b47), 16, pad(11, 6, inline(6, glyph("pulse", 15, colAccent), label(th, pretty(st.Config.CoolingPreset), 12, colAccent, font.Medium))))
			blocks = append(blocks, stack(10, pair(title(th, name), profile), tiles(th, data)))
		case engine.Performance:
			blocks = append(blocks, section(th, name, tiles(th, data)))
		default:
			var cards []W
			for _, r := range data {
				trend := history.Trend(r.Key, time.Duration(prefs.Minutes)*time.Minute)
				cards = append(cards, historyCard(th, r, trend, v.sensors[r.Key]))
			}
			cardList := stack(12, cards...)
			if group != int(engine.Temperatures) {
				cardList = section(th, name, cardList)
			}
			blocks = append(blocks, cardList)
		}
	}
	return stack(17, blocks...)
}

func editPage(th *material.Theme, v *viewState, p config.DashboardConfig, rows []engine.Reading) W {
	items := []W{pair(heading(th, "Edit dashboard"), inline(8, chip(th, &v.btnReset, "Reset", false), chip(th, &v.btnEdit, "Done", true))),
		caption(th, "Show or hide sensors and change their order within each section.")}
	for group, name := range groups {
		var controls []W
		for i, r := range rows {
			if int(r.Group) != group {
				continue
			}
			b := v.sensors[r.Key]
			arrow := func(btn *widget.Clickable, which string, enabled bool) W {
				if !enabled {
					return gap(34)
				}
				return button(btn, colLine, 9, pad(8, 7, glyph(which, 18, colMuted)))
			}
			left := body(th, r.Label)
			if strings.HasPrefix(r.Key, "disk") && r.Detail != "" {
				left = stack(2, left, caption(th, r.Detail))
			}
			show := !slices.Contains(p.Hidden, r.Key)
			state := "Hidden"
			if show {
				state = "Shown"
			}
			controls = append(controls, pair(left, inline(6, arrow(&b.up, "up", i > 0 && rows[i-1].Group == r.Group), arrow(&b.down, "down", i+1 < len(rows) && rows[i+1].Group == r.Group), width(78, chip(th, &b.toggle, state, show)))))
		}
		if len(controls) > 0 {
			items = append(items, section(th, name, panel(controls...)))
		}
	}
	return stack(16, items...)
}

func historyCard(th *material.Theme, r engine.Reading, t engine.Trend, cursor *sensorControl) W {
	tone, icon := colAccent, "drop"
	switch r.Key {
	case "gpu":
		tone, icon = colRose, "chip"
	case "cpu":
		tone, icon = colSky, "cpu"
	case "psu":
		tone, icon = colMint, "bolt"
	case "gpu-w":
		tone, icon = colRose, "bolt"
	default:
		if strings.HasPrefix(r.Key, "disk") {
			tone, icon = colMint, "disk"
		}
		if strings.HasPrefix(r.Key, "ccd") {
			tone, icon = colSky, "cpu"
		}
		if strings.HasPrefix(r.Key, "psu-temp") {
			tone, icon = colRose, "bolt"
		}
	}
	return func(g C) D {
		compact := g.Constraints.Max.X < g.Dp(480)
		size := unit.Sp(38)
		w := unit.Dp(184)
		if compact {
			size = 31
			w = 158
		}
		if r.Group == engine.OtherTemps {
			size = 28
		}
		number := func(v float64) string {
			if r.Unit == "W" || r.Key == "gpu" || icon == "disk" {
				return fmt.Sprintf("%.0f", v)
			}
			return fmt.Sprintf("%.1f", v)
		}
		reading := row(layout.Rigid(label(th, number(r.Value), size, tone, font.Medium)), layout.Rigid(gap(3)), layout.Rigid(label(th, r.Unit, 18, tone, font.Normal)))
		stats := "Collecting history…"
		if t.Samples > 0 {
			suffix := "°"
			if r.Unit == "W" {
				suffix = " W"
			}
			stats = fmt.Sprintf("Min %s%s    Max %s%s", number(t.Min), suffix, number(t.Max), suffix)
		}
		left := stack(4, inline(7, glyph(icon, 18, tone), body(th, r.Label)), reading, label(th, stats, 11, colMuted, font.Normal))
		if r.Detail != "" {
			left = stack(4, left, label(th, r.Detail, 10, colFaint, font.Normal))
		}
		chart := stack(5, bars(t, tone, cursor), func(g C) D {
			period, status := chartLabels(t, r.Unit, cursor, g.Constraints.Max.X)
			return pair(label(th, period, 10, colMuted, font.Normal), label(th, status, 10, colMuted, font.Normal))(g)
		})
		content := row(layout.Rigid(width(w, left)), layout.Flexed(1, chart))
		return surface(19, mix(colCard, tone, .095), rgb(0x242031), mix(colCard, tone, .2), pad(18, 13, content))(g)
	}
}

func chartLabels(t engine.Trend, suffix string, cursor *sensorControl, width int) (string, string) {
	if t.Samples == 0 || t.Span <= 0 {
		return "", ""
	}
	if !cursor.hover || width <= 0 {
		return "−" + durationLabel(t.Span), "Now"
	}
	idx := cursor.index(width)
	age := time.Duration(engine.BarCount-1-idx) * t.Span / engine.BarCount
	end := "now"
	if age > 0 {
		end = "−" + durationLabel(age)
	}
	period := "−" + durationLabel(age+t.Span/engine.BarCount) + " to " + end
	if t.Count[idx] == 0 {
		return period, "No sample"
	}
	if suffix == "W" {
		suffix = " W"
	}
	return period, fmt.Sprintf("Avg %.1f%s", t.Bars[idx], suffix)
}

func durationLabel(d time.Duration) string {
	s := int(d.Round(time.Second).Seconds())
	if s < 60 {
		return fmt.Sprintf("%ds", s)
	}
	if s%60 == 0 {
		return fmt.Sprintf("%d min", s/60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

func (c *sensorControl) index(w int) int {
	return max(0, min(engine.BarCount-1, int(c.x*engine.BarCount/float32(max(w, 1)))))
}

func bars(t engine.Trend, tone ink, cursor *sensorControl) W {
	return func(g C) D {
		size := image.Pt(g.Constraints.Max.X, g.Dp(60))
		w, h := size.X, size.Y
		for {
			e, ok := g.Event(pointer.Filter{Target: cursor, Kinds: pointer.Enter | pointer.Move | pointer.Leave | pointer.Cancel})
			if !ok {
				break
			}
			p := e.(pointer.Event)
			cursor.hover = p.Kind == pointer.Enter || p.Kind == pointer.Move
			cursor.x = p.Position.X
		}
		area := clip.Rect{Max: size}.Push(g.Ops)
		event.Op(g.Ops, cursor)
		area.Pop()
		for y := 0; y <= 3; y++ {
			for x := 0; x < w; x += g.Dp(7) {
				paint.FillShape(g.Ops, rgb(0x413a51), clip.Rect(image.Rect(x, y*(h-1)/3, min(w, x+g.Dp(2)), y*(h-1)/3+1)).Op())
			}
		}
		span := max(4.0, t.Max-t.Min)
		base := max(0, (t.Min+t.Max)/2-span*.88)
		for i, n := range t.Count {
			if n == 0 {
				continue
			}
			x0, x1 := w*i/engine.BarCount, w*(i+1)/engine.BarCount
			x1 -= max(1, (x1-x0)*35/100)
			y := h - max(g.Dp(3), int(float64(h)*min(1, (t.Bars[i]-base)/(span*1.45))))
			rect := image.Rect(x0, y, max(x0+1, x1), h)
			cl := clip.UniformRRect(rect, rect.Dx()/2).Push(g.Ops)
			color := tone
			if cursor.hover && cursor.index(w) == i {
				color = colText
			}
			paint.LinearGradientOp{Stop1: f32.Pt(0, float32(y)), Stop2: f32.Pt(0, float32(h)), Color1: color, Color2: mix(colCard, color, .48)}.Add(g.Ops)
			paint.PaintOp{}.Add(g.Ops)
			cl.Pop()
		}
		return D{Size: size}
	}
}

func tiles(th *material.Theme, data []engine.Reading) W {
	return func(g C) D {
		perRow := max(1, min(6, g.Constraints.Max.X/g.Dp(96)))
		if data[0].Group == engine.Performance {
			perRow = min(4, g.Constraints.Max.X/g.Dp(108))
		}
		perRow = max(1, perRow)
		lines := (len(data) + perRow - 1) / perRow
		perRow = (len(data) + lines - 1) / lines
		var rows []W
		for start := 0; start < len(data); start += perRow {
			var cells []W
			for _, r := range data[start:min(len(data), start+perRow)] {
				tone := colAccent
				if r.Key == "pump" || r.Key == "gpu-fan" || r.Key == "gpu-load" || r.Key == "vram" {
					tone = colRose
				}
				if r.Key == "psu-fan" || r.Key == "ram" {
					tone = colMint
				}
				if r.Group == engine.Cooling {
					icon := "fan"
					if r.Key == "pump" {
						icon = "pump"
					}
					value := fmt.Sprintf("%.0f", r.Value)
					if len(value) > 3 {
						value = value[:len(value)-3] + "," + value[len(value)-3:]
					}
					cells = append(cells, solid(16, colCard, pad(4, 12, stack(5, center(dial(icon, r.Fill, tone)), center(caption(th, r.Label)), center(label(th, value, 17, colText, font.Medium)), center(label(th, "RPM", 10, colFaint, font.Medium))))))
				} else {
					cells = append(cells, solid(16, colCard, pad(6, 13, stack(6, center(caption(th, r.Label)), center(label(th, fmt.Sprintf("%.0f%%", r.Value), 23, tone, font.Medium)), center(label(th, r.Detail, 10, colMuted, font.Normal)), pad(5, 2, meter(r.Value, tone))))))
				}
			}
			rows = append(rows, equal(10, cells...))
		}
		return stack(10, rows...)(g)
	}
}

func meter(percent float64, c ink) W {
	return func(g C) D {
		size := image.Pt(g.Constraints.Max.X, g.Dp(4))
		rounded(g, image.Rectangle{Max: size}, 2, colTrack)
		if percent > 0 {
			rounded(g, image.Rect(0, 0, int(math.Round(float64(size.X)*min(100, percent)/100)), size.Y), 2, c)
		}
		return D{Size: size}
	}
}
func dial(icon string, pct float64, tone ink) W {
	return func(g C) D {
		s := g.Dp(48)
		centerPt := f32.Pt(float32(s)/2, float32(s)/2)
		radius := float32(s)/2 - float32(g.Dp(3))
		arc(g, centerPt, radius, float32(g.Dp(3)), 1, colTrack)
		if pct >= 0 {
			arc(g, centerPt, radius, float32(g.Dp(3)), float32(pct/100), tone)
		}
		g.Constraints = layout.Exact(image.Pt(s, s))
		return center(glyph(icon, 23, tone))(g)
	}
}
