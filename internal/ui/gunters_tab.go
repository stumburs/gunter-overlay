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

	a.overlayURLEntry = widget.NewEntry()
	a.overlayURLEntry.Disable()
	a.overlayURLEntry.SetPlaceHolder("Overlay URL...")

	copyURLBtn := widget.NewButton("Copy URL", func() {
		a.mainWindow.Clipboard().SetContent(a.overlayURLEntry.Text)
	})
	overlayURLRow := container.NewBorder(nil, nil, nil, copyURLBtn, a.overlayURLEntry)

	overlayNote := widget.NewLabel("The overlay server starts automatically with the app, and EventSub connects automatically after authentication. In OBS use this URL as a Browser Source (not Local file). If OBS was already open before the app started, refresh the source once; after that it reconnects automatically.")
	overlayNote.Wrapping = fyne.TextWrapWord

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

	overlayTitle := widget.NewLabelWithStyle("Overlay", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})

	content := container.NewVBox(
		boldLabel("Gunters"),
		widget.NewSeparator(),
		a.imageCountLbl,
		container.NewGridWithColumns(3, addBtn, removeBtn, clearImagesBtn),
		a.guntersStatusLbl,
		widget.NewSeparator(),
		overlayTitle,
		overlayURLRow,
		overlayNote,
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
