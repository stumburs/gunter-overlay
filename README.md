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

To run a quick development build without the Windows resources:

```powershell
go build -o build/gunter-overlay.exe .
```

## Run

Launch `build/gunter-overlay.exe` from the folder where you want runtime data
to live. On first start the app creates `data/config.json` and
`data/saved_images.json` next to the working directory.

1. In the **Settings** tab, enter your Twitch Client ID (from
   [dev.twitch.tv/console](https://dev.twitch.tv/console)), target channel,
   redeem name, image/GIF path, port, and overlay resolution.
2. In **Auth & Status**, click **Authenticate with Twitch**, complete the device
   code flow, then click **Start Overlay Server**.
3. Add `http://localhost:<port>/` to OBS as a Browser Source sized to match your
   overlay resolution.
4. Use the **Preview** tab to test image counts, scale, and size variation
   without redeeming the reward.

## Repository layout

- `*.go` – application source (`ui.go`, `auth.go`, `twitch.go`, `overlay.go`, `config.go`)
- `icon.png` – icon embedded into the app at build time
- `winres/` – Windows icon and version resource definitions
- `assets/` – sample overlay images
- `build.ps1` – local build script
- `build/` – build output (ignored by git)
- `data/` – local config and saved state, including Twitch tokens (ignored by git)

## Notes

- `data/` contains your Twitch access/refresh tokens. It is git-ignored; never
  commit or share it.
- Images are served from the path configured in the Settings tab, so keep that
  file available while the overlay server is running.
