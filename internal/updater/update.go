package updater

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"
)

const (
	GitHubOwner       = "stumburs"
	GitHubRepo        = "gunter-overlay"
	releaseAssetName  = "gunter-overlay.exe"
	checksumAssetName = "checksums.txt"
)

type ChangelogEntry struct {
	Version string   `json:"version"`
	Notes   string   `json:"notes,omitempty"`
	Commits []string `json:"commits,omitempty"`
}

type UpdateInfo struct {
	CurrentVersion  string
	LatestVersion   string
	UpdateAvailable bool
	ReleaseURL      string
	ReleaseNotes    string
	NewReleases     []ChangelogEntry
	AssetName       string
	AssetURL        string
	AssetSize       int64
	ChecksumURL     string
}

type githubRelease struct {
	TagName    string        `json:"tag_name"`
	Name       string        `json:"name"`
	HTMLURL    string        `json:"html_url"`
	Body       string        `json:"body"`
	Draft      bool          `json:"draft"`
	Prerelease bool          `json:"prerelease"`
	Assets     []githubAsset `json:"assets"`
}

type githubAsset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
	Size               int64  `json:"size"`
}

func CheckForUpdate(ctx context.Context, currentVersion string) (*UpdateInfo, error) {
	releases, err := fetchReleases(ctx, currentVersion)
	if err != nil {
		return nil, err
	}
	info, err := buildUpdateInfo(releases, currentVersion)
	if err != nil {
		return nil, err
	}
	populateCommitChangelog(ctx, releases, info, currentVersion)
	return info, nil
}

func fetchReleases(ctx context.Context, currentVersion string) ([]githubRelease, error) {
	releases, err := fetchReleasesAPI(ctx, currentVersion)
	if err == nil && len(releases) > 0 {
		return releases, nil
	}
	feedReleases, feedErr := fetchReleasesFeed(ctx, currentVersion)
	if feedErr == nil && len(feedReleases) > 0 {
		return feedReleases, nil
	}
	if err != nil {
		return nil, err
	}
	return nil, feedErr
}

func fetchReleasesAPI(ctx context.Context, currentVersion string) ([]githubRelease, error) {
	const perPage = 100
	client := &http.Client{Timeout: 15 * time.Second}
	var all []githubRelease

	for page := 1; page <= 5; page++ {
		endpoint := fmt.Sprintf("https://api.github.com/repos/%s/%s/releases?per_page=%d&page=%d",
			GitHubOwner, GitHubRepo, perPage, page)
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/vnd.github+json")
		req.Header.Set("User-Agent", "gunter-overlay/"+strings.TrimPrefix(currentVersion, "v"))

		resp, err := client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("could not reach GitHub: %w", err)
		}
		if resp.StatusCode == http.StatusNotFound {
			_ = resp.Body.Close()
			return nil, fmt.Errorf("no releases found at github.com/%s/%s", GitHubOwner, GitHubRepo)
		}
		if resp.StatusCode != http.StatusOK {
			body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
			_ = resp.Body.Close()
			msg := strings.TrimSpace(string(body))
			if msg == "" {
				msg = resp.Status
			}
			return nil, fmt.Errorf("GitHub API returned %d: %s", resp.StatusCode, msg)
		}

		var pageReleases []githubRelease
		decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&pageReleases)
		_ = resp.Body.Close()
		if decodeErr != nil {
			return nil, fmt.Errorf("invalid GitHub release response: %w", decodeErr)
		}

		all = append(all, pageReleases...)
		if len(pageReleases) < perPage {
			break
		}
	}
	return all, nil
}

var htmlTagPattern = regexp.MustCompile(`<[^>]*>`)

func htmlReleaseNotesToText(content string) string {
	text := strings.ReplaceAll(content, "\r\n", "\n")
	text = regexp.MustCompile(`(?i)</(p|div|h[1-6]|li|tr)>`).ReplaceAllString(text, "\n")
	text = regexp.MustCompile(`(?i)<li[^>]*>`).ReplaceAllString(text, "- ")
	text = regexp.MustCompile(`(?i)<br\s*/?>`).ReplaceAllString(text, "\n")
	text = htmlTagPattern.ReplaceAllString(text, "")
	text = html.UnescapeString(text)

	lines := strings.Split(text, "\n")
	cleaned := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line != "" {
			cleaned = append(cleaned, line)
		}
	}
	return strings.TrimSpace(strings.Join(cleaned, "\n"))
}

