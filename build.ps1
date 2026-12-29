param(
    [string]$Version = ''
)

$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

if (-not (Get-Command go-winres -ErrorAction SilentlyContinue)) {
    throw 'go-winres not found. Install it with: go install github.com/tc-hib/go-winres@latest'
}

$buildDir = Join-Path $PSScriptRoot 'build'
New-Item -ItemType Directory -Force -Path $buildDir | Out-Null

try {
    # Generate Windows icon/version resource objects for go build.
    $winresArgs = @('make', '--in', 'winres/winres.json', '--out', 'cmd/gunter-overlay/rsrc')
    if ($Version -and ($Version -match '^v?\d+\.\d+\.\d+$')) {
        $numericVersion = $Version.TrimStart('v')
        $winresArgs += @('--product-version', $numericVersion, '--file-version', $numericVersion)
    }
    & go-winres @winresArgs
    if ($LASTEXITCODE -ne 0) { throw "go-winres failed with exit code $LASTEXITCODE" }

    $ldflags = '-H=windowsgui -s -w'
    if ($Version) {
        $ldflags += " -X gunter-overlay/internal/version.Version=$Version"
    }

    $exePath = Join-Path $buildDir 'gunter-overlay.exe'
    go build -trimpath -ldflags "$ldflags" -o $exePath ./cmd/gunter-overlay
    if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE" }

    Compress-Archive -Path $exePath -DestinationPath (Join-Path $buildDir 'gunter-overlay.zip') -Force
} finally {
    Remove-Item -Force -ErrorAction SilentlyContinue (Join-Path $PSScriptRoot 'cmd\gunter-overlay\rsrc_windows_*.syso')
}

$label = if ($Version) { " ($Version)" } else { '' }
Write-Host "Built build\gunter-overlay.exe and build\gunter-overlay.zip$label"
