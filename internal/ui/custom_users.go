package ui

import (
	"fmt"
	_ "image/gif"
	"os"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"gunter-overlay/internal/overlay"
)

func (a *App) buildCustomUsersTab() fyne.CanvasObject {
	a.customUsernameEntry = widget.NewEntry()
	a.customUsernameEntry.SetPlaceHolder("Twitch username (case-insensitive)")

	a.customImageEntry = widget.NewEntry()
	a.customImageEntry.SetPlaceHolder("Path to image or GIF")

	browseBtn := widget.NewButton("Browse...", func() {
		dialog.ShowFileOpen(func(reader fyne.URIReadCloser, err error) {
			if err != nil || reader == nil {
				return
			}
			defer reader.Close()
			a.customImageEntry.SetText(reader.URI().Path())
		}, a.mainWindow)
	})

	a.customEnabledCheck = widget.NewCheck("Enabled", nil)
	a.customEnabledCheck.SetChecked(true)

	addBtn := widget.NewButton("Add User", func() {
		a.addCustomUser()
	})

	a.customUserStatusLbl = widget.NewLabel("")
	a.customUserStatusLbl.Wrapping = fyne.TextWrapWord

	a.customUserList = container.NewVBox()
	a.refreshCustomUsersList()

	scroll := container.NewVScroll(a.customUserList)
	scroll.SetMinSize(fyne.NewSize(700, 250))

	form := container.NewVBox(
		widget.NewSeparator(),
		widget.NewLabelWithStyle("Add Custom User", fyne.TextAlignLeading, fyne.TextStyle{Bold: true}),
		widget.NewLabel("Username"),
		a.customUsernameEntry,
		widget.NewLabel("Image / GIF File"),
		container.NewBorder(nil, nil, nil, browseBtn, a.customImageEntry),
		a.customEnabledCheck,
		addBtn,
		a.customUserStatusLbl,
	)

	header := widget.NewLabel("Override the overlay image for specific Twitch users. Turning an entry on or off immediately updates images already on screen.")
	header.Wrapping = fyne.TextWrapWord

	content := container.NewBorder(
		container.NewVBox(header, widget.NewSeparator()),
		form,
		nil,
		nil,
		scroll,
	)
	return content
}

func (a *App) addCustomUser() {
	username := strings.TrimSpace(a.customUsernameEntry.Text)
	imageFile := strings.TrimSpace(a.customImageEntry.Text)

	if username == "" {
		a.customUserStatusLbl.SetText("Error: username is required.")
		return
	}
	if imageFile == "" {
		a.customUserStatusLbl.SetText("Error: image/GIF path is required.")
		return
	}
	info, err := os.Stat(imageFile)
	if err != nil || info.IsDir() {
		a.customUserStatusLbl.SetText("Error: image file not found: " + imageFile)
		return
	}

	err = a.overlay.AddCustomUser(overlay.CustomUser{
		Username:  username,
		ImageFile: imageFile,
		Enabled:   a.customEnabledCheck.Checked,
	})
	if err != nil {
		a.customUserStatusLbl.SetText("Error: " + err.Error())
		return
	}

	a.customUsernameEntry.SetText("")
	a.customImageEntry.SetText("")
	a.customEnabledCheck.SetChecked(true)
	a.refreshCustomUsersList()
	a.customUserStatusLbl.SetText(fmt.Sprintf("Added custom image for %s.", username))
}

func (a *App) refreshCustomUsersList() {
	if a.customUserList == nil {
		return
	}
	a.customUserList.RemoveAll()

	users := a.overlay.CustomUsers()
	if len(users) == 0 {
		empty := widget.NewLabel("No custom users configured yet. Add one below.")
		a.customUserList.Add(empty)
		a.customUserList.Refresh()
		return
	}

	for _, item := range users {
		user := item

		usernameLbl := widget.NewLabelWithStyle(user.Username, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
		imageLbl := widget.NewLabel(user.ImageFile)
		imageLbl.Wrapping = fyne.TextWrapWord

		enabledCheck := widget.NewCheck("Enabled", nil)
		enabledCheck.SetChecked(user.Enabled)
		enabledCheck.OnChanged = func(enabled bool) {
			if err := a.overlay.SetCustomUserEnabled(user.Username, enabled); err != nil {
				a.customUserStatusLbl.SetText("Error: " + err.Error())
				return
			}
			state := "disabled"
			if enabled {
				state = "enabled"
			}
			a.customUserStatusLbl.SetText(fmt.Sprintf("Custom image for %s %s.", user.Username, state))
		}

		removeBtn := widget.NewButton("Remove", func() {
			if err := a.overlay.RemoveCustomUser(user.Username); err != nil {
				a.customUserStatusLbl.SetText("Error: " + err.Error())
				return
			}
			a.refreshCustomUsersList()
			a.customUserStatusLbl.SetText(fmt.Sprintf("Removed custom image for %s.", user.Username))
		})

		preview := newCustomUserPreview(user.ImageFile)
		row := container.NewBorder(
			nil,
			nil,
			container.NewGridWrap(fyne.NewSize(64, 64), preview),
			container.NewHBox(enabledCheck, removeBtn),
			container.NewVBox(usernameLbl, imageLbl),
		)
		a.customUserList.Add(row)
		a.customUserList.Add(widget.NewSeparator())
	}

	a.customUserList.Refresh()
}

func newCustomUserPreview(path string) fyne.CanvasObject {
	if info, err := os.Stat(path); err != nil || info.IsDir() {
		placeholder := widget.NewLabel("No preview")
		placeholder.Alignment = fyne.TextAlignCenter
		return container.NewCenter(placeholder)
	}

	img := canvas.NewImageFromFile(path)
	img.FillMode = canvas.ImageFillContain
	img.ScaleMode = canvas.ImageScaleSmooth
	return img
}
