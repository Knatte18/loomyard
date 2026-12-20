// stage_other.go leaves the restore's start as it is where there is no parent-death signal.

//go:build !linux

package restorebytes

import "os/exec"

// dieWithParent does nothing: only Linux has a parent-death signal.
func dieWithParent(*exec.Cmd) {}
