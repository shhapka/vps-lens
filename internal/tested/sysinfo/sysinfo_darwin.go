//go:build darwin

package sysinfo

import (
	"encoding/binary"
	"strings"
	"syscall"
	"time"
)

func sysctlU64(name string) uint64 {
	s, err := syscall.Sysctl(name)
	if err != nil {
		return 0
	}
	b := []byte(s)
	for len(b) < 8 {
		b = append(b, 0)
	}
	return binary.LittleEndian.Uint64(b[:8])
}

func collectOS(in *Info) {
	in.CPUModel, _ = syscall.Sysctl("machdep.cpu.brand_string")
	if in.CPUModel == "" {
		in.CPUModel = "Apple " + in.Arch
	}
	if c, err := syscall.SysctlUint32("hw.physicalcpu"); err == nil {
		in.Cores = int(c)
	}
	in.RAMBytes = sysctlU64("hw.memsize")
	ver, _ := syscall.Sysctl("kern.osproductversion")
	in.OS = strings.TrimSpace("macOS " + ver)
	in.Kernel, _ = syscall.Sysctl("kern.osrelease")
	if tv, err := syscall.Sysctl("kern.boottime"); err == nil && len(tv) >= 8 {
		sec := int64(binary.LittleEndian.Uint64(append([]byte(tv), make([]byte, 8)...)[:8]))
		in.UptimeSec = time.Since(time.Unix(sec, 0)).Seconds()
	}
	in.Virt = "bare metal"
	if hv, err := syscall.SysctlUint32("kern.hv_vmm_present"); err == nil && hv == 1 {
		in.Virt = "VM"
	}
}

// CurrentMHz is unavailable on macOS without private APIs.
func CurrentMHz() float64 { return 0 }

// CurrentMHzPerCore is unavailable on macOS without private APIs.
func CurrentMHzPerCore() []float64 { return nil }
