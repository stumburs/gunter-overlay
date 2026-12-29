package ui

import (
	"fmt"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/widget"
)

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
