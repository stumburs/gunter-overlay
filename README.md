# Gunter Overlay

A small Windows desktop app that watches a Twitch channel point reward and
spawns the configured image or GIF around the edges of an OBS browser-source
overlay whenever the reward is redeemed.

> [!IMPORTANT]
> This project is personalized for a very specific use case. If it suits you, have fun! If not, too bad.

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
go build -o build/gunter-overlay.exe ./cmd/gunter-overlay
```

## Updates and releases

Releases are built and published by
`.github/workflows/release.yml`. To cut a release from a clean working tree:

```powershell
.\release.ps1 patch   # or: minor, major
```

## This project is licensed under AGPLv3. See [LICENSE](LICENSE) for details.

## AI disclaimer

This project uses AI in its source code. [See my rant](https://stumburs.github.io/ai) for more information.
