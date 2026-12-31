// sharedrelease.go has a farm user's server follow the release its machine's operator shares with it.

package farmserve

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// followShared takes each release the share directory holds that the farm is to take, until the server ends.
func (u *updater) followShared() {
	u.followRelease(u.opts.ReleaseShare, func() bool {
		u.takeShared()
		// A release the farm refuses leaves the server serving,
		// and it follows the share on for a newer one.
		return false
	})
}

// takeShared takes the release in the share directory when the farm is to take it, and reports whether it took one.
// A release whose lym the server runs already is stored.
// Any other release's lym is taken as an update, which waits for the farm's runs to end.
// A release whose plugin tar, or whose lym for an update, fails its check against the manifest
// is not tried again until the share is written anew.
// One the farm machine failed to copy or unpack is tried again at the next read.
func (u *updater) takeShared() bool {
	if u.busy() {
		return false
	}
	// The signature is the last file a writer of the share replaces, so it identifies what the share holds.
	// It is read before the release, so a share written meanwhile is never taken for the one that failed.
	written, err := os.Stat(filepath.Join(u.opts.ReleaseShare, netdirs.ReleaseSignatureFileName))
	if err != nil {
		return false
	}
	if u.unfitShare != nil && os.SameFile(u.unfitShare, written) && u.unfitShare.ModTime().Equal(written.ModTime()) {
		netlog.Debug("farmserve: the shared release failed its check and is not staged again", "dir", u.opts.ReleaseShare)
		return false
	}
	signed, manifest, ok := u.sharedOffer()
	if !ok {
		return false
	}
	warnNotTaken := func(err error) {
		netlog.Warn("farmserve: the shared release is not taken", "serial", manifest.Serial, "err", err)
	}
	// The unpack's directory is asked for before the release is staged.
	// A refusal of it is no fault of the release, and may carry no system call's error.
	if _, err := processTempDir(u.opts.TempDir); err != nil {
		warnNotTaken(err)
		return false
	}
	notTaken := func(err error) bool {
		warnNotTaken(err)
		// A system call's error is the farm machine's failure, which a later read may not meet.
		if !errors.As(err, new(syscall.Errno)) {
			u.unfitShare = written
		}
		return false
	}
	release, err := u.stageSharedPlugin(signed, manifest)
	if err != nil {
		return notTaken(err)
	}
	if manifest.LymSHA256 == u.opts.BuildID {
		err := u.releases.store(release, u.keepsPreviousBinary())
		release.discard()
		if err != nil {
			netlog.Warn("farmserve: the shared release of the lym the farm runs is not stored", "serial", manifest.Serial, "err", err)
			return false
		}
		netlog.Info("farmserve: stored the shared release of the lym the farm runs", "serial", manifest.Serial)
		return true
	}
	binary, err := u.stageSharedLym(manifest)
	if err != nil {
		release.discard()
		return notTaken(err)
	}
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.pending != nil {
		release.discard()
		removeStaged(binary)
		return false
	}
	p := &incomingUpdate{
		build: manifest.LymSHA256, path: binary, release: release, shared: true, arrived: true,
		whole: make(chan struct{}), over: make(chan struct{}),
	}
	close(p.whole)
	u.pending = p
	idle, lift := u.sched.holdForUpdate("update: the farm takes lym build " + shortBuild(p.build) +
		", which its machine shares, once its active runs end; new runs wait for it")
	p.lift = lift
	netlog.Info("farmserve: taking the release its machine shares", "serial", manifest.Serial, "build", p.build)
	u.goroutines.Go(func() { u.await(p, idle) })
	return true
}

// busy reports whether the farm takes an update.
func (u *updater) busy() bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.pending != nil
}