func fetchReleasesFeed(ctx context.Context, currentVersion string) ([]githubRelease, error) {
	endpoint := fmt.Sprintf("https://github.com/%s/%s/releases.atom", GitHubOwner, GitHubRepo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/atom+xml")
	req.Header.Set("User-Agent", "gunter-overlay/"+strings.TrimPrefix(currentVersion, "v"))

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach GitHub: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub releases feed returned %s", resp.Status)
	}

	var feed struct {
		Entries []struct {
			Link []struct {
				Href string `xml:"href,attr"`
				Rel  string `xml:"rel,attr"`
			} `xml:"link"`
			Content string `xml:"content"`
		} `xml:"entry"`
	}
	if err := xml.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&feed); err != nil {
		return nil, fmt.Errorf("invalid GitHub releases feed: %w", err)
	}

	releases := make([]githubRelease, 0, len(feed.Entries))
	for _, entry := range feed.Entries {
		htmlURL := ""
		for _, link := range entry.Link {
			if link.Href == "" {
				continue
			}
			if link.Rel == "" || link.Rel == "alternate" || strings.Contains(link.Href, "/releases/tag/") {
				htmlURL = link.Href
				break
			}
		}
		if htmlURL == "" {
			continue
		}
		idx := strings.Index(htmlURL, "/releases/tag/")
		if idx < 0 {
			continue
		}
		tag, err := url.PathUnescape(htmlURL[idx+len("/releases/tag/"):])
		if err != nil {
			continue
		}
		tag = strings.Trim(tag, "/")
		if tag == "" {
			continue
		}
		escapedTag := url.PathEscape(tag)
		base := fmt.Sprintf("https://github.com/%s/%s/releases/download/%s/", GitHubOwner, GitHubRepo, escapedTag)
		prerelease := strings.Contains(strings.TrimPrefix(tag, "v"), "-")
		releases = append(releases, githubRelease{
			TagName:    tag,
			HTMLURL:    htmlURL,
			Body:       htmlReleaseNotesToText(entry.Content),
			Prerelease: prerelease,
			Assets: []githubAsset{
				{Name: releaseAssetName, BrowserDownloadURL: base + releaseAssetName},
				{Name: checksumAssetName, BrowserDownloadURL: base + checksumAssetName},
			},
		})
	}
	if len(releases) == 0 {
		return nil, fmt.Errorf("GitHub releases feed contained no releases")
	}
	return releases, nil
}

type parsedStableRelease struct {
	rel githubRelease
	ver semver
}

func stableReleasesDesc(releases []githubRelease) []parsedStableRelease {
	var stable []parsedStableRelease
	for _, rel := range releases {
		if rel.Draft || rel.Prerelease {
			continue
		}
		ver, err := parseSemver(rel.TagName)
		if err != nil {
			continue // ignore tags that are not semver releases
		}
		stable = append(stable, parsedStableRelease{rel: rel, ver: ver})
	}
	sort.SliceStable(stable, func(i, j int) bool {
		return stable[i].ver.compare(stable[j].ver) > 0
	})
	return stable
}

func buildUpdateInfo(releases []githubRelease, currentVersion string) (*UpdateInfo, error) {
	currentVer, err := parseSemver(currentVersion)
	if err != nil {
		return nil, fmt.Errorf("invalid current app version %q: %w", currentVersion, err)
	}

	stable := stableReleasesDesc(releases)
	if len(stable) == 0 {
		return nil, fmt.Errorf("no published releases found at github.com/%s/%s", GitHubOwner, GitHubRepo)
	}

	latest := stable[0].rel
	info := &UpdateInfo{
		CurrentVersion: currentVersion,
		LatestVersion:  latest.TagName,
		ReleaseURL:     latest.HTMLURL,
		ReleaseNotes:   strings.TrimSpace(latest.Body),
	}

	// Collect every stable release newer than the running version, newest
	// first, so the changelog can show all intermediate versions.
	for _, item := range stable {
		if item.ver.compare(currentVer) > 0 {
			info.NewReleases = append(info.NewReleases, ChangelogEntry{
				Version: item.rel.TagName,
				Notes:   strings.TrimSpace(item.rel.Body),
			})
		}
	}
	info.UpdateAvailable = len(info.NewReleases) > 0

	for _, asset := range latest.Assets {
		switch {
		case strings.EqualFold(asset.Name, releaseAssetName):
			info.AssetName = asset.Name
			info.AssetURL = asset.BrowserDownloadURL
			info.AssetSize = asset.Size
		case strings.EqualFold(asset.Name, checksumAssetName):
			info.ChecksumURL = asset.BrowserDownloadURL
		}
	}
	return info, nil
}

func populateCommitChangelog(ctx context.Context, releases []githubRelease, info *UpdateInfo, userAgentVersion string) {
	if info == nil || len(info.NewReleases) == 0 {
		return
	}

	stable := stableReleasesDesc(releases)
	previousTag := make(map[string]string, len(stable))
	for i, item := range stable {
		if i+1 < len(stable) {
			previousTag[item.rel.TagName] = stable[i+1].rel.TagName
		}
	}

	for i := range info.NewReleases {
		entry := &info.NewReleases[i]
		base := previousTag[entry.Version]
		if base == "" {
			continue
		}
		commits, err := fetchCompareCommits(ctx, base, entry.Version, userAgentVersion)
		if err != nil {
			continue
		}
		entry.Commits = commits
	}
}

