// deploy.go installs this machine's release on a peer's farm machine over SSH, through the login there that runs no lym.
// It checks that the farm server started on the release connects and reports it, and swaps back to the kept one when not.

package farmlisten

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/spawn"
)

// DeployCheckBound is the longest a farm server started on a deployed release may take to connect and report it.
const DeployCheckBound = 2 * time.Minute

// deployInstallBound bounds the login that installs a release, which carries the release's lym over SSH.
const deployInstallBound = 10 * time.Minute

const (
	// deployStartRetry is the wait before a farm server's failed start is tried again within the check bound.
	deployStartRetry = time.Second
	// deployLockPoll is the wait between two tries of a deploy lock another listener holds.
	deployLockPoll = time.Second
)

// errLoginServesNoInstall says the farm machine's login does not serve the release install.
var errLoginServesNoInstall = errors.New("the login does not serve the release install")

// Deploy is how the listener reaches one peer's farm machine to install this machine's release there over SSH.
type Deploy struct {
	// Peer is the peer whose farm machine the deploy reaches, as Options.Peers names it.
	Peer string
	// Install returns the login that reads a release payload on its stdin and installs it, running no lym there.
	Install func(ctx context.Context) *exec.Cmd
	// Start starts the farm server on the farm machine, which the peer services then connect to the listener.
	Start func(ctx context.Context) error
	// Dir is this machine's directory for the peer's deploys, which every hub that deploys there shares.
	Dir string
	// CheckBound bounds each check of a started server; zero means DeployCheckBound.
	CheckBound time.Duration
	// Report posts a status line to the hub's orch once a swap back to the kept release ended; nil posts none.
	Report func(line string)
}

// deployRecord names a release of a deploy's records by its serial, with why it failed.
type deployRecord struct {
	Serial uint64 `json:"serial"`
	Cause  string `json:"cause,omitempty"`
	// Installing marks a pending record whose install is not confirmed, so the release may never have reached the farm.
	Installing bool `json:"installing,omitempty"`
}

// deployLink is what the listener holds of one peer's deploys.
// The hub's mu guards every field but deploy.
type deployLink struct {
	deploy Deploy
	// busy is set while a deploy or a check of this listener runs.
	busy bool
	// unusable says why the farm machine's login serves no install, so later releases go over the link instead.
	unusable string
	// fetchFailed is set once a fetch of the farm's running release to keep failed.
	// While no release is kept, this listener's releases then go to the peer over the link.
	fetchFailed bool
	// installFailure says why the deploy under way installed nothing, empty while its install has not failed.
	installFailure string
	// failed is the serial of the last release whose check failed under this listener, 0 for none.
	// It holds when the failed record cannot be written or read.
	failed uint64
	// running is the serial the peer's farm's latest Hello names as running.
	// An install that restarts the server clears it, and so does the loss of the farm.
	running uint64
	// awaiting is the serial a check waits for a Hello to name as running, 0 for none; seen is closed once one does.
	awaiting uint64
	seen     chan struct{}
}

func (d Deploy) keptDir() string {
	return filepath.Join(d.Dir, netdirs.DeployKeptDirName)
}

func (d Deploy) keptLym() string {
	return filepath.Join(d.keptDir(), netdirs.DeployLymName)
}

func (d Deploy) checkBound() time.Duration {
	if d.CheckBound > 0 {
		return d.CheckBound
	}
	return DeployCheckBound
}

// lock takes the peer's deploy lock, which every hub on this machine shares; wait false takes it only when free.
// A wait ends with ctx, and reports false with no error then.
func (d Deploy) lock(ctx context.Context, wait bool) (*filelock.Lock, bool, error) {
	if err := os.MkdirAll(d.Dir, 0o700); err != nil {
		return nil, false, fmt.Errorf("farmlisten: make the deploy directory: %w", err)
	}
	path := filepath.Join(d.Dir, netdirs.DeployLockName)
	tick := time.NewTicker(deployLockPoll)
	defer tick.Stop()
	for {
		held, ok, err := filelock.TryAcquire(path)
		if ok || err != nil || !wait {
			return held, ok, err
		}
		select {
		case <-ctx.Done():
			return nil, false, nil
		case <-tick.C:
		}
	}
}

