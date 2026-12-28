$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

if (-not (Get-Command go-winres -ErrorAction SilentlyContinue)) {
    throw 'go-winres not found. Install it with: go install github.com/tc-hib/go-winres@latest'
}

$buildDir = Join-Path $PSScriptRoot 'build'
New-Item -ItemType Directory -Force -Path $buildDir | Out-Null

try {
    # Generate Windows icon/version resource objects for go build.
    go-winres make --in winres/winres.json --out rsrc
    if ($LASTEXITCODE -ne 0) { throw "go-winres failed with exit code $LASTEXITCODE" }

    $exePath = Join-Path $buildDir 'gunter-overlay.exe'
    go build -trimpath -ldflags '-H=windowsgui -s -w' -o $exePath .
    if ($LASTEXITCODE -ne 0) { throw "go build failed with exit code $LASTEXITCODE" }

    Compress-Archive -Path $exePath -DestinationPath (Join-Path $buildDir 'gunter-overlay.zip') -Force
} finally {
    Remove-Item -Force -ErrorAction SilentlyContinue (Join-Path $PSScriptRoot 'rsrc_windows_*.syso')
}

Write-Host 'Built build\gunter-overlay.exe and build\gunter-overlay.zip'
