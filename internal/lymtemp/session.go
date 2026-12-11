// session.go — the session directory: one per key under a temp root, which no sweep takes.

package lymtemp

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
)

const (
	// sessionPrefix starts every session directory's name; the sweep takes no entry with it.
	sessionPrefix = "s"

	// sessionHashBytes is how many leading bytes of the key's SHA-256 a session directory's name carries, as hex.
	sessionHashBytes = 4
)

// SessionDir returns the session directory of key under the temp root at rootPath, creating it 0700 when absent.
// A process that outlives its starter, such as a confined agent session, takes it as its system temp directory.
// Its name is `s` and the first four bytes of the SHA-256 of key, hex-encoded, so one key always gets one directory.
// A process whose system temp directory is a session directory takes the root above it as its own.
// No sweep removes it: it stays until the root is cleared.
// It fails when the directory exists but is not a private directory of the user.
func SessionDir(rootPath, key string) (string, error) {
	sum := sha256.Sum256([]byte(key))
	dir := filepath.Join(rootPath, sessionPrefix+hex.EncodeToString(sum[:sessionHashBytes]))
	if err := MkdirPrivate(dir); err != nil {
		return "", err
	}
	return dir, nil
}