// readRecord returns the record of d named name, and false when there is none or it cannot be read.
func (d Deploy) readRecord(name string) (deployRecord, bool) {
	path := filepath.Join(d.Dir, name)
	record, found, err := records.ReadJSON[deployRecord](path, path+".lock")
	if err != nil {
		netlog.Warn("farmlisten: a deploy record is not read", "path", path, "err", err)
		return deployRecord{}, false
	}
	return record, found
}

// writeRecord writes record as the record of d named name, warning when it cannot.
// It returns the error it warned about.
func (d Deploy) writeRecord(name string, record deployRecord) error {
	path := filepath.Join(d.Dir, name)
	err := records.WriteJSON(path, path+".lock", record)
	if err != nil {
		netlog.Warn("farmlisten: a deploy record is not written", "path", path, "err", err)
	}
	return err
}

// removeRecord removes the record of d named name, warning when it cannot.
func (d Deploy) removeRecord(name string) {
	if err := os.Remove(filepath.Join(d.Dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		netlog.Warn("farmlisten: a deploy record is not removed", "name", name, "err", err)
	}
}

// failedSerial returns the serial of the last release that failed its check on the farm machine, 0 for none.
func (d Deploy) failedSerial() uint64 {
	record, _ := d.readRecord(netdirs.DeployFailedName)
	return record.Serial
}

// keptSerial returns the serial of the kept release, and false while none is kept whole.
func (d Deploy) keptSerial() (uint64, bool) {
	if _, err := os.Stat(d.keptLym()); err != nil {
		return 0, false
	}
	if _, found, err := lymrelease.ReadRelease(d.keptDir()); err != nil || !found {
		return 0, false
	}
	serial, found, err := lymrelease.ReleaseSerial(d.keptDir())
	return serial, err == nil && found
}

// keep makes signed the kept release, with the plugin tar at pluginTar and the lym at lym.
// The signature goes first and returns last, so a kept release with a signature always has its own lym beside it.
func (d Deploy) keep(signed lymrelease.Signed, lym, pluginTar string) error {
	if err := os.MkdirAll(d.keptDir(), 0o700); err != nil {
		return fmt.Errorf("farmlisten: make the kept release directory: %w", err)
	}
	signature := filepath.Join(d.keptDir(), netdirs.ReleaseSignatureFileName)
	if err := os.Remove(signature); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("farmlisten: remove the kept release's signature: %w", err)
	}
	if err := copyExecutable(lym, d.keptLym()); err != nil {
		return fmt.Errorf("farmlisten: keep the release's lym: %w", err)
	}
	tar, err := os.Open(pluginTar)
	if err != nil {
		return fmt.Errorf("farmlisten: read the release's plugin tar: %w", err)
	}
	defer tar.Close()
	return lymrelease.WriteRelease(d.keptDir(), signed, tar)
}

// heldParts returns the lym and the plugin tar of the release machine holds.
func heldParts(machine lymrelease.Machine) (string, string) {
	return machine.Lym, filepath.Join(machine.Dirs.ReleaseDir(), netdirs.ReleasePluginTarFileName)
}

// copyExecutable copies the file src to dst through a temporary file beside dst and a rename, owner-executable.
func copyExecutable(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	temp, err := os.CreateTemp(filepath.Dir(dst), ".tmp-")
	if err != nil {
		return err
	}
	// Removing fails harmlessly once the rename has moved the file.
	defer os.Remove(temp.Name())
	_, copyErr := io.Copy(temp, in)
	if err := errors.Join(copyErr, temp.Chmod(0o700), temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), dst)
}

// deployOf returns the deploy link of held's peer, nil for a peer that Options.Deploys does not reach.
func (h *hub) deployOf(held *heldFarm) *deployLink {
	if held.link == nil {
		return nil
	}
	return h.deploys[held.link.record.Peer]
}

// sawRunning records serial as the release a Hello of link's farm names as running, and ends a check waiting for it.
func (h *hub) sawRunning(link *deployLink, serial uint64) {
	h.mu.Lock()
	defer h.mu.Unlock()
	link.running = serial
	if link.awaiting != 0 && link.awaiting == serial {
		close(link.seen)
		link.awaiting = 0
	}
}

