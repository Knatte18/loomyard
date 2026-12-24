// push.go takes the release a caller pushes: its signed manifest and its plugin tar.
// The farm checks both against its pin before it stores the release or takes the release's lym as an update.

package farmserve

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/tempdir"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// incomingRelease is a release a caller pushes, from its push until the farm stored or dropped it.
type incomingRelease struct {
	signed   lymrelease.Signed
	manifest lymrelease.Manifest
	// tarPath is the spool of the plugin tar in the install directory, and tar the file open on it while chunks arrive.
	tarPath string
	tar     *os.File
	// size is how much of the plugin tar arrived.
	size int64
	// whole is set once the plugin tar arrived whole and unpacked to the manifest's tree hash.
	whole bool
}

// add appends the chunk of the plugin tar to the spool.
func (r *incomingRelease) add(chunk farmwire.ReleaseChunk) error {
	switch {
	case chunk.Part != farmwire.ReleasePartPlugin:
		return fmt.Errorf("a chunk of the part %q arrived where one of the plugin was due", chunk.Part)
	case chunk.Offset != r.size:
		return fmt.Errorf("a chunk at offset %d arrived where %d was due", chunk.Offset, r.size)
	case r.size+int64(len(chunk.Data)) > maxUpdateBytes:
		return fmt.Errorf("the plugin tar passes the bound of %d bytes", maxUpdateBytes)
	}
	if _, err := r.tar.Write(chunk.Data); err != nil {
		return fmt.Errorf("the plugin tar cannot be written: %w", err)
	}
	r.size += int64(len(chunk.Data))
	return nil
}

// checkPlugin closes the spool of the whole plugin tar and returns an error unless its tree hashes to the manifest's.
// It unpacks below the temp directory tempDir names, and returns an error when tempDir is nil.
func (r *incomingRelease) checkPlugin(tempDir func() (string, error)) error {
	if err := r.tar.Close(); err != nil {
		return fmt.Errorf("the plugin tar cannot be written: %w", err)
	}
	return checkPluginTar(r.tarPath, r.manifest.PluginTreeHash, tempDir)
}

// checkPluginTar unpacks the plugin tar at path and returns an error unless its tree hashes to treeHash.
// It unpacks below the temp directory tempDir names, and returns an error when tempDir is nil.
func checkPluginTar(path, treeHash string, tempDir func() (string, error)) error {
	parent, err := processTempDir(tempDir)
	if err != nil {
		return fmt.Errorf("the plugin tar cannot be unpacked: %w", err)
	}
	dir, err := tempdir.Make(parent, "farm-plugin-*")
	if err != nil {
		return fmt.Errorf("the plugin tar cannot be unpacked: %w", err)
	}
	defer os.RemoveAll(dir)
	tar, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("the plugin tar cannot be read: %w", err)
	}
	defer tar.Close()
	if _, err := lymrelease.ExtractPluginTar(tar, dir); err != nil {
		return err
	}
	files, err := lymrelease.DiskTree(dir)
	if err != nil {
		return err
	}
	if got := lymrelease.TreeHash(files); got != treeHash {
		return fmt.Errorf("the plugin tar unpacks to the tree hash %s, not the manifest's %s", got, treeHash)
	}
	return nil
}

// discard removes the plugin spool.
func (r *incomingRelease) discard() {
	// A spool whose tar arrived whole is closed already.
	_ = r.tar.Close()
	if err := os.Remove(r.tarPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		netlog.Warn("farmserve: a plugin spool stays in the install directory", "path", r.tarPath, "err", err)
	}
}

