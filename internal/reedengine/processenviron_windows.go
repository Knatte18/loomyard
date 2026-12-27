// processenviron_windows.go answers for Windows, where reed reads no other process's environment.

package reedengine

import "errors"

// processEnviron returns errors.ErrUnsupported for every process.
func processEnviron(int) ([]string, error) {
	return nil, errors.ErrUnsupported
}
