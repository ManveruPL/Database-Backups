package retention

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestGetDiskSpaceAndCheckDiskSpace(t *testing.T) {
	dir := t.TempDir()
	// Also test with a non-existent subdirectory inside the existing temp dir.
	nested := filepath.Join(dir, "does", "not", "exist")

	info, err := GetDiskSpace(nested)
	if err != nil {
		t.Fatalf("GetDiskSpace(%q): %v", nested, err)
	}
	if info.TotalBytes == 0 {
		t.Fatalf("expected non-zero TotalBytes, got %+v", info)
	}
	if info.AvailableBytes > info.TotalBytes {
		t.Fatalf("AvailableBytes (%d) > TotalBytes (%d)", info.AvailableBytes, info.TotalBytes)
	}

	// minFreeGB == 0 should always pass.
	if _, err := CheckDiskSpace(nested, 0); err != nil {
		t.Fatalf("expected minFreeGB=0 to pass, got %v", err)
	}

	// Impossibly high threshold must return *InsufficientDiskSpaceError.
	_, err = CheckDiskSpace(nested, 10_000_000)
	var lowErr *InsufficientDiskSpaceError
	if !errors.As(err, &lowErr) {
		t.Fatalf("expected *InsufficientDiskSpaceError, got %v", err)
	}
	if lowErr.AvailableBytes != info.AvailableBytes {
		t.Fatalf("unexpected AvailableBytes in error: got %d, want %d", lowErr.AvailableBytes, info.AvailableBytes)
	}
}

func TestCheckDestinationRootUnmounted(t *testing.T) {
	if runtime.GOOS == "windows" {
		// Find an unused drive letter dynamically.
		var missingRoot string
		for ch := 'Z'; ch >= 'D'; ch-- {
			candidate := string(ch) + `:\`
			if _, err := os.Stat(candidate); os.IsNotExist(err) {
				missingRoot = candidate
				break
			}
		}
		if missingRoot == "" {
			t.Skip("no unused Windows drive letter found")
		}
		if err := CheckDestinationRoot(filepath.Join(missingRoot, "Backups")); err == nil {
			t.Fatalf("expected error for missing Windows drive %s", missingRoot)
		}
		return
	}

	missing := "/mnt/netivo-nonexistent-volume-12345/backups"
	if _, err := os.Stat("/mnt/netivo-nonexistent-volume-12345"); err == nil {
		t.Skip("test mount path unexpectedly exists")
	}
	if err := CheckDestinationRoot(missing); err == nil {
		t.Fatalf("expected error for unmounted path %s", missing)
	}
}