// verifyPushed returns the manifest of signed when the farm's pinned key signed it for this platform.
// Its error says why the farm takes no such release, with the way forward.
func (c *connection) verifyPushed(signed lymrelease.Signed) (lymrelease.Manifest, error) {
	pin, pinned, err := c.served.updates.releases.trusted()
	switch {
	case err != nil:
		return lymrelease.Manifest{}, fmt.Errorf("the farm cannot read its release pin: %w; "+
			"way forward: fix the cause on the farm machine", err)
	case !pinned && c.pinFailure != nil:
		return lymrelease.Manifest{}, fmt.Errorf("the farm pins no release key: %w; "+
			"way forward: fix the cause on the farm machine, after which the caller's next connection reports again", c.pinFailure)
	case !pinned:
		return lymrelease.Manifest{}, errors.New("the caller sent no readable release report before its push; " +
			"way forward: its next connection reports again")
	}
	manifest, err := lymrelease.Verify(signed, pin.PublicKey, lymrelease.ThisPlatform())
	if err != nil {
		return lymrelease.Manifest{}, fmt.Errorf("%w; way forward: deploy a lym for the farm's platform signed by the key "+
			"the farm pins, or run `lym gate farm start --repin` from a machine whose key the farm is to pin", err)
	}
	return manifest, nil
}

// pushRefusal returns why the farm takes no release signed, with the way forward, and "" when it takes it.
// manifest is the verified manifest of signed.
// running is the serial of the release the farm runs.
func (u *updater) pushRefusal(signed lymrelease.Signed, manifest lymrelease.Manifest, running uint64) string {
	if pending := u.pendingSerial(); manifest.Serial <= max(running, pending) {
		return fmt.Sprintf("its release's serial %d is not above the farm's running serial %d and pending serial %d; "+
			"way forward: deploy a newer signed lym", manifest.Serial, running, pending)
	}
	if u.opts.OwnUser != nil {
		return refusedHere(u.opts.OwnUser.Release, signed)
	}
	for _, refused := range readUpdateRecord(u.opts.InstallDir).Refused {
		if refused.Build == manifest.LymSHA256 || refused.Serial == manifest.Serial {
			return "the farm refused it before: " + refused.Cause
		}
	}
	return ""
}

// refusePush makes the farm grant the caller no run, since it takes no release of it for cause.
func (c *connection) refusePush(cause string) {
	netlog.Warn("farmserve: a caller's release is refused", "hub", c.served.hub, "cause", cause)
	c.refuseRunsAside("the farm takes no release of the caller: " + cause)
}

// declinePush ends a push of signed, whose manifest is manifest, the farm takes nothing of, and reports whether it did.
// A push of the release the farm runs closes the connection, so the caller connects again and is told it is running.
// A push of the release the farm takes from another caller has this one refused runs.
// Its connection is closed once that update ends.
// Any other release the farm does not take has the caller refused runs.
func (c *connection) declinePush(signed lymrelease.Signed, manifest lymrelease.Manifest) bool {
	updates := c.served.updates
	_, running, runs := updates.releases.running()
	if runs && manifest.Serial == running.Serial && manifest.LymSHA256 == c.served.opts.BuildID {
		c.conn.Close()
		return true
	}
	if updates.blockBehindPending(c, manifest.Serial, manifest.LymSHA256) {
		c.refuseRunsAside(takenFromAnother(manifest.LymSHA256))
		return true
	}
	if cause := updates.pushRefusal(signed, manifest, running.Serial); cause != "" {
		c.refusePush(cause)
		return true
	}
	return false
}

// takeReleasePush takes the release whose manifest and signature body carries; a later push is ignored.
// A release the farm takes has its plugin tar spooled from the chunks that follow.
func (c *connection) takeReleasePush(body []byte) {
	if c.pushSeen {
		return
	}
	c.pushSeen = true
	var push farmwire.ReleasePush
	if err := json.Unmarshal(body, &push); err != nil {
		netlog.Warn("farmserve: ignored a release push that does not decode", "hub", c.served.hub, "err", err)
		return
	}
	updates := c.served.updates
	signed := lymrelease.Signed{Manifest: push.Manifest, Signature: push.Signature}
	manifest, err := c.verifyPushed(signed)
	if err != nil {
		c.refusePush(err.Error())
		return
	}
	if c.declinePush(signed, manifest) {
		return
	}
	tar, err := os.CreateTemp(updates.opts.InstallDir, netdirs.FarmUpdatePrefix+"*")
	if err != nil {
		clause, at := updates.retryClause()
		c.closeAt(at)
		c.refusePush(fmt.Sprintf("the farm cannot receive it: %v; way forward: free space on the farm machine's disk; %s", err, clause))
		return
	}
	c.release = &incomingRelease{signed: signed, manifest: manifest, tarPath: tar.Name(), tar: tar}
}

