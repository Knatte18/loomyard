// pin.go reads and writes the pin directory's records: the trust pin and the refused release serial.

package lymrelease

import (
	"crypto/ed25519"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// lockSuffix names a file's lock, which sits beside it.
const lockSuffix = ".lock"

// Pin names the machine whose releases this machine accepts, and the key that machine signs with.
type Pin struct {
	Machine   string            `json:"machine"`
	PublicKey ed25519.PublicKey `json:"public_key"`
}

// Refusal records a release this machine will not install again.
type Refusal struct {
	// Serial is the serial of the release whose probe failed.
	Serial uint64 `json:"serial"`
	// Cause says why the probe failed.
	Cause string `json:"cause"`
}

// ReadPin reads the pin.
// It reports false with no error when the machine has none.
// It returns an error when the pinned key is not a public key's length.
func ReadPin(dirs Dirs) (Pin, bool, error) {
	path := pinPath(dirs)
	pin, found, err := state.ReadJSON[Pin](path, path+lockSuffix)
	if err != nil {
		return Pin{}, false, fmt.Errorf("read release pin: %w", err)
	}
	if found && len(pin.PublicKey) != ed25519.PublicKeySize {
		return Pin{}, false, fmt.Errorf("release pin %s holds a public key of %d bytes, not %d",
			path, len(pin.PublicKey), ed25519.PublicKeySize)
	}
	return pin, found, nil
}

// WritePin replaces the pin with pin and forgets the refused release, which holds only until the pin changes.
func WritePin(dirs Dirs, pin Pin) error {
	if err := removeRecord(refusedPath(dirs)); err != nil {
		return fmt.Errorf("clear refused release: %w", err)
	}
	path := pinPath(dirs)
	if err := state.WriteJSON(path, path+lockSuffix, pin); err != nil {
		return fmt.Errorf("write release pin: %w", err)
	}
	return nil
}

// ClearPin removes the pin and forgets the refused release.
// A machine with no pin is left as it is.
func ClearPin(dirs Dirs) error {
	if err := removeRecord(refusedPath(dirs)); err != nil {
		return fmt.Errorf("clear refused release: %w", err)
	}
	if err := removeRecord(pinPath(dirs)); err != nil {
		return fmt.Errorf("remove release pin: %w", err)
	}
	return nil
}

// ReadRefused reads the refused release.
// It reports false with no error when none is recorded.
func ReadRefused(dirs Dirs) (Refusal, bool, error) {
	path := refusedPath(dirs)
	refusal, found, err := state.ReadJSON[Refusal](path, path+lockSuffix)
	if err != nil {
		return Refusal{}, false, fmt.Errorf("read refused release: %w", err)
	}
	return refusal, found, nil
}

// RecordRefused replaces the refused release with refusal.
func RecordRefused(dirs Dirs, refusal Refusal) error {
	path := refusedPath(dirs)
	if err := state.WriteJSON(path, path+lockSuffix, refusal); err != nil {
		return fmt.Errorf("record refused release: %w", err)
	}
	return nil
}

// removeRecord removes the record at path under its write lock.
// An absent record, or an absent directory, is no error.
func removeRecord(path string) error {
	held, err := lock.AcquireWriteLock(path + lockSuffix)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer held.Release()

	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}

func pinPath(dirs Dirs) string {
	return filepath.Join(dirs.PinDir(), lymdirs.ReleasePinFileName)
}

func refusedPath(dirs Dirs) string {
	return filepath.Join(dirs.PinDir(), lymdirs.ReleaseRefusedFileName)
}