// await returns a channel closed once a Hello of link's farm names serial as running.
// A Hello seen before counts unless fresh, which forgets it since an install restarted the server.
func (h *hub) await(link *deployLink, serial uint64, fresh bool) <-chan struct{} {
	h.mu.Lock()
	defer h.mu.Unlock()
	if fresh {
		link.running = 0
	}
	link.seen = make(chan struct{})
	if link.running == serial {
		close(link.seen)
		return link.seen
	}
	link.awaiting = serial
	return link.seen
}

// stopAwaiting ends link's wait for a Hello.
func (h *hub) stopAwaiting(link *deployLink) {
	h.mu.Lock()
	defer h.mu.Unlock()
	link.awaiting = 0
}

// endDeploy marks link as running no deploy of this listener.
func (h *hub) endDeploy(link *deployLink) {
	h.mu.Lock()
	defer h.mu.Unlock()
	link.busy = false
}

// keepServed keeps the release of serial, which machine holds as signed and link's farm runs, unless one as new is kept.
// It runs aside, and keeps nothing while a deploy holds the peer's directory.
// That deploy keeps what passes its check.
func (h *hub) keepServed(link *deployLink, machine lymrelease.Machine, signed lymrelease.Signed, serial uint64) {
	d := link.deploy
	if kept, found := d.keptSerial(); found && kept >= serial {
		return
	}
	h.deploying.Go(func() {
		held, ok, err := d.lock(h.deployCtx, false)
		if err != nil || !ok {
			return
		}
		defer held.Release()
		if kept, found := d.keptSerial(); found && kept >= serial {
			return
		}
		lym, pluginTar := heldParts(machine)
		if err := d.keep(signed, lym, pluginTar); err != nil {
			netlog.Warn("farmlisten: the release the farm machine serves is not kept to swap back to", "peer", d.Peer, "serial", serial, "err", err)
		}
	})
}

// fetchToKeep starts a fetch of the release held's farm runs, of serial running, to keep it to swap back to.
// That lets this machine's release of serial reach the farm machine by a deploy.
// It starts none for a farm that runs no release, and none while a release is kept.
// Nor does it once link's login serves no install or such a fetch of this listener failed.
// It reports whether it started one, and marks held's farm down meanwhile.
func (h *hub) fetchToKeep(held *heldFarm, link *deployLink, running, serial uint64) bool {
	if running == 0 {
		return false
	}
	if _, found := link.deploy.keptSerial(); found {
		return false
	}
	h.mu.Lock()
	skip := link.unusable != "" || link.fetchFailed
	h.mu.Unlock()
	if skip {
		return false
	}
	h.markUpdating(held, fmt.Sprintf("this machine fetches release %d, which the farm machine runs, to keep it to swap back to "+
		"ahead of a deploy of its release %d over SSH; way forward: wait for the farm to connect again", running, serial))
	h.offers.Go(func() { h.takeInTurn(releaseOffer{held: held, keep: link, running: running}) })
	return true
}

// keepRunning fetches the release held's farm runs, of serial running, and keeps it for link when it verifies.
// Its caller holds the claim on the offers.
// It then closes the farm's connection, so the farm's next Hello deploys once a release is kept.
// A fetch that fails while the farm stays held marks link, so the next Hello pushes over the link instead.
// A fetch whose request was never sent marks nothing, since the connection broke.
// A farm of an earlier build fails it: it sends the parts without the signed manifest.
func (h *hub) keepRunning(held *heldFarm, link *deployLink, running uint64) {
	var fetch *releaseFetch
	defer func() {
		h.mu.Lock()
		h.fetch = nil
		h.mu.Unlock()
		if fetch != nil {
			fetch.discard()
		}
		held.conn.Close()
	}()
	var err error
	fetch, err = newReleaseFetch(held, h.opts.Release.TempDir)
	if err == nil {
		fetch.keeping, fetch.running = true, running
		err = h.awaitParts(fetch, running)
	}
	if err == nil {
		err = h.keepFetched(link, fetch, running)
	}
	if err == nil {
		return
	}
	select {
	case <-held.lost:
		netlog.Info("farmlisten: the farm's connection ended during the fetch of its release to keep", "peer", link.deploy.Peer, "err", err)
		return
	default:
	}
	if errors.Is(err, errFetchNotSent) {
		netlog.Info("farmlisten: the farm's connection broke before the fetch of its release to keep", "peer", link.deploy.Peer, "err", err)
		return
	}
	netlog.Warn("farmlisten: the release the farm machine runs is not kept to swap back to, so this listener pushes over the link",
		"peer", link.deploy.Peer, "serial", running, "err", err)
	h.mu.Lock()
	link.fetchFailed = true
	h.mu.Unlock()
}

