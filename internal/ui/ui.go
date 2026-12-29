package main

import (
	"context"
	_ "embed"
	"fmt"
	"os"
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
	authCircle      *widget.Icon
	eventsubCircle  *widget.Icon
	authStatusLbl   *widget.Label
	authCodeLbl     *widget.Label
	authCodeEntry   *widget.Entry
	overlayURLEntry *widget.Entry
	esSubStatusLbl  *widget.Label
	authBtn         *widget.Button
	signOutBtn      *widget.Button
	copyCodeBtn     *widget.Button

	// Gunters widgets
	imageCountLbl    *widget.Label
	guntersStatusLbl *widget.Label

	// Custom Users widgets
	customUserList      *fyne.Container
	customUsernameEntry *widget.Entry
	customImageEntry    *widget.Entry
	customEnabledCheck  *widget.Check
	customUserStatusLbl *widget.Label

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

	// Update widgets
	updateStatusLbl   *widget.Label
	updateCurrentLbl  *widget.Label
	updateLatestLbl   *widget.Label
	updateBtn         *widget.Button
	updateCheckBtn    *widget.Button
	updateInfo        *UpdateInfo
	updateChecking    bool
	updateDownloading bool

	mainTabs       *container.AppTabs
	statusTabItem  *container.TabItem
	updatesTabItem *container.TabItem
	authLevel      statusLevel
	eventsubLevel  statusLevel

	eventsubMu      sync.Mutex
	eventsubCancel  context.CancelFunc
	eventsubDone    chan struct{}
	eventsubRunning bool
	ctx             context.Context
	cancel          context.CancelFunc
}

func NewApp() *App {
	return &App{}
}

func boldLabel(text string) *widget.Label {
	return widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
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

	updatesTab := container.NewTabItem("Check for Updates", a.buildUpdateTab())
	a.updatesTabItem = updatesTab
	statusTab := container.NewTabItem("Auth & Status", a.buildAuthTab())
	a.statusTabItem = statusTab
	tabs := container.NewAppTabs(
		container.NewTabItem("Settings", a.buildSettingsTab()),
		statusTab,
		container.NewTabItem("Preview", a.buildPreviewTab()),
		container.NewTabItem("Gunters", a.buildGuntersTab()),
		container.NewTabItem("Custom Users", a.buildCustomUsersTab()),
		container.NewTabItem("Log", a.buildLogTab()),
		updatesTab,
	)
	a.mainTabs = tabs
	tabs.SetTabLocation(container.TabLocationTop)
	tabs.OnSelected = func(tab *container.TabItem) {
		if tab == updatesTab {
			a.checkForUpdates()
		}
	}

	a.mainWindow.SetContent(tabs)
	a.mainWindow.SetOnClosed(func() {
		a.cancel()
		a.eventsub.CleanupSubscription()
	})

	// Load saved values into fields
	a.loadSettingsFields()

	// Start the HTTP overlay server immediately so OBS Browser Sources can
	// connect as soon as the app opens, and previously loaded overlay pages
	// reconnect automatically after an app restart.
	go a.overlay.Start()

	// Auto-connect EventSub if the saved settings and auth are already usable.
	a.maybeStartEventSub()

	// Refresh the taskbar badge once the window has been created/shown.
	go func() {
		time.Sleep(800 * time.Millisecond)
		fyne.Do(func() {
			a.updateStatusIndicator()
		})
	}()

	// Check for updates in the background after startup.
	go func() {
		time.Sleep(1500 * time.Millisecond)
		fyne.Do(func() {
			a.checkForUpdates()
		})
	}()

	// If the app was just updated, show the new release's changelog once the
	// main window is visible.
	if pending := takePendingChangelog(version); pending != nil {
		go func() {
			time.Sleep(600 * time.Millisecond)
			fyne.Do(func() {
				a.showChangelogDialog(pending)
			})
		}()
	}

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
		a.previewScaleLbl,
		a.previewScaleSlider,
		a.previewCountLbl,
		a.previewCountSlider,
		widget.NewSeparator(),
		container.NewGridWithColumns(2, clearPreviewBtn, resetDefaultsBtn),
	)

	return container.NewVScroll(content)
}

