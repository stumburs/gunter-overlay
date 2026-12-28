param(
    [Parameter(Mandatory = $true)]
    [ValidateSet('patch', 'minor', 'major')]
    [string]$Bump
)

$ErrorActionPreference = 'Stop'
Set-Location $PSScriptRoot

if (-not (Get-Command git -ErrorAction SilentlyContinue)) {
    throw 'git not found.'
}
if (git status --porcelain) {
    throw 'Working tree is not clean. Commit or stash changes before releasing.'
}

git fetch --tags --quiet
$latest = git tag --list 'v*' --sort=-version:refname | Select-Object -First 1
if (-not $latest) {
    $latest = 'v0.0.0'
}
if ($latest -notmatch '^v(\d+)\.(\d+)\.(\d+)$') {
    throw "Latest tag '$latest' is not semver vMAJOR.MINOR.PATCH."
}

$major = [int]$Matches[1]
$minor = [int]$Matches[2]
$patch = [int]$Matches[3]
switch ($Bump) {
    'major' { $major++; $minor = 0; $patch = 0 }
    'minor' { $minor++; $patch = 0 }
    'patch' { $patch++ }
}

$tag = "v$major.$minor.$patch"
if (git tag --list $tag) {
    throw "Tag $tag already exists."
}

go test ./...
if ($LASTEXITCODE -ne 0) {
    throw 'Tests failed.'
}

git tag -a $tag -m "Release $tag"
git push origin $tag
Write-Host "Pushed $tag. GitHub Actions will build and publish the release."
