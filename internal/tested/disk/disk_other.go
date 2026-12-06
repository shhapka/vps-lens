//go:build !linux && !darwin

package disk

import "os"

func openTest(path string) (*os.File, string, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_SYNC, 0o600)
	return f, "O_SYNC", err
}
func dropCache(string)        {}
func freeBytes(string) uint64 { return 0 }
func fsType(string) string    { return "" }
