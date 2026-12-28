$ErrorActionPreference = 'Stop'

$RepoRoot = Resolve-Path (Join-Path $PSScriptRoot "..")
$CliExe = Join-Path $RepoRoot "dbbackup-cli.exe"
if (-not (Test-Path $CliExe)) {
    throw "dbbackup-cli.exe not found at $CliExe. Build it first with: go build -o dbbackup-cli.exe ./cmd/dbbackup-cli"
}

$TmpDir = Join-Path $env:TEMP ("netivo-e2e-" + [guid]::NewGuid().ToString("N"))
$DbPath = Join-Path $TmpDir "e2e.db"
$DestDir = Join-Path $TmpDir "backups"
$KeyPath = Join-Path $TmpDir "id_ed25519"
New-Item -ItemType Directory -Force -Path $TmpDir | Out-Null
New-Item -ItemType Directory -Force -Path $DestDir | Out-Null

$env:NETIVO_VAULT_PASSPHRASE = "e2e-test-passphrase"
$DbPass = 's3cr3t!''"$&;'
$SshPass = 'ssh-test-pass'
$KeyPass = 'e2e-key-pass-123'

function Assert-ExitZero([string]$Label) {
    if ($LASTEXITCODE -ne 0) {
        throw "$Label failed with exit code $LASTEXITCODE"
    }
}

