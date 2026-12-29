package main

import "os"

func main() {
	if handleUpdateHelper(os.Args[1:]) {
		return
	}
	cleanupStaleUpdaters()

	app := NewApp()
	app.Run()
}
