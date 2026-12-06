//go:build !linux && !darwin

package sysinfo

func collectOS(in *Info) { in.CPUModel = "unknown " + in.Arch }

// CurrentMHz is not implemented on this OS.
func CurrentMHz() float64 { return 0 }

// CurrentMHzPerCore is not implemented on this OS.
func CurrentMHzPerCore() []float64 { return nil }
