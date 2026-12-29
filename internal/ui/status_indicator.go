package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"

	"fyne.io/fyne/v2"
)

type statusLevel int

const (
	statusRed statusLevel = iota
	statusYellow
	statusGreen
)

var statusColors = [...]color.NRGBA{
	statusRed:    {R: 0xD3, G: 0x2F, B: 0x2F, A: 0xFF},
	statusYellow: {R: 0xF5, G: 0xB4, B: 0x00, A: 0xFF},
	statusGreen:  {R: 0x2E, G: 0x9E, B: 0x44, A: 0xFF},
}

var statusIcons = [...]fyne.Resource{
	makeStatusIcon("status-red", statusColors[statusRed]),
	makeStatusIcon("status-yellow", statusColors[statusYellow]),
	makeStatusIcon("status-green", statusColors[statusGreen]),
}

func makeStatusIcon(name string, fill color.NRGBA) fyne.Resource {
	const size = 24
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	cx := float64(size-1) / 2
	cy := float64(size-1) / 2
	radius := float64(size)/2 - 2

	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			dx := float64(x) - cx
			dy := float64(y) - cy
			dist := math.Hypot(dx, dy)
			if dist > radius {
				continue
			}
			alpha := uint8(255)
			if dist > radius-1 {
				alpha = uint8((radius - dist) * 255)
			}
			img.SetNRGBA(x, y, color.NRGBA{
				R: fill.R,
				G: fill.G,
				B: fill.B,
				A: uint8(int(fill.A) * int(alpha) / 255),
			})
		}
	}

	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return fyne.NewStaticResource(name, buf.Bytes())
}

func statusBadgeDescription(level statusLevel) string {
	switch level {
	case statusGreen:
		return "Connected"
	case statusYellow:
		return "Connecting"
	default:
		return "Not connected"
	}
}

func eventsubLevelForStatus(status string) statusLevel {
	if status == "EventSub: Connected" {
		return statusGreen
	}
	if strings.Contains(status, "Connecting") || strings.Contains(status, "reconnecting") {
		return statusYellow
	}
	return statusRed
}

func (a *App) updateStatusIndicator() {
	if a.statusTabItem == nil {
		return
	}

	level := statusRed
	if a.authLevel == statusGreen && a.eventsubLevel == statusGreen {
		level = statusGreen
	} else if a.authLevel == statusYellow || a.eventsubLevel == statusYellow {
		level = statusYellow
	}

	icon := statusIcons[level]
	if a.statusTabItem.Icon != icon {
		a.statusTabItem.Icon = icon
		if a.mainTabs != nil {
			a.mainTabs.Refresh()
		}
	}
	if a.authCircle != nil {
		authIcon := statusIcons[a.authLevel]
		if a.authCircle.Resource != authIcon {
			a.authCircle.SetResource(authIcon)
		}
	}
	if a.eventsubCircle != nil {
		eventsubIcon := statusIcons[a.eventsubLevel]
		if a.eventsubCircle.Resource != eventsubIcon {
			a.eventsubCircle.SetResource(eventsubIcon)
		}
	}
	setTaskbarBadge(level)
}
