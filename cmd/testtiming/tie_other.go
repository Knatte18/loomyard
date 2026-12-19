// tie_other.go leaves the capped redundancy process untied where the kernel has no parent-death signal.

//go:build !linux

package main

import "os/exec"

// tieToThisProcess does nothing, and its untie does nothing.
func tieToThisProcess(*exec.Cmd) (untie func()) {
	return func() {}
}