// sharedOffer returns the release in the share directory when the farm is to take it.
// The release must verify against the trusted key for this platform,
// and its serial must be above the stored one's.
// It must also pass the checks of a caller's push.
// Its serial is then above the running and pending ones,
// and the update record does not refuse it.
func (u *updater) sharedOffer() (lymrelease.Signed, lymrelease.Manifest, bool) {
	share := u.opts.ReleaseShare
	none := func(err error) (lymrelease.Signed, lymrelease.Manifest, bool) {
		if err != nil {
			netlog.Debug("farmserve: the shared release is not read", "dir", share, "err", err)
		}
		return lymrelease.Signed{}, lymrelease.Manifest{}, false
	}
	key, trusting, err := u.releases.trusted()
	if err != nil || !trusting {
		return none(err)
	}
	signed, manifest, found, err := lymrelease.ReadVerified(share, key)
	if err != nil || !found {
		return none(err)
	}
	if stored, _ := u.releases.storedAbove(manifest.Serial); stored >= manifest.Serial {
		return none(nil)
	}
	_, running, _ := u.releases.running()
	if refusal := u.pushRefusal(signed, manifest, running.Serial); refusal != "" {
		netlog.Debug("farmserve: the shared release is not taken", "serial", manifest.Serial, "cause", refusal)
		return none(nil)
	}
	return signed, manifest, true
}

// stageSharedPlugin copies the shared release's plugin tar into the install directory and checks it against manifest.
// It returns the release of signed, whose plugin tar arrived whole and checked.
func (u *updater) stageSharedPlugin(signed lymrelease.Signed, manifest lymrelease.Manifest) (*incomingRelease, error) {
	tarPath, err := u.copyFromShare(netdirs.ReleasePluginTarFileName)
	if err != nil {
		return nil, err
	}
	release := &incomingRelease{signed: signed, manifest: manifest, tarPath: tarPath, whole: true}
	if err := checkPluginTar(tarPath, manifest.PluginTreeHash, u.opts.TempDir); err != nil {
		release.discard()
		return nil, err
	}
	return release, nil
}

// stageSharedLym copies the shared release's lym into the install directory, checks it against manifest
// and returns the copy's path.
func (u *updater) stageSharedLym(manifest lymrelease.Manifest) (string, error) {
	binary, err := u.copyFromShare(netdirs.ReleaseShareLymName)
	if err != nil {
		return "", err
	}
	sum, err := lymrelease.FileSHA256(binary)
	if err == nil && sum != manifest.LymSHA256 {
		err = fmt.Errorf("the shared lym has SHA-256 %s, not the manifest's %s", shortBuild(sum), shortBuild(manifest.LymSHA256))
	}
	if err != nil {
		removeStaged(binary)
		return "", err
	}
	return binary, nil
}

// copyFromShare copies the file name of the share directory into a new file of the install directory.
// It returns the new file's path.
func (u *updater) copyFromShare(name string) (string, error) {
	source, err := os.Open(filepath.Join(u.opts.ReleaseShare, name))
	if err != nil {
		return "", fmt.Errorf("read the shared %s: %w", name, err)
	}
	defer source.Close()
	path, err := stageCopy(source, u.opts.InstallDir)
	if err != nil {
		return "", fmt.Errorf("copy the shared %s: %w", name, err)
	}
	return path, nil
}

// stageCopy copies what source holds into a new staged file of installDir and returns the file's path.
// A source above the bound on an update's binary is an error.
func stageCopy(source io.Reader, installDir string) (string, error) {
	target, err := os.CreateTemp(installDir, netdirs.FarmUpdatePrefix+"*")
	if err != nil {
		return "", err
	}
	copied, copyErr := io.Copy(target, io.LimitReader(source, maxUpdateBytes+1))
	err = errors.Join(copyErr, target.Close())
	if err == nil && copied > maxUpdateBytes {
		err = fmt.Errorf("it passes the bound of %d bytes", maxUpdateBytes)
	}
	if err != nil {
		removeStaged(target.Name())
		return "", err
	}
	return target.Name(), nil
}

// removeStaged removes the file at path, which the server staged in its install directory, and warns when it stays.
func removeStaged(path string) {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		netlog.Warn("farmserve: a staged file stays in the install directory", "path", path, "err", err)
	}
}
