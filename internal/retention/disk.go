package retention

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const bytesPerGB = 1024 * 1024 * 1024

// DiskSpaceInfo describes capacity and available free space on a filesystem volume.
type DiskSpaceInfo struct {
	Path           string
	TotalBytes     uint64
	FreeBytes      uint64
	AvailableBytes uint64
}

// InsufficientDiskSpaceError is returned when free disk space is below the configured threshold.
type InsufficientDiskSpaceError struct {
	Path             string
	AvailableBytes   uint64
	MinRequiredBytes uint64
}

func (e *InsufficientDiskSpaceError) Error() string {
	availGB := float64(e.AvailableBytes) / float64(bytesPerGB)
	minGB := float64(e.MinRequiredBytes) / float64(bytesPerGB)
	return fmt.Sprintf("insufficient disk space on %s: %.1f GiB available, minimum %.1f GiB required", e.Path, availGB, minGB)
}

// CheckDestinationRoot verifies the target volume/mount root exists before MkdirAll,
// preventing backups from silently writing to an OS drive when an external 4 TB drive is unmounted.
func CheckDestinationRoot(localDest string) error {
	if strings.TrimSpace(localDest) == "" {
		return errors.New("local destination path is empty")
	}
	abs, err := filepath.Abs(localDest)
	if err != nil {
		return fmt.Errorf("resolve destination path: %w", err)
	}
	if runtime.GOOS == "windows" {
		vol := filepath.VolumeName(abs)
		if vol == "" {
			return fmt.Errorf("invalid Windows destination path %q", localDest)
		}
		root := vol + `\`
		if _, err := os.Stat(root); err != nil {
			return fmt.Errorf("backup drive %s is unavailable or unmounted: %w", root, err)
		}
		return nil
	}

	// On macOS/Linux, guard standard mount prefixes (/Volumes/<name>, /mnt/<name>, /media/<user>/<name>).
	clean := filepath.ToSlash(filepath.Clean(abs))
	parts := strings.Split(strings.TrimPrefix(clean, "/"), "/")
	if len(parts) >= 2 && (parts[0] == "Volumes" || parts[0] == "mnt") {
		mountRoot := "/" + parts[0] + "/" + parts[1]
		if _, err := os.Stat(mountRoot); err != nil {
			return fmt.Errorf("backup mount %s is unavailable or unmounted: %w", mountRoot, err)
		}
	} else if len(parts) >= 3 && parts[0] == "media" {
		mountRoot := "/" + parts[0] + "/" + parts[1] + "/" + parts[2]
		if _, err := os.Stat(mountRoot); err != nil {
			return fmt.Errorf("backup mount %s is unavailable or unmounted: %w", mountRoot, err)
		}
	}
	return nil
}

// findExistingAncestor walks up from path until it finds an existing directory (or file).
func findExistingAncestor(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	cur := abs
	for {
		if _, err := os.Stat(cur); err == nil {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("no existing ancestor directory found for %q", path)
		}
		cur = parent
	}
}

// GetDiskSpace queries volume capacity and available space for localDest
// after verifying the target drive/mount root exists.
func GetDiskSpace(localDest string) (DiskSpaceInfo, error) {
	if err := CheckDestinationRoot(localDest); err != nil {
		return DiskSpaceInfo{}, err
	}
	target, err := findExistingAncestor(localDest)
	if err != nil {
		return DiskSpaceInfo{}, err
	}
	info, err := getDiskSpace(target)
	if err != nil {
		return DiskSpaceInfo{}, fmt.Errorf("query disk space for %s: %w", target, err)
	}
	info.Path = target
	return info, nil
}

// CheckDiskSpace checks both mount-root presence and available disk space against minFreeGB.
// Returns *InsufficientDiskSpaceError if minFreeGB > 0 and available space is below the threshold.
func CheckDiskSpace(localDest string, minFreeGB int) (DiskSpaceInfo, error) {
	info, err := GetDiskSpace(localDest)
	if err != nil {
		return DiskSpaceInfo{}, err
	}
	if minFreeGB > 0 {
		minBytes := uint64(minFreeGB) * bytesPerGB
		if info.AvailableBytes < minBytes {
			return info, &InsufficientDiskSpaceError{
				Path:             info.Path,
				AvailableBytes:   info.AvailableBytes,
				MinRequiredBytes: minBytes,
			}
		}
	}
	return info, nil
}
