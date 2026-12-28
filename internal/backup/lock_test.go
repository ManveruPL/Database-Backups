package backup

import (
	"bufio"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestProfileLockInProcess(t *testing.T) {
	lockDir := t.TempDir()

	l1, err := TryAcquireProfileLock(lockDir, "prof-1")
	if err != nil {
		t.Fatalf("first TryAcquireProfileLock: %v", err)
	}

	if _, err := TryAcquireProfileLock(lockDir, "prof-1"); !errors.Is(err, ErrProfileLocked) {
		t.Fatalf("expected ErrProfileLocked on second acquire, got %v", err)
	}

	// Distinct profile ID must succeed concurrently.
	l2, err := TryAcquireProfileLock(lockDir, "prof-2")
	if err != nil {
		t.Fatalf("acquire distinct profile failed: %v", err)
	}
	_ = l2.Release()

	if err := l1.Release(); err != nil {
		t.Fatalf("Release: %v", err)
	}
	// Idempotent release.
	if err := l1.Release(); err != nil {
		t.Fatalf("second Release: %v", err)
	}

	// Re-acquire after release must succeed.
	l3, err := TryAcquireProfileLock(lockDir, "prof-1")
	if err != nil {
		t.Fatalf("re-acquire after release failed: %v", err)
	}
	_ = l3.Release()
}

func TestProfileLockCrossProcess(t *testing.T) {
	lockDir := t.TempDir()
	testExe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}

	cmd := exec.Command(testExe)
	cmd.Env = append(os.Environ(),
		"GO_WANT_LOCK_HELPER=1",
		"HELPER_LOCK_DIR="+lockDir,
		"HELPER_LOCK_PROFILE=cross-proc-prof",
	)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("StdinPipe: %v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start helper: %v", err)
	}
	defer func() {
		_ = stdin.Close()
		_ = cmd.Wait()
	}()

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "LOCKED" {
		t.Fatalf("helper failed to report LOCKED: line=%q err=%v", line, err)
	}

	// Parent process must receive ErrProfileLocked while child holds the OS lock.
	if _, err := TryAcquireProfileLock(lockDir, "cross-proc-prof"); !errors.Is(err, ErrProfileLocked) {
		t.Fatalf("expected ErrProfileLocked while child holds lock, got %v", err)
	}

	// Tell child to release & exit.
	_ = stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatalf("helper exit error: %v", err)
	}

	// Acquire should now succeed (allow brief retry for OS handle teardown if needed).
	var lock *ProfileLock
	for i := 0; i < 10; i++ {
		lock, err = TryAcquireProfileLock(lockDir, "cross-proc-prof")
		if err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("expected lock acquire after child exit, got %v", err)
	}
	_ = lock.Release()
}
