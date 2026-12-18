// release.go keeps the release records of the farm's install directory.
// They are the pinned release key, the stored release and the record of an earlier release's lym.

package farmserve

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/tempdir"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// releaseStore is the farm server's view of the release records in its install directory.
// Every change of the records runs under the install directory's release lock.
// It is safe for concurrent use.
type releaseStore struct {
	installDir string
	// buildID is the SHA-256 of the server's own binary, by which the store tells whether the farm runs the stored release.
	buildID string
	// machine is set in own-user mode, whose server runs the release its machine holds and keeps no record of its own.
	machine *lymrelease.Machine

	// mu guards watchers and badPlugin.
	mu       sync.Mutex
	watchers map[chan struct{}]struct{}
	// badPlugin is the manifest of the stored release whose plugin tar does not match it, nil for none.
	badPlugin []byte
}

// newReleaseStore returns the release store of installDir for a server whose own build is buildID.
func newReleaseStore(installDir, buildID string) *releaseStore {
	return &releaseStore{installDir: installDir, buildID: buildID, watchers: map[chan struct{}]struct{}{}}
}

// dirs returns the roots the release package works under for the store.
func (s *releaseStore) dirs() lymrelease.Dirs {
	if s.machine != nil {
		return s.machine.Dirs
	}
	return releaseDirs(s.installDir)
}

// trusted returns the key the farm takes releases of, with the machine it came from when that is known.
// It reports false while the farm trusts none.
func (s *releaseStore) trusted() (lymrelease.Pin, bool, error) {
	pin, pinned, err := lymrelease.ReadPin(s.dirs())
	if err != nil || pinned || s.machine == nil {
		return pin, pinned, err
	}
	// A machine that signs releases trusts its own key with no pin.
	trust, linked, err := lymrelease.Trusted(s.machine.Dirs)
	return lymrelease.Pin{PublicKey: trust.Key}, linked, err
}

// releaseDirs returns the roots the release package works under for installDir.
func releaseDirs(installDir string) lymrelease.Dirs {
	return lymrelease.Dirs{State: installDir}
}

// previousReleaseDir returns the directory of installDir that records the release whose lym the previous binary is.
func previousReleaseDir(installDir string) string {
	return filepath.Join(installDir, netdirs.FarmPreviousReleaseDirName)
}

// lockReleases takes the lock of installDir's release records.
// Its file lies beside the release directory, since a promotion renames that directory.
func lockReleases(installDir string) (*filelock.Lock, error) {
	held, err := filelock.Acquire(filepath.Join(installDir, netdirs.ReleaseInstallLockName))
	if err != nil {
		return nil, fmt.Errorf("farmserve: lock the release records: %w", err)
	}
	return held, nil
}

// releaseKey decodes a release key from its standard base64.
func releaseKey(encoded string) (ed25519.PublicKey, error) {
	key, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("farmserve: decode a release key: %w", err)
	}
	if len(key) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("farmserve: a release key holds %d bytes, not %d", len(key), ed25519.PublicKeySize)
	}
	return key, nil
}

// unverifiedRelease returns the manifest of the release in dir, without checking its signature.
// It reports false with no error when dir holds no release.
func unverifiedRelease(dir string) (lymrelease.Manifest, bool, error) {
	signed, found, err := lymrelease.ReadRelease(dir)
	if err != nil || !found {
		return lymrelease.Manifest{}, false, err
	}
	var manifest lymrelease.Manifest
	if err := json.Unmarshal(signed.Manifest, &manifest); err != nil {
		return lymrelease.Manifest{}, false, fmt.Errorf("farmserve: decode the release manifest in %s: %w", dir, err)
	}
	return manifest, true, nil
}

