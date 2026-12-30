//go:build windows

package ui

import (
	"fmt"
	"image"
	"image/color"
	"strings"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"github.com/Samma3ll/corsair-lite/internal/engine"
)

type C = layout.Context
type D = layout.Dimensions
type W = layout.Widget
type ink = color.NRGBA

func rgb(v uint32) ink { return ink{R: byte(v >> 16), G: byte(v >> 8), B: byte(v), A: 255} }
func mix(a, b ink, f float32) ink {
	blend := func(x, y byte) byte { return byte(float32(x)*(1-f) + float32(y)*f + .5) }
	return ink{R: blend(a.R, b.R), G: blend(a.G, b.G), B: blend(a.B, b.B), A: 255}
}

var (
	colBg     = rgb(0x171420)
	colCard   = rgb(0x252131)
	colTrack  = rgb(0x443d57)
	colLine   = rgb(0x383247)
	colAccent = rgb(0xc2a8ff)
	colRose   = rgb(0xffaebd)
	colMint   = rgb(0x85e2d0)
	colSky    = rgb(0x94c7ff)
	colText   = rgb(0xf7f4ff)
	colMuted  = rgb(0xb7afca)
	colFaint  = rgb(0x9d94b2)
)

func label(th *material.Theme, s string, size unit.Sp, c ink, weight font.Weight) W {
	return func(g C) D {
		l := material.Label(th, size, s)
		l.Color, l.Font.Weight = c, weight
		return l.Layout(g)
	}
}
func body(th *material.Theme, s string) W    { return label(th, s, 14, colText, font.Medium) }
func caption(th *material.Theme, s string) W { return label(th, s, 12, colMuted, font.Normal) }
func title(th *material.Theme, s string) W   { return label(th, s, 16, colText, font.SemiBold) }
func gap(x unit.Dp) W                        { return layout.Spacer{Width: x}.Layout }
func stack(space unit.Dp, items ...W) W {
	return func(g C) D {
		var children []layout.FlexChild
		for i, w := range items {
			if i > 0 {
				children = append(children, layout.Rigid(layout.Spacer{Height: space}.Layout))
			}
			children = append(children, layout.Rigid(w))
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(g, children...)
	}
}
func row(items ...layout.FlexChild) W {
	return func(g C) D { return layout.Flex{Alignment: layout.Middle}.Layout(g, items...) }
}
func pair(left, right W) W {
	return row(layout.Flexed(1, left), layout.Rigid(gap(8)), layout.Rigid(right))
}
func inline(space unit.Dp, items ...W) W {
	var children []layout.FlexChild
	for i, w := range items {
		if i > 0 {
			children = append(children, layout.Rigid(gap(space)))
		}
		children = append(children, layout.Rigid(w))
	}
	return row(children...)
}
func equal(space unit.Dp, items ...W) W {
	var children []layout.FlexChild
	for i, w := range items {
		if i > 0 {
			children = append(children, layout.Rigid(gap(space)))
		}
		children = append(children, layout.Flexed(1, w))
	}
	return row(children...)
}
func center(w W) W { return func(g C) D { return layout.Center.Layout(g, w) } }
func pad(x, y unit.Dp, w W) W {
	return func(g C) D { return layout.Inset{Left: x, Right: x, Top: y, Bottom: y}.Layout(g, w) }
}
func width(x unit.Dp, w W) W {
	return func(g C) D {
		g.Constraints.Min.X = min(g.Dp(x), g.Constraints.Max.X)
		g.Constraints.Max.X = g.Constraints.Min.X
		return w(g)
	}
}
func rounded(g C, rect image.Rectangle, r unit.Dp, c ink) {
	paint.FillShape(g.Ops, c, clip.UniformRRect(rect, g.Dp(r)).Op(g.Ops))
}

func surface(r unit.Dp, start, end, border ink, w W) W {
	return func(g C) D {
		m := op.Record(g.Ops)
		dims := w(g)
		content := m.Stop()
		box := image.Rectangle{Max: dims.Size}
		if border.A != 0 {
			rounded(g, box, r, border)
			box = box.Inset(1)
		}
		if start == end {
			rounded(g, box, r, start)
		} else {
			cl := clip.UniformRRect(box, g.Dp(r)).Push(g.Ops)
			paint.LinearGradientOp{Stop1: f32.Pt(0, 0), Stop2: f32.Pt(float32(box.Max.X), float32(box.Max.Y)), Color1: start, Color2: end}.Add(g.Ops)
			paint.PaintOp{}.Add(g.Ops)
			cl.Pop()
		}
		content.Add(g.Ops)
		return dims
	}
}
func solid(r unit.Dp, c ink, w W) W { return surface(r, c, c, ink{}, w) }
func panel(items ...W) W            { return solid(18, colCard, pad(18, 16, stack(13, items...))) }
func button(btn *widget.Clickable, bg ink, r unit.Dp, w W) W {
	return func(g C) D {
		c := bg
		if btn.Hovered() || btn.Pressed() {
			c = mix(colCard, colAccent, .18)
		}
		return btn.Layout(g, func(g C) D {
			pointer.CursorPointer.Add(g.Ops)
			return solid(r, c, w)(g)
		})
	}
}
func chip(th *material.Theme, btn *widget.Clickable, name string, on bool) W {
	bg, fg := colCard, colMuted
	if on {
		bg, fg = colAccent, colBg
	}
	if on && btn.Hovered() {
		fg = colText
	}
	return button(btn, bg, 18, pad(11, 7, center(label(th, name, 12, fg, font.Medium))))
}
func divider(g C) D {
	size := image.Pt(g.Constraints.Max.X, 1)
	paint.FillShape(g.Ops, colLine, clip.Rect{Max: size}.Op())
	return D{Size: size}
}
func layoutOrbit(g C, th *material.Theme, st engine.State, v *viewState, active int, history trendReader) {
	size := g.Constraints.Max
	paint.Fill(g.Ops, colBg)
	paint.LinearGradientOp{Stop1: f32.Pt(float32(size.X), 0), Stop2: f32.Pt(float32(size.X)*.55, float32(g.Dp(330))), Color1: rgb(0x35284e), Color2: colBg}.Add(g.Ops)
	paint.PaintOp{}.Add(g.Ops)
	layout.Flex{Axis: layout.Vertical}.Layout(g,
		layout.Rigid(orbitHeader(th, st, v)),
		layout.Rigid(divider),
		layout.Flexed(1, func(g C) D {
			compact := g.Constraints.Max.X < g.Dp(610)
			nav := navigationBar(th, v, active, compact)
			axis := layout.Horizontal
			if compact {
				axis = layout.Vertical
			}
			return layout.Flex{Axis: axis}.Layout(g, layout.Rigid(nav), layout.Flexed(1, func(g C) D {
				var page W
				switch active {
				case 0:
					page = dashboard(th, st, v, history)
				case 1:
					page = coolingPage(th, st, v)
				case 2:
					page = lightingPage(th, st, v)
				case 3:
					page = settingsPage(th, st, v)
				}
				inset := unit.Dp(22)
				if compact {
					inset = 14
				}
				list := material.List(th, &v.scrollList)
				list.AnchorStrategy = material.Overlay
				list.Indicator.Color = colTrack
				list.Indicator.HoverColor = colMuted
				list.Indicator.MinorWidth = 4
				return list.Layout(g, 1, func(g C, _ int) D {
					return pad(inset, 18, page)(g)
				})
			}))
		}),
	)
}

func orbitHeader(th *material.Theme, st engine.State, v *viewState) W {
	status, dot := "Commander CORE", colMint
	if !st.Hardware.Connected {
		status, dot = "Hub offline", colRose
	}
	brand := inline(9, glyph("sail", 27, colAccent), inline(4, label(th, "Corsair", 18, colText, font.SemiBold), label(th, "Lite", 18, colAccent, font.Medium)))
	maximize := "maximize"
	if v.maximized {
		maximize = "restore"
	}
	actions := inline(0, button(&v.btnMin, ink{}, 8, pad(12, 10, glyph("minimize", 15, colMuted))), button(&v.btnMax, ink{}, 8, pad(12, 10, glyph(maximize, 15, colMuted))), button(&v.btnHide, ink{}, 8, pad(12, 10, glyph("close", 15, colMuted))))
	return func(g C) D {
		drag := clip.Rect{Max: image.Pt(g.Constraints.Max.X-g.Dp(135), g.Dp(54))}.Push(g.Ops)
		system.ActionInputOp(system.ActionMove).Add(g.Ops)
		drag.Pop()
		return layout.Inset{Left: 20, Right: 9, Top: 10, Bottom: 10}.Layout(g, pair(brand, inline(20, inline(7, glyph("dot", 8, dot), caption(th, status)), actions)))
	}
}
func navigationBar(th *material.Theme, v *viewState, active int, compact bool) W {
	labels := []string{"Dashboard", "Cooling", "RGB lighting", "Settings"}
	icons := []string{"grid", "fan", "rgb", "settings"}
	var tabs []W
	for i, name := range labels {
		bg, fg := ink{}, colMuted
		if i == active {
			bg, fg = rgb(0x342c47), colAccent
		}
		icon := glyph(icons[i], 22, fg)
		txt := label(th, name, 11, fg, font.Medium)
		content := pad(2, 13, stack(7, center(icon), center(txt)))
		if compact {
			content = pad(0, 10, center(inline(6, glyph(icons[i], 16, fg), txt)))
		}
		tabs = append(tabs, button(&v.nav[i], bg, 14, content))
	}
	if compact {
		return pad(10, 6, equal(3, tabs...))
	}
	return width(98, solid(0, rgb(0x15121e), pad(9, 18, func(g C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(g, layout.Rigid(stack(9, tabs[:3]...)), layout.Flexed(1, layout.Spacer{}.Layout), layout.Rigid(tabs[3]))
	})))
}

func heading(th *material.Theme, name string) W      { return label(th, name, 24, colText, font.Medium) }
func section(th *material.Theme, name string, w W) W { return stack(12, title(th, name), w) }
func pretty(s string) string {
	if s == "" {
		return ""
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
func currentTemps(th *material.Theme, s engine.State) W {
	var parts []W
	if s.Hardware.Connected && s.Hardware.HasCoolant {
		parts = append(parts, inline(5, glyph("drop", 15, colAccent), caption(th, fmt.Sprintf("%.1f°C", s.Hardware.CoolantTempC))))
	}
	if s.GPU.Available {
		parts = append(parts, inline(5, glyph("chip", 15, colRose), caption(th, fmt.Sprintf("%.0f°C", s.GPU.TempC))))
	}
	return inline(16, parts...)
}
