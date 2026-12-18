// update.go holds the farm server's self-update.
// The server probes the lym of a release a caller pushes, puts it in place and restarts as it.
// It also holds the record the install directory keeps of the updates across restarts.

package farmserve

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/spawn"
)

// maxUpdateBytes bounds the binary an update may send, so a broken caller cannot fill the install directory.
const maxUpdateBytes = 512 << 20

// updateProbeBound bounds the probe of an update's binary.
const updateProbeBound = farmwire.UpdateProbeBound

// updateProbeOutputDelay bounds how long the probe's output is read after the probe exited.
const updateProbeOutputDelay = 10 * time.Second

// probeBusyFirstDelay is the wait before the first new start of a probe refused because its binary is open for writing.
// Each later wait doubles it, up to probeBusyDelayCeiling.
const probeBusyFirstDelay = 100 * time.Millisecond

// probeBusyDelayCeiling is the longest wait between two starts of such a probe.
const probeBusyDelayCeiling = time.Second

// shortBuildDigits is how many hex digits of a build id a message names.
const shortBuildDigits = 12

// refusedWayForward is the way forward of a refused build.
// The farm takes that build again only once the caller's build changes.
const refusedWayForward = "the farm takes this build again only once the caller's build changes: " +
	"fix each cause it names, then deploy a new lym"

// maxRefusedBuilds bounds how many refused builds the update record keeps; a further refusal drops the oldest.
const maxRefusedBuilds = 8

// updateRetryAfter is how long the farm waits before it closes the caller's connection.
// The wait follows a refusal caused on the farm machine.
// The caller's next connection then sends the update again.
const updateRetryAfter = 5 * time.Minute

// updateRecord is what the install directory keeps of the farm's updates across restarts.
type updateRecord struct {
	// Refused are the builds the farm refused for good, oldest first, at most maxRefusedBuilds of them.
	Refused []refusedBuild `json:"refused_builds,omitempty"`
}

// refusedBuild is one build the farm refused for good.
type refusedBuild struct {
	// Build is the build id of the refused update.
	Build string `json:"build"`
	// Cause says why the farm refused it, with the way forward.
	Cause string `json:"cause"`
	// Serial is the serial of the release the build is the lym of, 0 for a build that came with no release.
	Serial uint64 `json:"serial,omitempty"`
}

// refusal returns why the record refuses build for good, "" when it does not.
func (r updateRecord) refusal(build string) string {
	for _, refused := range r.Refused {
		if refused.Build == build {
			return refused.Cause
		}
	}
	return ""
}

// refuse records build as refused for good, for cause.
// A build refused before takes the new cause and becomes the newest; past maxRefusedBuilds the oldest are dropped.
func (r *updateRecord) refuse(build, cause string) {
	r.refuseRelease(build, 0, cause)
}

// refuseRelease records build, the lym of the release with serial, as refused for good, for cause.
// A build refused before takes the new cause and serial and becomes the newest;
// past maxRefusedBuilds the oldest are dropped.
func (r *updateRecord) refuseRelease(build string, serial uint64, cause string) {
	r.Refused = slices.DeleteFunc(r.Refused, func(refused refusedBuild) bool { return refused.Build == build })
	r.Refused = append(r.Refused, refusedBuild{Build: build, Cause: cause, Serial: serial})
	if excess := len(r.Refused) - maxRefusedBuilds; excess > 0 {
		r.Refused = r.Refused[excess:]
	}
}

// updateRecordPath returns the update record's path in installDir.
func updateRecordPath(installDir string) string {
	return filepath.Join(installDir, netdirs.FarmUpdateRecordName)
}

// readUpdateRecord returns the update record of installDir.
// A record that cannot be read is warned about and reads as empty.
func readUpdateRecord(installDir string) updateRecord {
	path := updateRecordPath(installDir)
	record, _, err := records.ReadJSON[updateRecord](path, path+".lock")
	if err != nil {
		netlog.Warn("farmserve: the update record is not read, so it reads as empty", "path", path, "err", err)
	}
	return record
}

