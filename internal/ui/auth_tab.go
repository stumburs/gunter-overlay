package ui

import (
	"context"
	"fmt"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"gunter-overlay/internal/auth"
)

func (a *App) buildAuthTab() fyne.CanvasObject {
	a.authStatusLbl = widget.NewLabel("Not authenticated")
	a.authStatusLbl.Wrapping = fyne.TextWrapWord

	a.authCodeLbl = widget.NewLabel("")
	a.authCodeLbl.Hide()

	a.authCodeEntry = widget.NewEntry()
	a.authCodeEntry.Disable()
	a.authCodeEntry.SetPlaceHolder("Code appears here...")
	a.authCodeEntry.Hide()

	a.copyCodeBtn = widget.NewButton("Copy Code", func() {
		a.mainWindow.Clipboard().SetContent(a.authCodeEntry.Text)
	})
	a.copyCodeBtn.Hide()

	a.authBtn = widget.NewButton("Authenticate with Twitch", func() {
		a.startAuth()
	})

	a.signOutBtn = widget.NewButton("Sign Out", func() {
		a.auth.SignOut()
		a.authBtn.Enable()
	})
	a.signOutBtn.Disable()

	a.esSubStatusLbl = widget.NewLabel("EventSub: Not connected")
	a.authCircle = widget.NewIcon(statusIcons[a.authLevel])
	a.eventsubCircle = widget.NewIcon(statusIcons[statusRed])

	authCodeBox := container.NewVBox(a.authCodeLbl, a.authCodeEntry, a.copyCodeBtn)

	twitchTitle := widget.NewLabelWithStyle("Twitch", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
	eventsubTitle := widget.NewLabelWithStyle("EventSub", fyne.TextAlignLeading, fyne.TextStyle{Bold: true})

	content := container.NewVBox(
		container.NewHBox(a.authCircle, twitchTitle),
		a.authStatusLbl,
		authCodeBox,
		container.NewGridWithColumns(2, a.authBtn, a.signOutBtn),
		widget.NewSeparator(),
		container.NewHBox(a.eventsubCircle, eventsubTitle),
		a.esSubStatusLbl,
	)

	return container.NewVScroll(content)
}

func (a *App) startAuth() {
	a.authBtn.Disable()
	a.authStatusLbl.SetText("Authenticating...")

	go func() {
		err := a.auth.RunDeviceAuthFlow(a.ctx)
		if err != nil {
			a.appendLog(fmt.Sprintf("Auth error: %v", err))
		} else {
			a.appendLog("Authentication successful!")
		}
	}()
}

func (a *App) maybeStartEventSub() {
	if strings.TrimSpace(a.cfg.ClientID) == "" ||
		strings.TrimSpace(a.cfg.TargetChannel) == "" ||
		strings.TrimSpace(a.cfg.RedeemName) == "" {
		return
	}
	if strings.TrimSpace(a.cfg.AccessToken) == "" && strings.TrimSpace(a.cfg.RefreshToken) == "" {
		return
	}

	a.eventsubMu.Lock()
	if a.eventsubRunning {
		a.eventsubMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	done := make(chan struct{})
	a.eventsubRunning = true
	a.eventsubCancel = cancel
	a.eventsubDone = done
	a.eventsubMu.Unlock()

	a.appendLog("EventSub: auto-connecting...")
	go func() {
		defer func() {
			close(done)
			a.eventsubMu.Lock()
			if a.eventsubDone == done {
				a.eventsubRunning = false
				a.eventsubCancel = nil
				a.eventsubDone = nil
			}
			a.eventsubMu.Unlock()
		}()
		a.eventsub.Run(ctx)
	}()
}

func (a *App) stopEventSub() {
	a.eventsubMu.Lock()
	cancel := a.eventsubCancel
	a.eventsubRunning = false
	a.eventsubCancel = nil
	a.eventsubDone = nil
	a.eventsubMu.Unlock()

	if cancel != nil {
		cancel()
	}
}

func (a *App) onAuthStatusChange(status auth.Status, msg string) {
	fyne.Do(func() {
		switch status {
		case auth.StatusIdle:
			a.authStatusLbl.SetText(msg)
			a.authBtn.Enable()
			a.signOutBtn.Disable()
			a.authCodeLbl.Hide()
			a.authCodeEntry.Hide()
			a.copyCodeBtn.Hide()
			a.authLevel = statusRed
			a.stopEventSub()
			a.esSubStatusLbl.SetText("EventSub: Not connected")
			a.eventsubLevel = statusRed
		case auth.StatusAuthenticating:
			a.authStatusLbl.SetText(msg)
			a.authBtn.Disable()
			a.authLevel = statusYellow
		case auth.StatusAuthenticated:
			a.authStatusLbl.SetText(msg)
			a.authBtn.Disable()
			a.signOutBtn.Enable()
			a.authCodeLbl.Hide()
			a.authCodeEntry.Hide()
			a.copyCodeBtn.Hide()
			a.authLevel = statusGreen
			a.maybeStartEventSub()
		case auth.StatusError:
			a.authStatusLbl.SetText("Error: " + msg)
			a.authBtn.Enable()
			a.authCodeLbl.Hide()
			a.authCodeEntry.Hide()
			a.copyCodeBtn.Hide()
			a.authLevel = statusRed
		}
		a.updateStatusIndicator()
	})
}

func (a *App) onUserCode(uri, code string) {
	fyne.Do(func() {
		a.authCodeLbl.SetText(fmt.Sprintf("Go to %s and enter code:", uri))
		a.authCodeLbl.Show()
		a.authCodeEntry.SetText(code)
		a.authCodeEntry.Show()
		a.copyCodeBtn.Show()
	})

	// Auto-open browser
	go func() {
		if err := openBrowser(uri); err != nil {
			a.appendLog(fmt.Sprintf("Failed to open browser: %v", err))
		}
	}()
}

func (a *App) onRedeem(userName, rewardTitle string) {
	a.overlay.BroadcastRedeem(userName)
}

func (a *App) onEventSubStatus(status string) {
	fyne.Do(func() {
		a.esSubStatusLbl.SetText(status)
		a.eventsubLevel = eventsubLevelForStatus(status)
		a.updateStatusIndicator()
	})
}