// receivePlugin appends the plugin chunk body carries to the pushed release's spool.
// After the last chunk it checks the plugin and the signature.
// A chunk or a release that fails a check drops the release and closes the connection.
// A release the farm declines by then is dropped, and its caller answered as a declined push is.
// Of the rest, it stores a release whose lym the farm runs already, and takes any other release's lym as an update.
func (c *connection) receivePlugin(body []byte) {
	release := c.release
	if release == nil {
		return
	}
	var chunk farmwire.ReleaseChunk
	err := json.Unmarshal(body, &chunk)
	if err == nil {
		err = release.add(chunk)
	}
	if err == nil && !chunk.Last {
		return
	}
	if err == nil {
		err = release.checkPlugin(c.served.updates.opts.TempDir)
	}
	// A repin may have replaced the pin while the plugin tar arrived.
	if err == nil {
		_, err = c.verifyPushed(release.signed)
	}
	if err != nil {
		netlog.Warn("farmserve: dropped a pushed release", "hub", c.served.hub, "serial", release.manifest.Serial, "err", err)
		c.dropRelease()
		c.conn.Close()
		return
	}
	release.whole = true
	c.release = nil
	// Another caller's release may have been stored or taken while the plugin tar arrived.
	if c.declinePush(release.signed, release.manifest) {
		release.discard()
		return
	}
	if release.manifest.LymSHA256 == c.served.opts.BuildID {
		c.storeRunningRelease(release)
		return
	}
	c.takeReleaseUpdate(release)
}

// dropRelease drops the pushed release whose plugin tar still arrives, if any.
func (c *connection) dropRelease() {
	if c.release != nil {
		c.release.discard()
		c.release = nil
	}
}

// storeRunningRelease stores release, whose lym the farm runs already, and closes the connection,
// so the caller connects again and is told the release is running.
// A failed store refuses the caller runs and closes the connection after the retry span.
func (c *connection) storeRunningRelease(release *incomingRelease) {
	updates := c.served.updates
	var err error
	if updates.opts.OwnUser == nil {
		err = updates.releases.store(release, updates.keepsPreviousBinary())
	} else {
		err = updates.installRelease(release, updates.opts.RunnerBinary)
	}
	release.discard()
	if err == nil {
		c.conn.Close()
		return
	}
	c.refusePush(fmt.Sprintf("the farm could not store it beside the lym it runs: %v; way forward: "+
		"free the install directory of whatever blocks the write, after which the caller pushes it again", err))
	// Never at once, since the caller would push the plugin tar again about once a second.
	c.closeAt(c.served.opts.Now().Add(updateRetryAfter))
}

// keepsPreviousBinary reports whether a store of the release whose lym the server runs keeps the previous binary.
// It keeps an earlier release's lym, and the binary the server runs even when that is no earlier release's lym.
func (u *updater) keepsPreviousBinary() bool {
	previous := filepath.Join(u.opts.InstallDir, netdirs.FarmPreviousServerName)
	return keepsPrevious(u.opts.InstallDir) || u.opts.RunnerBinary == previous
}

// takeReleaseUpdate takes release's lym as an update, whose chunks the caller sends next.
func (c *connection) takeReleaseUpdate(release *incomingRelease) {
	updates := c.served.updates
	incoming, refusal := updates.begin(c, release.manifest.LymSHA256)
	if refusal != "" {
		release.discard()
		c.refusePush(refusal)
		return
	}
	updates.mu.Lock()
	incoming.release = release
	updates.mu.Unlock()
	c.incoming = incoming
}
