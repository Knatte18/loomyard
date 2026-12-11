//go:build !unix

// fifo_other_test.go stands in where the platform makes no FIFO.

package farmserve

import "errors"

// makeFIFO makes nothing and returns errors.ErrUnsupported.
func makeFIFO(string) error {
	return errors.ErrUnsupported
}