// checkStoredPlugin unpacks the stored release's plugin tar below the temp directory tempDir names.
// A release whose tar does not unpack to its manifest's tree hash never counts as running.
// That holds whichever key the farm comes to pin.
func (s *releaseStore) checkStoredPlugin(tempDir func() (string, error)) {
	dir := s.dirs().ReleaseDir()
	signed, found, err := lymrelease.ReadRelease(dir)
	var manifest lymrelease.Manifest
	if err == nil && found {
		err = json.Unmarshal(signed.Manifest, &manifest)
	}
	if err != nil {
		netlog.Warn("farmserve: the stored release is not read", "dir", s.installDir, "err", err)
		return
	}
	if !found {
		return
	}
	err = checkPluginTar(filepath.Join(dir, netdirs.ReleasePluginTarFileName), manifest.PluginTreeHash, tempDir)
	if err == nil {
		return
	}
	netlog.Warn("farmserve: the stored release's plugin is not the signed one, so the farm runs no release",
		"serial", manifest.Serial, "err", err)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.badPlugin = signed.Manifest
}

// hasBadPlugin reports whether the release of manifest is the one whose plugin tar failed its check.
func (s *releaseStore) hasBadPlugin(manifest []byte) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return bytes.Equal(s.badPlugin, manifest)
}

// running returns the release the farm runs.
// That is the stored release when it verifies against the pin for this platform and its lym is the server's own build.
// Its plugin tar must also not have failed its check.
// It reports false otherwise, and warns about a record that cannot be read.
func (s *releaseStore) running() (lymrelease.Signed, lymrelease.Manifest, bool) {
	none := func(err error) (lymrelease.Signed, lymrelease.Manifest, bool) {
		if err != nil {
			netlog.Warn("farmserve: the stored release is not read", "dir", s.installDir, "err", err)
		}
		return lymrelease.Signed{}, lymrelease.Manifest{}, false
	}
	pin, pinned, err := s.trusted()
	if err != nil || !pinned {
		return none(err)
	}
	signed, found, err := lymrelease.ReadRelease(s.dirs().ReleaseDir())
	if err != nil || !found {
		return none(err)
	}
	manifest, err := lymrelease.Verify(signed, pin.PublicKey, lymrelease.ThisPlatform())
	if err != nil || manifest.LymSHA256 != s.buildID || s.hasBadPlugin(signed.Manifest) {
		return none(err)
	}
	return signed, manifest, true
}

// hello fills the release fields of hello.
// They are the pin, the running release, the pending serial and the releases refused above the running one.
func (s *releaseStore) hello(hello *farmwire.Hello, pending uint64) {
	pin, pinned, err := s.trusted()
	switch {
	case err != nil:
		netlog.Warn("farmserve: the release pin is not read", "dir", s.installDir, "err", err)
	case pinned:
		hello.ReleasePin = base64.StdEncoding.EncodeToString(pin.PublicKey)
		hello.ReleasePinMachine = pin.Machine
		// A machine that trusts its own key pins none, and the key is then the farm machine's.
		if s.machine != nil && pin.Machine == "" {
			hello.ReleasePinMachine = hello.Machine
		}
	}
	_, running, _ := s.running()
	hello.ReleaseRunning, hello.ReleasePending = running.Serial, pending
	if s.machine != nil {
		refusal, refused, err := lymrelease.ReadRefused(s.machine.Dirs)
		if err != nil {
			netlog.Warn("farmserve: the refused release is not read", "err", err)
		}
		if refused && refusal.Serial > running.Serial {
			hello.ReleaseRefused = append(hello.ReleaseRefused, refusal.Serial)
			hello.ReleaseRefusals = append(hello.ReleaseRefusals, farmwire.ReleaseRefusal{Serial: refusal.Serial, Cause: refusal.Cause})
		}
		return
	}
	for _, refused := range readUpdateRecord(s.installDir).Refused {
		if refused.Serial > running.Serial {
			hello.ReleaseRefused = append(hello.ReleaseRefused, refused.Serial)
			hello.ReleaseRefusals = append(hello.ReleaseRefusals,
				farmwire.ReleaseRefusal{Serial: refused.Serial, Build: refused.Build, Cause: refused.Cause})
		}
	}
}

