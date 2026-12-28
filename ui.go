package main

import (
	"context"
	_ "embed"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"

	"fyne.io/fyne/v2/widget"
)

//go:embed icon.png
var iconData []byte

var iconResource = fyne.NewStaticResource("icon.png", iconData)

type App struct {
	fyneApp    fyne.App
	mainWindow fyne.Window

	cfg      Config
	auth     *AuthManager
	eventsub *EventSubManager
	overlay  *OverlayServer

	// Settings widgets
	clientIDEntry    *widget.Entry
	channelEntry     *widget.Entry
	redeemNameEntry  *widget.Entry
	imageFileEntry   *widget.Entry
	portEntry        *widget.Entry
	overlayWEntry    *widget.Entry
	overlayHEntry    *widget.Entry
	settingsSavedLbl *widget.Label

	// Auth widgets
	authStatusLbl   *widget.Label
	authCodeLbl     *widget.Label
	authCodeEntry   *widget.Entry
	overlayURLEntry *widget.Entry
	esSubStatusLbl  *widget.Label
	imageCountLbl   *widget.Label
	authBtn         *widget.Button
	signOutBtn      *widget.Button
	copyCodeBtn     *widget.Button

	// Log widgets
	logList     *widget.List
	logMessages []string
	logMu       sync.Mutex

	// Preview widgets
	previewScaleSlider *widget.Slider
	previewCountSlider *widget.Slider
	previewScaleLbl    *widget.Label
	previewCountLbl    *widget.Label
	previewModeBtn     *widget.Button
	previewModeActive  bool
	sizeMinSlider      *widget.Slider
	sizeMaxSlider      *widget.Slider
	sizeMinLbl         *widget.Label
	sizeMaxLbl         *widget.Label

	ctx    context.Context
	cancel context.CancelFunc
}

func NewApp() *App {
	return &App{}
}