type githubCompareResponse struct {
	Commits []struct {
		Commit struct {
			Message string `json:"message"`
		} `json:"commit"`
	} `json:"commits"`
}

func fetchCompareCommits(ctx context.Context, base, head, userAgentVersion string) ([]string, error) {
	endpoint := fmt.Sprintf("https://api.github.com/repos/%s/%s/compare/%s...%s",
		GitHubOwner, GitHubRepo, url.PathEscape(base), url.PathEscape(head))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "gunter-overlay/"+strings.TrimPrefix(userAgentVersion, "v"))

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub compare API returned %s", resp.Status)
	}

	var compare githubCompareResponse
	if err := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&compare); err != nil {
		return nil, err
	}

	commits := make([]string, 0, len(compare.Commits))
	for _, entry := range compare.Commits {
		message := strings.TrimSpace(entry.Commit.Message)
		if idx := strings.IndexByte(message, '\n'); idx >= 0 {
			message = message[:idx]
		}
		message = strings.TrimSpace(message)
		if message != "" {
			commits = append(commits, message)
		}
	}
	return commits, nil
}

func DownloadUpdate(ctx context.Context, info *UpdateInfo, progress func(downloaded, total int64)) (string, error) {
	if info.AssetURL == "" {
		return "", errors.New("release has no downloadable Windows executable")
	}

	tmp, err := os.CreateTemp("", "gunter-overlay-update-*.exe")
	if err != nil {
		return "", err
	}
	tmpPath := tmp.Name()
	keep := false
	defer func() {
		_ = tmp.Close()
		if !keep {
			_ = os.Remove(tmpPath)
		}
	}()

	hash, err := downloadToFile(ctx, info.AssetURL, tmp, info.AssetSize, progress)
	if err != nil {
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}

	// Basic sanity check: a Windows executable starts with the "MZ" header.
	f, err := os.Open(tmpPath)
	if err != nil {
		return "", err
	}
	var magic [2]byte
	_, readErr := io.ReadFull(f, magic[:])
	_ = f.Close()
	if readErr != nil || magic[0] != 'M' || magic[1] != 'Z' {
		return "", errors.New("downloaded file is not a valid Windows executable")
	}

	if info.ChecksumURL != "" {
		assetName := info.AssetName
		if assetName == "" {
			assetName = releaseAssetName
		}
		expected, err := fetchChecksum(ctx, info.ChecksumURL, assetName)
		if err != nil {
			return "", fmt.Errorf("could not verify update checksum: %w", err)
		}
		if !strings.EqualFold(expected, hash) {
			return "", errors.New("downloaded update failed checksum verification")
		}
	}

	keep = true
	return tmpPath, nil
}

func downloadToFile(ctx context.Context, url string, dst io.Writer, expectedSize int64, progress func(downloaded, total int64)) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "gunter-overlay-updater")

	client := &http.Client{Timeout: 10 * time.Minute}
	resp, err := client.Do(req)
	if err != nil {
		return "", fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("download failed: HTTP %s", resp.Status)
	}

	total := resp.ContentLength
	if total <= 0 {
		total = expectedSize
	}

	h := sha256.New()
	w := io.MultiWriter(dst, h)
	buf := make([]byte, 64*1024)
	var written int64
	for {
		n, readErr := resp.Body.Read(buf)
		if n > 0 {
			if _, writeErr := w.Write(buf[:n]); writeErr != nil {
				return "", writeErr
			}
			written += int64(n)
			if progress != nil {
				progress(written, total)
			}
		}
		if readErr == io.EOF {
			break
		}
		if readErr != nil {
			return "", fmt.Errorf("download interrupted: %w", readErr)
		}
	}

	if expectedSize > 0 && written != expectedSize {
		return "", fmt.Errorf("downloaded size mismatch: got %d bytes, expected %d", written, expectedSize)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func fetchChecksum(ctx context.Context, url, assetName string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("User-Agent", "gunter-overlay-updater")

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("HTTP %s", resp.Status)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, 64*1024))
	if err != nil {
		return "", err
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(strings.TrimSpace(line))
		if len(fields) < 2 {
			continue
		}
		name := strings.TrimPrefix(fields[1], "*")
		if strings.EqualFold(name, assetName) {
			return strings.ToLower(fields[0]), nil
		}
	}
	return "", fmt.Errorf("%s not listed in %s", assetName, checksumAssetName)
}
