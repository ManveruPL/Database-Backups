package restore

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/backup"
	"github.com/ManveruPL/Database-Backups/internal/models"
)

// TestTarget runs categorized pre-flight checks against a restore target (SSH, client tools,
// MySQL auth & version, target DB existence & table count, and compatibility warnings).
// For custom ad-hoc targets, hkOpts.OnPinFingerprint should be nil so nothing is persisted.
func TestTarget(
	ctx context.Context,
	target resolvedTarget,
	mysqlBinOverride string,
	configuredDumpPath string,
	hkOpts backup.HostKeyOptions,
	inspectRes *models.BackupInspectResult,
) *models.RestoreTargetCheckResult {
	res := &models.RestoreTargetCheckResult{Success: true}
	addStep := func(step models.TestStepResult) {
		res.Steps = append(res.Steps, step)
		if !step.Passed {
			res.Success = false
		}
	}

	var runSQL func(dbName, stmt string) (string, error)

	if target.Profile.TransferMode != models.TransferModeDirect {
		// Step 1: SSH connectivity & auth
		conn, err := backup.DialSSH(ctx, target.Profile, target.Secrets, hkOpts)
		if err != nil {
			addStep(models.TestStepResult{Name: "ssh", Passed: false, Message: backup.CategorizeSSHError(err)})
			return res
		}
		defer conn.Close()
		res.HostKeyFP = conn.PinnedFingerprint
		addStep(models.TestStepResult{
			Name:    "ssh",
			Passed:  true,
			Message: fmt.Sprintf("Connected to %s:%d as %s", target.Profile.SSHHost, target.Profile.SSHPort, target.Profile.SSHUser),
		})

		// Step 2: Remote mysql/mariadb and gunzip/gzip probe
		probeOut, probeErr, err := backup.RunSSHCommand(ctx, conn.Client, buildRemoteRestoreProbeCommand(), "")
		if err != nil {
			addStep(models.TestStepResult{Name: "tools", Passed: false, Message: fmt.Sprintf("Probe failed: %v (%s)", err, strings.TrimSpace(probeErr))})
			return res
		}
		caps, err := parseRemoteRestoreProbe(probeOut)
		if err != nil {
			addStep(models.TestStepResult{Name: "tools", Passed: false, Message: err.Error()})
			return res
		}
		addStep(models.TestStepResult{
			Name:    "tools",
			Passed:  true,
			Message: fmt.Sprintf("Found %s and %s (%s)", caps.CLIBin, caps.GunzipCmd, caps.CLIVer),
		})

		runSQL = func(dbName, stmt string) (string, error) {
			return execRemoteSQLWithConn(ctx, conn, caps, target.Profile, target.Secrets, dbName, stmt)
		}
	} else {
		// Step 1 (Direct): Local mysql/mariadb client
		mysqlBin, err := findLocalMySQLBinary(mysqlBinOverride, configuredDumpPath)
		if err != nil {
			addStep(models.TestStepResult{Name: "tools", Passed: false, Message: err.Error()})
			return res
		}
		verCtx, verCancel := context.WithTimeout(ctx, 10*time.Second)
		verOut, _ := exec.CommandContext(verCtx, mysqlBin, "--version").CombinedOutput()
		verCancel()
		addStep(models.TestStepResult{
			Name:    "tools",
			Passed:  true,
			Message: fmt.Sprintf("Found %s (%s)", mysqlBin, strings.TrimSpace(string(verOut))),
		})

		runSQL = func(dbName, stmt string) (string, error) {
			return execTargetSQL(ctx, target, dbName, stmt, mysqlBinOverride, configuredDumpPath, hkOpts)
		}
	}

	// Step 3: MySQL auth & server version (no database selected so missing DBs still pass auth)
	verOut, err := runSQL("", "SELECT VERSION();")
	if err != nil {
		addStep(models.TestStepResult{Name: "mysql", Passed: false, Message: fmt.Sprintf("Authentication or connection failed: %v", err)})
		return res
	}
	res.ServerVersion = strings.TrimSpace(verOut)
	res.IsMariaDB = strings.Contains(strings.ToLower(res.ServerVersion), "mariadb")
	addStep(models.TestStepResult{
		Name:    "mysql",
		Passed:  true,
		Message: fmt.Sprintf("Authenticated successfully (%s)", res.ServerVersion),
	})

	// Step 4: Target database existence and existing table count
	exists, existingTables, err := checkDBStatusWithSQL(runSQL, target.Profile.DBName)
	if err != nil {
		addStep(models.TestStepResult{
			Name:    "target_db",
			Passed:  true,
			Message: fmt.Sprintf("Could not inspect database %q via information_schema", target.Profile.DBName),
			Warning: err.Error(),
		})
	} else {
		res.TargetExists = exists
		res.ExistingTables = existingTables
		if !exists {
			addStep(models.TestStepResult{
				Name:    "target_db",
				Passed:  true,
				Message: fmt.Sprintf("Database %q does not exist yet", target.Profile.DBName),
				Warning: "Enable 'Create DB if missing' to create it automatically before restore",
			})
		} else if existingTables > 0 {
			addStep(models.TestStepResult{
				Name:    "target_db",
				Passed:  true,
				Message: fmt.Sprintf("Database %q exists with %d table(s)", target.Profile.DBName, existingTables),
				Warning: "Target database is non-empty — consider enabling a safety backup and/or 'Drop existing tables'",
			})
		} else {
			addStep(models.TestStepResult{
				Name:    "target_db",
				Passed:  true,
				Message: fmt.Sprintf("Database %q exists and is empty", target.Profile.DBName),
			})
		}
	}

	// Step 5: Compatibility notes when an inspected backup is available
	if inspectRes != nil {
		var notes []string
		if inspectRes.HasMariaDBSandbox && !res.IsMariaDB {
			notes = append(notes, "Backup has MariaDB sandbox mode header but target is MySQL — enable 'Strip MariaDB sandbox'")
		}
		if inspectRes.HasDefiner {
			notes = append(notes, "Backup contains DEFINER clauses — enable 'Strip DEFINER' for cross-server or different-user restores")
		}
		if inspectRes.HasGTIDPurged {
			notes = append(notes, "Backup contains GTID_PURGED/SQL_LOG_BIN statements — enable 'Strip GTID' on non-SUPER accounts")
		}
		if len(notes) > 0 {
			addStep(models.TestStepResult{
				Name:    "compatibility",
				Passed:  true,
				Message: strings.Join(notes, "; "),
				Warning: strings.Join(notes, "; "),
			})
		}
	}

	return res
}
