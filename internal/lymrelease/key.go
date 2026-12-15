// key.go creates, reads and encodes the ed25519 keys that sign and verify releases.

package lymrelease

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// EncodeKey returns key as the standard base64 of its bytes, the form a public key is shown and typed in.
func EncodeKey(key ed25519.PublicKey) string {
	return base64.StdEncoding.EncodeToString(key)
}

// ParseKey returns the public key that text holds in standard base64.
// It refuses text that is not base64 or does not hold exactly one public key's bytes.
func ParseKey(text string) (ed25519.PublicKey, error) {
	decoded, err := base64.StdEncoding.DecodeString(text)
	if err != nil {
		return nil, fmt.Errorf("parse release public key: %w", err)
	}
	if len(decoded) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("parse release public key: %d bytes, not %d", len(decoded), ed25519.PublicKeySize)
	}
	return decoded, nil
}

// EnsureKey returns the public half of this machine's release key, creating the key when there is none.
// The private key is readable by its owner alone, in a credential directory closed to other users.
func EnsureKey(dirs Dirs) (ed25519.PublicKey, error) {
	if err := os.MkdirAll(dirs.Credential, 0o700); err != nil {
		return nil, fmt.Errorf("make credential directory: %w", err)
	}
	// MkdirAll leaves the mode of a directory that already exists.
	if err := os.Chmod(dirs.Credential, 0o700); err != nil {
		return nil, fmt.Errorf("close credential directory: %w", err)
	}

	// The lock keeps a second creator from replacing the key whose public half the first one returned.
	path := keyPath(dirs)
	held, err := lock.AcquireWriteLock(path + lockSuffix)
	if err != nil {
		return nil, fmt.Errorf("lock release key: %w", err)
	}
	defer held.Release()

	private, found, err := PrivateKey(dirs)
	if err != nil {
		return nil, err
	}
	if !found {
		if _, private, err = ed25519.GenerateKey(nil); err != nil {
			return nil, fmt.Errorf("generate release key: %w", err)
		}
		if err := StoreKey(dirs, private); err != nil {
			return nil, err
		}
	}
	return private.Public().(ed25519.PublicKey), nil
}

// StoreKey writes private as this machine's release key, readable by its owner alone, replacing any it holds.
// The credential directory must exist.
func StoreKey(dirs Dirs, private ed25519.PrivateKey) error {
	// The temporary file behind the atomic write is created with mode 0600.
	encoded := base64.StdEncoding.EncodeToString(private.Seed())
	if err := fsx.AtomicWriteBytes(keyPath(dirs), []byte(encoded)); err != nil {
		return fmt.Errorf("write release key: %w", err)
	}
	return nil
}

// PrivateKey reads this machine's release private key.
// It reports false with no error when the machine has none.
func PrivateKey(dirs Dirs) (ed25519.PrivateKey, bool, error) {
	path := keyPath(dirs)
	content, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read release key: %w", err)
	}
	seed, err := base64.StdEncoding.DecodeString(string(content))
	if err != nil {
		return nil, false, fmt.Errorf("decode release key %s: %w", path, err)
	}
	if len(seed) != ed25519.SeedSize {
		return nil, false, fmt.Errorf("release key %s holds %d bytes, not %d", path, len(seed), ed25519.SeedSize)
	}
	return ed25519.NewKeyFromSeed(seed), true, nil
}

func keyPath(dirs Dirs) string {
	return filepath.Join(dirs.Credential, lymdirs.ReleaseKeyFileName)
}
