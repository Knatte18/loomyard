//go:build !linux

// launch_other.go starts a runner in no namespace and has no run user where Linux offers neither.

package farmserve

import (
	"errors"
	"syscall"
)

func runnerAttributes(bool, bool) *syscall.SysProcAttr { return nil }

func ensureRunUser() (RunUser, error) {
	return RunUser{}, errors.New("farmserve: the run user needs Linux")
}