// keepFetched makes the release fetch spooled, of serial running, link's kept release, under the peer's deploy lock.
// The release must verify against the key this machine trusts, and its parts must match its manifest.
// It keeps nothing while another deploy holds the lock or a release as new is kept.
func (h *hub) keepFetched(link *deployLink, fetch *releaseFetch, running uint64) error {
	machine := *h.opts.Release
	signed, ok := fetch.signedRelease()
	if !ok {
		return errNoSignedRelease
	}
	trust, linked, err := lymrelease.Trusted(machine.Dirs)
	if err != nil {
		return fmt.Errorf("farmlisten: read the release trust: %w", err)
	}
	if !linked {
		return errors.New("farmlisten: this machine trusts no release key")
	}
	manifest, err := lymrelease.Verify(signed, trust.Key, lymrelease.ThisPlatform())
	if err != nil {
		return fmt.Errorf("farmlisten: the farm's release does not verify: %w", err)
	}
	if manifest.Serial != running {
		return fmt.Errorf("farmlisten: the farm sent release %d for its running %d", manifest.Serial, running)
	}
	tempDir, err := machine.TempDir()
	if err != nil {
		return fmt.Errorf("farmlisten: check the farm's release: %w", err)
	}
	parts := fetch.parts()
	if err := lymrelease.CheckParts(manifest, parts, tempDir); err != nil {
		return fmt.Errorf("farmlisten: check the farm's release: %w", err)
	}
	d := link.deploy
	lock, locked, err := d.lock(h.deployCtx, false)
	if err != nil || !locked {
		return err
	}
	defer lock.Release()
	if kept, found := d.keptSerial(); found && kept >= running {
		return nil
	}
	netlog.Info("farmlisten: keeping the release the farm machine runs to swap back to", "peer", d.Peer, "serial", running)
	return d.keep(signed, parts.Lym, parts.Plugin)
}

// failedSerial returns the serial of the last release that failed its check on link's farm machine, 0 for none.
// It is the newer of what the failed record names and what this listener saw fail.
func (h *hub) failedSerial(link *deployLink) uint64 {
	recorded := link.deploy.failedSerial()
	h.mu.Lock()
	defer h.mu.Unlock()
	return max(recorded, link.failed)
}

// closeFarm closes the connection of peer's held farm, if any, so the farm's next Hello is reported afresh.
func (h *hub) closeFarm(peer string) {
	var conn *farmwire.Conn
	h.mu.Lock()
	if link := h.linkOf(peer); link != nil && link.held != nil {
		conn = link.held.conn
	}
	h.mu.Unlock()
	if conn != nil {
		conn.Close()
	}
}

// farmConnected reports whether peer's farm is held.
func (h *hub) farmConnected(peer string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	link := h.linkOf(peer)
	return link != nil && link.held != nil
}

// markPeerDown records cause as why peer's held farm, if any, takes no run of this hub.
func (h *hub) markPeerDown(peer, cause string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if link := h.linkOf(peer); link != nil && link.held != nil {
		link.held.farm.Down, link.held.farm.Updating = cause, false
		h.recordHeld(link.held)
	}
}

// deployRelease starts a deploy of this machine's release of serial to held's farm machine.
// It starts none while one of this listener runs, and marks held's farm down meanwhile.
// It reports false and starts nothing unless an older release is kept to swap back to.
// It does so too when the farm machine's login serves no install; the release then goes over the link.
func (h *hub) deployRelease(held *heldFarm, link *deployLink, serial uint64) bool {
	if kept, found := link.deploy.keptSerial(); !found || kept >= serial {
		return false
	}
	cause := fmt.Sprintf("the farm machine takes this machine's release %d by a deploy over SSH, which restarts its server; "+
		"way forward: wait for it to connect again", serial)
	h.mu.Lock()
	if link.unusable != "" {
		h.mu.Unlock()
		return false
	}
	start := !link.busy
	mark := h.markUpdating
	if start {
		link.busy, link.installFailure = true, ""
	} else if link.installFailure != "" {
		cause, mark = link.installFailure, h.markDown
	}
	h.mu.Unlock()
	if start {
		h.deploying.Go(func() { h.runDeploy(link) })
	}
	mark(held, cause)
	return true
}

