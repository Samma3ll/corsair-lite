//go:build windows

package ui

import (
	"fmt"
	"image/color"
	"strings"

	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"github.com/Samma3ll/corsair-lite/internal/engine"
)

func layoutTelemetry(gtx layout.Context, th *material.Theme, st engine.State) layout.Dimensions {
	if !st.CPU.Available && !st.PSU.Available {
		return layout.Dimensions{}
	}
	var cards []layout.FlexChild
	add := func(title, value string, details []string, tone color.NRGBA) {
		if len(cards) > 0 {
			cards = append(cards, layout.Rigid(layout.Spacer{Width: unit.Dp(8)}.Layout))
		}
		cards = append(cards, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return drawCard(gtx, colCard, 10, func(gtx layout.Context) layout.Dimensions {
				return layout.UniformInset(unit.Dp(12)).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
								layout.Flexed(1, material.Body2(th, title).Layout),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									l := material.Label(th, unit.Sp(18), value)
									l.Color, l.Font.Weight = tone, font.SemiBold
									return l.Layout(gtx)
								}),
							)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if len(details) == 0 {
								return layout.Dimensions{}
							}
							l := material.Caption(th, strings.Join(details, "  ·  "))
							l.Color, l.TextSize = colMuted, unit.Sp(11)
							return layout.Inset{Top: unit.Dp(4)}.Layout(gtx, l.Layout)
						}),
					)
				})
			})
		}))
	}
	if c := st.CPU; c.Available {
		var details []string
		for i, ok := range c.HasCCD {
			if ok {
				details = append(details, fmt.Sprintf("CCD%d %.1f°C", i+1, c.CCD[i]))
			}
		}
		add("Ryzen CPU", fmt.Sprintf("%.1f°C", c.TempC), details, color.NRGBA{R: 194, G: 168, B: 255, A: 255})
	}
	if p := st.PSU; p.Available {
		var details []string
		for i, ok := range p.HasTemp {
			if ok {
				details = append(details, fmt.Sprintf("T%d %.1f°C", i+1, p.TempC[i]))
			}
		}
		if p.HasFan {
			details = append(details, fmt.Sprintf("%d RPM", p.FanRPM))
		}
		add("PSU output", fmt.Sprintf("%.0f W", p.OutputW), details, color.NRGBA{R: 255, G: 174, B: 189, A: 255})
	}
	return layout.Inset{Bottom: unit.Dp(10)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{}.Layout(gtx, cards...)
	})
}
