[CmdletBinding()]
param(
    [string]$Version = '0.3.1',
    [switch]$SkipBuild
)

$ErrorActionPreference = 'Stop'

$RepoRoot = (Resolve-Path (Join-Path $PSScriptRoot '..')).Path
$BinDir = Join-Path $RepoRoot 'build\bin'
$DistDir = Join-Path $RepoRoot 'dist'
$CacheDir = Join-Path $RepoRoot '.cache\nssm'
$NssmZip = Join-Path $CacheDir 'nssm-2.24.zip'
$NssmExtractDir = Join-Path $CacheDir 'extract'
$NssmExe = Join-Path $NssmExtractDir 'nssm-2.24\win64\nssm.exe'
$NssmUrls = @(
    'https://nssm.cc/release/nssm-2.24.zip',
    'https://web.archive.org/web/20240101000000id_/https://nssm.cc/release/nssm-2.24.zip'
)
$NssmExpectedSha256 = '727d1e42275c605e0f04aba98095c38a8e1e46def453cdffce42869428aa6743'

function Resolve-WailsExe {
    $cmd = Get-Command wails -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    $goBin = Join-Path $env:USERPROFILE 'go\bin\wails.exe'
    if (Test-Path $goBin) { return $goBin }
    throw 'Wails CLI not found. Install with: go install github.com/wailsapp/wails/v2/cmd/wails@latest'
}

function Resolve-MakensisExe {
    $cmd = Get-Command makensis -ErrorAction SilentlyContinue
    if ($cmd) { return $cmd.Source }
    foreach ($candidate in @(
        'C:\Program Files (x86)\NSIS\makensis.exe',
        'C:\Program Files\NSIS\makensis.exe'
    )) {
        if (Test-Path $candidate) { return $candidate }
    }
    throw 'NSIS makensis.exe not found. Install NSIS via winget (winget install NSIS.NSIS) or choco (choco install nsis).'
}

function Write-Sha256File {
    param([string]$FilePath)
    $fileName = Split-Path -Leaf $FilePath
    $hash = (Get-FileHash -Path $FilePath -Algorithm SHA256).Hash.ToLowerInvariant()
    "$hash  $fileName`n" | Out-File -FilePath "$FilePath.sha256" -Encoding ascii -NoNewline
}

Push-Location $RepoRoot
try {
    New-Item -ItemType Directory -Force -Path $BinDir, $DistDir, $CacheDir | Out-Null

    if (-not $SkipBuild) {
        $sha = (git rev-parse --short HEAD).Trim()
        $date = (Get-Date).ToUniversalTime().ToString('yyyy-MM-ddTHH:mm:ssZ')
        $ldflags = "-s -w -X github.com/ManveruPL/Database-Backups/internal/version.Version=$Version -X github.com/ManveruPL/Database-Backups/internal/version.Commit=$sha -X github.com/ManveruPL/Database-Backups/internal/version.BuildDate=$date"

        $wailsExe = Resolve-WailsExe
        Write-Host "Building GUI with $wailsExe..."
        & $wailsExe build -platform windows/amd64 -ldflags "$ldflags"
        if ($LASTEXITCODE -ne 0) {
            throw "wails build failed with exit code $LASTEXITCODE"
        }

        Write-Host "Building CLI..."
        go build -ldflags "$ldflags" -o (Join-Path $BinDir 'dbbackup-cli.exe') .\cmd\dbbackup-cli
        if ($LASTEXITCODE -ne 0) {
            throw "go build dbbackup-cli failed with exit code $LASTEXITCODE"
        }
    }

    # Ensure NSSM binary is cached and SHA256-verified (with retry + mirror fallback).
    if (-not (Test-Path $NssmZip)) {
        $downloaded = $false
        foreach ($url in $NssmUrls) {
            for ($attempt = 1; $attempt -le 2; $attempt++) {
                try {
                    Write-Host "Downloading NSSM 2.24 (attempt $attempt) from $url..."
                    Invoke-WebRequest -Uri $url -OutFile $NssmZip -TimeoutSec 30
                    $actualHash = (Get-FileHash -Path $NssmZip -Algorithm SHA256).Hash.ToLowerInvariant()
                    if ($actualHash -ne $NssmExpectedSha256) {
                        Remove-Item -Force $NssmZip -ErrorAction SilentlyContinue
                        throw "SHA256 mismatch: expected $NssmExpectedSha256, got $actualHash"
                    }
                    $downloaded = $true
                    break
                } catch {
                    Write-Warning "NSSM download failed from $url (attempt $attempt): $_"
                    Remove-Item -Force $NssmZip -ErrorAction SilentlyContinue
                    Start-Sleep -Seconds 5
                }
            }
            if ($downloaded) { break }
        }
        if (-not $downloaded) {
            throw "Failed to download and verify NSSM 2.24 from all configured mirrors."
        }
    }
    $actualHash = (Get-FileHash -Path $NssmZip -Algorithm SHA256).Hash.ToLowerInvariant()
    if ($actualHash -ne $NssmExpectedSha256) {
        Remove-Item -Force $NssmZip
        throw "NSSM SHA256 mismatch: expected $NssmExpectedSha256, got $actualHash"
    }
    if (-not (Test-Path $NssmExe)) {
        New-Item -ItemType Directory -Force -Path $NssmExtractDir | Out-Null
        Expand-Archive -Path $NssmZip -DestinationPath $NssmExtractDir -Force
    }

    # Build portable ZIP archive.
    $zipPath = Join-Path $DistDir "database-backups-$Version-windows-amd64.zip"
    Write-Host "Packaging portable archive: $zipPath"
    Compress-Archive -Path (Join-Path $BinDir 'database-backups.exe'), (Join-Path $BinDir 'dbbackup-cli.exe') -DestinationPath $zipPath -Force
    Write-Sha256File -FilePath $zipPath

    # Build NSIS installer.
    $makensis = Resolve-MakensisExe
    $installerPath = Join-Path $DistDir "database-backups-$Version-windows-amd64-setup.exe"
    $nsiScript = Join-Path $RepoRoot 'build\windows\installer\database-backups.nsi'
    $licenseFile = Join-Path $RepoRoot 'LICENSE'
    $iconFile = Join-Path $RepoRoot 'build\windows\icon.ico'

    Write-Host "Building NSIS installer with $makensis..."
    & $makensis `
        /V2 `
        "/DAPP_VERSION=$Version" `
        "/DBIN_DIR=$BinDir" `
        "/DNSSM_EXE=$NssmExe" `
        "/DLICENSE_FILE=$licenseFile" `
        "/DICON_FILE=$iconFile" `
        "/DOUT_FILE=$installerPath" `
        $nsiScript
    if ($LASTEXITCODE -ne 0) {
        throw "makensis failed with exit code $LASTEXITCODE"
    }
    Write-Sha256File -FilePath $installerPath

    Write-Host ""
    Write-Host "Windows artifacts created:"
    Get-Item $installerPath, "$installerPath.sha256", $zipPath, "$zipPath.sha256" | Select-Object Name, Length
} finally {
    Pop-Location
}
