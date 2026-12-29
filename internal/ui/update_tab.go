package ui

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"gunter-overlay/internal/updater"
	"gunter-overlay/internal/version"
)

func (a *App) buildUpdateTab() fyne.CanvasObject {
	a.updateStatusLbl = widget.NewLabel("Open this tab to check for updates.")
	a.updateStatusLbl.Wrapping = fyne.TextWrapWord

	a.updateCurrentLbl = widget.NewLabel("Current version: " + displayVersion(version.Version))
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
		widget.NewLabel("Checks the latest GitHub release of github.com/"+updater.GitHubOwner+"/"+updater.GitHubRepo+"."),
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
	a.updateCurrentLbl.SetText("Current version: " + displayVersion(version.Version))
	a.updateLatestLbl.SetText("")
	a.updateBtn.SetText("Download & Install Update")
	a.updateBtn.Disable()
	if a.updateCheckBtn != nil {
		a.updateCheckBtn.Disable()
	}

	go func() {
		ctx, cancel := context.WithTimeout(a.ctx, 20*time.Second)
		defer cancel()
		info, err := updater.CheckForUpdate(ctx, version.Version)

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
		path, err := updater.DownloadUpdate(ctx, &info, func(downloaded, total int64) {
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
					if err := updater.SavePendingChangelog(info.LatestVersion, info.NewReleases); err != nil {
						_ = os.Remove(path)
						a.updateStatusLbl.SetText("Update failed: " + err.Error())
						a.updateBtn.Enable()
						return
					}
					if err := updater.LaunchUpdateHelper(path, exePath); err != nil {
						_ = os.Remove(path)
						updater.ClearPendingChangelog()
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
