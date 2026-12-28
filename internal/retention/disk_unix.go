//go:build !windows

package retention

import "golang.org/x/sys/unix"

func getDiskSpace(path string) (DiskSpaceInfo, error) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return DiskSpaceInfo{}, err
	}
	blockSize := uint64(stat.Bsize)
	return DiskSpaceInfo{
		TotalBytes:     stat.Blocks * blockSize,
		FreeBytes:      stat.Bfree * blockSize,
		AvailableBytes: stat.Bavail * blockSize,
	}, nil
}
