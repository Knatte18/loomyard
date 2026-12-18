// share.go copies the release a machine holds, with its lym, into a directory every user of the machine reads.

package lymrelease

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/netdirs"
)

const (
	// shareFileMode lets every user of the machine read a shared file.
	shareFileMode = 0o644
	// shareLymMode lets every user of the machine read and run the shared lym.
	shareLymMode = 0o755
)

// Share copies the release machine holds into the directory share, with its lym, readable by every user of the machine.
// The release is the one in the machine's release directory.
// It must verify against the key the machine trusts for this platform.
// The machine holds it while its installed lym hashes to the manifest's value, which a dev build or a hand deploy ends.
// It reports whether share holds that release once it returns, and writes nothing when share holds it already.
// A missing share, an unlinked machine and a release the machine does not hold report false with no error.
// It reads the release under the machine's install lock, so no install changes it part way.
// It writes the signature last.
// A reader that finds the signature beside another release's lym or plugin tar so finds parts that fail their check.
func Share(machine Machine, share string) (bool, error) {
	releaseDir := machine.Dirs.ReleaseDir()
	for _, dir := range []string{share, releaseDir} {
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			return false, nil
		} else if err != nil {
			return false, fmt.Errorf("share the release: %w", err)
		}
	}
	held, err := filelock.Acquire(filepath.Join(releaseDir, netdirs.ReleaseInstallLockName))
	if err != nil {
		return false, fmt.Errorf("share the release: lock the release install: %w", err)
	}
	defer held.Release()

	trust, linked, err := Trusted(machine.Dirs)
	if err != nil || !linked {
		return false, err
	}
	signed, found, err := ReadRelease(releaseDir)
	if err != nil || !found {
		return false, err
	}
	manifest, err := Verify(signed, trust.Key, ThisPlatform())
	if err != nil {
		return false, nil
	}
	if installed, err := fileHashesTo(machine.Lym, manifest.LymSHA256); err != nil || !installed {
		return false, err
	}
	sharedLym := filepath.Join(share, netdirs.ReleaseShareLymName)
	shared, found, err := ReadRelease(share)
	if err != nil {
		return false, err
	}
	if found && bytes.Equal(shared.Manifest, signed.Manifest) && bytes.Equal(shared.Signature, signed.Signature) {
		if whole, err := fileHashesTo(sharedLym, manifest.LymSHA256); err != nil || whole {
			return whole, err
		}
	}
	tar := filepath.Join(releaseDir, netdirs.ReleasePluginTarFileName)
	if err := writeShare(share, signed, manifest.LymSHA256, machine.Lym, tar); err != nil {
		return false, fmt.Errorf("share the release: %w", err)
	}
	return true, nil
}

// writeShare replaces the release in share with signed.
// Its lym is the file at lym, and its plugin tar the file at tar.
// It returns an error, and leaves share with no signature, when the copied lym does not hash to lymSHA256.
func writeShare(share string, signed Signed, lymSHA256, lym, tar string) error {
	signature := filepath.Join(share, netdirs.ReleaseSignatureFileName)
	if err := os.Remove(signature); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the shared signature: %w", err)
	}
	sharedLym := filepath.Join(share, netdirs.ReleaseShareLymName)
	if err := copyShared(lym, sharedLym, shareLymMode); err != nil {
		return err
	}
	// A deploy renames a new lym into place without the install lock, so the copy may be of another lym.
	whole, err := fileHashesTo(sharedLym, lymSHA256)
	if err != nil {
		return err
	}
	if !whole {
		return fmt.Errorf("the lym at %s changed while it was copied, so it is not the manifest's", lym)
	}
	if err := copyShared(tar, filepath.Join(share, netdirs.ReleasePluginTarFileName), shareFileMode); err != nil {
		return err
	}
	if err := records.WriteFile(filepath.Join(share, netdirs.ReleaseManifestFileName), signed.Manifest, shareFileMode); err != nil {
		return fmt.Errorf("write the shared manifest: %w", err)
	}
	if err := records.WriteFile(signature, signed.Signature, shareFileMode); err != nil {
		return fmt.Errorf("write the shared signature: %w", err)
	}
	return nil
}

// copyShared copies the file at source to target with mode, through a temporary file beside target and a rename.
func copyShared(source, target string, mode os.FileMode) error {
	in, err := os.Open(source)
	if err != nil {
		return fmt.Errorf("share %s: %w", source, err)
	}
	defer in.Close()
	temp, err := os.CreateTemp(filepath.Dir(target), ".tmp-")
	if err != nil {
		return fmt.Errorf("share %s: %w", source, err)
	}
	// Removing fails harmlessly once the rename has moved the file.
	defer os.Remove(temp.Name())
	_, copyErr := io.Copy(temp, in)
	if err := errors.Join(copyErr, temp.Chmod(mode), temp.Close()); err != nil {
		return fmt.Errorf("share %s: %w", source, err)
	}
	if err := os.Rename(temp.Name(), target); err != nil {
		return fmt.Errorf("share %s: %w", source, err)
	}
	return nil
}
