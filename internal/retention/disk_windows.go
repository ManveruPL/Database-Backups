//go:build windows

package retention

import "golang.org/x/sys/windows"

func getDiskSpace(path string) (DiskSpaceInfo, error) {
	ptr, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return DiskSpaceInfo{}, err
	}
	var freeBytesAvail, totalBytes, totalFreeBytes uint64
	if err := windows.GetDiskFreeSpaceEx(ptr, &freeBytesAvail, &totalBytes, &totalFreeBytes); err != nil {
		return DiskSpaceInfo{}, err
	}
	return DiskSpaceInfo{
		TotalBytes:     totalBytes,
		FreeBytes:      totalFreeBytes,
		AvailableBytes: freeBytesAvail,
	}, nil
}
