package updater

import (
	"testing"
)

func TestBuildUpdateInfoCollectsIntermediateReleases(t *testing.T) {
	releases := []githubRelease{
		{TagName: "v0.0.5", Body: "changes in 0.0.5"},
		{TagName: "v0.0.8", Body: "changes in 0.0.8", HTMLURL: "https://example.test/0.0.8", Assets: []githubAsset{
			{Name: "gunter-overlay.exe", BrowserDownloadURL: "https://example.test/exe", Size: 123},
			{Name: "checksums.txt", BrowserDownloadURL: "https://example.test/sums"},
		}},
		{TagName: "v0.0.9-rc.1", Body: "prerelease", Prerelease: true},
		{TagName: "v0.0.3", Body: "changes in 0.0.3"},
		{TagName: "v0.0.2", Body: "changes in 0.0.2"},
		{TagName: "v0.0.1", Body: "changes in 0.0.1"},
		{TagName: "nightly", Body: "not semver"},
		{TagName: "v0.0.10", Body: "draft", Draft: true},
	}

	info, err := buildUpdateInfo(releases, "v0.0.2")
	if err != nil {
		t.Fatalf("buildUpdateInfo returned error: %v", err)
	}
	if !info.UpdateAvailable {
		t.Fatal("expected an update to be available")
	}
	if info.LatestVersion != "v0.0.8" {
		t.Fatalf("LatestVersion = %q, want v0.0.8", info.LatestVersion)
	}
	if info.AssetURL != "https://example.test/exe" || info.ChecksumURL != "https://example.test/sums" {
		t.Fatalf("unexpected asset URLs: %q %q", info.AssetURL, info.ChecksumURL)
	}

	want := []string{"v0.0.8", "v0.0.5", "v0.0.3"}
	if len(info.NewReleases) != len(want) {
		t.Fatalf("got %d releases, want %d: %+v", len(info.NewReleases), len(want), info.NewReleases)
	}
	for i, version := range want {
		if info.NewReleases[i].Version != version {
			t.Errorf("NewReleases[%d].Version = %q, want %q", i, info.NewReleases[i].Version, version)
		}
	}
}

func TestBuildUpdateInfoUpToDate(t *testing.T) {
	releases := []githubRelease{
		{TagName: "v0.0.8", Body: "latest"},
		{TagName: "v0.0.2", Body: "old"},
	}
	info, err := buildUpdateInfo(releases, "v0.0.8")
	if err != nil {
		t.Fatalf("buildUpdateInfo returned error: %v", err)
	}
	if info.UpdateAvailable {
		t.Fatal("expected no update to be available")
	}
	if len(info.NewReleases) != 0 {
		t.Fatalf("expected no new releases, got %+v", info.NewReleases)
	}
}

func TestHTMLReleaseNotesToText(t *testing.T) {
	content := `<h2>Changes</h2><ul><li>Fix &amp; improve updates</li><li>Second item</li></ul>`
	got := htmlReleaseNotesToText(content)
	want := "Changes\n- Fix & improve updates\n- Second item"
	if got != want {
		t.Fatalf("htmlReleaseNotesToText = %q, want %q", got, want)
	}
}

func TestBuildUpdateInfoNoStableReleases(t *testing.T) {
	releases := []githubRelease{
		{TagName: "v0.0.9-rc.1", Prerelease: true},
		{TagName: "not-a-version"},
	}
	if _, err := buildUpdateInfo(releases, "v0.0.1"); err == nil {
		t.Fatal("expected an error when no stable semver releases exist")
	}
}