// changeUpdateRecord applies change to the update record of installDir and writes it.
// A write that fails is warned about.
func changeUpdateRecord(installDir string, change func(*updateRecord)) {
	if err := writeUpdateRecord(installDir, change); err != nil {
		netlog.Warn("farmserve: the update record is not written", "dir", installDir, "err", err)
	}
}

// writeUpdateRecord applies change to the update record of installDir and writes it.
func writeUpdateRecord(installDir string, change func(*updateRecord)) error {
	record := readUpdateRecord(installDir)
	change(&record)
	path := updateRecordPath(installDir)
	if err := records.WriteJSON(path, path+".lock", record); err != nil {
		return fmt.Errorf("farmserve: write the update record %s: %w", path, err)
	}
	return nil
}

// removeUpdateLeftovers removes what an ended server left in installDir while it received or stored a release.
func removeUpdateLeftovers(installDir string) {
	leftovers, err := filepath.Glob(filepath.Join(installDir, netdirs.FarmUpdatePrefix+"*"))
	if err != nil {
		netlog.Warn("farmserve: the install directory's update leftovers are not listed", "dir", installDir, "err", err)
		return
	}
	for _, leftover := range leftovers {
		if err := os.RemoveAll(leftover); err != nil {
			netlog.Warn("farmserve: an update leftover stays", "path", leftover, "err", err)
		}
	}
}

// retryClause returns the way forward of a refusal whose cause lies on the farm machine, and the time the refusal lifts.
// The farm closes the caller's connection at that time, so the caller's next connection sends the update again.
func (u *updater) retryClause() (string, time.Time) {
	at := u.opts.Now().Add(updateRetryAfter)
	return fmt.Sprintf("the farm closes this caller's connection at %s, and its next connection sends the update again",
		at.UTC().Format(time.RFC3339)), at
}

// shortBuild returns the first hex digits of build id, as a message names it.
func shortBuild(id string) string {
	return id[:min(len(id), shortBuildDigits)]
}

// withoutFlag returns args with every flag argument dropped.
func withoutFlag(args []string, flag string) []string {
	return slices.DeleteFunc(slices.Clone(args), func(arg string) bool { return arg == flag })
}

// updater takes the updates callers send, one at a time, and restarts the server as the binary it put in place.
// It is safe for concurrent use.
type updater struct {
	opts    Options
	sched   *scheduler
	machine *machine
	// ctx ends with the server.
	ctx context.Context
	// restart ends the server, which then restarts as binary.
	restart func(binary string)
	// goroutines counts the waits of the updates, which the server's end waits for.
	goroutines *sync.WaitGroup
	// releases are the release records of the install directory.
	releases *releaseStore
	// connectedOnce settles the previous binary at a swapped start's first connection.
	connectedOnce sync.Once
	// unfitShare is the signature file of the last shared release whose parts failed their check, nil while none did.
	// Only the goroutine that follows the release share reads and writes it.
	unfitShare os.FileInfo

	// mu guards pending, blocked and the received state, release and claimed mark of each update.
	mu      sync.Mutex
	pending *incomingUpdate
	// blocked are the connections refused while pending was taken.
	// Each is closed once pending ends, so its caller connects again and asks anew.
	blocked []*connection
}

// incomingUpdate is the binary one caller sends, from its begin until the server put it in place or gave it up.
type incomingUpdate struct {
	build string
	conn  *connection
	path  string
	file  *os.File
	// release is the pushed release whose lym the binary is.
	release *incomingRelease
	// installed says the server's machine installed the binary itself, so no caller sends it and conn and file are nil.
	installed bool
	// shared says the binary is the lym of the release the server's machine shares.
	// No caller sends it, so conn and file are nil.
	shared bool
	// claimed is set by whichever comes first: the swap, or a repin that gives the update up.
	claimed bool
	// digest and size are those of what arrived so far.
	digest hash.Hash
	size   int64
	// arrived is set, and whole closed, once the binary arrived whole and matched build.
	arrived bool
	whole   chan struct{}
	// over is closed once the update is given up.
	over chan struct{}
}

