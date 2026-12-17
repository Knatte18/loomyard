// children_other.go stands in for the child and process calls on a platform that has none of them.

//go:build !linux

package spawn

import "os/exec"

// Detach leaves cmd as it is.
func Detach(cmd *exec.Cmd) {}

// StartTime reports false, since the platform offers no start time to read.
func StartTime(pid int) (string, bool) {
	return "", false
}

// AdoptChildren adopts no child and returns none.
func AdoptChildren() ([]int, error) {
	return nil, nil
}
