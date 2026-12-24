//go:build !linux

// launch_other.go starts a runner in no namespace where Linux namespaces are missing.

package farmserve

import "syscall"

// runnerAttributes returns nil, the attributes that start a runner in no namespace.
func runnerAttributes(bool, runIdentity) *syscall.SysProcAttr { return nil }