// begin takes c's request to update the farm to build, and returns the update it receives.
// It returns why the farm takes no update instead.
// While it takes one, every new grant of every caller waits for the update.
// A build the farm refused for good stays refused.
func (u *updater) begin(c *connection, build string) (*incomingUpdate, string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.sched.draining() {
		return nil, drainRefusal
	}
	if refusal := readUpdateRecord(u.opts.InstallDir).refusal(build); refusal != "" {
		return nil, refusal
	}
	if u.pending != nil {
		u.blocked = append(u.blocked, c)
		switch {
		case u.pending.installed:
			return nil, fmt.Sprintf("the farm restarts as lym build %s, which its machine installed; "+
				"way forward: this caller asks again at its next connection, once the farm has restarted", shortBuild(u.pending.build))
		case u.pending.shared:
			return nil, fmt.Sprintf("the farm takes lym build %s, which its machine shares; "+
				"way forward: this caller asks again at its next connection, once that update has ended", shortBuild(u.pending.build))
		}
		return nil, takenFromAnother(u.pending.build)
	}
	file, err := os.CreateTemp(u.opts.InstallDir, netdirs.FarmUpdatePrefix+"*")
	if err != nil {
		clause, at := u.retryClause()
		c.closeAt(at)
		return nil, fmt.Sprintf("the farm cannot receive an update: %v; way forward: free space on the farm machine's disk; %s", err, clause)
	}
	p := &incomingUpdate{
		build: build, conn: c, path: file.Name(), file: file, digest: sha256.New(),
		whole: make(chan struct{}), over: make(chan struct{}),
	}
	u.pending = p
	idle := u.sched.holdForUpdate("update: the farm takes lym build " + shortBuild(build) +
		" once its active runs end; new runs wait for it")
	netlog.Info("farmserve: taking an update", "hub", c.dialer.hub, "build", build)
	u.goroutines.Go(func() { u.await(p, idle) })
	return p, ""
}

// takenFromAnother returns why a caller is refused while the farm takes lym build from another one.
func takenFromAnother(build string) string {
	return fmt.Sprintf("the farm takes lym build %s from another caller; "+
		"way forward: this caller asks for its build again at its next connection, once that update has ended",
		shortBuild(build))
}

// blockBehindPending reports whether the pending update is of the release with serial whose lym is build.
// When it is, c is closed once that update ends.
func (u *updater) blockBehindPending(c *connection, serial uint64, build string) bool {
	u.mu.Lock()
	defer u.mu.Unlock()
	p := u.pending
	if p == nil || p.release == nil || p.release.manifest.Serial != serial || p.build != build {
		return false
	}
	u.blocked = append(u.blocked, c)
	return true
}

// receive appends the chunk body carries to p's binary.
// After the last chunk it closes whole once the binary matches p's build.
// A chunk out of order, past maxUpdateBytes or ending a binary that does not match gives the update up.
// It then closes the caller's connection, so its next one sends the binary again.
// It runs on the goroutine that reads the caller's frames.
func (u *updater) receive(p *incomingUpdate, body []byte) {
	var chunk farmwire.UpdateChunk
	decodeErr := json.Unmarshal(body, &chunk)
	u.mu.Lock()
	if u.pending != p || p.arrived {
		u.mu.Unlock()
		return
	}
	cause := ""
	switch {
	case decodeErr != nil:
		cause = fmt.Sprintf("a chunk does not decode: %v", decodeErr)
	case chunk.Offset != p.size:
		cause = fmt.Sprintf("a chunk at offset %d arrived where %d was due", chunk.Offset, p.size)
	case p.size+int64(len(chunk.Data)) > maxUpdateBytes:
		cause = fmt.Sprintf("the binary passes the bound of %d bytes", maxUpdateBytes)
	default:
		cause = p.add(chunk)
	}
	u.mu.Unlock()
	if cause != "" {
		netlog.Warn("farmserve: gave up an update", "build", p.build, "cause", cause)
		p.conn.dialer.running.Go(func() {
			u.giveUp(p, "the farm received no whole lym build "+shortBuild(p.build)+": "+cause+
				"; way forward: the caller's next connection sends it again")
			p.conn.conn.Close()
		})
	}
}

