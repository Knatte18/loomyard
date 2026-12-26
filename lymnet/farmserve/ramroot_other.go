//go:build !linux

// ramroot_other.go refuses the RAM root where no tmpfs can be mounted.

package farmserve

import "errors"

// errNoTmpfs says this platform has no tmpfs.
var errNoTmpfs = errors.New("farmserve: the RAM root needs Linux")

// mountTmpfs returns an error, since this platform has no tmpfs.
func mountTmpfs(string, string) error { return errNoTmpfs }

// freeMB returns an error, since this platform has no tmpfs.
func (r *storageRoot) freeMB() (int64, error) { return 0, errNoTmpfs }

// sizeMB returns an error, since this platform has no tmpfs.
func (r *storageRoot) sizeMB() (int64, error) { return 0, errNoTmpfs }

// resizeTmpfs returns an error, since this platform has no tmpfs.
func resizeTmpfs(string, int64) error { return errNoTmpfs }
