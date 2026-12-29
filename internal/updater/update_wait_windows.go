//go:build windows

package updater

import (
	"time"

	"golang.org/x/sys/windows"
)

func waitForProcessExit(pid int, timeout time.Duration) {
	h, err := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return
	}
	defer windows.CloseHandle(h)

	event, err := windows.WaitForSingleObject(h, uint32(timeout/time.Millisecond))
	if err != nil {
		return
	}
	if event == uint32(windows.WAIT_TIMEOUT) {
		// The old process did not exit in time (for example a stuck dialog or
		// network cleanup); terminate it so the update can proceed promptly.
		_ = windows.TerminateProcess(h, 1)
		_, _ = windows.WaitForSingleObject(h, 2000)
	}
}
