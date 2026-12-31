// envmarker_windows.go gives Windows no lookup of processes by their environment, and no look at what one started with.

package proc

import "errors"

// PIDsWithEnv reports errors.ErrUnsupported on Windows, where no process's environment is readable by pid.
func PIDsWithEnv(string) ([]int, error) {
	return nil, errors.ErrUnsupported
}

// PIDsByEnv reports errors.ErrUnsupported on Windows, where no process's environment is readable by pid.
func PIDsByEnv(string) (map[int]string, error) {
	return nil, errors.ErrUnsupported
}

// StartedWithEnv reports false on Windows, where no process's environment is readable by pid.
func StartedWithEnv(int, string) (string, bool) {
	return "", false
}

// Arguments returns nothing on Windows, where it reads no command line by pid.
func Arguments(int) []string {
	return nil
}
