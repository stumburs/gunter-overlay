package ui

import (
	"context"
	_ "embed"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/app"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"gunter-overlay/internal/auth"
	"gunter-overlay/internal/config"
	"gunter-overlay/internal/eventsub"
	"gunter-overlay/internal/overlay"
	"gunter-overlay/internal/updater"
	"gunter-overlay/internal/version"
)

//go:embed icon.png
var iconData []byte

var iconResource = fyne.NewStaticResource("icon.png", iconData)

type App struct {
	fyneApp    fyne.App
	mainWindow fyne.Window

	cfg      config.Config
	auth     *auth.Manager
	eventsub *eventsub.Manager
	overlay  *overlay.Server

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
	clusterCheck       *widget.Check

	// Update widgets
	updateStatusLbl   *widget.Label
	updateCurrentLbl  *widget.Label
	updateLatestLbl   *widget.Label
	updateBtn         *widget.Button
	updateCheckBtn    *widget.Button
	updateInfo        *updater.UpdateInfo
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

func New() *App {
	return &App{}
}

func boldLabel(text string) *widget.Label {
	return widget.NewLabelWithStyle(text, fyne.TextAlignLeading, fyne.TextStyle{Bold: true})
}

func (a *App) Run() {
	a.ctx, a.cancel = context.WithCancel(context.Background())

	a.cfg = config.Load()
	a.auth = auth.NewManager(&a.cfg)
	a.eventsub = eventsub.New(&a.cfg, a.auth)
	a.overlay = overlay.New(&a.cfg)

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
		container.NewTabItem("Overlay", a.buildPreviewTab()),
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
	if pending := updater.TakePendingChangelog(version.Version); pending != nil {
		go func() {
			time.Sleep(600 * time.Millisecond)
			fyne.Do(func() {
				a.showChangelogDialog(pending)
			})
		}()
	}

	a.mainWindow.ShowAndRun()
}
