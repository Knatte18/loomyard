//go:build windows

// exec_windows.go refuses to replace this process on a platform that cannot.

package areacli

import "errors"

// execProgram refuses with errors.ErrUnsupported.
func execProgram(argv, env []string) error {
	return errors.ErrUnsupported
}