try {
    Write-Host "=== [1/6] Generating ephemeral passphrase-protected Ed25519 SSH key & installing in netivo-test-ssh ==="
    ssh-keygen -t ed25519 -N $KeyPass -f $KeyPath -C "netivo-e2e" | Out-Null
    Assert-ExitZero "ssh-keygen"
    $PubKey = (Get-Content "$KeyPath.pub" -Raw).Trim()
    docker exec netivo-test-ssh sh -c "mkdir -p /home/backup/.ssh && printf '%s\n' '$PubKey' > /home/backup/.ssh/authorized_keys && chown -R backup:backup /home/backup/.ssh && chmod 700 /home/backup/.ssh && chmod 600 /home/backup/.ssh/authorized_keys"
    Assert-ExitZero "install authorized_keys"

    Write-Host "=== [2/6] Adding ssh_stream (password auth) & ssh_sftp (key auth) profiles ==="
    & $CliExe --db $DbPath profile add `
        --name "e2e-ssh-stream" `
        --mode ssh_stream `
        --db-host mysql-source --db-port 3306 --db-name wp_test --db-user wp_user --db-pass $DbPass `
        --ssh-host 127.0.0.1 --ssh-port 2222 --ssh-user backup --ssh-auth password --ssh-pass $SshPass `
        --dest $DestDir --retention 2 --gzip-level 3
    Assert-ExitZero "profile add e2e-ssh-stream"

    & $CliExe --db $DbPath profile add `
        --name "e2e-ssh-sftp" `
        --mode ssh_sftp `
        --db-host mysql-source --db-port 3306 --db-name wp_test --db-user wp_user --db-pass $DbPass `
        --ssh-host 127.0.0.1 --ssh-port 2222 --ssh-user backup --ssh-auth key --ssh-key $KeyPath --ssh-key-pass $KeyPass `
        --dest $DestDir --retention 2 --gzip-level 1
    Assert-ExitZero "profile add e2e-ssh-sftp"

    & $CliExe --db $DbPath list
    Assert-ExitZero "cli list"

    Write-Host "=== [3/6] Running categorized connection tests ==="
    & $CliExe --db $DbPath test "e2e-ssh-stream"
    Assert-ExitZero "test e2e-ssh-stream"
    & $CliExe --db $DbPath test "e2e-ssh-sftp"
    Assert-ExitZero "test e2e-ssh-sftp"

    Write-Host "=== [4/6] Running ssh_stream & ssh_sftp backups and checking temp hygiene ==="
    & $CliExe --db $DbPath run "e2e-ssh-stream"
    Assert-ExitZero "run e2e-ssh-stream"
    & $CliExe --db $DbPath run "e2e-ssh-sftp"
    Assert-ExitZero "run e2e-ssh-sftp"

    $PartFiles = Get-ChildItem -Recurse -Path $DestDir -Filter "*.part"
    if ($PartFiles.Count -ne 0) {
        throw "Found leftover .part files: $($PartFiles.FullName -join ', ')"
    }
    $RemoteLeftovers = (docker exec netivo-test-ssh sh -c "ls -A /home/backup/tmp 2>/dev/null" | Out-String).Trim()
    if ($RemoteLeftovers -ne "") {
        throw "Found leftover remote temp files in /home/backup/tmp: $RemoteLeftovers"
    }

    Write-Host "=== [5/6] Restoring both .sql.gz dumps into mysql-restore & verifying UTF-8/emoji/hex ==="
    $SrcPosts = (docker exec netivo-test-mysql-source mysql -uroot -prootpass --default-character-set=utf8mb4 wp_test -N -B -e "SELECT id, HEX(post_title), HEX(post_content), HEX(meta_serialized) FROM wp_posts ORDER BY id;" | Out-String).Trim()
    $SrcBlobs = (docker exec netivo-test-mysql-source mysql -uroot -prootpass wp_test -N -B -e "SELECT id, HEX(payload) FROM wp_blobs ORDER BY id;" | Out-String).Trim()
    $SrcTriggers = (docker exec netivo-test-mysql-source mysql -uroot -prootpass wp_test -N -B -e "SELECT TRIGGER_NAME FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA='wp_test';" | Out-String).Trim()

    foreach ($ProfileDir in @("e2e-ssh-stream", "e2e-ssh-sftp")) {
        $Archive = Get-ChildItem -Path (Join-Path $DestDir $ProfileDir) -Filter "*.sql.gz" | Sort-Object LastWriteTime -Descending | Select-Object -First 1
        if (-not $Archive) {
            throw "No .sql.gz backup found for $ProfileDir"
        }
        $RestoreDb = "restore_" + ($ProfileDir -replace '-', '_')
        docker exec netivo-test-mysql-restore mysql -uroot -prootpass -e "DROP DATABASE IF EXISTS $RestoreDb; CREATE DATABASE $RestoreDb CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;"
        Assert-ExitZero "create $RestoreDb"

        # Decompress with .NET GZipStream (binary-safe, zero Windows CRLF/encoding mangling) and pipe raw bytes into docker exec
        $Stream = [System.IO.File]::OpenRead($Archive.FullName)
        $Gz = New-Object System.IO.Compression.GZipStream($Stream, [System.IO.Compression.CompressionMode]::Decompress)
        $Ms = New-Object System.IO.MemoryStream
        $Gz.CopyTo($Ms)
        $Gz.Close()
        $Stream.Close()
        $TmpSql = Join-Path $TmpDir "$RestoreDb.sql"
        [System.IO.File]::WriteAllBytes($TmpSql, $Ms.ToArray())
        $Ms.Close()

        docker cp $TmpSql "netivo-test-mysql-restore:/tmp/$RestoreDb.sql" | Out-Null
        Assert-ExitZero "docker cp $RestoreDb.sql"
        docker exec netivo-test-mysql-restore sh -c "mysql -uroot -prootpass --default-character-set=utf8mb4 $RestoreDb < /tmp/$RestoreDb.sql && rm -f /tmp/$RestoreDb.sql"
        Assert-ExitZero "restore $RestoreDb"

        $DstPosts = (docker exec netivo-test-mysql-restore mysql -uroot -prootpass --default-character-set=utf8mb4 $RestoreDb -N -B -e "SELECT id, HEX(post_title), HEX(post_content), HEX(meta_serialized) FROM wp_posts ORDER BY id;" | Out-String).Trim()
        $DstBlobs = (docker exec netivo-test-mysql-restore mysql -uroot -prootpass $RestoreDb -N -B -e "SELECT id, HEX(payload) FROM wp_blobs ORDER BY id;" | Out-String).Trim()
        $DstTriggers = (docker exec netivo-test-mysql-restore mysql -uroot -prootpass $RestoreDb -N -B -e "SELECT TRIGGER_NAME FROM information_schema.TRIGGERS WHERE TRIGGER_SCHEMA='$RestoreDb';" | Out-String).Trim()

        if ($SrcPosts -ne $DstPosts) {
            throw "wp_posts UTF-8/emoji mismatch after restoring $ProfileDir!"
        }
        if ($SrcBlobs -ne $DstBlobs) {
            throw "wp_blobs binary mismatch after restoring $ProfileDir!"
        }
        if ($SrcTriggers -ne $DstTriggers) {
            throw "Triggers mismatch after restoring $ProfileDir! src='$SrcTriggers' dst='$DstTriggers'"
        }
        Write-Host "  [VERIFIED] $ProfileDir restored byte-identically (UTF-8, emojis, binary blobs, triggers)"
    }

    Write-Host "=== [6/6] Running --all twice more to verify retention pruning (keep last 2) ==="
    Start-Sleep -Milliseconds 1200
    & $CliExe --db $DbPath run --all
    Assert-ExitZero "run --all (2nd)"
    Start-Sleep -Milliseconds 1200
    & $CliExe --db $DbPath run --all
    Assert-ExitZero "run --all (3rd)"

    foreach ($ProfileDir in @("e2e-ssh-stream", "e2e-ssh-sftp")) {
        $Count = (Get-ChildItem -Path (Join-Path $DestDir $ProfileDir) -Filter "*.sql.gz").Count
        if ($Count -ne 2) {
            throw "Expected exactly 2 retained .sql.gz files for $ProfileDir, found $Count"
        }
        Write-Host "  [VERIFIED] $ProfileDir retained $Count .sql.gz files (oldest pruned)"
    }

    & $CliExe --db $DbPath history --limit 10
    Assert-ExitZero "cli history"

    Write-Host "`nALL CLI E2E USAGE TESTS PASSED!" -ForegroundColor Green
} finally {
    Remove-Item Env:\NETIVO_VAULT_PASSPHRASE -ErrorAction SilentlyContinue
    Remove-Item -Recurse -Force $TmpDir -ErrorAction SilentlyContinue
}
