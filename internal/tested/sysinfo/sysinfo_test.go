package sysinfo

import "testing"

const cpuinfo = `processor	: 0
model name	: AMD EPYC 7763 64-Core Processor
cpu MHz		: 2445.404
physical id	: 0
core id		: 0
flags		: fpu vme aes avx avx2 hypervisor sha_ni
processor	: 1
model name	: AMD EPYC 7763 64-Core Processor
cpu MHz		: 2445.000
physical id	: 0
core id		: 1
flags		: fpu vme aes avx avx2 hypervisor sha_ni
`

func TestParseCPUInfo(t *testing.T) {
	m, cores, sockets, mhz, flags := ParseCPUInfo(cpuinfo)
	if m != "AMD EPYC 7763 64-Core Processor" || cores != 2 || sockets != 1 {
		t.Fatalf("got %q %d %d", m, cores, sockets)
	}
	if mhz < 2445 || mhz > 2446 {
		t.Fatalf("mhz %v", mhz)
	}
	if len(flags) != 5 {
		t.Fatalf("flags %v", flags)
	}
	per := ParseCPUInfoMHzPerCore(cpuinfo)
	if len(per) != 2 || per[0] < 2445 || per[1] != 2445 {
		t.Fatalf("per-core mhz %v", per)
	}
}

func TestParseMeminfo(t *testing.T) {
	tot, av, sw := ParseMeminfo("MemTotal:  2048 kB\nMemFree: 1 kB\nMemAvailable: 1024 kB\nSwapTotal: 512 kB\n")
	if tot != 2048*1024 || av != 1024*1024 || sw != 512*1024 {
		t.Fatal(tot, av, sw)
	}
}

func TestParseOSRelease(t *testing.T) {
	if got := ParseOSRelease("NAME=\"Ubuntu\"\nPRETTY_NAME=\"Ubuntu 24.04.1 LTS\"\n"); got != "Ubuntu 24.04.1 LTS" {
		t.Fatal(got)
	}
	if got := ParseOSRelease("NAME=Alpine\nVERSION=3.20\n"); got != "Alpine 3.20" {
		t.Fatal(got)
	}
}

func TestDetectVirt(t *testing.T) {
	cases := []struct {
		in   VirtInput
		want string
	}{
		{VirtInput{SysVendor: "QEMU", ProductName: "Standard PC (Q35 + ICH9, 2009)"}, "KVM"},
		{VirtInput{SysVendor: "VMware, Inc."}, "VMware"},
		{VirtInput{HasVZ: true}, "OpenVZ"},
		{VirtInput{Container: "lxc", SysVendor: "QEMU"}, "LXC"},
		{VirtInput{HypervisorType: "xen"}, "Xen"},
		{VirtInput{SysVendor: "Supermicro", ProductName: "SYS-5019"}, "bare metal"},
		{VirtInput{HypervisorFlag: true}, "VM"},
		{VirtInput{SysVendor: "Microsoft Corporation", ProductName: "Virtual Machine"}, "Hyper-V"},
		{VirtInput{}, "unknown"},
	}
	for _, c := range cases {
		if got, _ := DetectVirt(c.in); got != c.want {
			t.Errorf("%+v: got %s want %s", c.in, got, c.want)
		}
	}
}
