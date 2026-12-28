[CmdletBinding()]
param(
    [Parameter(Mandatory = $true)]
    [ValidateSet('add-path', 'remove-path', 'install-service', 'remove-service')]
    [string]$Action,

    [Parameter(Mandatory = $true)]
    [string]$InstallDir,

    [string]$DataDir = "$env:PROGRAMDATA\DatabaseBackups",
    [string]$ServiceName = 'DatabaseBackups'
)

$ErrorActionPreference = 'Stop'

function Normalize-PathEntry {
    param([string]$Entry)
    return $Entry.Trim().TrimEnd('\').ToLowerInvariant()
}

function Broadcast-EnvironmentChange {
    $signature = @'
[DllImport("user32.dll", SetLastError = true, CharSet = CharSet.Auto)]
public static extern IntPtr SendMessageTimeout(
    IntPtr hWnd,
    uint Msg,
    UIntPtr wParam,
    string lParam,
    uint fuFlags,
    uint uTimeout,
    out UIntPtr lpdwResult
);
'@
    try {
        if (-not ([System.Management.Automation.PSTypeName]'Win32.NativeMethods').Type) {
            Add-Type -MemberDefinition $signature -Name 'NativeMethods' -Namespace 'Win32' -ErrorAction Stop | Out-Null
        }
        $HWND_BROADCAST = [IntPtr]0xffff
        $WM_SETTINGCHANGE = 0x001A
        $SMTO_ABORTIFHUNG = 0x0002
        $result = [UIntPtr]::Zero
        [Win32.NativeMethods]::SendMessageTimeout($HWND_BROADCAST, $WM_SETTINGCHANGE, [UIntPtr]::Zero, 'Environment', $SMTO_ABORTIFHUNG, 5000, [ref]$result) | Out-Null
    } catch {
        Write-Warning "Failed to broadcast environment change: $_"
    }
}

function Add-ToMachinePath {
    param([string]$Dir)
    $cleanDir = $Dir.Trim().TrimEnd('\')
    $targetNorm = Normalize-PathEntry $cleanDir

    $current = [Environment]::GetEnvironmentVariable('Path', 'Machine')
    $entries = @()
    if (-not [string]::IsNullOrEmpty($current)) {
        $entries = $current -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) }
    }

    $seen = New-Object 'System.Collections.Generic.HashSet[string]'
    $updated = New-Object 'System.Collections.Generic.List[string]'
    foreach ($entry in $entries) {
        $norm = Normalize-PathEntry $entry
        if ($seen.Add($norm)) {
            $updated.Add($entry.Trim())
        }
    }

    if ($seen.Add($targetNorm)) {
        $updated.Add($cleanDir)
        [Environment]::SetEnvironmentVariable('Path', ($updated -join ';'), 'Machine')
        Broadcast-EnvironmentChange
        Write-Host "Added $cleanDir to system PATH."
    } else {
        Write-Host "$cleanDir is already present in system PATH."
    }
}

function Remove-FromMachinePath {
    param([string]$Dir)
    $targetNorm = Normalize-PathEntry $Dir
    $current = [Environment]::GetEnvironmentVariable('Path', 'Machine')
    if ([string]::IsNullOrEmpty($current)) {
        return
    }

    $entries = $current -split ';' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) }
    $filtered = @($entries | Where-Object { (Normalize-PathEntry $_) -ne $targetNorm })

    if ($filtered.Count -ne $entries.Count) {
        [Environment]::SetEnvironmentVariable('Path', ($filtered -join ';'), 'Machine')
        Broadcast-EnvironmentChange
        Write-Host "Removed $Dir from system PATH."
    }
}

function Invoke-Nssm {
    param(
        [string]$NssmExe,
        [string[]]$Arguments,
        [switch]$IgnoreExitCode
    )
    & $NssmExe @Arguments
    if (-not $IgnoreExitCode -and $LASTEXITCODE -ne 0) {
        throw "nssm $($Arguments -join ' ') failed with exit code $LASTEXITCODE"
    }
}

