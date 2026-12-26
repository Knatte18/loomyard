//go:build windows

// handover_windows.go hands no listening socket on, since Windows replaces no process in place.

package hubview

import (
	"errors"
	"net"
)

// keepAcrossExec returns errors.ErrUnsupported on Windows.
func keepAcrossExec(net.Listener) (descriptor int, closeDescriptor func(), err error) {
	return 0, nil, errors.ErrUnsupported
}