func (a *App) Run() {
	a.ctx, a.cancel = context.WithCancel(context.Background())

	a.cfg = loadConfig()
	a.auth = NewAuthManager(&a.cfg)
	a.eventsub = NewEventSubManager(&a.cfg, a.auth)
	a.overlay = NewOverlayServer(&a.cfg)

	a.fyneApp = app.NewWithID("com.github.stumburs.gunter-overlay")
	a.fyneApp.SetIcon(iconResource)
	a.mainWindow = a.fyneApp.NewWindow("Gunter Overlay")
	a.mainWindow.Resize(fyne.NewSize(800, 800))
	a.mainWindow.SetIcon(iconResource)

	a.auth.SetCallbacks(a.onAuthStatusChange, a.onUserCode)
	a.eventsub.SetCallbacks(a.appendLog, a.onRedeem, a.onEventSubStatus)
	a.overlay.SetOnLog(a.appendLog)
	a.overlay.SetOnCountChanged(a.onImageCountChanged)
	a.overlay.SetOnPreviewCountChanged(a.onPreviewCountChanged)

	tabs := container.NewAppTabs(
		container.NewTabItem("Settings", a.buildSettingsTab()),
		container.NewTabItem("Auth & Status", a.buildAuthTab()),
		container.NewTabItem("Preview", a.buildPreviewTab()),
		container.NewTabItem("Log", a.buildLogTab()),
	)
	tabs.SetTabLocation(container.TabLocationTop)

	a.mainWindow.SetContent(tabs)
	a.mainWindow.SetOnClosed(func() {
		a.cancel()
		a.eventsub.CleanupSubscription()
	})

	// Load saved values into fields
	a.loadSettingsFields()

	a.mainWindow.ShowAndRun()
}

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
	a.redeemNameEntry.SetPlaceHolder("e.g. Günter")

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
		} else {
			a.settingsSavedLbl.SetText("Settings saved!")
		}
	})

	imageRow := container.NewBorder(nil, nil, nil, browseBtn, a.imageFileEntry)

	form := container.NewVBox(
		widget.NewLabel("Client ID"),
		a.clientIDEntry,
		noteLabel,
		widget.NewSeparator(),
		widget.NewLabel("Target Channel"),
		a.channelEntry,
		widget.NewLabel("Redeem Name"),
		a.redeemNameEntry,
		widget.NewLabel("Image / GIF File"),
		imageRow,
		widget.NewSeparator(),
		widget.NewLabel("Port"),
		a.portEntry,
		container.NewGridWithColumns(2,
			container.NewVBox(widget.NewLabel("Overlay Width"), a.overlayWEntry),
			container.NewVBox(widget.NewLabel("Overlay Height"), a.overlayHEntry),
		),
		widget.NewSeparator(),
		container.NewBorder(nil, nil, nil, a.settingsSavedLbl, saveBtn),
	)

	return container.NewVScroll(form)
}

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

	a.overlayURLEntry = widget.NewEntry()
	a.overlayURLEntry.Disable()
	a.overlayURLEntry.SetPlaceHolder("Start the overlay server first...")

	copyURLBtn := widget.NewButton("Copy URL", func() {
		a.mainWindow.Clipboard().SetContent(a.overlayURLEntry.Text)
	})

	startServerBtn := widget.NewButton("Start Overlay Server", func() {
		a.startOverlayServer()
	})

	clearImagesBtn := widget.NewButton("Clear Images", func() {
		dialog.ShowConfirm("Clear Images", "Are you sure you want to clear all images on screen?", func(ok bool) {
			if ok {
				a.overlay.BroadcastClear()
				a.overlay.ClearSavedImages()
			}
		}, a.mainWindow)
	})

	a.esSubStatusLbl = widget.NewLabel("EventSub: Not connected")
	a.imageCountLbl = widget.NewLabel(fmt.Sprintf("Images on screen: %d", a.overlay.SavedImageCount()))

	authCodeBox := container.NewVBox(a.authCodeLbl, a.authCodeEntry, a.copyCodeBtn)

	overlayURLRow := container.NewBorder(nil, nil, nil, copyURLBtn, a.overlayURLEntry)

	content := container.NewVBox(
		widget.NewLabel("Authentication"),
		a.authStatusLbl,
		authCodeBox,
		container.NewGridWithColumns(2, a.authBtn, a.signOutBtn),
		widget.NewSeparator(),
		widget.NewLabel("Overlay"),
		overlayURLRow,
		container.NewGridWithColumns(2, startServerBtn, clearImagesBtn),
		widget.NewLabel("Remember to refresh the browser source in OBS after starting the server."),
		widget.NewSeparator(),
		a.esSubStatusLbl,
		a.imageCountLbl,
	)

	return container.NewVScroll(content)
}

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
		_ = saveConfig(a.cfg)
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
		_ = saveConfig(a.cfg)
	}

	a.previewScaleLbl = widget.NewLabel("Scale: 1.00x")
	a.previewScaleSlider = widget.NewSlider(0.25, 3.0)
	a.previewScaleSlider.Value = 1.0
	a.previewScaleSlider.Step = 0.05
	a.previewScaleSlider.OnChanged = func(v float64) {
		a.previewScaleLbl.SetText(fmt.Sprintf("Scale: %.2fx", v))
		a.cfg.PreviewScale = v
		a.overlay.RecalculateSavedSizes()
		a.overlay.RecalculatePreviewSizes()
		_ = saveConfig(a.cfg)
	}

	a.previewCountLbl = widget.NewLabel("Preview images: 0")
	a.previewCountSlider = widget.NewSlider(0, 200)
	a.previewCountSlider.Value = 0
	a.previewCountSlider.Step = 1
	a.previewCountSlider.OnChanged = func(v float64) {
		count := int(v)
		a.previewCountLbl.SetText(fmt.Sprintf("Preview images: %d", count))
		a.cfg.PreviewCount = count
		a.overlay.SetPreviewCount(count, a.previewScaleSlider.Value)
		_ = saveConfig(a.cfg)
	}

	clearPreviewBtn := widget.NewButton("Clear Preview", func() {
		a.previewCountSlider.SetValue(0)
	})

	resetDefaultsBtn := widget.NewButton("Reset to Defaults", func() {
		a.cfg.PreviewScale = 1.0
		a.cfg.SizeVariationMin = 0.7
		a.cfg.SizeVariationMax = 1.3
		a.previewScaleSlider.SetValue(1.0)
		a.sizeMinSlider.SetValue(0.7)
		a.sizeMaxSlider.SetValue(1.3)
		a.overlay.RecalculateSavedSizes()
		a.overlay.RecalculatePreviewSizes()
		_ = saveConfig(a.cfg)
	})

	content := container.NewVBox(
		widget.NewLabel("Preview"),
		widget.NewLabel("Test images independently from redeems. Settings apply to both preview and on-screen images."),
		widget.NewSeparator(),
		a.previewModeBtn,
		widget.NewSeparator(),
		a.sizeMinLbl,
		a.sizeMinSlider,
		a.sizeMaxLbl,
		a.sizeMaxSlider,
		widget.NewSeparator(),
		a.previewScaleLbl,
		a.previewScaleSlider,
		a.previewCountLbl,
		a.previewCountSlider,
		widget.NewSeparator(),
		container.NewGridWithColumns(2, clearPreviewBtn, resetDefaultsBtn),
	)

	return container.NewVScroll(content)
}

