//go:build !linux

// identity_other.go knows no identity but the server's own, since a subordinate id needs Linux.

package farmserve

import "errors"

// act runs work as the server's own user.
func (runIdentity) act(work func() error) error { return work() }

// ownerOf refuses, since no subordinate id owns a file here.
func ownerOf(string) (int, error) {
	return 0, errors.New("farmserve: a file's owning subordinate id needs Linux")
}