// take handles the release a caller's machine says it holds.
// A farm with no pin takes the caller's key as its pin; a caller with no key changes nothing.
// It returns why the farm grants the caller no run when the caller's key differs from the pinned one,
// and an error when the pin cannot be read or written.
func (s *releaseStore) take(held farmwire.ReleaseHeld) (string, error) {
	if held.PublicKey == "" {
		return "", nil
	}
	key, err := releaseKey(held.PublicKey)
	if err != nil {
		return "", err
	}
	if s.machine != nil {
		return s.takeOwn(held, key)
	}
	releases, err := lockReleases(s.installDir)
	if err != nil {
		return "", err
	}
	defer releases.Release()

	dirs := releaseDirs(s.installDir)
	pin, pinned, err := lymrelease.ReadPin(dirs)
	switch {
	case err != nil:
		return "", fmt.Errorf("farmserve: %w", err)
	case !pinned:
		if err := lymrelease.WritePin(dirs, lymrelease.Pin{Machine: held.Machine, PublicKey: key}); err != nil {
			return "", fmt.Errorf("farmserve: %w", err)
		}
		netlog.Info("farmserve: pinned a release key", "machine", held.Machine)
		return "", nil
	case pin.PublicKey.Equal(key):
		return "", nil
	}
	return fmt.Sprintf("the farm pins the release key %s of machine %s, and this caller's machine %s trusts the release key %s, "+
		"so the farm grants it no run; way forward: run `lym gate farm start --repin` from a machine whose key the farm is to pin",
		base64.StdEncoding.EncodeToString(pin.PublicKey), pin.Machine, held.Machine, held.PublicKey), nil
}

// takeOwn is take for an own-user farm, which holds the caller's key against the one its machine trusts and pins none:
// the operator alone decides whose releases that machine installs.
func (s *releaseStore) takeOwn(held farmwire.ReleaseHeld, key ed25519.PublicKey) (string, error) {
	trusted, linked, err := s.trusted()
	if err != nil {
		return "", fmt.Errorf("farmserve: %w", err)
	}
	if linked && trusted.PublicKey.Equal(key) {
		return "", nil
	}
	trusts := "no release key"
	if linked {
		trusts = "the release key " + base64.StdEncoding.EncodeToString(trusted.PublicKey)
	}
	return fmt.Sprintf("the farm's machine trusts %s, and this caller's machine %s trusts the release key %s, "+
		"so the farm grants it no run; way forward: the operator makes both machines trust one key "+
		"with `lym machine release trust`, from a shell outside any lym session, "+
		"after which the refusal lifts at this caller's next connection", trusts, held.Machine, held.PublicKey), nil
}

// repin replaces the farm's pin with the key repin names, and reports whether the pin changed.
// The pinned key changes nothing.
// Another key drops the stored and previous release that do not verify against it, and clears every refused build.
// A changed pin is signalled to every watcher.
func (s *releaseStore) repin(repin farmwire.Repin) (bool, error) {
	key, err := releaseKey(repin.PublicKey)
	if err != nil {
		return false, err
	}
	releases, err := lockReleases(s.installDir)
	if err != nil {
		return false, err
	}
	defer releases.Release()

	dirs := releaseDirs(s.installDir)
	pin, pinned, err := lymrelease.ReadPin(dirs)
	if err != nil {
		return false, fmt.Errorf("farmserve: %w", err)
	}
	if pinned && pin.PublicKey.Equal(key) {
		return false, nil
	}
	// The pin is written last, so a change that fails part way is made again by the next repin.
	for _, dir := range []string{dirs.ReleaseDir(), previousReleaseDir(s.installDir)} {
		if err := dropUnverified(dir, key); err != nil {
			return false, err
		}
	}
	if err := writeUpdateRecord(s.installDir, func(record *updateRecord) { record.Refused = nil }); err != nil {
		return false, err
	}
	if err := lymrelease.WritePin(dirs, lymrelease.Pin{Machine: repin.Machine, PublicKey: key}); err != nil {
		return false, fmt.Errorf("farmserve: %w", err)
	}
	netlog.Info("farmserve: pinned another release key", "machine", repin.Machine)
	s.signal()
	return true, nil
}

