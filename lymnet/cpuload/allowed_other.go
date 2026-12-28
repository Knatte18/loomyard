// allowed_other.go names no CPUs, since the load is measured on Linux alone.

//go:build !linux

package cpuload

import "errors"

// allowedCPUs returns an error that wraps errors.ErrUnsupported.
func allowedCPUs() ([]int, error) { return nil, errors.ErrUnsupported }
