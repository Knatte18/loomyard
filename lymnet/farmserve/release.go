// release.go keeps the release records of the farm's install directory and judges the release key of each caller.
// The records are the stored release and that of an earlier release's lym.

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
	"github.com/Knatte18/lymnet/peerengine"
)

// releaseStore is the farm server's view of the release records in its install directory.
// Every change of the records runs under the install directory's release lock.
// It is safe for concurrent use.
type releaseStore struct {
	installDir string
	// buildID is the SHA-256 of the server's own binary, by which the store tells whether the farm runs the stored release.
	buildID string
	// policyFile is the policy file that carries the release key a farm user's server trusts.
	policyFile string
	// machine is set in own-user mode, whose server runs the release its machine holds and keeps no record of its own.
	machine *lymrelease.Machine

	// mu guards watchers and badPlugin.
	mu       sync.Mutex
	watchers map[chan struct{}]struct{}
	// badPlugin is the manifest of the stored release whose plugin tar does not match it, nil for none.
	badPlugin []byte
}

// newReleaseStore returns the release store of the server of opts.
func newReleaseStore(opts Options) *releaseStore {
	store := &releaseStore{
		installDir: opts.InstallDir, buildID: opts.BuildID, policyFile: opts.PolicyFile, watchers: map[chan struct{}]struct{}{},
	}
	if opts.OwnUser != nil {
		store.machine = &opts.OwnUser.Release
	}
	return store
}

// dirs returns the roots the release package works under for the store.
func (s *releaseStore) dirs() lymrelease.Dirs {
	if s.machine != nil {
		return s.machine.Dirs
	}
	return releaseDirs(s.installDir)
}

// trusted returns the release key the farm's machine trusts, the one key the farm takes releases of.
// It reports false while the machine trusts none.
func (s *releaseStore) trusted() (ed25519.PublicKey, bool, error) {
	if s.machine != nil {
		trust, trusting, err := lymrelease.Trusted(s.machine.Dirs)
		return trust.Key, trusting, err
	}
	policy, err := peerengine.ReadPolicy(s.policyFile)
	if err != nil || policy.ReleaseKey == "" {
		return nil, false, err
	}
	key, err := releaseKey(policy.ReleaseKey)
	return key, err == nil, err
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
// That holds whichever key the farm's machine comes to trust.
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
// That is the stored release when it verifies against the trusted key for this platform.
// Its lym must be the server's own build.
// Its plugin tar must also not have failed its check.
// It reports false otherwise, and warns about a record that cannot be read.
func (s *releaseStore) running() (lymrelease.Signed, lymrelease.Manifest, bool) {
	none := func(err error) (lymrelease.Signed, lymrelease.Manifest, bool) {
		if err != nil {
			netlog.Warn("farmserve: the stored release is not read", "dir", s.installDir, "err", err)
		}
		return lymrelease.Signed{}, lymrelease.Manifest{}, false
	}
	key, trusting, err := s.trusted()
	if err != nil || !trusting {
		return none(err)
	}
	signed, found, err := lymrelease.ReadRelease(s.dirs().ReleaseDir())
	if err != nil || !found {
		return none(err)
	}
	manifest, err := lymrelease.Verify(signed, key, lymrelease.ThisPlatform())
	if err != nil || manifest.LymSHA256 != s.buildID || s.hasBadPlugin(signed.Manifest) {
		return none(err)
	}
	return signed, manifest, true
}

// hello fills the release fields of hello.
// They are the key the farm's machine trusts, the running release, the pending serial and the refused releases.
// The refused releases are those above the running one.
func (s *releaseStore) hello(hello *farmwire.Hello, pending uint64) {
	key, trusting, err := s.trusted()
	switch {
	case err != nil:
		netlog.Warn("farmserve: the release key the machine trusts is not read", "dir", s.installDir, "err", err)
	case trusting:
		hello.ReleasePin, hello.ReleasePinMachine = lymrelease.EncodeKey(key), hello.Machine
	}
	_, running, _ := s.running()
	hello.ReleaseRunning, hello.ReleasePending = running.Serial, pending
	hello.ReleaseRefusals = s.refusals(running.Serial)
	for _, refused := range hello.ReleaseRefusals {
		hello.ReleaseRefused = append(hello.ReleaseRefused, refused.Serial)
	}
}

// refusals returns the releases above the serial running that the farm refused for good, with the cause of each.
func (s *releaseStore) refusals(running uint64) []farmwire.ReleaseRefusal {
	var refusals []farmwire.ReleaseRefusal
	if s.machine != nil {
		refusal, refused, err := lymrelease.ReadRefused(s.machine.Dirs)
		if err != nil {
			netlog.Warn("farmserve: the refused release is not read", "err", err)
		}
		if refused && refusal.Serial > running {
			refusals = append(refusals, farmwire.ReleaseRefusal{Serial: refusal.Serial, Cause: refusal.Cause})
		}
		return refusals
	}
	for _, refused := range readUpdateRecord(s.installDir).Refused {
		if refused.Serial > running {
			refusals = append(refusals, farmwire.ReleaseRefusal{Serial: refused.Serial, Build: refused.Build, Cause: refused.Cause})
		}
	}
	return refusals
}

// keyRefusal returns why the farm grants no run to the caller whose machine holds held, empty when its key raises none.
// The caller's release key must be the one the farm's machine trusts, and a caller that names none is not refused.
// It returns an error when the machine's own key cannot be read.
func (s *releaseStore) keyRefusal(held farmwire.ReleaseHeld) (string, error) {
	if held.PublicKey == "" {
		return "", nil
	}
	key, err := releaseKey(held.PublicKey)
	if err != nil {
		return "", err
	}
	trusted, trusting, err := s.trusted()
	if err != nil {
		return "", fmt.Errorf("farmserve: %w", err)
	}
	if trusting && trusted.Equal(key) {
		return "", nil
	}
	trusts := "no release key"
	if trusting {
		trusts = "the release key " + lymrelease.EncodeKey(trusted)
	}
	return fmt.Sprintf("the farm's machine trusts %s, and this caller's machine %s trusts the release key %s, "+
		"so the farm grants it no run; way forward: the operator makes both machines trust one key "+
		"with `lym machine release trust`, from a shell outside any lym session, "+
		"after which the refusal lifts at this caller's next connection", trusts, held.Machine, held.PublicKey), nil
}

// store makes release the stored one, once it verifies against the trusted key read under the release lock.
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
	key, trusting, err := s.trusted()
	if err != nil {
		return fmt.Errorf("farmserve: %w", err)
	}
	if !trusting {
		return errors.New("farmserve: store a release: the farm's machine trusts no release key")
	}
	manifest, err := lymrelease.Verify(release.signed, key, lymrelease.ThisPlatform())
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
// A stored release that cannot be read, or that another key than the trusted one signed, counts as none.
// So another release replaces it.
func (s *releaseStore) storedAbove(serial uint64) (uint64, bool) {
	signed, found, err := lymrelease.ReadRelease(releaseDirs(s.installDir).ReleaseDir())
	if err != nil {
		netlog.Warn("farmserve: the stored release is not read", "dir", s.installDir, "err", err)
		return 0, false
	}
	key, trusting, err := s.trusted()
	if !found || err != nil || !trusting {
		return 0, false
	}
	stored, err := lymrelease.Verify(signed, key, lymrelease.ThisPlatform())
	if err != nil {
		return 0, false
	}
	return stored.Serial, stored.Serial > serial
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

// watch returns a channel that holds one pending signal for a release the store stores, and the call that ends the watch.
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