// dropUnverified removes the release in dir when it does not verify against key for this platform.
func dropUnverified(dir string, key ed25519.PublicKey) error {
	signed, found, err := lymrelease.ReadRelease(dir)
	if err != nil {
		return fmt.Errorf("farmserve: %w", err)
	}
	if !found {
		return nil
	}
	if _, err := lymrelease.Verify(signed, key, lymrelease.ThisPlatform()); err == nil {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("farmserve: drop a release: %w", err)
	}
	return nil
}

// store makes release the stored one, once it verifies against the pin read under the release lock.
// It refuses a release whose serial is below the stored one's.
// It writes the release aside and renames it into place, so a failed store leaves the stored release as it was.
// Without keepPrevious it then removes the previous binary and the earlier release's record.
// A release it stored is signalled to every watcher.
func (s *releaseStore) store(release *incomingRelease, keepPrevious bool) error {
	releases, err := lockReleases(s.installDir)
	if err != nil {
		return err
	}
	defer releases.Release()

	dirs := releaseDirs(s.installDir)
	pin, pinned, err := lymrelease.ReadPin(dirs)
	if err != nil {
		return fmt.Errorf("farmserve: %w", err)
	}
	if !pinned {
		return errors.New("farmserve: store a release: the farm pins no release key")
	}
	manifest, err := lymrelease.Verify(release.signed, pin.PublicKey, lymrelease.ThisPlatform())
	if err != nil {
		return fmt.Errorf("farmserve: store a release: %w", err)
	}
	if stored, above := s.storedAbove(manifest.Serial); above {
		return fmt.Errorf("farmserve: store a release: its serial %d is below the stored release's %d", manifest.Serial, stored)
	}
	tar, err := os.Open(release.tarPath)
	if err != nil {
		return fmt.Errorf("farmserve: store a release: %w", err)
	}
	defer tar.Close()
	staging, err := tempdir.Make(s.installDir, netdirs.FarmUpdatePrefix+"*")
	if err != nil {
		return fmt.Errorf("farmserve: store a release: %w", err)
	}
	// Removing fails harmlessly once the rename has moved the directory.
	defer os.RemoveAll(staging)
	if err := lymrelease.WriteRelease(staging, release.signed, tar); err != nil {
		return fmt.Errorf("farmserve: store a release: %w", err)
	}

	aside, err := tempdir.Make(s.installDir, netdirs.FarmUpdatePrefix+"*")
	if err != nil {
		return fmt.Errorf("farmserve: set the replaced release aside: %w", err)
	}
	defer os.RemoveAll(aside)
	stored, moved := dirs.ReleaseDir(), filepath.Join(aside, netdirs.ReleaseDirName)
	err = os.Rename(stored, moved)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("farmserve: set the replaced release aside: %w", err)
	}
	replaced := err == nil
	if err := os.Rename(staging, stored); err != nil {
		if replaced {
			err = errors.Join(err, os.Rename(moved, stored))
		}
		return fmt.Errorf("farmserve: store a release: %w", err)
	}
	if !keepPrevious {
		previous := filepath.Join(s.installDir, netdirs.FarmPreviousServerName)
		// The release is stored by now, so what cannot be removed is only warned about.
		if err := errors.Join(os.RemoveAll(previous), os.RemoveAll(previousReleaseDir(s.installDir))); err != nil {
			netlog.Warn("farmserve: the previous binary or its release stays", "err", err)
		}
	}
	// The stored tar passed its check before it came here, whatever the replaced one held.
	s.mu.Lock()
	s.badPlugin = nil
	s.mu.Unlock()
	s.signal()
	return nil
}

