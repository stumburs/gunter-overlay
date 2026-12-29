package updater

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type PendingChangelog struct {
	Version     string           `json:"version"`
	Notes       string           `json:"notes,omitempty"`
	Releases    []ChangelogEntry `json:"releases"`
	InstalledAt time.Time        `json:"installed_at"`
}

func pendingChangelogPath() string {
	return filepath.Join(os.TempDir(), "gunter-overlay-pending-changelog.json")
}

func ClearPendingChangelog() {
	_ = os.Remove(pendingChangelogPath())
}

func SavePendingChangelog(version string, releases []ChangelogEntry) error {
	entries := make([]ChangelogEntry, 0, len(releases))
	for _, release := range releases {
		ver := strings.TrimSpace(release.Version)
		if ver == "" {
			continue
		}
		entries = append(entries, ChangelogEntry{
			Version: ver,
			Notes:   strings.TrimSpace(release.Notes),
			Commits: normalizeCommitMessages(release.Commits),
		})
	}

	data, err := json.MarshalIndent(PendingChangelog{
		Version:     strings.TrimSpace(version),
		Releases:    entries,
		InstalledAt: time.Now(),
	}, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(pendingChangelogPath(), data, 0644)
}

// TakePendingChangelog reads and removes the pending changelog. It only
// returns it if the pending version matches the version now running, so a
// stale file from a failed update is ignored.
func TakePendingChangelog(currentVersion string) *PendingChangelog {
	path := pendingChangelogPath()
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	_ = os.Remove(path)

	var pending PendingChangelog
	if err := json.Unmarshal(data, &pending); err != nil || pending.Version == "" {
		return nil
	}
	if cmp, err := compareSemver(pending.Version, currentVersion); err != nil || cmp != 0 {
		return nil
	}

	// Backward compatibility with the earlier single-release format.
	if len(pending.Releases) == 0 && strings.TrimSpace(pending.Notes) != "" {
		pending.Releases = []ChangelogEntry{{
			Version: pending.Version,
			Notes:   strings.TrimSpace(pending.Notes),
		}}
	}
	for i := range pending.Releases {
		pending.Releases[i].Version = strings.TrimSpace(pending.Releases[i].Version)
		pending.Releases[i].Notes = strings.TrimSpace(pending.Releases[i].Notes)
		pending.Releases[i].Commits = normalizeCommitMessages(pending.Releases[i].Commits)
	}
	return &pending
}

func normalizeCommitMessages(commits []string) []string {
	if len(commits) == 0 {
		return nil
	}
	out := make([]string, 0, len(commits))
	for _, commit := range commits {
		commit = strings.TrimSpace(commit)
		if commit != "" {
			out = append(out, commit)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