func (a *App) buildLogTab() fyne.CanvasObject {
	a.logMessages = []string{}

	a.logList = widget.NewList(
		func() int {
			a.logMu.Lock()
			defer a.logMu.Unlock()
			return len(a.logMessages)
		},
		func() fyne.CanvasObject {
			return widget.NewLabel("")
		},
		func(id widget.ListItemID, obj fyne.CanvasObject) {
			a.logMu.Lock()
			defer a.logMu.Unlock()
			if id < len(a.logMessages) {
				obj.(*widget.Label).SetText(a.logMessages[id])
			}
		},
	)

	clearBtn := widget.NewButton("Clear Log", func() {
		a.logMu.Lock()
		a.logMessages = nil
		a.logMu.Unlock()
		a.logList.Refresh()
	})

	return container.NewBorder(nil, nil, nil, clearBtn, a.logList)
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
}

func (a *App) saveSettings() error {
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

	return saveConfig(a.cfg)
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

func (a *App) startOverlayServer() {
	if err := a.saveSettings(); err != nil {
		a.appendLog(fmt.Sprintf("Failed to save settings: %v", err))
		return
	}

	fyne.Do(func() {
		a.overlayURLEntry.SetText(fmt.Sprintf("http://localhost:%d/", a.cfg.Port))
	})
	a.appendLog("Starting overlay server...")

	go a.overlay.Start()

	// Start EventSub after a short delay
	go func() {
		time.Sleep(1 * time.Second)
		a.eventsub.Run(a.ctx)
	}()
}

func (a *App) onAuthStatusChange(status AuthStatus, msg string) {
	fyne.Do(func() {
		switch status {
		case AuthStatusIdle:
			a.authStatusLbl.SetText(msg)
			a.authBtn.Enable()
			a.signOutBtn.Disable()
			a.authCodeLbl.Hide()
			a.authCodeEntry.Hide()
			a.copyCodeBtn.Hide()
		case AuthStatusAuthenticating:
			a.authStatusLbl.SetText(msg)
			a.authBtn.Disable()
		case AuthStatusAuthenticated:
			a.authStatusLbl.SetText(msg)
			a.authBtn.Disable()
			a.signOutBtn.Enable()
			a.authCodeLbl.Hide()
			a.authCodeEntry.Hide()
			a.copyCodeBtn.Hide()
		case AuthStatusError:
			a.authStatusLbl.SetText("Error: " + msg)
			a.authBtn.Enable()
			a.authCodeLbl.Hide()
			a.authCodeEntry.Hide()
			a.copyCodeBtn.Hide()
		}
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
	})
}

func (a *App) onImageCountChanged(count int) {
	fyne.Do(func() {
		a.imageCountLbl.SetText(fmt.Sprintf("Images on screen: %d", count))
	})
}

func (a *App) onPreviewCountChanged(count int) {
	fyne.Do(func() {
		a.previewCountLbl.SetText(fmt.Sprintf("Preview images: %d", count))
		a.previewCountSlider.Value = float64(count)
		a.previewCountSlider.Refresh()
	})
}

func (a *App) appendLog(msg string) {
	a.logMu.Lock()
	timestamp := time.Now().Format("15:04:05")
	a.logMessages = append(a.logMessages, fmt.Sprintf("[%s] %s", timestamp, msg))

	// Keep only last 500 messages
	if len(a.logMessages) > 500 {
		a.logMessages = a.logMessages[len(a.logMessages)-500:]
	}
	a.logMu.Unlock()

	fyne.Do(func() {
		a.logList.Refresh()
		a.logList.ScrollToBottom()
	})
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}
