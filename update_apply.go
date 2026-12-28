package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"time"
)

const updateHelperArg = "--apply-update"

// handleUpdateHelper runs the detached updater helper mode. It returns true if
// this process was started to apply an update and should exit after handling it.
func handleUpdateHelper(args []string) bool {
	if len(args) != 4 || args[0] != updateHelperArg {
		return false
	}

	newPath := args[1]
	targetPath := args[2]
	if pid, err := strconv.Atoi(args[3]); err == nil && pid > 0 {
		waitForProcessExit(pid, 30*time.Second)
	}

	if err := installUpdate(newPath, targetPath); err != nil {
		writeUpdateErrorLog(fmt.Errorf("install update: %w", err))
		_ = exec.Command(targetPath).Start()
		return true
	}
	if err := exec.Command(targetPath).Start(); err != nil {
		writeUpdateErrorLog(fmt.Errorf("launch updated app: %w", err))
	}
	return true
}

// launchUpdateHelper copies the running executable to a temporary helper file,
// starts it in helper mode, and lets it wait for this process to exit before
// replacing the executable and relaunching it.
func launchUpdateHelper(newPath, targetPath string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	helperPath := filepath.Join(os.TempDir(), fmt.Sprintf("gunter-overlay-updater-%d.exe", time.Now().UnixNano()))
	if err := copyFile(self, helperPath); err != nil {
		return fmt.Errorf("copy updater: %w", err)
	}

	cmd := exec.Command(helperPath, updateHelperArg, newPath, targetPath, strconv.Itoa(os.Getpid()))
	if err := cmd.Start(); err != nil {
		_ = os.Remove(helperPath)
		return fmt.Errorf("start updater: %w", err)
	}
	_ = cmd.Process.Release()
	return nil
}

func installUpdate(newPath, targetPath string) error {
	if _, err := os.Stat(newPath); err != nil {
		return err
	}

	var lastErr error
	deadline := time.Now().Add(30 * time.Second)
	for {
		if err := replaceFile(newPath, targetPath); err == nil {
			return nil
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			return lastErr
		}
		time.Sleep(250 * time.Millisecond)
	}
}

func replaceFile(src, dst string) error {
	// Same-volume rename is atomic and replaces the destination on Windows.
	if err := os.Rename(src, dst); err == nil {
		return nil
	}

	// Fallback for cross-volume downloads or transient sharing violations:
	// copy next to the target, then rename over it.
	staged := fmt.Sprintf("%s.update-%d", dst, time.Now().UnixNano())
	if err := copyFile(src, staged); err != nil {
		return err
	}
	if err := os.Rename(staged, dst); err != nil {
		_ = os.Remove(staged)
		return err
	}
	_ = os.Remove(src)
	return nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()

	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	return nil
}

func cleanupStaleUpdaters() {
	patterns := []string{
		filepath.Join(os.TempDir(), "gunter-overlay-updater-*.exe"),
		filepath.Join(os.TempDir(), "gunter-overlay-update-*.exe"),
	}
	for _, pattern := range patterns {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			continue
		}
		for _, path := range matches {
			_ = os.Remove(path)
		}
	}
}

func writeUpdateErrorLog(err error) {
	path := filepath.Join(os.TempDir(), "gunter-overlay-update-error.log")
	_ = os.WriteFile(path, []byte(fmt.Sprintf("%s: %v\n", time.Now().Format(time.RFC3339), err)), 0644)
}
