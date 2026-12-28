package backup

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// ErrProfileLocked is returned when another in-process goroutine or OS process
// already holds the exclusive backup lock for the same profile.
var ErrProfileLocked = errors.New("backup: profile is already running")

var (
	inProcessLocksMu sync.Mutex
	inProcessLocks   = map[string]struct{}{}
)

// ProfileLock represents an acquired in-process and OS-level exclusive lock for a profile.
type ProfileLock struct {
	file    *os.File
	lockKey string
	once    sync.Once
}

// TryAcquireProfileLock attempts to acquire a non-blocking exclusive lock for profileID
// in lockDir, protecting against overlapping runs across both goroutines and OS processes.
func TryAcquireProfileLock(lockDir, profileID string) (*ProfileLock, error) {
	if lockDir == "" {
		lockDir = filepath.Join(os.TempDir(), "netivo-backup-locks")
	}
	if err := os.MkdirAll(lockDir, 0o700); err != nil {
		return nil, fmt.Errorf("backup: create lock directory: %w", err)
	}
	lockPath := filepath.Join(lockDir, "profile-"+SanitizeFilename(profileID)+".lock")
	if abs, err := filepath.Abs(lockPath); err == nil {
		lockPath = abs
	}

	inProcessLocksMu.Lock()
	if _, held := inProcessLocks[lockPath]; held {
		inProcessLocksMu.Unlock()
		return nil, ErrProfileLocked
	}
	inProcessLocks[lockPath] = struct{}{}
	inProcessLocksMu.Unlock()

	cleanupInProcess := func() {
		inProcessLocksMu.Lock()
		delete(inProcessLocks, lockPath)
		inProcessLocksMu.Unlock()
	}

	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		cleanupInProcess()
		return nil, fmt.Errorf("backup: open lockfile %s: %w", lockPath, err)
	}

	if err := lockFileExclusive(f); err != nil {
		_ = f.Close()
		cleanupInProcess()
		if errors.Is(err, ErrProfileLocked) {
			return nil, ErrProfileLocked
		}
		return nil, fmt.Errorf("backup: acquire lockfile %s: %w", lockPath, err)
	}

	// Best-effort diagnostics; ignore errors if truncate/write fails on unusual filesystems.
	_ = f.Truncate(0)
	_, _ = f.Seek(0, 0)
	_, _ = fmt.Fprintf(f, "pid=%d\ntime=%s\n", os.Getpid(), time.Now().UTC().Format(time.RFC3339))

	return &ProfileLock{
		file:    f,
		lockKey: lockPath,
	}, nil
}

// Release releases the OS-level and in-process profile lock. Safe to call multiple times.
func (l *ProfileLock) Release() error {
	if l == nil {
		return nil
	}
	var releaseErr error
	l.once.Do(func() {
		if l.file != nil {
			if err := unlockFile(l.file); err != nil {
				releaseErr = err
			}
			if err := l.file.Close(); err != nil && releaseErr == nil {
				releaseErr = err
			}
		}
		inProcessLocksMu.Lock()
		delete(inProcessLocks, l.lockKey)
		inProcessLocksMu.Unlock()
	})
	return releaseErr
}
