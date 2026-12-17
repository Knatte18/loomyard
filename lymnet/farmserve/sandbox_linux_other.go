//go:build linux && !amd64 && !arm64

// sandbox_linux_other.go lets the package build for a Linux architecture the run's seccomp filter is not built for.

package farmserve

import (
	"fmt"
	"runtime"
)

// installRunFilter returns an error, since the run's seccomp filter is built for amd64 and arm64 alone.
// A runner on any other architecture then ends before any command.
func installRunFilter() error {
	return fmt.Errorf("farmserve: the run's seccomp filter is not built for %s; "+
		"way forward: run the farm on amd64 or arm64", runtime.GOARCH)
}
