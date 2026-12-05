//go:build !linux

// launch_other.go starts a runner in no namespace where Linux namespaces are missing.

package farmserve

import "syscall"

func runnerAttributes(bool) *syscall.SysProcAttr { return nil }
