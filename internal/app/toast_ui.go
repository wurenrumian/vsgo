package app

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// installAnimatedToasts shows framework toasts with the workbench's
// animated stack: cards slide in, displaced cards glide, and leaving
// toasts fade out instead of snapping away.
func installAnimatedToasts() {
	ui.ToastViewportBase(func(v ui.Element) {
		v.Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Bottom(16),
			s.Gap(8), s.Align(s.Center),
		)
	}, func(t ui.ToastParts) {
		bg, fg := s.Palette.Inverse, s.Palette.InverseText
		if t.Type == "error" {
			bg = s.Palette.Danger
		}
		t.Root.Style(
			styleToastMotion,
			s.Direction(s.Horizontal), s.Align(s.Center), s.Gap(12),
			s.Padding(8, 14), s.MaxWidth(480),
			s.Radius(8), s.Background(bg), s.TextColor(fg),
			s.Shadow(s.BoxShadow{Y: 4, Blur: 16, Color: s.RGBA(0, 0, 0, 0.2)}),
		)
		t.Root.Children(func() {
			ui.Column().Style(s.Grow(1), s.Gap(2), s.MinWidth(0)).Children(func() {
				ui.Text(t.Title).Style(s.FontWeight(s.Medium), s.TextColor(fg), s.SingleLine(false))
				if t.Description != "" {
					ui.Text(t.Description).Style(s.TextColor(fg), s.Opacity(0.75))
				}
			})
			if t.Action != "" {
				b := t.ActionButton()
				b.Label(t.Action)
				b.Style(
					s.Padding(4, 10), s.Radius(6), s.BorderWidth(0),
					s.Background(s.RGBA(255, 255, 255, 0.15)),
					s.Hover(s.Background(s.RGBA(255, 255, 255, 0.25))),
					s.Pressed(s.Background(s.RGBA(255, 255, 255, 0.3))),
					s.TextColor(fg), s.FontSize(13), s.Cursor(s.CursorPointer),
					ui.Animate(motionMicro),
				)
				b.Children(func() {
					ui.Text(t.Action).Style(s.TextColor(fg), s.FontSize(13))
				})
			}
		})
	})
}
