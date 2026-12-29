package main

import (
	"os"

	"gunter-overlay/internal/ui"
	"gunter-overlay/internal/updater"
)

func main() {
	if updater.HandleUpdateHelper(os.Args[1:]) {
		return
	}
	updater.CleanupStaleUpdaters()

	ui.New().Run()
}