func (a *App) buildUpdateTab() fyne.CanvasObject {
	a.updateStatusLbl = widget.NewLabel("Open this tab to check for updates.")
	a.updateStatusLbl.Wrapping = fyne.TextWrapWord

	a.updateCurrentLbl = widget.NewLabel("Current version: " + displayVersion(version))
	a.updateLatestLbl = widget.NewLabel("")
	a.updateLatestLbl.Wrapping = fyne.TextWrapWord

	a.updateBtn = widget.NewButton("Download & Install Update", func() {
		a.startUpdate()
	})
	a.updateBtn.Disable()

	a.updateCheckBtn = widget.NewButton("Check Again", func() {
		a.checkForUpdates()
	})

	content := container.NewVBox(
		widget.NewLabel("Check for Updates"),
		widget.NewLabel("Checks the latest GitHub release of github.com/"+githubOwner+"/"+githubRepo+"."),
		widget.NewSeparator(),
		a.updateStatusLbl,
		a.updateCurrentLbl,
		a.updateLatestLbl,
		widget.NewSeparator(),
		container.NewGridWithColumns(2, a.updateBtn, a.updateCheckBtn),
	)

	return container.NewVScroll(content)
}

func displayVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "" {
		return "unknown"
	}
	if strings.HasPrefix(v, "v") || strings.HasPrefix(v, "V") {
		return v
	}
	return "v" + v
}

func (a *App) setUpdateTabAvailable(available bool) {
	tab := a.updatesTabItem
	if tab == nil {
		return
	}

	text := "Check for Updates"
	var icon fyne.Resource
	if available {
		text = "Update Available!"
		icon = statusIcons[statusGreen]
	}
	if tab.Text == text && tab.Icon == icon {
		return
	}
	tab.Text = text
	tab.Icon = icon
	if a.mainTabs != nil {
		a.mainTabs.Refresh()
	}
}

func (a *App) checkForUpdates() {
	if a.updateChecking || a.updateDownloading {
		return
	}
	a.updateChecking = true
	a.updateInfo = nil
	a.updateStatusLbl.SetText("Checking GitHub Releases for the latest version...")
	a.updateCurrentLbl.SetText("Current version: " + displayVersion(version))
	a.updateLatestLbl.SetText("")
	a.updateBtn.SetText("Download & Install Update")
	a.updateBtn.Disable()
	if a.updateCheckBtn != nil {
		a.updateCheckBtn.Disable()
	}

	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		info, err := checkForUpdate(ctx, version)

		fyne.Do(func() {
			a.updateChecking = false
			if a.updateCheckBtn != nil {
				a.updateCheckBtn.Enable()
			}
			if err != nil {
				a.setUpdateTabAvailable(false)
				a.updateStatusLbl.SetText("Update check failed: " + err.Error())
				return
			}

			a.updateInfo = info
			a.updateCurrentLbl.SetText("Current version: " + displayVersion(info.CurrentVersion))
			a.updateLatestLbl.SetText("Latest version: " + displayVersion(info.LatestVersion))

			if !info.UpdateAvailable {
				a.setUpdateTabAvailable(false)
				a.updateStatusLbl.SetText("You are up to date.")
				return
			}
			a.setUpdateTabAvailable(true)
			if info.AssetURL == "" {
				a.updateStatusLbl.SetText("Update available, but the release does not include a downloadable Windows executable.")
				return
			}
			a.updateStatusLbl.SetText("Update available!")
			a.updateBtn.Enable()
		})
	}()
}

