# Gunter Overlay

A small Windows desktop app that watches a Twitch channel point reward and
spawns the configured image or GIF around the edges of an OBS browser-source
overlay whenever the reward is redeemed.

It uses a Fyne GUI for configuration, Twitch Device Code auth, and an embedded
EventSub WebSocket client. The overlay itself is served locally over HTTP with
Server-Sent Events, so you can add `http://localhost:<port>/` as a Browser
Source in OBS.

## Requirements

- Windows 10/11
- Go 1.27+
- [`go-winres`](https://github.com/tc-hib/go-winres) (only for the Windows icon/version resources)

```powershell
go install github.com/tc-hib/go-winres@latest
```

## Build

```powershell
.\build.ps1
```

The script regenerates the Windows resource objects from `winres/winres.json`
and writes the outputs to the ignored `build/` folder:

- `build/gunter-overlay.exe`
- `build/gunter-overlay.zip`

To embed a specific version (used by releases):

```powershell
.\build.ps1 -Version v0.1.0
```

Without a `-Version` argument, the app reports `0.1.0-dev`. To run a quick
development build without the Windows resources:

```powershell
go build -o build/gunter-overlay.exe .
```

## Updates and releases

The **Check for Update** tab checks the latest release of
[github.com/stumburs/gunter-overlay](https://github.com/stumburs/gunter-overlay).
It compares the running version with the release tag using semver. When a newer
release is available, it shows both versions; the update button downloads
`gunter-overlay.exe`, verifies it against the release's `checksums.txt`, asks
for confirmation, then replaces the executable and relaunches the app.

Releases are built and published by
`.github/workflows/release.yml`. To cut a release from a clean working tree:

```powershell
.\release.ps1 patch   # or: minor, major
```

The script computes the next semver tag from the latest `vX.Y.Z` tag, runs the
tests, and pushes the tag. The workflow then builds the app with the tag's
version, generates `checksums.txt`, and creates the GitHub Release with the
executable and zip attached. You can also run the **Release** workflow manually
from the GitHub Actions tab and choose `patch`, `minor`, or `major`.

## Run

Launch `build/gunter-overlay.exe` from the folder where you want runtime data
to live. On first start the app creates `data/config.json` and
`data/saved_images.json` next to the working directory.

1. In the **Settings** tab, enter your Twitch Client ID (from
   [dev.twitch.tv/console](https://dev.twitch.tv/console)), target channel,
   redeem name, image/GIF path, port, and overlay resolution.
2. In **Auth & Status**, click **Authenticate with Twitch** and complete the
   device code flow. The overlay HTTP server auto-starts with the app, and
   EventSub auto-connects on launch or right after authentication.
3. Add `http://localhost:<port>/` to OBS as a Browser Source sized to match your
   overlay resolution.
   - The overlay server starts automatically when the app launches, so keep
     Gunter Overlay running before opening/loading the OBS Browser Source.
   - If the OBS source was loaded while the app was closed, refresh the source
     once after launching the app. After that, overlay pages reconnect
     automatically across app/server restarts.
4. Use the **Preview** tab to test image counts, scale, and size variation
   without redeeming the reward.

## Repository layout

- `*.go` – application source (`ui.go`, `auth.go`, `twitch.go`, `overlay.go`, `config.go`, update/version code)
- `icon.png` – icon embedded into the app at build time
- `winres/` – Windows icon and version resource definitions
- `assets/` – sample overlay images
- `build.ps1` – local build script (outputs to `build/`)
- `release.ps1` – semver tag and release helper
- `.github/workflows/release.yml` – builds and publishes GitHub Releases
- `build/` – build output (ignored by git)
- `data/` – local config and saved state, including Twitch tokens (ignored by git)

## Notes

- `data/` contains your Twitch access/refresh tokens. It is git-ignored; never
  commit or share it.
- Images are served from the path configured in the Settings tab, so keep that
  file available while the overlay server is running.
