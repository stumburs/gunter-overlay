package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"
)

const (
	githubOwner       = "stumburs"
	githubRepo        = "gunter-overlay"
	releaseAssetName  = "gunter-overlay.exe"
	checksumAssetName = "checksums.txt"
)

type UpdateInfo struct {
	CurrentVersion  string
	LatestVersion   string
	UpdateAvailable bool
	ReleaseURL      string
	ReleaseNotes    string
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

func checkForUpdate(ctx context.Context, currentVersion string) (*UpdateInfo, error) {
	endpoint := fmt.Sprintf("https://api.github.com/repos/%s/%s/releases/latest", githubOwner, githubRepo)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "gunter-overlay/"+strings.TrimPrefix(currentVersion, "v"))

	client := &http.Client{Timeout: 15 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("could not reach GitHub: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotFound {
		return nil, fmt.Errorf("no releases found at github.com/%s/%s", githubOwner, githubRepo)
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			msg = resp.Status
		}
		return nil, fmt.Errorf("GitHub API returned %d: %s", resp.StatusCode, msg)
	}

	var rel githubRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("invalid GitHub release response: %w", err)
	}
	if rel.Draft || rel.Prerelease {
		return nil, errors.New("latest GitHub release is a draft or prerelease")
	}

	cmp, err := compareSemver(rel.TagName, currentVersion)
	if err != nil {
		return nil, fmt.Errorf("cannot compare versions (latest %q, current %q): %w", rel.TagName, currentVersion, err)
	}

	info := &UpdateInfo{
		CurrentVersion:  currentVersion,
		LatestVersion:   rel.TagName,
		UpdateAvailable: cmp > 0,
		ReleaseURL:      rel.HTMLURL,
		ReleaseNotes:    rel.Body,
	}
	for _, asset := range rel.Assets {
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

func downloadUpdate(ctx context.Context, info *UpdateInfo, progress func(downloaded, total int64)) (string, error) {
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