function Install-SchedulerService {
    param(
        [string]$Dir,
        [string]$Data,
        [string]$Name
    )
    $cliExe = Join-Path $Dir 'dbbackup-cli.exe'
    $nssmExe = Join-Path $Dir 'nssm.exe'
    $logsDir = Join-Path $Data 'logs'
    $dbPath = Join-Path $Data 'backups.db'

    if (-not (Test-Path $cliExe)) {
        throw "CLI executable not found: $cliExe"
    }
    if (-not (Test-Path $nssmExe)) {
        throw "NSSM executable not found: $nssmExe"
    }

    New-Item -ItemType Directory -Force -Path $Data | Out-Null
    New-Item -ItemType Directory -Force -Path $logsDir | Out-Null

    Write-Host "Initializing shared service vault and database at $Data..."
    & $cliExe vault init --dir "$Data"
    if ($LASTEXITCODE -ne 0) {
        throw "dbbackup-cli vault init failed with exit code $LASTEXITCODE"
    }

    # Locale-independent well-known SIDs:
    # *S-1-5-18     = SYSTEM
    # *S-1-5-32-544 = Administrators
    # *S-1-5-32-545 = Users (Modify so desktop UI & CLI share the DB and vault.key)
    & icacls "$Data" /inheritance:r /grant "*S-1-5-18:(OI)(CI)F" /grant "*S-1-5-32-544:(OI)(CI)F" /grant "*S-1-5-32-545:(OI)(CI)M" | Out-Null
    if ($LASTEXITCODE -ne 0) {
        throw "icacls failed with exit code $LASTEXITCODE"
    }

    # Stop and remove any previous installation for a clean upgrade.
    $existing = Get-Service -Name $Name -ErrorAction SilentlyContinue
    if ($null -ne $existing) {
        Write-Host "Stopping and replacing existing service $Name..."
        Invoke-Nssm -NssmExe $nssmExe -Arguments @('stop', $Name) -IgnoreExitCode
        Start-Sleep -Milliseconds 500
        Invoke-Nssm -NssmExe $nssmExe -Arguments @('remove', $Name, 'confirm') -IgnoreExitCode
        Start-Sleep -Milliseconds 500
    }

    Write-Host "Installing Windows service $Name via NSSM..."
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('install', $Name, $cliExe, '--db', $dbPath, 'daemon')
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('set', $Name, 'DisplayName', 'Database Backups Scheduler')
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('set', $Name, 'Description', 'Automated verified MySQL/MariaDB backup scheduler')
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('set', $Name, 'AppDirectory', $Dir)
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('set', $Name, 'Start', 'SERVICE_AUTO_START')
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('set', $Name, 'AppStdout', (Join-Path $logsDir 'service.log'))
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('set', $Name, 'AppStderr', (Join-Path $logsDir 'service-error.log'))
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('set', $Name, 'AppRotateFiles', '1')
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('set', $Name, 'AppRotateOnline', '1')
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('set', $Name, 'AppRotateBytes', '5242880')
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('set', $Name, 'AppExit', 'Default', 'Restart')
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('set', $Name, 'AppRestartDelay', '5000')
    Invoke-Nssm -NssmExe $nssmExe -Arguments @('start', $Name)
    Write-Host "Service $Name installed and started."
}

function Remove-SchedulerService {
    param(
        [string]$Dir,
        [string]$Name
    )
    $existing = Get-Service -Name $Name -ErrorAction SilentlyContinue
    if ($null -eq $existing) {
        return
    }

    $nssmExe = Join-Path $Dir 'nssm.exe'
    if (Test-Path $nssmExe) {
        Invoke-Nssm -NssmExe $nssmExe -Arguments @('stop', $Name) -IgnoreExitCode
        Start-Sleep -Milliseconds 500
        Invoke-Nssm -NssmExe $nssmExe -Arguments @('remove', $Name, 'confirm') -IgnoreExitCode
    } else {
        Stop-Service -Name $Name -Force -ErrorAction SilentlyContinue
        & sc.exe delete $Name | Out-Null
    }
    Write-Host "Service $Name removed (data preserved)."
}

switch ($Action) {
    'add-path' {
        Add-ToMachinePath -Dir $InstallDir
    }
    'remove-path' {
        Remove-FromMachinePath -Dir $InstallDir
    }
    'install-service' {
        Install-SchedulerService -Dir $InstallDir -Data $DataDir -Name $ServiceName
    }
    'remove-service' {
        Remove-SchedulerService -Dir $InstallDir -Name $ServiceName
    }
}
