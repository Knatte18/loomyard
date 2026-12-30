// pathuse_windows.go gives Windows no lookup of the paths processes use.

package proc

import "errors"

// PathsInUse reports errors.ErrUnsupported on Windows, where the files a process uses are not readable by pid.
func PathsInUse([]string) (map[string]bool, error) {
	return nil, errors.ErrUnsupported
}
