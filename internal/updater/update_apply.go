package updater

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

// HandleUpdateHelper runs the detached updater helper mode. It returns true if
// this process was started to apply an update and should exit after handling it.
func HandleUpdateHelper(args []string) bool {
	if len(args) != 4 || args[0] != updateHelperArg {
		return false
	}

	newPath := args[1]
	targetPath := args[2]
	if pid, err := strconv.Atoi(args[3]); err == nil && pid > 0 {
		waitForProcessExit(pid, 5*time.Second)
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

// LaunchUpdateHelper copies the running executable to a temporary helper file,
// starts it in helper mode, and lets it wait for this process to exit before
// replacing the executable and relaunching it.
func LaunchUpdateHelper(newPath, targetPath string) error {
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

	// Copy next to the target first so the final rename is same-volume even
	// when the download was placed in the system temp directory.
	staged := fmt.Sprintf("%s.new-%d", targetPath, time.Now().UnixNano())
	if err := copyFile(newPath, staged); err != nil {
		return fmt.Errorf("stage update next to executable: %w", err)
	}
	installed := false
	defer func() {
		if !installed {
			_ = os.Remove(staged)
		}
	}()

	var lastErr error
	deadline := time.Now().Add(15 * time.Second)
	for {
		if err := replaceExecutable(staged, targetPath); err == nil {
			installed = true
			_ = os.Remove(newPath)
			return nil
		} else {
			lastErr = err
		}
		if time.Now().After(deadline) {
			return lastErr
		}
		time.Sleep(200 * time.Millisecond)
	}
}

func replaceExecutable(staged, target string) error {
	backup := fmt.Sprintf("%s.old-%d", target, time.Now().UnixNano())

	// Windows does not allow overwriting a running executable, but it does
	// allow renaming it. Move the old executable aside, put the new one in
	// place, and clean up the backup when possible.
	if err := os.Rename(target, backup); err != nil {
		if os.IsNotExist(err) {
			return os.Rename(staged, target)
		}
		// Fallback if moving the old file aside failed for a transient reason.
		if directErr := os.Rename(staged, target); directErr == nil {
			return nil
		}
		return err
	}

	if err := os.Rename(staged, target); err != nil {
		// Roll back so the original executable is still launchable.
		_ = os.Rename(backup, target)
		return err
	}

	// If another instance is still holding the old executable, removal can
	// fail; CleanupStaleUpdaters will remove it on a later launch.
	_ = os.Remove(backup)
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

func CleanupStaleUpdaters() {
	patterns := []string{
		filepath.Join(os.TempDir(), "gunter-overlay-updater-*.exe"),
		filepath.Join(os.TempDir(), "gunter-overlay-update-*.exe"),
	}
	if self, err := os.Executable(); err == nil {
		patterns = append(patterns, self+".old-*", self+".new-*")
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