// runDeploy installs the release this machine holds on link's farm machine and checks it, under the peer's deploy lock.
// It installs nothing once another hub's deploy kept that release or a newer one, or recorded one as new as failed.
// It then closes the farm's connection, so the farm's next Hello is reported afresh.
// A login that serves no install makes this listener push its releases to the peer over the link.
// It closes the connection then too, so the farm's next Hello takes the release that way.
// Any other failed install leaves the farm on a release that serves, and a later Hello deploys again.
func (h *hub) runDeploy(link *deployLink) {
	defer h.endDeploy(link)
	d := link.deploy
	held, ok, err := d.lock(h.deployCtx, true)
	if err != nil {
		netlog.Warn("farmlisten: the deploy lock is not taken", "peer", d.Peer, "err", err)
	}
	if !ok {
		return
	}
	defer held.Release()
	machine := *h.opts.Release
	signed, manifest, holds, err := heldRelease(machine)
	if err != nil || !holds {
		h.closeFarm(d.Peer)
		return
	}
	serial := manifest.Serial
	if kept, found := d.keptSerial(); !found || kept >= serial || h.failedSerial(link) >= serial {
		h.closeFarm(d.Peer)
		return
	}
	pluginTar := filepath.Join(machine.Dirs.ReleaseDir(), netdirs.ReleasePluginTarFileName)
	netlog.Info("farmlisten: deploying this machine's release over SSH", "peer", d.Peer, "serial", serial)
	// Written ahead of the install, since the login may complete it after this listener ended.
	_ = d.writeRecord(netdirs.DeployPendingName, deployRecord{Serial: serial, Installing: true})
	err = h.installOn(d, signed, pluginTar, machine.Lym)
	switch {
	case err == nil:
		_ = d.writeRecord(netdirs.DeployPendingName, deployRecord{Serial: serial})
		h.checkDeploy(link, serial, true, true)
	case h.deployCtx.Err() != nil:
	case errors.Is(err, errLoginServesNoInstall):
		netlog.Warn("farmlisten: the farm machine's login serves no install, so this listener pushes releases over the link",
			"peer", d.Peer, "err", err)
		d.removeRecord(netdirs.DeployPendingName)
		h.mu.Lock()
		link.unusable = err.Error()
		h.mu.Unlock()
		h.closeFarm(d.Peer)
	default:
		h.recoverInstall(link, serial, err)
	}
}

// recoverInstall brings link's farm machine back to serving after the install of serial failed with installErr.
// Such an install may have left no server running there.
// It starts the server there, and swaps back to the kept release only when no farm server is then connected,
// so a server that serves any release stays on it.
func (h *hub) recoverInstall(link *deployLink, serial uint64, installErr error) {
	d := link.deploy
	netlog.Warn("farmlisten: a deploy installed nothing", "peer", d.Peer, "serial", serial, "err", installErr)
	cause := fmt.Sprintf("the deploy of release %d over SSH installed nothing: %v; "+
		"way forward: fix the cause, then run `lym gate farm %s`, after which the farm's next connection deploys it again",
		serial, installErr, ReplaceListenerVerb)
	h.mu.Lock()
	link.installFailure = cause
	h.mu.Unlock()
	kept, _ := d.keptSerial()
	back := h.startAndCheck(link, kept, false)
	if h.deployCtx.Err() != nil {
		return
	}
	if back != "" && !h.farmConnected(d.Peer) {
		h.swapBackAndReport(link, fmt.Sprintf("farm machine of peer %s: the deploy of release %d installed nothing: %v; "+
			"no farm server serves there either: %s; ", d.Peer, serial, installErr, back), "")
	}
	if h.deployCtx.Err() != nil {
		return
	}
	d.removeRecord(netdirs.DeployPendingName)
	h.markPeerDown(d.Peer, cause)
}