// signal gives every watcher one pending signal.
func (s *releaseStore) signal() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for watcher := range s.watchers {
		// A watcher that has a signal pending needs no second one.
		select {
		case watcher <- struct{}{}:
		default:
		}
	}
}

// storedAbove returns the serial of the stored release, and reports whether it is above serial.
// A stored release that cannot be read counts as none, so another release replaces it.
func (s *releaseStore) storedAbove(serial uint64) (uint64, bool) {
	stored, found, err := unverifiedRelease(releaseDirs(s.installDir).ReleaseDir())
	if err != nil {
		netlog.Warn("farmserve: the stored release is not read", "dir", s.installDir, "err", err)
		return 0, false
	}
	return stored.Serial, found && stored.Serial > serial
}

// setAside moves each of names, in the install directory, into a new directory there that a start sweeps.
// A name that does not exist is skipped.
// The returned restore moves them back to their places, and discard removes them.
// A failed setAside leaves every name in its place.
func (s *releaseStore) setAside(names ...string) (restore, discard func(), err error) {
	releases, err := lockReleases(s.installDir)
	if err != nil {
		return nil, nil, err
	}
	defer releases.Release()

	aside, err := tempdir.Make(s.installDir, netdirs.FarmUpdatePrefix+"*")
	if err != nil {
		return nil, nil, fmt.Errorf("farmserve: set the previous release aside: %w", err)
	}
	discard = func() {
		if err := os.RemoveAll(aside); err != nil {
			netlog.Warn("farmserve: what was set aside stays", "path", aside, "err", err)
		}
	}
	var moved []string
	moveBack := func() {
		all := true
		for _, name := range moved {
			from, to := filepath.Join(aside, name), filepath.Join(s.installDir, name)
			// What still stands at the place, such as the server's own binary that could not be moved back, stays.
			if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
				netlog.Warn("farmserve: what was set aside is not put back, since its place is taken", "path", from)
				all = false
				continue
			}
			if err := os.Rename(from, to); err != nil {
				netlog.Warn("farmserve: what was set aside is not put back", "path", from, "err", err)
				all = false
			}
		}
		if all {
			discard()
		}
	}
	for _, name := range names {
		err := os.Rename(filepath.Join(s.installDir, name), filepath.Join(aside, name))
		switch {
		case err == nil:
			moved = append(moved, name)
		case !errors.Is(err, fs.ErrNotExist):
			moveBack()
			return nil, nil, fmt.Errorf("farmserve: set the previous release aside: %w", err)
		}
	}
	restore = func() {
		releases, err := lockReleases(s.installDir)
		if err != nil {
			netlog.Warn("farmserve: what was set aside is not put back", "path", aside, "err", err)
			return
		}
		defer releases.Release()
		moveBack()
	}
	return restore, discard, nil
}

// keepStoredAsPrevious copies the stored release to the record of the earlier release.
func (s *releaseStore) keepStoredAsPrevious() error {
	releases, err := lockReleases(s.installDir)
	if err != nil {
		return err
	}
	defer releases.Release()

	stored := releaseDirs(s.installDir).ReleaseDir()
	signed, found, err := lymrelease.ReadRelease(stored)
	if err == nil && !found {
		err = errors.New("no release is stored")
	}
	if err != nil {
		return fmt.Errorf("farmserve: keep the previous release: %w", err)
	}
	tar, err := os.Open(filepath.Join(stored, netdirs.ReleasePluginTarFileName))
	if err != nil {
		return fmt.Errorf("farmserve: keep the previous release: %w", err)
	}
	defer tar.Close()
	previous := previousReleaseDir(s.installDir)
	if err := os.MkdirAll(previous, 0o700); err != nil {
		return fmt.Errorf("farmserve: keep the previous release: %w", err)
	}
	if err := lymrelease.WriteRelease(previous, signed, tar); err != nil {
		return fmt.Errorf("farmserve: keep the previous release: %w", err)
	}
	return nil
}