// add writes chunk to p's file, and marks the binary arrived after the last chunk.
// The binary must then match p's build, and the release's plugin tar must have arrived whole and checked.
// It returns why the binary is given up, "" when it is not; the caller holds the updater's mu.
func (p *incomingUpdate) add(chunk farmwire.UpdateChunk) string {
	if _, err := p.file.Write(chunk.Data); err != nil {
		return fmt.Sprintf("the binary cannot be written: %v", err)
	}
	p.digest.Write(chunk.Data)
	p.size += int64(len(chunk.Data))
	if !chunk.Last {
		return ""
	}
	if got := hex.EncodeToString(p.digest.Sum(nil)); got != p.build {
		return fmt.Sprintf("the binary that arrived has SHA-256 %s, not the %s asked for", shortBuild(got), shortBuild(p.build))
	}
	if p.release == nil || !p.release.whole {
		return "the release's plugin tar has not arrived whole and checked"
	}
	if err := p.file.Close(); err != nil {
		return fmt.Sprintf("the binary cannot be written: %v", err)
	}
	p.arrived = true
	close(p.whole)
	return ""
}

// await puts p in place once it arrived whole, no run holds slots and no provision runs, and restarts the server as it.
// It gives p up when the server ends first or the probe of p's binary fails.
func (u *updater) await(p *incomingUpdate, idle <-chan struct{}) {
	for _, ready := range []<-chan struct{}{p.whole, idle} {
		select {
		case <-ready:
		case <-p.over:
			return
		case <-u.ctx.Done():
			u.giveUp(p, "")
			return
		}
	}
	select {
	case <-u.machine.holdProvisions():
	case <-u.ctx.Done():
		u.machine.releaseProvisions()
		u.giveUp(p, "")
		return
	}
	u.mu.Lock()
	dropped := p.claimed
	p.claimed = true
	u.mu.Unlock()
	if dropped {
		u.machine.releaseProvisions()
		return
	}
	place := u.swap
	switch {
	case p.installed:
		place = u.useInstalled
	case u.opts.OwnUser != nil:
		place = u.installOwn
	}
	binary, refusal, retryAt := place(p)
	if binary != "" {
		u.restart(binary)
		return
	}
	u.machine.releaseProvisions()
	u.giveUp(p, refusal)
	// An update no caller sent is taken again at the next read of its directory.
	if !retryAt.IsZero() && p.conn != nil {
		p.conn.closeAt(retryAt)
	}
}

// pendingSerial returns the serial of the release whose lym the farm takes as an update, 0 while it takes none.
func (u *updater) pendingSerial() uint64 {
	u.mu.Lock()
	defer u.mu.Unlock()
	if u.pending == nil || u.pending.release == nil {
		return 0
	}
	return u.pending.release.manifest.Serial
}

// dropUnpinned gives up the pending update whose release does not verify against key, unless its swap has begun.
// It closes the connection of the caller that sent it, so the caller connects again and is told the pin.
func (u *updater) dropUnpinned(key ed25519.PublicKey) {
	u.mu.Lock()
	p := u.pending
	drop := p != nil && p.release != nil && !p.claimed
	if drop {
		_, err := lymrelease.Verify(p.release.signed, key, lymrelease.ThisPlatform())
		drop = err != nil
	}
	if drop {
		p.claimed = true
	}
	u.mu.Unlock()
	if !drop {
		return
	}
	netlog.Warn("farmserve: gave up an update whose release the new pin does not verify", "build", p.build)
	u.giveUp(p, "")
	if p.conn != nil {
		p.conn.conn.Close()
	}
}