// resumeDeploy takes up the check of a release whose deploy an earlier listener left pending.
// It holds the peer's deploy lock meanwhile.
// After a swap back from an unconfirmed install it closes the farm's connection,
// so the farm's next Hello may deploy that release again.
func (h *hub) resumeDeploy(link *deployLink) {
	again := false
	// Ahead of the deploy's end, which runs first, so the next Hello finds no deploy under way.
	defer func() {
		if again {
			h.closeFarm(link.deploy.Peer)
		}
	}()
	defer h.endDeploy(link)
	held, ok, err := link.deploy.lock(h.deployCtx, true)
	if err != nil {
		netlog.Warn("farmlisten: the deploy lock is not taken", "peer", link.deploy.Peer, "err", err)
	}
	if !ok {
		return
	}
	defer held.Release()
	// Another hub's listener may have ended the check while this one waited for the lock.
	if pending, found := link.deploy.readRecord(netdirs.DeployPendingName); found {
		again = h.checkDeploy(link, pending.Serial, false, !pending.Installing)
	}
}

// checkDeploy checks that the farm server started on the release of serial connects and reports it.
// fresh forgets a Hello seen before, for a check that follows an install.
// installed reports that the release's install is confirmed.
// A pass keeps the release when this machine holds it, and clears the pending record.
// A failure swaps the farm machine back to the kept release and reports it.
// It records the release as failed only when its install is confirmed.
// A listener that ends during the check leaves the pending record, and the next listener's check takes it up.
// It reports whether it swapped back from a release whose install is not confirmed.
func (h *hub) checkDeploy(link *deployLink, serial uint64, fresh, installed bool) bool {
	d := link.deploy
	cause := h.startAndCheck(link, serial, fresh)
	if h.deployCtx.Err() != nil {
		return false
	}
	if cause == "" {
		netlog.Info("farmlisten: a deployed release passed its check", "peer", d.Peer, "serial", serial)
		if signed, manifest, holds, err := heldRelease(*h.opts.Release); err == nil && holds && manifest.Serial == serial {
			lym, pluginTar := heldParts(*h.opts.Release)
			if err := d.keep(signed, lym, pluginTar); err != nil {
				netlog.Warn("farmlisten: the deployed release is not kept to swap back to", "peer", d.Peer, "serial", serial, "err", err)
			}
		}
		d.removeRecord(netdirs.DeployPendingName)
		return false
	}
	if !installed {
		h.swapBackAndReport(link, fmt.Sprintf("farm machine of peer %s: release %d, whose install was not confirmed, "+
			"failed its check: %s; ", d.Peer, serial, cause), "")
		return h.deployCtx.Err() == nil
	}
	h.mu.Lock()
	link.failed = max(link.failed, serial)
	h.mu.Unlock()
	after := fmt.Sprintf("; no release up to %d goes to that farm machine again", serial)
	if err := d.writeRecord(netdirs.DeployFailedName, deployRecord{Serial: serial, Cause: cause}); err != nil {
		after += fmt.Sprintf(", which holds only for this listener's life since the failed record is not written: %v", err)
	}
	if h.opts.RecordEvent != nil {
		h.opts.RecordEvent(fmt.Sprintf("release %d failed its check on the farm machine of peer %s after a deploy: %s", serial, d.Peer, cause))
	}
	h.swapBackAndReport(link, fmt.Sprintf("farm machine of peer %s: release %d failed its check after a deploy: %s; ",
		d.Peer, serial, cause), after)
	return false
}

// swapBackAndReport swaps link's farm machine back to the kept release and posts line with the outcome.
// after follows the words of a swap back that serves.
// A listener that ends during the swap back posts nothing.
func (h *hub) swapBackAndReport(link *deployLink, line, after string) {
	kept, backCause := h.swapBack(link)
	if h.deployCtx.Err() != nil {
		return
	}
	if backCause == "" {
		line += fmt.Sprintf("swapped back to release %d, which serves again%s", kept, after)
	} else {
		line += fmt.Sprintf("the swap back to the kept release failed too: %s; "+
			"way forward: the operator runs the peer setup script that `lym peer start` writes and prints on that machine, "+
			"from a shell outside any lym session", backCause)
	}
	netlog.Warn("farmlisten: " + line)
	if link.deploy.Report != nil {
		link.deploy.Report(line)
	}
}

