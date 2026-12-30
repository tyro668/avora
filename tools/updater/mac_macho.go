//go:build darwin || linux

package main

import "debug/macho"

// No Xcode or command line developer tools on the end user's Mac.
func universalBinary(path string) bool {
	f, err := macho.OpenFat(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var intel, apple bool
	for _, a := range f.Arches {
		switch a.Cpu {
		case macho.CpuAmd64:
			intel = true
		case macho.CpuArm64:
			apple = true
		}
	}
	return len(f.Arches) == 2 && apple && intel
}
