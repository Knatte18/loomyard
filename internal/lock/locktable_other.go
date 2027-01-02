//go:build !linux

// locktable_other.go lists no lock on the platforms that keep no holder record.

package lock

// lockTableBelow returns no lock: a holder record is kept on Linux only.
func lockTableBelow(string) ([]lockEntry, error) {
	return nil, nil
}
