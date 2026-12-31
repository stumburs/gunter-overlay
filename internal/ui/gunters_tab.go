package ui

import (
	"fmt"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

func (a *App) buildGuntersTab() fyne.CanvasObject {
	a.imageCountLbl = widget.NewLabel(fmt.Sprintf("Images on screen: %d", a.overlay.SavedImageCount()))
	a.guntersStatusLbl = widget.NewLabel("")

	addBtn := widget.NewButton("Add Gunter", func() {
		a.overlay.AddManualImage()
		a.guntersStatusLbl.SetText("Added a new image.")
	})

	removeBtn := widget.NewButton("Remove Latest Gunter", func() {
		if a.overlay.RemoveLatestSavedImage() {
			a.guntersStatusLbl.SetText("Removed the latest image.")
		} else {
			a.guntersStatusLbl.SetText("No images to remove.")
		}
	})

	clearImagesBtn := widget.NewButton("Clear Images", func() {
		dialog.ShowConfirm("Clear Images", "Are you sure you want to clear all images on screen?", func(ok bool) {
			if ok {
				a.overlay.BroadcastClear()
				a.overlay.ClearSavedImages()
				a.guntersStatusLbl.SetText("Cleared all images.")
			}
		}, a.mainWindow)
	})

	content := container.NewVBox(
		boldLabel("Gunters"),
		widget.NewSeparator(),
		a.imageCountLbl,
		container.NewGridWithColumns(3, addBtn, removeBtn, clearImagesBtn),
		a.guntersStatusLbl,
	)

	return container.NewVScroll(content)
}

func (a *App) onImageCountChanged(count int) {
	fyne.Do(func() {
		if a.imageCountLbl != nil {
			a.imageCountLbl.SetText(fmt.Sprintf("Images on screen: %d", count))
		}
	})
}