// giveUp ends p without putting it in place.
// It removes the received file and the release's plugin spool, and lifts the hold on new grants.
// It closes the connections refused meanwhile, so their callers ask anew.
// A non-empty refusal is why the farm takes no run of p's caller, and the caller is told it.
// The refusal of an update no caller sent is logged instead.
func (u *updater) giveUp(p *incomingUpdate, refusal string) {
	u.mu.Lock()
	if u.pending != p {
		u.mu.Unlock()
		return
	}
	u.pending = nil
	blocked := u.blocked
	u.blocked = nil
	release := p.release
	close(p.over)
	u.mu.Unlock()
	if release != nil {
		release.discard()
	}
	// A file closed after the last chunk refuses a second close, which removes nothing.
	_ = p.file.Close()
	if err := os.Remove(p.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		netlog.Warn("farmserve: an update's binary stays in the install directory", "path", p.path, "err", err)
	}
	u.sched.endUpdateHold()
	for _, c := range blocked {
		c.conn.Close()
	}
	switch {
	case refusal == "":
	case p.conn != nil:
		p.conn.refuseRuns(refusal)
	default:
		netlog.Warn("farmserve: gave up an update no caller sent", "build", p.build, "cause", refusal)
	}
}

// leave forgets c once its connection ended: an update c had not sent whole is given up.
func (u *updater) leave(c *connection) {
	u.mu.Lock()
	u.blocked = slices.DeleteFunc(u.blocked, func(blocked *connection) bool { return blocked == c })
	p := u.pending
	sending := p != nil && p.conn == c && !p.arrived
	u.mu.Unlock()
	if sending {
		u.giveUp(p, "")
	}
}

// connected settles the previous binary once a swapped start has connected to a caller for the first time.
// The lym of an earlier release stays, so a later failure can return to it; any other binary is removed.
func (u *updater) connected() {
	if !u.opts.Swapped {
		return
	}
	u.connectedOnce.Do(func() {
		previous := filepath.Join(u.opts.InstallDir, netdirs.FarmPreviousServerName)
		if keepsPrevious(u.opts.InstallDir) {
			netlog.Info("farmserve: kept the previous binary, an earlier release's lym", "path", previous)
			return
		}
		if err := os.Remove(previous); err != nil && !errors.Is(err, fs.ErrNotExist) {
			netlog.Warn("farmserve: the previous binary stays after the first connection", "path", previous, "err", err)
			return
		}
		netlog.Info("farmserve: removed the previous binary after the first connection", "path", previous)
		if err := u.releases.dropPrevious(); err != nil {
			netlog.Warn("farmserve: the previous release's record stays", "err", err)
		}
	})
}

