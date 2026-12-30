//go:build windows

package ui

import (
	"image"
	"math"

	"gioui.org/f32"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// Draw icons on the same 24-unit grid at any Windows display scale.
func glyph(name string, size unit.Dp, c ink) W {
	return func(g C) D {
		px := g.Dp(size)
		k := float32(px) / 24
		pt := func(x, y float32) f32.Point { return f32.Pt(x*k, y*k) }
		path := func(fill bool, coords ...float32) {
			var p clip.Path
			p.Begin(g.Ops)
			p.MoveTo(pt(coords[0], coords[1]))
			for i := 2; i < len(coords); i += 2 {
				p.LineTo(pt(coords[i], coords[i+1]))
			}
			if fill {
				p.Close()
				paint.FillShape(g.Ops, c, clip.Outline{Path: p.End()}.Op())
			} else {
				paint.FillShape(g.Ops, c, clip.Stroke{Path: p.End(), Width: 1.75 * k}.Op())
			}
		}
		circle := func(x, y, r float32) { arc(g, pt(x, y), k*r, 1.65*k, 1, c) }
		box := func(x, y, w float32) { path(false, x, y, x+w, y, x+w, y+w, x, y+w, x, y) }
		switch name {
		case "sail":
			path(true, 14, 1, 18, 5, 21, 11, 22, 16, 15, 17, 16, 11, 16, 6)
			path(true, 8, 4, 11, 7, 13, 12, 13.8, 17.4, 8, 18, 9.5, 12, 9.5, 8)
			path(true, 2, 8, 5.5, 11, 7.3, 15, 7, 18.3, 1, 19, 3.5, 14)
			path(true, 1, 20.5, 23, 18, 20, 22, 4, 22)
		case "grid":
			for _, x := range []float32{3, 14} {
				for _, y := range []float32{3, 14} {
					box(x, y, 7)
				}
			}
		case "fan":
			circle(12, 12, 2.4)
			for i := 0; i < 5; i++ {
				rot := f32.Affine2D{}.Rotate(pt(12, 12), float32(i)*2*math.Pi/5)
				tr := op.Affine(rot).Push(g.Ops)
				var p clip.Path
				p.Begin(g.Ops)
				p.MoveTo(pt(10, 10.6))
				p.CubeTo(pt(5.7, 7.6), pt(8.6, 1.4), pt(14.4, 2.2))
				p.QuadTo(pt(17.2, 2.7), pt(15.8, 5.2))
				p.LineTo(pt(12.5, 9.6))
				paint.FillShape(g.Ops, c, clip.Stroke{Path: p.End(), Width: 1.55 * k}.Op())
				tr.Pop()
			}
		case "pump":
			circle(12, 12, 7)
			circle(12, 12, 3)
			path(false, 3, 9, 3, 4, 8, 4)
			path(false, 16, 4, 21, 4, 21, 9)
			path(false, 3, 15, 3, 20, 8, 20)
			path(false, 16, 20, 21, 20, 21, 15)
		case "rgb":
			circle(12, 8, 5.7)
			circle(7.5, 15, 5.7)
			circle(16.5, 15, 5.7)
		case "dot":
			paint.FillShape(g.Ops, c, clip.Ellipse{Max: image.Pt(px, px)}.Op(g.Ops))
		case "settings":
			circle(12, 12, 7.5)
			circle(12, 12, 3)
			for i := 0; i < 8; i++ {
				a := float64(i) * math.Pi / 4
				x, y := float32(math.Cos(a)), float32(math.Sin(a))
				path(false, 12+7*x, 12+7*y, 12+10.5*x, 12+10.5*y)
			}
		case "minimize":
			path(false, 4, 12, 20, 12)
		case "maximize":
			box(5, 5, 14)
		case "restore":
			box(4, 8, 12)
			path(false, 8, 6, 8, 4, 20, 4, 20, 16, 18, 16)
		case "close":
			path(false, 5, 5, 19, 19)
			path(false, 5, 19, 19, 5)
		case "drop":
			var p clip.Path
			p.Begin(g.Ops)
			p.MoveTo(pt(12, 2))
			p.CubeTo(pt(10, 6), pt(5, 10), pt(5, 14.4))
			p.CubeTo(pt(5, 24), pt(19, 24), pt(19, 14.4))
			p.CubeTo(pt(19, 10), pt(14, 6), pt(12, 2))
			p.Close()
			paint.FillShape(g.Ops, c, clip.Stroke{Path: p.End(), Width: 1.8 * k}.Op())
			path(false, 8.5, 14, 9.5, 16.5, 12, 18)
		case "chip", "cpu":
			box(5, 5, 14)
			box(9, 9, 6)
			for i := float32(8); i <= 16; i += 4 {
				path(false, i, 2, i, 5)
				path(false, i, 19, i, 22)
				path(false, 2, i, 5, i)
				path(false, 19, i, 22, i)
			}
		case "bolt":
			path(false, 14, 2, 5, 14, 11, 14, 10, 22, 19, 10, 13, 10, 14, 2)
		case "edit":
			path(false, 3, 7, 8, 7)
			circle(11, 7, 3)
			path(false, 14, 7, 21, 7)
			path(false, 3, 17, 12, 17)
			circle(15, 17, 3)
			path(false, 18, 17, 21, 17)
		case "up":
			path(false, 5, 15, 12, 8, 19, 15)
		case "down":
			path(false, 5, 9, 12, 16, 19, 9)
		case "pulse":
			path(false, 2, 12, 7, 12, 10, 4, 14, 20, 17, 12, 22, 12)
		case "disk":
			path(false, 3, 5, 21, 5, 21, 19, 3, 19, 3, 5)
			path(false, 3, 13, 21, 13)
			path(false, 6, 16, 9, 16)
		}
		return D{Size: image.Pt(px, px)}
	}
}

func arc(g C, center f32.Point, radius, stroke, fraction float32, c ink) {
	if fraction <= 0 {
		return
	}
	var p clip.Path
	p.Begin(g.Ops)
	p.MoveTo(f32.Pt(center.X, center.Y-radius))
	p.ArcTo(center, center, 2*math.Pi*min(fraction, 1))
	paint.FillShape(g.Ops, c, clip.Stroke{Path: p.End(), Width: stroke}.Op())
}
