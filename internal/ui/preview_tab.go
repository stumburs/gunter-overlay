package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"gunter-overlay/internal/config"
)

func (a *App) buildPreviewTab() fyne.CanvasObject {
	a.previewModeActive = false
	a.previewModeBtn = widget.NewButton("Enable Preview Mode", func() {
		a.previewModeActive = !a.previewModeActive
		a.overlay.BroadcastPreviewMode(a.previewModeActive)
		if a.previewModeActive {
			a.previewModeBtn.SetText("Disable Preview Mode")
		} else {
			a.previewModeBtn.SetText("Enable Preview Mode")
		}
	})

	a.sizeMinLbl = widget.NewLabel("Size min: 0.70x")
	a.sizeMinSlider = widget.NewSlider(0.25, 1.0)
	a.sizeMinSlider.Value = 0.7
	a.sizeMinSlider.Step = 0.05
	a.sizeMinSlider.OnChanged = func(v float64) {
		a.sizeMinLbl.SetText(fmt.Sprintf("Size min: %.2fx", v))
		a.cfg.SizeVariationMin = v
		a.overlay.RecalculateSavedSizes()
		a.overlay.RecalculatePreviewSizes()
		_ = config.Save(a.cfg)
	}

	a.sizeMaxLbl = widget.NewLabel("Size max: 1.30x")
	a.sizeMaxSlider = widget.NewSlider(1.0, 3.0)
	a.sizeMaxSlider.Value = 1.3
	a.sizeMaxSlider.Step = 0.05
	a.sizeMaxSlider.OnChanged = func(v float64) {
		a.sizeMaxLbl.SetText(fmt.Sprintf("Size max: %.2fx", v))
		a.cfg.SizeVariationMax = v
		a.overlay.RecalculateSavedSizes()
		a.overlay.RecalculatePreviewSizes()
		_ = config.Save(a.cfg)
	}

	a.clusterCheck = widget.NewCheck("New algorithm", func(checked bool) {
		a.cfg.ClusteringEnabled = checked
		_ = config.Save(a.cfg)
	})
	newAlgorithmNote := widget.NewLabel("Note: All preview images and redeemed images must be cleared for the new algorithm to function properly.")
	newAlgorithmNote.Wrapping = fyne.TextWrapWord

	a.previewScaleLbl = widget.NewLabel("Scale: 1.00x")
	a.previewScaleSlider = widget.NewSlider(0.25, 3.0)
	a.previewScaleSlider.Value = 1.0
	a.previewScaleSlider.Step = 0.05
	a.previewScaleSlider.OnChanged = func(v float64) {
		a.previewScaleLbl.SetText(fmt.Sprintf("Scale: %.2fx", v))
		a.cfg.PreviewScale = v
		a.overlay.RecalculateSavedSizes()
		a.overlay.RecalculatePreviewSizes()
		_ = config.Save(a.cfg)
	}

	a.overlayURLEntry = widget.NewEntry()
	a.overlayURLEntry.Disable()
	a.overlayURLEntry.SetPlaceHolder("Overlay URL...")

	copyURLBtn := widget.NewButton("Copy URL", func() {
		a.mainWindow.Clipboard().SetContent(a.overlayURLEntry.Text)
	})
	overlayURLRow := container.NewBorder(nil, nil, nil, copyURLBtn, a.overlayURLEntry)

	overlayNote := widget.NewLabel("The overlay server starts automatically with the app, and EventSub connects automatically after authentication. In OBS use this URL as a Browser Source (not Local file). If OBS was already open before the app started, refresh the source once; after that it reconnects automatically.")
	overlayNote.Wrapping = fyne.TextWrapWord

	a.previewCountLbl = widget.NewLabel("Preview images: 0")
	a.previewCountSlider = widget.NewSlider(0, 200)
	a.previewCountSlider.Value = 0
	a.previewCountSlider.Step = 1
	a.previewCountSlider.OnChanged = func(v float64) {
		count := int(v)
		a.previewCountLbl.SetText(fmt.Sprintf("Preview images: %d", count))
		a.cfg.PreviewCount = count
		a.overlay.SetPreviewCount(count, a.previewScaleSlider.Value)
		_ = config.Save(a.cfg)
	}

	clearPreviewBtn := widget.NewButton("Clear Preview", func() {
		a.previewCountSlider.SetValue(0)
	})

	resetDefaultsBtn := widget.NewButton("Reset to Defaults", func() {
		a.cfg.PreviewScale = 1.0
		a.cfg.SizeVariationMin = 0.7
		a.cfg.SizeVariationMax = 1.3
		a.cfg.ClusteringEnabled = true
		a.previewScaleSlider.SetValue(1.0)
		a.sizeMinSlider.SetValue(0.7)
		a.sizeMaxSlider.SetValue(1.3)
		a.clusterCheck.SetChecked(true)
		a.overlay.RecalculateSavedSizes()
		a.overlay.RecalculatePreviewSizes()
		_ = config.Save(a.cfg)
	})

	content := container.NewVBox(
		boldLabel("Preview"),
		widget.NewLabel("Test images independently from redeems. Settings apply to both preview and on-screen images."),
		widget.NewSeparator(),
		a.previewModeBtn,
		widget.NewSeparator(),
		a.sizeMinLbl,
		a.sizeMinSlider,
		a.sizeMaxLbl,
		a.sizeMaxSlider,
		widget.NewSeparator(),
		a.clusterCheck,
		newAlgorithmNote,
		widget.NewSeparator(),
		a.previewScaleLbl,
		a.previewScaleSlider,
		a.previewCountLbl,
		a.previewCountSlider,
		widget.NewSeparator(),
		container.NewGridWithColumns(2, clearPreviewBtn, resetDefaultsBtn),
		widget.NewSeparator(),
		boldLabel("Overlay"),
		overlayURLRow,
		overlayNote,
	)

	return container.NewVScroll(content)
}

func (a *App) onPreviewCountChanged(count int) {
	fyne.Do(func() {
		a.previewCountLbl.SetText(fmt.Sprintf("Preview images: %d", count))
		a.previewCountSlider.Value = float64(count)
		a.previewCountSlider.Refresh()
	})
}
