package ui

import (
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"

	"gunter-overlay/internal/updater"
)

func (a *App) showChangelogDialog(pending *updater.PendingChangelog) {
	releases := pending.Releases
	if len(releases) == 0 {
		releases = []updater.ChangelogEntry{{Version: pending.Version, Notes: pending.Notes}}
	}

	sections := container.NewVBox()
	first := true
	for _, release := range releases {
		if !first {
			sections.Add(widget.NewSeparator())
		}
		first = false

		header := widget.NewLabelWithStyle(
			"Version "+displayVersion(release.Version),
			fyne.TextAlignLeading,
			fyne.TextStyle{Bold: true},
		)
		sections.Add(header)

		commits := release.Commits
		if len(commits) > 0 {
			commitList := container.NewVBox()
			for _, commit := range commits {
				line := widget.NewLabel("• " + strings.TrimSpace(commit))
				line.Wrapping = fyne.TextWrapWord
				commitList.Add(line)
			}
			sections.Add(commitList)
			continue
		}

		notes := strings.TrimSpace(release.Notes)
		if notes == "" {
			notes = "No commit messages or release notes were provided for this release."
		}
		notesLabel := widget.NewLabel(notes)
		notesLabel.Wrapping = fyne.TextWrapWord
		sections.Add(notesLabel)
	}

	scroll := container.NewVScroll(sections)
	scroll.SetMinSize(fyne.NewSize(560, 360))

	title := "What's New in " + displayVersion(pending.Version)
	if len(releases) > 1 {
		title = "What's New (" + displayVersion(pending.Version) + ")"
	}
	d := dialog.NewCustom(title, "Close", scroll, a.mainWindow)
	d.Resize(fyne.NewSize(640, 520))
	d.Show()
}
