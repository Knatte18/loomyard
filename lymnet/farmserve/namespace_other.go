//go:build !linux

// namespace_other.go refuses a runner's namespaces where Linux offers none.

package farmserve

import "errors"

// errNoNamespaces says this platform has no namespaces for a runner.
var errNoNamespaces = errors.New("farmserve: a runner's namespaces need Linux")

// PrepareRunNamespace refuses, since a runner's namespaces need Linux.
func PrepareRunNamespace(MountSteps) error { return errNoNamespaces }

// RunInit refuses, since a runner's namespaces need Linux.
func RunInit(InitOptions) (int, error) { return 0, errNoNamespaces }

// LimitCoreDumps sets nothing, since the core file size it bounds is Linux's.
func LimitCoreDumps(bool) error { return nil }
