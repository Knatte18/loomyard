// release.go assigns a release its serial and reads and writes the release directory.

package lymrelease

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/netdirs"
)

// NextSerial returns the serial of a release made at now, above every serial up to floor.
func NextSerial(now time.Time, floor uint64) uint64 {
	return max(uint64(now.UnixNano()), floor+1)
}

// ReadRelease reads the signed manifest in the release directory dir.
// It reports false with no error when the manifest or the signature is missing.
// The result is unverified.
func ReadRelease(dir string) (Signed, bool, error) {
	manifest, found, err := readReleaseFile(dir, netdirs.ReleaseManifestFileName)
	if err != nil || !found {
		return Signed{}, false, err
	}
	signature, found, err := readReleaseFile(dir, netdirs.ReleaseSignatureFileName)
	if err != nil || !found {
		return Signed{}, false, err
	}
	return Signed{Manifest: manifest, Signature: signature}, true, nil
}

// ErrUnverified reports a release that is not one of the trusted key for this platform.
var ErrUnverified = errors.New("lymrelease: the release does not verify")

// ReadVerified reads the release in the release directory dir, which trusted must have signed for this platform.
// It returns the signed manifest and the manifest that encodes.
// It reports false with no error when dir holds no release.
// A release that does not verify is an ErrUnverified, and any other error is of the read.
// Beside an error every other result is zero.
func ReadVerified(dir string, trusted ed25519.PublicKey) (Signed, Manifest, bool, error) {
	signed, found, err := ReadRelease(dir)
	if err != nil || !found {
		return Signed{}, Manifest{}, false, err
	}
	manifest, err := Verify(signed, trusted, ThisPlatform())
	if err != nil {
		return Signed{}, Manifest{}, false, fmt.Errorf("%w: %w", ErrUnverified, err)
	}
	return signed, manifest, true, nil
}

// ReleaseSerial returns the serial the manifest in the release directory dir names, signed or not.
// It reports false with no error when there is no manifest.
func ReleaseSerial(dir string) (uint64, bool, error) {
	encoded, found, err := readReleaseFile(dir, netdirs.ReleaseManifestFileName)
	if err != nil || !found {
		return 0, false, err
	}
	var manifest Manifest
	if err := json.Unmarshal(encoded, &manifest); err != nil {
		return 0, false, fmt.Errorf("decode release manifest in %s: %w", dir, err)
	}
	return manifest.Serial, true, nil
}

// InstalledSerial returns the serial of the release in the release directory dir, once its install has finished.
// It reports false with no error when there is no manifest and while an install is unfinished, also one that broke off.
func InstalledSerial(dir string) (uint64, bool, error) {
	// The marker is written before the manifest, so it is read after it to tell of the install that wrote the manifest.
	serial, found, err := ReleaseSerial(dir)
	if err != nil || !found {
		return 0, false, err
	}
	unfinished, err := installUnfinished(dir)
	if err != nil || unfinished {
		return 0, false, err
	}
	return serial, true, nil
}

// markInstallUnfinished records in the release directory dir that an install has begun to replace its release.
func markInstallUnfinished(dir string) error {
	if err := records.WriteFile(filepath.Join(dir, netdirs.ReleaseInstallMarkerName), nil, 0o600); err != nil {
		return fmt.Errorf("write the install marker: %w", err)
	}
	return nil
}

// MarkInstallFinished records in the release directory dir that its release is installed.
// It changes nothing when no install is marked unfinished.
func MarkInstallFinished(dir string) error {
	err := os.Remove(filepath.Join(dir, netdirs.ReleaseInstallMarkerName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove the install marker: %w", err)
	}
	return nil
}

// installUnfinished reports whether an install into the release directory dir has begun and not finished.
func installUnfinished(dir string) (bool, error) {
	_, found, err := readReleaseFile(dir, netdirs.ReleaseInstallMarkerName)
	return found, err
}

// WriteRelease replaces the release in the release directory dir with signed and the plugin tar.
// A write that dies part way leaves no signature, so the directory then holds no release.
// Its manifest still names a serial no lower than the replaced release's.
func WriteRelease(dir string, signed Signed, pluginTar io.Reader) error {
	// The signature goes first and returns last, so it never stands beside another release's files.
	err := os.Remove(filepath.Join(dir, netdirs.ReleaseSignatureFileName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove release signature: %w", err)
	}
	if err := records.WriteFile(filepath.Join(dir, netdirs.ReleaseManifestFileName), signed.Manifest, 0o600); err != nil {
		return fmt.Errorf("write release manifest: %w", err)
	}
	if err := writePluginTar(dir, pluginTar); err != nil {
		return fmt.Errorf("write release plugin tar: %w", err)
	}
	if err := records.WriteFile(filepath.Join(dir, netdirs.ReleaseSignatureFileName), signed.Signature, 0o600); err != nil {
		return fmt.Errorf("write release signature: %w", err)
	}
	return nil
}

// writePluginTar atomically replaces the plugin tar in the release directory dir with the content of pluginTar.
func writePluginTar(dir string, pluginTar io.Reader) error {
	temp, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		return err
	}
	// Removing fails harmlessly once the rename has moved the file.
	defer os.Remove(temp.Name())
	_, copyErr := io.Copy(temp, pluginTar)
	if err := errors.Join(copyErr, temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), filepath.Join(dir, netdirs.ReleasePluginTarFileName))
}

// readReleaseFile reads the file called name in the release directory dir.
// It reports false with no error when the file is missing.
func readReleaseFile(dir, name string) ([]byte, bool, error) {
	content, err := os.ReadFile(filepath.Join(dir, name))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("read release: %w", err)
	}
	return content, true, nil
}