// swap probes p's binary.
// Once the probe passes, it puts p's at the installed server's path and makes p's release the stored one.
// It keeps the server's own binary as the previous one, with the record of the release the farm ran.
// It does not rename a server that runs as the previous binary already.
// A farm that ran no release keeps neither, except a previous binary the server runs as.
// It returns the binary to restart as.
// Otherwise it returns why the farm refused the update, with the way forward.
// A failed probe's refusal is recorded for good.
// A release below the stored one's serial is refused too, and not recorded.
// A failed rename or store is not recorded either, and leaves the binaries and both releases' records as they were.
// Then retryAt is when the caller's connection is to close for a retry.
// A server that ends during the probe returns neither.
func (u *updater) swap(p *incomingUpdate) (binary, refusal string, retryAt time.Time) {
	if cause := u.probe(p.path); cause != "" {
		if u.ctx.Err() != nil {
			return "", "", time.Time{}
		}
		refusal = "the farm refused lym build " + shortBuild(p.build) + ": " + cause
		changeUpdateRecord(u.opts.InstallDir, func(record *updateRecord) {
			record.refuseRelease(p.build, p.release.manifest.Serial, refusal)
		})
		netlog.Warn("farmserve: refused an update", "build", p.build, "cause", cause)
		return "", refusal, time.Time{}
	}
	// A release stored while this one was taken must not be replaced by an older one.
	if stored, above := u.releases.storedAbove(p.release.manifest.Serial); above {
		return "", fmt.Sprintf("the farm stores release %d, newer than release %d of lym build %s; "+
			"way forward: deploy a newer signed lym", stored, p.release.manifest.Serial, shortBuild(p.build)), time.Time{}
	}
	own := u.opts.RunnerBinary
	installed := filepath.Join(u.opts.InstallDir, netdirs.FarmServerName)
	previous := filepath.Join(u.opts.InstallDir, netdirs.FarmPreviousServerName)
	// A server that a start script of an earlier build started as the previous binary is that binary already.
	keepsOwn := own != previous
	_, _, runsRelease := u.releases.running()
	retry := func(failed string, err error) (string, string, time.Time) {
		clause, at := u.retryClause()
		return "", fmt.Sprintf("the farm could not %s: %v; way forward: fix the cause on the farm machine; %s", failed, err, clause), at
	}
	// The earlier release's record and binary are set aside where the swap writes, so a failed swap puts them back.
	var overwritten []string
	if runsRelease {
		overwritten = append(overwritten, netdirs.FarmPreviousReleaseDirName)
	}
	if keepsOwn {
		overwritten = append(overwritten, netdirs.FarmPreviousServerName)
	}
	restoreEarlier, discardEarlier, err := u.releases.setAside(overwritten...)
	if err != nil {
		return retry("set the earlier release aside", err)
	}
	restoreRecords := func() {
		if runsRelease {
			if err := u.releases.dropPrevious(); err != nil {
				netlog.Warn("farmserve: the copied release record stays", "err", err)
			}
		}
		restoreEarlier()
	}
	if runsRelease {
		if err := u.releases.keepStoredAsPrevious(); err != nil {
			restoreRecords()
			return retry("keep the record of the release it runs", err)
		}
	}
	restoreOwn := func() {
		if !keepsOwn {
			return
		}
		if err := os.Rename(previous, own); err != nil {
			netlog.Warn("farmserve: the server's own binary stays as the previous one", "path", previous, "err", err)
		}
	}
	if keepsOwn {
		if err := os.Rename(own, previous); err != nil {
			restoreRecords()
			return retry("keep its own binary as the previous one", err)
		}
	}
	if err := os.Rename(p.path, installed); err != nil {
		restoreOwn()
		restoreRecords()
		return retry("put lym build "+shortBuild(p.build)+" in place", err)
	}
	if err := u.releases.store(p.release, runsRelease || !keepsOwn); err != nil {
		if backErr := os.Rename(installed, p.path); backErr != nil {
			netlog.Warn("farmserve: the update's binary stays in the installed server's place", "path", installed, "err", backErr)
		}
		restoreOwn()
		restoreRecords()
		return retry("store the release of lym build "+shortBuild(p.build), err)
	}
	discardEarlier()
	p.release.discard()
	netlog.Info("farmserve: put an update in place", "build", p.build, "previous", previous)
	return installed, "", time.Time{}
}

// probe runs the binary at path in its probe mode with the server's own flags.
// It returns "" once the probe passes and prints this server's handshake version.
// Otherwise it returns why the binary may not serve, with the way forward.
func (u *updater) probe(path string) string {
	if err := os.Chmod(path, 0o700); err != nil {
		return fmt.Sprintf("it cannot be made executable: %v; way forward: %s", err, refusedWayForward)
	}
	ctx, cancel := context.WithTimeout(u.ctx, updateProbeBound)
	defer cancel()
	printed, output, err := u.runProbeUntilStarted(ctx, path)
	var exited *exec.ExitError
	switch {
	case err == nil && printed == strconv.Itoa(u.opts.HandshakeVersion):
		return ""
	case err == nil:
		return fmt.Sprintf("its probe prints handshake version %q, and this farm's pairings speak %d; way forward: %s",
			printed, u.opts.HandshakeVersion, refusedWayForward)
	case errors.As(err, &exited) && exited.ExitCode() == farmwire.ProbeMachineExit:
		return fmt.Sprintf("its start probes fail on this machine: %s; way forward: %s", output, refusedWayForward)
	}
	return fmt.Sprintf("its probe failed: %v: %s; "+
		"way forward: deploy a lym whose `lym %s %s` passes, and the caller's next connection sends it",
		err, output, farmwire.FarmCommand, farmwire.ProbeMode)
}