// watch returns a channel that holds one pending signal for a release the store stores or a pin it replaces,
// and the call that ends the watch.
func (s *releaseStore) watch() (<-chan struct{}, func()) {
	stored := make(chan struct{}, 1)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.watchers[stored] = struct{}{}
	return stored, func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		delete(s.watchers, stored)
	}
}

// dropPrevious removes the record of the release whose lym the previous binary was.
func (s *releaseStore) dropPrevious() error {
	releases, err := lockReleases(s.installDir)
	if err != nil {
		return err
	}
	defer releases.Release()
	if err := os.RemoveAll(previousReleaseDir(s.installDir)); err != nil {
		return fmt.Errorf("farmserve: drop the previous release: %w", err)
	}
	return nil
}

// RefuseStoredRelease gives up the release the install directory installDir stores, which failed for cause.
// It records the release's build and serial as refused.
// When that record cannot be written, it fails without giving the release up.
// With promote and a record of an earlier release, that release becomes the stored one;
// otherwise both records are removed.
// With no stored release, promote makes a recorded earlier release the stored one and records nothing.
// This completes a promotion that was cut short.
func RefuseStoredRelease(installDir, cause string, promote bool) error {
	releases, err := lockReleases(installDir)
	if err != nil {
		return err
	}
	defer releases.Release()

	release, previous := releaseDirs(installDir).ReleaseDir(), previousReleaseDir(installDir)
	stored, found, err := unverifiedRelease(release)
	if err != nil {
		return err
	}
	_, hasPrevious, err := lymrelease.ReadRelease(previous)
	if err != nil {
		return fmt.Errorf("farmserve: %w", err)
	}
	promotes := promote && hasPrevious
	if found {
		err := writeUpdateRecord(installDir, func(record *updateRecord) {
			record.refuseRelease(stored.LymSHA256, stored.Serial, cause)
		})
		if err != nil {
			return err
		}
		if !promotes {
			if err := errors.Join(os.RemoveAll(release), os.RemoveAll(previous)); err != nil {
				return fmt.Errorf("farmserve: drop the refused release: %w", err)
			}
		}
	}
	if !promotes {
		return nil
	}
	return promotePrevious(installDir)
}

// promotePrevious makes the recorded earlier release of installDir the stored one; the caller holds the release lock.
func promotePrevious(installDir string) error {
	release := releaseDirs(installDir).ReleaseDir()
	aside, err := tempdir.Make(installDir, netdirs.FarmUpdatePrefix+"*")
	if err != nil {
		return fmt.Errorf("farmserve: set the refused release aside: %w", err)
	}
	err = os.Rename(release, filepath.Join(aside, netdirs.ReleaseDirName))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("farmserve: set the refused release aside: %w", err)
	}
	if err := os.Rename(previousReleaseDir(installDir), release); err != nil {
		return fmt.Errorf("farmserve: make the previous release the stored one: %w", err)
	}
	if err := os.RemoveAll(aside); err != nil {
		return fmt.Errorf("farmserve: remove the refused release: %w", err)
	}
	return nil
}

// keepsPrevious reports whether the previous binary of installDir is the lym of the recorded earlier release.
func keepsPrevious(installDir string) bool {
	earlier, found, err := unverifiedRelease(previousReleaseDir(installDir))
	if err != nil {
		netlog.Warn("farmserve: the previous release is not read", "dir", installDir, "err", err)
	}
	if !found {
		return false
	}
	sum, err := lymrelease.FileSHA256(filepath.Join(installDir, netdirs.FarmPreviousServerName))
	return err == nil && sum == earlier.LymSHA256
}
