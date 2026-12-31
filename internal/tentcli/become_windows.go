// become_windows.go stands in for the start of a tent, which Windows has none of.

package tentcli

import "errors"

// become reports errors.ErrUnsupported on Windows, where no tent starts.
func become(_, _ []string) error { return errors.ErrUnsupported }
