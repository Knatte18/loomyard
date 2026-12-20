//go:build !linux

// ramroot_other.go refuses the RAM root where no tmpfs can be mounted.

package farmserve

import "errors"

// errNoTmpfs says this platform has no tmpfs.
var errNoTmpfs = errors.New("farmserve: the RAM root needs Linux")

func mountTmpfs(string, string) error { return errNoTmpfs }

func (r *ramRoot) freeMB() (int64, error) { return 0, errNoTmpfs }

func (r *ramRoot) sizeMB() (int64, error) { return 0, errNoTmpfs }

func resizeTmpfs(string, int64) error { return errNoTmpfs }