// swapBack installs the kept release on link's farm machine and checks it.
// It returns the kept release's serial, and why the swap back failed, "" once the server on it serves.
// The pending record names the kept release meanwhile, with its install unconfirmed.
// It stays when the listener ends before the check does.
func (h *hub) swapBack(link *deployLink) (uint64, string) {
	d := link.deploy
	kept, found := d.keptSerial()
	if !found {
		d.removeRecord(netdirs.DeployPendingName)
		return 0, "no earlier release is kept on this machine to swap back to"
	}
	_ = d.writeRecord(netdirs.DeployPendingName, deployRecord{Serial: kept, Installing: true})
	cause := h.installKept(link, kept)
	if h.deployCtx.Err() == nil {
		d.removeRecord(netdirs.DeployPendingName)
	}
	return kept, cause
}

// installKept installs the kept release, of serial kept, on link's farm machine and checks it.
// It returns why that failed, "" once the server on it serves.
func (h *hub) installKept(link *deployLink, kept uint64) string {
	d := link.deploy
	signed, _, err := lymrelease.ReadRelease(d.keptDir())
	if err != nil {
		return err.Error()
	}
	pluginTar := filepath.Join(d.keptDir(), netdirs.ReleasePluginTarFileName)
	if err := h.installOn(d, signed, pluginTar, d.keptLym()); err != nil {
		return err.Error()
	}
	return h.startAndCheck(link, kept, true)
}

// startAndCheck starts the farm server on link's farm machine, trying a failed start again within the check bound.
// It then waits, within that bound anew, for the server's Hello to name the release of serial as running.
// It returns why the check failed, "" once it passed.
func (h *hub) startAndCheck(link *deployLink, serial uint64, fresh bool) string {
	seen := h.await(link, serial, fresh)
	defer h.stopAwaiting(link)
	bound := link.deploy.checkBound()
	starting, cancel := context.WithTimeout(h.deployCtx, bound)
	defer cancel()
	for {
		err := link.deploy.Start(starting)
		if err == nil {
			break
		}
		select {
		case <-starting.Done():
			return fmt.Sprintf("its server's start failed: %v", err)
		case <-time.After(deployStartRetry):
		}
	}
	timer := time.NewTimer(bound)
	defer timer.Stop()
	select {
	case <-seen:
		return ""
	case <-timer.C:
		return fmt.Sprintf("no farm server connected and reported release %d within %s", serial, bound)
	case <-h.deployCtx.Done():
		return "the listener ended during the check"
	}
}

// installOn sends the release signed to the login of d's farm machine.
// The plugin tar at pluginTar and the lym at lym go with it.
// It returns an error naming what the login printed when the login installed nothing.
// That error wraps errLoginServesNoInstall when the login does not serve the release install.
// A payload this machine cannot write is returned as its own error.
func (h *hub) installOn(d Deploy, signed lymrelease.Signed, pluginTar, lym string) error {
	ctx, cancel := context.WithTimeout(h.deployCtx, deployInstallBound)
	defer cancel()
	cmd := d.Install(ctx)
	payload, writer := io.Pipe()
	cmd.Stdin = payload
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	written := make(chan error, 1)
	go func() {
		err := peerengine.WriteReleasePayload(writer, signed, pluginTar, lym)
		writer.CloseWithError(err)
		written <- err
	}()
	err := spawn.Run(cmd, "the login that installs a release on the farm machine of peer "+d.Peer)
	// The payload's writer ends once its reader is closed, when the login stopped reading early.
	payload.Close()
	// A closed pipe says the login stopped reading, which its own exit explains.
	if writeErr := <-written; writeErr != nil && !errors.Is(writeErr, io.ErrClosedPipe) {
		return fmt.Errorf("this machine cannot send the release to the farm machine of peer %s: %w", d.Peer, errors.Join(writeErr, err))
	}
	if err == nil {
		return nil
	}
	printed := strings.TrimSpace(stderr.String())
	// A login that runs the farm entry refuses the word as any command it does not serve.
	if strings.Contains(printed, fmt.Sprintf("command %q is none of", peerengine.ReleaseInstallWord)) {
		err = fmt.Errorf("%w: %w", errLoginServesNoInstall, err)
	}
	return fmt.Errorf("the login on the farm machine of peer %s installed no release: %w: %s", d.Peer, err, printed)
}
