# Copyright (c) 2026 muxd.sh by Bata Labs
# SPDX-License-Identifier: MIT

# muxd installer for Windows
# Usage: irm https://raw.githubusercontent.com/batalabs/muxd/main/install.ps1 | iex

$ErrorActionPreference = "Stop"

$repo = "batalabs/muxd"
$installDir = "$env:LOCALAPPDATA\muxd"

# Detect architecture
$arch = if ([Environment]::Is64BitOperatingSystem) {
    if ($env:PROCESSOR_ARCHITECTURE -eq "ARM64") { "arm64" } else { "amd64" }
} else {
    Write-Error "32-bit Windows is not supported."
    exit 1
}

$suffix = "windows-$arch.exe"

# Get latest version
if ($env:MUXD_VERSION) {
    $version = $env:MUXD_VERSION
    # muxd release tags are v-prefixed. If the user (or a stale env var)
    # supplied a bare semver like '0.53.2', normalize it so the asset URL
    # resolves instead of 404ing into an HTML wrapper page.
    if ($version -notmatch '^v' -and $version -match '^\d') {
        Write-Host "Note: MUXD_VERSION='$version' has no 'v' prefix; using 'v$version'."
        $version = "v$version"
    }
} else {
    $release = Invoke-RestMethod "https://api.github.com/repos/$repo/releases/latest"
    $version = $release.tag_name
    if (-not $version) {
        Write-Error "Failed to fetch latest version."
        exit 1
    }
}

$baseUrl = "https://github.com/$repo/releases/download/$version"
$binaries = @("muxd")

Write-Host "Installing muxd $version (windows/$arch)..."

# Create install directory
if (-not (Test-Path $installDir)) {
    New-Item -ItemType Directory -Path $installDir -Force | Out-Null
}

foreach ($bin in $binaries) {
    $url = "$baseUrl/$bin-$suffix"
    $dest = "$installDir\$bin.exe"

    Write-Host "  downloading $bin..."

    $tmp = Join-Path $env:TEMP "$bin-download.exe"
    try {
        Invoke-WebRequest -Uri $url -OutFile $tmp -UseBasicParsing -ErrorAction Stop
    } catch {
        Remove-Item $tmp -Force -ErrorAction SilentlyContinue
        Write-Error "Failed to download $bin from $url`n$($_.Exception.Message)"
        exit 1
    }

    # GitHub will sometimes return an HTML page (404 wrapper, login redirect)
    # with status 200 when an asset URL doesn't exist. Verify the downloaded
    # file actually starts with the Windows PE magic number 'MZ' (0x4D 0x5A)
    # so we fail loudly instead of writing an HTML page to disk and pretending
    # the install succeeded.
    $bytes = [System.IO.File]::ReadAllBytes($tmp)
    if ($bytes.Length -lt 2 -or $bytes[0] -ne 0x4D -or $bytes[1] -ne 0x5A) {
        Remove-Item $tmp -Force -ErrorAction SilentlyContinue
        Write-Error "Download for $bin from $url is not a Windows executable (got HTML or other content). If MUXD_VERSION is set, verify it matches a real release tag (release tags are usually prefixed with 'v')."
        exit 1
    }

    # Stop any running process so the executable is not locked
    Get-Process -Name $bin -ErrorAction SilentlyContinue |
        Where-Object { $_.Path -eq $dest } | Stop-Process -Force

    # Replace the existing binary
    if (Test-Path $dest) {
        $old = "$installDir\$bin.old.exe"
        if (Test-Path $old) { Remove-Item $old -Force }
        Rename-Item -Path $dest -NewName "$bin.old.exe" -Force
    }
    Move-Item -Path $tmp -Destination $dest -Force
    if (Test-Path "$installDir\$bin.old.exe") {
        Remove-Item "$installDir\$bin.old.exe" -Force -ErrorAction SilentlyContinue
    }
}

# Add to PATH if not already there
$userPath = [Environment]::GetEnvironmentVariable("Path", "User")
if ($userPath -notlike "*$installDir*") {
    [Environment]::SetEnvironmentVariable("Path", "$userPath;$installDir", "User")
    Write-Host "  Added $installDir to PATH (restart your terminal to use muxd)"
}

Write-Host ""
Write-Host "muxd $version installed successfully!"
Write-Host ""
Write-Host "Installed: $($binaries -join ', ')"
Write-Host ""
Write-Host "Quick start:"
Write-Host "  muxd                  # choose a Hub and open the terminal"
Write-Host "  muxd dashboard        # open the local dashboard"
