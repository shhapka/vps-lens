//go:build !linux && !darwin

package sysinfo

// DiskUsage is not implemented on this OS.
func DiskUsage(string) (uint64, uint64) { return 0, 0 }
