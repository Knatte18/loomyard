//go:build !linux

// limit_other.go refuses the file size limit on every platform but Linux.

package fsizekit

import "errors"

// setFileSizeLimit fails, since only Linux sets the limit.
func setFileSizeLimit(uint64) error {
	return errors.New("only Linux sets the file size limit")
}
