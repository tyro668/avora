//go:build darwin || linux

package main

import "debug/macho"

// No Xcode or command line developer tools on the end user's Mac.
// Verifies a single-architecture Mach-O matching the target GOARCH.
func nativeMachO(path, goarch string) bool {
	var want macho.Cpu
	switch goarch {
	case "arm64":
		want = macho.CpuArm64
	case "amd64":
		want = macho.CpuAmd64
	default:
		return false
	}
	f, err := macho.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	return f.Cpu == want
}
