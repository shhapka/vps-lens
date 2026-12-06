//go:build linux

package disk

import (
	"os"
	"syscall"
)

func openTest(path string) (*os.File, string, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_DIRECT, 0o600)
	if err == nil {
		// some filesystems accept the flag but fail on the first I/O; probe it.
		buf := alignedBuf(align, 3)
		if _, werr := f.WriteAt(buf, 0); werr == nil {
			return f, "O_DIRECT", nil
		}
		f.Close()
	}
	f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE|syscall.O_DSYNC, 0o600)
	if err != nil {
		return nil, "", err
	}
	return f, "O_DSYNC+fadvise", nil
}

// dropCache asks the kernel to evict the file's pages (matters only for the fallback mode).
func dropCache(path string) {
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	f.Sync()
	const posixFadvDontneed = 4
	syscall.Syscall6(syscall.SYS_FADVISE64, f.Fd(), 0, 0, posixFadvDontneed, 0, 0)
}

func freeBytes(dir string) uint64 {
	var s syscall.Statfs_t
	if syscall.Statfs(dir, &s) != nil {
		return 0
	}
	return s.Bavail * uint64(s.Bsize)
}

var fsMagic = map[int64]string{
	0xEF53: "ext4", 0x58465342: "xfs", 0x9123683E: "btrfs", 0x01021994: "tmpfs", 0x858458f6: "ramfs",
	0x794c7630: "overlay", 0x2fc12fc1: "zfs", 0x6969: "nfs", 0xF2F52010: "f2fs", 0xFF534D42: "cifs",
	0x65735546: "fuse", 0x5346544e: "ntfs", 0x4d44: "vfat", 0xca451a4e: "bcachefs", 0x52654973: "reiserfs",
	0x00c36400: "ceph", 0x9fa0: "proc",
}

func fsType(dir string) string {
	var s syscall.Statfs_t
	if syscall.Statfs(dir, &s) != nil {
		return ""
	}
	if n, ok := fsMagic[int64(s.Type)]; ok {
		return n
	}
	return "0x" + itox(uint64(s.Type))
}

func itox(v uint64) string {
	const h = "0123456789abcdef"
	if v == 0 {
		return "0"
	}
	var b []byte
	for v > 0 {
		b = append([]byte{h[v&15]}, b...)
		v >>= 4
	}
	return string(b)
}