func (a *App) startUpdate() {
	if a.updateDownloading || a.updateInfo == nil || !a.updateInfo.UpdateAvailable || a.updateInfo.AssetURL == "" {
		return
	}
	info := *a.updateInfo
	a.updateDownloading = true
	a.updateBtn.Disable()
	if a.updateCheckBtn != nil {
		a.updateCheckBtn.Disable()
	}
	a.updateStatusLbl.SetText("Downloading " + displayVersion(info.LatestVersion) + "...")

	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()

		var lastProgress time.Time
		path, err := downloadUpdate(ctx, &info, func(downloaded, total int64) {
			if !lastProgress.IsZero() && time.Since(lastProgress) < 200*time.Millisecond {
				return
			}
			lastProgress = time.Now()
			msg := formatDownloadProgress(info.LatestVersion, downloaded, total)
			fyne.Do(func() {
				if a.updateDownloading {
					a.updateStatusLbl.SetText(msg)
				}
			})
		})

		fyne.Do(func() {
			a.updateDownloading = false
			if a.updateCheckBtn != nil {
				a.updateCheckBtn.Enable()
			}
			if err != nil {
				a.updateStatusLbl.SetText("Update failed: " + err.Error())
				a.updateBtn.Enable()
				return
			}

			a.updateStatusLbl.SetText("Version " + displayVersion(info.LatestVersion) + " downloaded and verified.")
			dialog.ShowConfirm(
				"Update Ready",
				fmt.Sprintf("Version %s has been downloaded.\n\nRestart now to install the update and reopen Gunter Overlay?", displayVersion(info.LatestVersion)),
				func(restart bool) {
					if !restart {
						_ = os.Remove(path)
						a.updateStatusLbl.SetText("Update cancelled.")
						a.updateBtn.Enable()
						return
					}

					exePath, err := os.Executable()
					if err != nil {
						_ = os.Remove(path)
						a.updateStatusLbl.SetText("Update failed: " + err.Error())
						a.updateBtn.Enable()
						return
					}
					if err := savePendingChangelog(info.LatestVersion, info.NewReleases); err != nil {
						_ = os.Remove(path)
						a.updateStatusLbl.SetText("Update failed: " + err.Error())
						a.updateBtn.Enable()
						return
					}
					if err := launchUpdateHelper(path, exePath); err != nil {
						_ = os.Remove(path)
						_ = os.Remove(pendingChangelogPath())
						a.updateStatusLbl.SetText("Update failed: " + err.Error())
						a.updateBtn.Enable()
						dialog.ShowError(fmt.Errorf("failed to start updater: %w", err), a.mainWindow)
						return
					}

					a.updateStatusLbl.SetText("Installing update and restarting...")
					a.updateBtn.Disable()
					a.cancel()
					a.fyneApp.Quit()
				},
				a.mainWindow,
			)
		})
	}()
}

func formatDownloadProgress(version string, downloaded, total int64) string {
	const mb = 1024 * 1024
	if total > 0 {
		pct := float64(downloaded) / float64(total) * 100
		if pct > 100 {
			pct = 100
		}
		return fmt.Sprintf("Downloading %s... %.0f%% (%.1f / %.1f MB)",
			displayVersion(version), pct, float64(downloaded)/mb, float64(total)/mb)
	}
	return fmt.Sprintf("Downloading %s... %.1f MB", displayVersion(version), float64(downloaded)/mb)
}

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
		dialog.ShowConfirm("Clear Log", "Are you sure you want to clear the entire log?", func(ok bool) {
			if !ok {
				return
			}
			a.logMu.Lock()
			a.logMessages = nil
			a.logMu.Unlock()
			a.logList.Refresh()
		}, a.mainWindow)
	})

	exportBtn := widget.NewButton("Export Log", func() {
		saveDialog := dialog.NewFileSave(func(writer fyne.URIWriteCloser, err error) {
			if err != nil {
				dialog.ShowError(err, a.mainWindow)
				return
			}
			if writer == nil {
				return
			}
			defer writer.Close()

			a.logMu.Lock()
			content := strings.Join(a.logMessages, "\n")
			a.logMu.Unlock()
			if content != "" {
				content += "\n"
			}
			if _, err := writer.Write([]byte(content)); err != nil {
				dialog.ShowError(fmt.Errorf("failed to export log: %w", err), a.mainWindow)
			}
		}, a.mainWindow)
		saveDialog.SetFileName("gunter-overlay-log-" + time.Now().Format("20060102-150405") + ".txt")
		saveDialog.Show()
	})

	bottomBar := container.NewGridWithColumns(2, clearBtn, exportBtn)
	return container.NewBorder(nil, bottomBar, nil, nil, a.logList)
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

	a.updateStatusIndicator()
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
			a.authLevel = statusRed
			a.stopEventSub()
			a.esSubStatusLbl.SetText("EventSub: Not connected")
			a.eventsubLevel = statusRed
		case AuthStatusAuthenticating:
			a.authStatusLbl.SetText(msg)
			a.authBtn.Disable()
			a.authLevel = statusYellow
		case AuthStatusAuthenticated:
			a.authStatusLbl.SetText(msg)
			a.authBtn.Disable()
			a.signOutBtn.Enable()
			a.authCodeLbl.Hide()
			a.authCodeEntry.Hide()
			a.copyCodeBtn.Hide()
			a.authLevel = statusGreen
			a.maybeStartEventSub()
		case AuthStatusError:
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

func (a *App) onImageCountChanged(count int) {
	fyne.Do(func() {
		if a.imageCountLbl != nil {
			a.imageCountLbl.SetText(fmt.Sprintf("Images on screen: %d", count))
		}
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
