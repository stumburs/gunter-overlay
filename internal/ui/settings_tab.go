package ui

import (
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"gunter-overlay/internal/config"
)

func (a *App) buildSettingsTab() fyne.CanvasObject {
	a.clientIDEntry = widget.NewPasswordEntry()
	a.clientIDEntry.SetPlaceHolder("Enter your Twitch Client ID")

	noteLabel := widget.NewRichTextFromMarkdown(
		"**Where to get a Client ID:**\n\n" +
			"1. Go to [dev.twitch.tv/console](https://dev.twitch.tv/console)\n" +
			"2. Click **Applications**, **Register Your Application**\n" +
			"3. Set **Type** to *Public*\n" +
			"4. Set **OAuth Redirect URL** to `http://localhost` (**without a trailing `/` at the end**)\n" +
			"5. Copy the **Client ID** and paste it above",
	)
	noteLabel.Wrapping = fyne.TextWrapWord

	a.channelEntry = widget.NewEntry()
	a.channelEntry.SetPlaceHolder("e.g. sir_lysergium")

	a.redeemNameEntry = widget.NewEntry()
	a.redeemNameEntry.SetPlaceHolder("e.g. G++nter")

	a.imageFileEntry = widget.NewEntry()
	a.imageFileEntry.SetPlaceHolder("Path to image or GIF")

	browseBtn := widget.NewButton("Browse...", func() {
		dialog.ShowFileOpen(func(reader fyne.URIReadCloser, err error) {
			if err != nil || reader == nil {
				return
			}
			defer reader.Close()
			a.imageFileEntry.SetText(reader.URI().Path())
		}, a.mainWindow)
	})

	a.portEntry = widget.NewEntry()
	a.portEntry.SetText("8080")

	a.overlayWEntry = widget.NewEntry()
	a.overlayWEntry.SetText("1920")

	a.overlayHEntry = widget.NewEntry()
	a.overlayHEntry.SetText("1080")

	a.settingsSavedLbl = widget.NewLabel("")

	saveBtn := widget.NewButton("Save Settings", func() {
		if err := a.saveSettings(); err != nil {
			a.settingsSavedLbl.SetText("Error: " + err.Error())
			return
		}
		a.settingsSavedLbl.SetText("Settings saved!")
		go a.overlay.Start()
		a.maybeStartEventSub()
	})

	imageRow := container.NewBorder(nil, nil, nil, browseBtn, a.imageFileEntry)

	form := container.NewVBox(
		boldLabel("Client ID"),
		a.clientIDEntry,
		noteLabel,
		widget.NewSeparator(),
		boldLabel("Target Channel"),
		a.channelEntry,
		boldLabel("Redeem Name"),
		a.redeemNameEntry,
		boldLabel("Image / GIF File"),
		imageRow,
		widget.NewSeparator(),
		boldLabel("Port"),
		a.portEntry,
		container.NewGridWithColumns(2,
			container.NewVBox(boldLabel("Overlay Width"), a.overlayWEntry),
			container.NewVBox(boldLabel("Overlay Height"), a.overlayHEntry),
		),
		widget.NewSeparator(),
		a.settingsSavedLbl,
		saveBtn,
	)

	return container.NewVScroll(form)
}

func (a *App) loadSettingsFields() {
	a.clientIDEntry.SetText(a.cfg.ClientID)
	a.channelEntry.SetText(a.cfg.TargetChannel)
	a.redeemNameEntry.SetText(a.cfg.RedeemName)
	a.imageFileEntry.SetText(a.cfg.ImageFile)

	if a.cfg.Port > 0 {
		a.portEntry.SetText(fmt.Sprintf("%d", a.cfg.Port))
	}
	if a.cfg.OverlayWidth > 0 {
		a.overlayWEntry.SetText(fmt.Sprintf("%d", a.cfg.OverlayWidth))
	}
	if a.cfg.OverlayHeight > 0 {
		a.overlayHEntry.SetText(fmt.Sprintf("%d", a.cfg.OverlayHeight))
	}

	if a.cfg.AccessToken != "" {
		a.authStatusLbl.SetText("Authenticated (token saved)")
		a.signOutBtn.Enable()
		a.authBtn.Disable()
		a.authLevel = statusGreen
	} else {
		a.authLevel = statusRed
	}

	if a.cfg.Port > 0 {
		a.overlayURLEntry.SetText(fmt.Sprintf("http://localhost:%d/", a.cfg.Port))
	}

	if a.cfg.PreviewScale > 0 {
		a.previewScaleSlider.Value = a.cfg.PreviewScale
		a.previewScaleLbl.SetText(fmt.Sprintf("Scale: %.2fx", a.cfg.PreviewScale))
	}
	a.previewCountSlider.Value = float64(a.cfg.PreviewCount)
	a.previewCountLbl.SetText(fmt.Sprintf("Preview images: %d", a.cfg.PreviewCount))

	if a.cfg.SizeVariationMin > 0 {
		a.sizeMinSlider.Value = a.cfg.SizeVariationMin
		a.sizeMinLbl.SetText(fmt.Sprintf("Size min: %.2fx", a.cfg.SizeVariationMin))
	}
	if a.cfg.SizeVariationMax > 0 {
		a.sizeMaxSlider.Value = a.cfg.SizeVariationMax
		a.sizeMaxLbl.SetText(fmt.Sprintf("Size max: %.2fx", a.cfg.SizeVariationMax))
	}

	a.clusterCheck.SetChecked(a.cfg.ClusteringEnabled)

	a.updateStatusIndicator()
}

func (a *App) saveSettings() error {
	oldImageFile := a.cfg.ImageFile
	a.cfg.ClientID = strings.TrimSpace(a.clientIDEntry.Text)
	a.cfg.TargetChannel = strings.TrimSpace(a.channelEntry.Text)
	a.cfg.RedeemName = strings.TrimSpace(a.redeemNameEntry.Text)
	a.cfg.ImageFile = strings.TrimSpace(a.imageFileEntry.Text)

	fmt.Sscanf(strings.TrimSpace(a.portEntry.Text), "%d", &a.cfg.Port)
	fmt.Sscanf(strings.TrimSpace(a.overlayWEntry.Text), "%d", &a.cfg.OverlayWidth)
	fmt.Sscanf(strings.TrimSpace(a.overlayHEntry.Text), "%d", &a.cfg.OverlayHeight)

	if a.cfg.Port == 0 {
		a.cfg.Port = 8080
	}
	if a.cfg.OverlayWidth == 0 {
		a.cfg.OverlayWidth = 1920
	}
	if a.cfg.OverlayHeight == 0 {
		a.cfg.OverlayHeight = 1080
	}

	a.overlayURLEntry.SetText(fmt.Sprintf("http://localhost:%d/", a.cfg.Port))

	if err := config.Save(a.cfg); err != nil {
		return err
	}
	if oldImageFile != a.cfg.ImageFile {
		a.overlay.BroadcastImageChanged()
	}
	return nil
}
