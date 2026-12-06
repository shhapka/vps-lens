//go:build linux || darwin

package sysinfo

import "syscall"

// DiskUsage returns total and available bytes of the filesystem holding path.
func DiskUsage(path string) (total, free uint64) {
	var s syscall.Statfs_t
	if syscall.Statfs(path, &s) != nil {
		return 0, 0
	}
	return s.Blocks * uint64(s.Bsize), s.Bavail * uint64(s.Bsize)
}
