# Builds each game's extension package directory, unsigned, and checks it.
# The script stops before signing: the publisher's key is Paul's alone, and
# the README gives the command he runs to sign a package.
param([string[]]$Game = @('holdem', 'spades', 'bridge'), [string]$Out = (Join-Path $PSScriptRoot '../dist'))
$ErrorActionPreference = 'Stop'
$repo = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$Out = [IO.Path]::GetFullPath($Out)

# The notices cover every module linked into the backends, which is the same
# set for every game, so they are gathered once.
$notices = [Collections.Generic.List[string]]::new()
$notices.Add('Third-party licenses for the statically linked Dinah Games extension backends.')
$goRoot = & go env GOROOT
$notices.Add("`nGo runtime and standard library`n")
$notices.Add([IO.File]::ReadAllText((Join-Path $goRoot 'LICENSE')))
$modules = & go -C $repo list -m '-f={{.Path}}|{{.Version}}|{{.Dir}}' all
if ($LASTEXITCODE) { throw 'Module inventory failed' }
foreach ($module in $modules) {
  $parts = $module -split '\|', 3
  if ($parts[0] -eq 'github.com/paulmooreparks/dinah-games' -or -not $parts[2]) { continue }
  $found = $false
  foreach ($name in @('LICENSE', 'LICENSE.md', 'LICENSE.txt', 'COPYING', 'NOTICE')) {
    $licensePath = Join-Path $parts[2] $name
    if (Test-Path -LiteralPath $licensePath -PathType Leaf) {
      $notices.Add("`n$($parts[0]) $($parts[1]) ($name)`n")
      $notices.Add([IO.File]::ReadAllText($licensePath))
      $found = $true
    }
  }
  if (-not $found) { throw "No license file found for $($parts[0])" }
}

$packages = @()
foreach ($g in $Game) {
  $binary = "dinah-$g"
  $source = Join-Path $repo $g
  if (-not (Test-Path -LiteralPath (Join-Path $source "cmd/$binary") -PathType Container)) { throw "There is no game called $g" }
  $dir = Join-Path $Out $binary

  # Each package starts empty, so that no file from an earlier build lingers
  # in the inventory. A directory this script did not make is left alone.
  if (Test-Path -LiteralPath $dir) {
    if (Test-Path -LiteralPath (Join-Path $dir 'dinah-extension.json') -PathType Leaf) {
      Remove-Item -LiteralPath $dir -Recurse -Force
    } elseif (Get-ChildItem -LiteralPath $dir -Force) {
      throw "$dir is not empty and holds no extension package, so the build will not overwrite it"
    }
  }
  New-Item -ItemType Directory -Force (Join-Path $dir 'bin'), (Join-Path $dir 'web') | Out-Null

  # The backends, amd64 for the three systems Dinah runs on, with the names
  # the manifest gives them.
  $previousOS = $env:GOOS
  $previousArch = $env:GOARCH
  $previousCGO = $env:CGO_ENABLED
  try {
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    foreach ($target in @(@('windows', "$binary.exe"), @('linux', $binary), @('darwin', "$binary-darwin"))) {
      $env:GOOS = $target[0]
      & go -C $repo build -trimpath -o (Join-Path $dir ('bin/' + $target[1])) "./$g/cmd/$binary"
      if ($LASTEXITCODE) { throw "Build of $binary failed for $($target[0])" }
    }
  } finally {
    $env:GOOS = $previousOS
    $env:GOARCH = $previousArch
    $env:CGO_ENABLED = $previousCGO
  }

  # The pages. Until they are written, each game has placeholders under its
  # own web folder.
  Copy-Item -Path (Join-Path $source 'web/*.html') -Destination (Join-Path $dir 'web') -Force
  Copy-Item -LiteralPath (Join-Path $repo 'LICENSE'), (Join-Path $repo 'NOTICE') -Destination $dir -Force
  [IO.File]::WriteAllText((Join-Path $dir 'THIRD-PARTY-NOTICES.txt'), ($notices -join "`n"), [Text.UTF8Encoding]::new($false))

  # The manifest, from the backend itself, then the inventory of every file
  # beside it, then the check that fails the build on any fault in either.
  $manifest = & go -C $repo run "./$g/cmd/$binary" --manifest
  if ($LASTEXITCODE) { throw "Manifest generation failed for $binary" }
  [IO.File]::WriteAllText((Join-Path $dir 'dinah-extension.json'), (($manifest -join "`n") + "`n"), [Text.UTF8Encoding]::new($false))
  & go -C $repo run ./tools/pack inventory $dir
  if ($LASTEXITCODE) { throw "Taking the inventory failed for $binary" }
  & go -C $repo run ./tools/pack check $dir
  if ($LASTEXITCODE) { throw "The package check failed for $binary" }
  $packages += $dir
}

# The build stops here, before signing.
Write-Output 'Built and checked, unsigned:'
$packages | ForEach-Object { Write-Output "  $_" }
Write-Output 'Signing is the publisher''s step. See "Signing a package" in the README.'
