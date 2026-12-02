//go:build !linux

// restart_other.go refuses the restart into an update where the farm server does not run.

package farmserve

import "errors"

// restartAs refuses, since a farm server restarts into an update on Linux alone.
func restartAs(string, []string) error {
	return errors.New("farmserve: a farm server restarts into an update on Linux alone")
}