// runProbeUntilStarted runs the probe mode of the binary at path, and returns what it printed on stdout and stderr.
// A start refused because the binary is open for writing is tried again until the binary starts or ctx ends.
// Such a refusal comes before the binary runs and says nothing about the binary.
// It passes once every writer lets go.
// A child forked while the binary was written lets go only when it execs, which a loaded machine can delay for seconds.
// The error is that of the last start, also when ctx ends a wait between two.
func (u *updater) runProbeUntilStarted(ctx context.Context, path string) (printed, output string, err error) {
	delay := probeBusyFirstDelay
	for attempt := 1; ; attempt++ {
		var stdout, stderr bytes.Buffer
		cmd := spawn.Command(ctx, path,
			append([]string{farmwire.FarmCommand, farmwire.ProbeMode}, withoutFlag(u.opts.Args, farmwire.SwappedFlag)...)...)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		cmd.WaitDelay = updateProbeOutputDelay
		err = spawn.Run(cmd, "probe of an update, attempt "+strconv.Itoa(attempt))
		printed, output = strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String())
		if !spawn.IsBusy(err) {
			return printed, output, err
		}
		select {
		case <-u.opts.After(delay):
		case <-ctx.Done():
			return printed, output, err
		}
		delay = min(2*delay, probeBusyDelayCeiling)
	}
}

// restorePrevious puts the previous binary back in the server's place once a swapped start's probes failed with cause.
// It records the start's own build as refused for good, so no caller of that build updates the farm again.
// A start that runs the stored release also gives that release up, previous binary or not.
// It puts nothing back and returns an error when the release cannot be given up.
// It returns the binary to restart as, or "" when there is no previous binary.
func restorePrevious(opts Options, cause error) (string, error) {
	previous := filepath.Join(opts.InstallDir, netdirs.FarmPreviousServerName)
	_, statErr := os.Stat(previous)
	hasPrevious := !errors.Is(statErr, fs.ErrNotExist)
	_, _, runsRelease := newReleaseStore(opts.InstallDir, opts.BuildID).running()
	if !hasPrevious && !runsRelease {
		return "", nil
	}
	refusal := fmt.Sprintf("the farm refused lym build %s: its start probes failed once it was put in place: %v; "+
		"way forward: %s", shortBuild(opts.BuildID), cause, refusedWayForward)
	if runsRelease {
		if err := RefuseStoredRelease(opts.InstallDir, refusal, hasPrevious); err != nil {
			return "", fmt.Errorf("farmserve: give up the release whose start probes failed; way forward: "+
				"free the install directory %s of whatever blocks the write, then start the farm again: %w", opts.InstallDir, err)
		}
	} else {
		changeUpdateRecord(opts.InstallDir, func(record *updateRecord) {
			// An entry that names a release's serial stays as it is.
			recorded := slices.ContainsFunc(record.Refused, func(refused refusedBuild) bool {
				return refused.Build == opts.BuildID && refused.Serial != 0
			})
			if !recorded {
				record.refuse(opts.BuildID, refusal)
			}
		})
	}
	if !hasPrevious {
		return "", nil
	}
	if err := os.Rename(previous, opts.RunnerBinary); err != nil {
		return "", fmt.Errorf("farmserve: put the previous binary back: %w", err)
	}
	netlog.Warn("farmserve: put the previous binary back, since the updated server's start probes failed", "err", cause)
	return opts.RunnerBinary, nil
}
