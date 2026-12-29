package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ManveruPL/Database-Backups/internal/models"
)

// CategorizeSSHError formats common SSH connection, auth, and host-key errors for users.
func CategorizeSSHError(err error) string {
	var mismatch *HostKeyMismatchError
	if errors.As(err, &mismatch) {
		return mismatch.Error()
	}
	msg := err.Error()
	lower := strings.ToLower(msg)
	switch {
	case strings.Contains(lower, "connection refused"):
		return fmt.Sprintf("SSH port refused connection (%s)", msg)
	case strings.Contains(lower, "unable to authenticate") || strings.Contains(lower, "no supported methods remain"):
		return fmt.Sprintf("SSH authentication rejected — check username, password, or key (%s)", msg)
	case strings.Contains(lower, "parse ssh private key"):
		return fmt.Sprintf("SSH private key invalid or wrong passphrase (%s)", msg)
	case strings.Contains(lower, "i/o timeout") || strings.Contains(lower, "deadline exceeded"):
		return fmt.Sprintf("SSH host unreachable or timed out (%s)", msg)
	default:
		return msg
	}
}

// TestConnection runs categorized sequential checks for SSH, dump/gzip tools,
// MySQL `SELECT 1;` (validated strictly by exit code and output, ignoring benign stderr warnings),
// and local destination writability.
func TestConnection(
	ctx context.Context,
	p models.Profile,
	secrets models.ProfileSecrets,
	settings models.AppSettings,
	hkOpts HostKeyOptions,
) *models.ConnectionTestResult {
	res := &models.ConnectionTestResult{Success: true}
	addStep := func(step models.TestStepResult) {
		res.Steps = append(res.Steps, step)
		if !step.Passed {
			res.Success = false
		}
	}

	if p.TransferMode != models.TransferModeDirect {
		// Step 1: SSH connectivity & auth
		conn, err := DialSSH(ctx, p, secrets, hkOpts)
		if err != nil {
			addStep(models.TestStepResult{Name: "ssh", Passed: false, Message: CategorizeSSHError(err)})
			return res
		}
		defer conn.Close()
		res.HostKeyFP = conn.PinnedFingerprint
		addStep(models.TestStepResult{
			Name:    "ssh",
			Passed:  true,
			Message: fmt.Sprintf("Connected to %s:%d as %s", p.SSHHost, p.SSHPort, p.SSHUser),
		})

		// Step 2: Remote tools check
		probeOut, probeErr, err := RunSSHCommand(ctx, conn.Client, BuildRemoteProbeCommand(), "")
		if err != nil {
			addStep(models.TestStepResult{Name: "remote_tools", Passed: false, Message: fmt.Sprintf("Probe failed: %v (%s)", err, strings.TrimSpace(probeErr))})
			return res
		}
		caps, hasGzip, err := ParseRemoteProbe(probeOut)
		if err != nil {
			addStep(models.TestStepResult{Name: "remote_tools", Passed: false, Message: err.Error()})
			return res
		}
		if !hasGzip {
			addStep(models.TestStepResult{Name: "remote_tools", Passed: false, Message: "gzip not found in remote PATH"})
			return res
		}
		res.DumpBinary = caps.Binary
		res.DumpVersion = caps.VersionRaw
		step := models.TestStepResult{
			Name:    "remote_tools",
			Passed:  true,
			Message: fmt.Sprintf("Found %s and gzip (%s)", caps.Binary, caps.VersionRaw),
		}
		if p.DumpRoutines {
			step.Warning = "--routines is enabled; ensure the DB user has SHOW_ROUTINE / mysql.proc SELECT privileges on shared hosting"
		}
		addStep(step)

		// Step 3: MySQL SELECT 1; check (exit code + output only)
		if secrets.DBPassword != "" {
			if err := ValidatePasswordForStdin(secrets.DBPassword); err != nil {
				addStep(models.TestStepResult{Name: "mysql", Passed: false, Message: err.Error()})
				return res
			}
		}
		mysqlCmd, err := BuildMySQLTestCommand(p, secrets.DBPassword != "")
		if err != nil {
			addStep(models.TestStepResult{Name: "mysql", Passed: false, Message: err.Error()})
			return res
		}
		out, stderr, err := RunSSHCommand(ctx, conn.Client, mysqlCmd, secrets.DBPassword)
		if err != nil {
			addStep(models.TestStepResult{
				Name:    "mysql",
				Passed:  false,
				Message: fmt.Sprintf("Query failed: %v (%s)", err, strings.TrimSpace(stderr)),
			})
		} else if !strings.Contains(strings.TrimSpace(out), "1") {
			addStep(models.TestStepResult{
				Name:    "mysql",
				Passed:  false,
				Message: fmt.Sprintf("Unexpected SELECT 1 output: %q", strings.TrimSpace(out)),
			})
		} else {
			addStep(models.TestStepResult{
				Name:    "mysql",
				Passed:  true,
				Message: fmt.Sprintf("SELECT 1 succeeded on %s:%d/%s", p.DBHost, p.DBPort, p.DBName),
			})
		}
	} else {
		// Direct mode Step 1: Local tools check
		binPath, err := FindLocalDumpBinary(settings.MysqldumpPath)
		if err != nil {
			addStep(models.TestStepResult{Name: "local_tools", Passed: false, Message: err.Error()})
			return res
		}
		caps := probeLocalDumpBinary(ctx, binPath)
		res.DumpBinary = binPath
		res.DumpVersion = caps.VersionRaw
		step := models.TestStepResult{
			Name:    "local_tools",
			Passed:  true,
			Message: fmt.Sprintf("Found %s (%s)", binPath, caps.VersionRaw),
		}
		if p.DumpRoutines {
			step.Warning = "--routines is enabled; ensure the DB user has SHOW_ROUTINE / mysql.proc SELECT privileges"
		}
		addStep(step)

		// Direct mode Step 2: Local mysql client SELECT 1; check
		mysqlBin, err := FindLocalMySQLBinary()
		if err != nil {
			addStep(models.TestStepResult{Name: "mysql", Passed: false, Message: err.Error()})
		} else {
			queryCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(queryCtx, mysqlBin,
				"-h", p.DBHost,
				"-P", strconv.Itoa(p.DBPort),
				"-u", p.DBUser,
				"-N", "-B", "-e", "SELECT 1;",
				p.DBName,
			)
			cmd.Env = EnvWithMySQLPassword(secrets.DBPassword)
			outBuf := &boundedBuffer{max: 4096}
			errBuf := &boundedBuffer{max: maxStderrBytes}
			cmd.Stdout = outBuf
			cmd.Stderr = errBuf
			err := cmd.Run()
			if err != nil {
				addStep(models.TestStepResult{
					Name:    "mysql",
					Passed:  false,
					Message: fmt.Sprintf("Query failed: %v (%s)", err, strings.TrimSpace(errBuf.String())),
				})
			} else if !strings.Contains(strings.TrimSpace(outBuf.String()), "1") {
				addStep(models.TestStepResult{
					Name:    "mysql",
					Passed:  false,
					Message: fmt.Sprintf("Unexpected SELECT 1 output: %q", strings.TrimSpace(outBuf.String())),
				})
			} else {
				addStep(models.TestStepResult{
					Name:    "mysql",
					Passed:  true,
					Message: fmt.Sprintf("SELECT 1 succeeded on %s:%d/%s", p.DBHost, p.DBPort, p.DBName),
				})
			}
		}
	}

	// Final step: Local destination volume & writability check
	if err := checkLocalDestWritable(p.LocalDest); err != nil {
		addStep(models.TestStepResult{Name: "local_dest", Passed: false, Message: err.Error()})
	} else {
		addStep(models.TestStepResult{Name: "local_dest", Passed: true, Message: fmt.Sprintf("Destination %s is writable", p.LocalDest)})
	}
	return res
}

func checkLocalDestWritable(localDest string) error {
	if err := CheckDestinationRoot(localDest); err != nil {
		return err
	}
	if err := os.MkdirAll(localDest, 0o700); err != nil {
		return fmt.Errorf("create destination directory %s: %w", localDest, err)
	}
	probe := filepath.Join(localDest, fmt.Sprintf(".netivo-write-test-%d", time.Now().UnixNano()))
	f, err := os.OpenFile(probe, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o600)
	if err != nil {
		return fmt.Errorf("destination directory %s is not writable: %w", localDest, err)
	}
	_ = f.Close()
	_ = os.Remove(probe)
	return nil
}
