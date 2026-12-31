// update.go holds the farm server's self-update.
// The server probes the lym of a release a caller pushes, puts it in place and restarts as it.
// It also holds the record the install directory keeps of the updates across restarts.

package farmserve

import (
	"bytes"
	"context"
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
// Each later wait doubles it, up to a ceiling.
const probeBusyFirstDelay = 100 * time.Millisecond

// probeBusyDelayCeiling is the longest wait between two starts of such a probe.
const probeBusyDelayCeiling = time.Second

// shortBuildDigits is how many hex digits of a build id a message names.
const shortBuildDigits = 12

// refusedWayForward is the way forward of a build refused for a fault of its own.
const refusedWayForward = "the farm takes this build again only once the caller's build changes: " +
	"fix each cause it names, then deploy a new lym"

// newerReleaseWayForward is the way forward of a refusal that a newer release lifts, also one of the same build.
const newerReleaseWayForward = "fix each cause it names, then make a new signed deploy: " +
	"the farm probes this build again once a newer release brings it"

// maxRefusedBuilds bounds how many refused builds the update record keeps; a further refusal drops the oldest.
const maxRefusedBuilds = 8

// updateRetryAfter is how long the farm waits before it closes the caller's connection.
// The wait follows a refusal caused on the farm machine.
// The caller's next connection then sends the update again.
const updateRetryAfter = 5 * time.Minute

// updateRecord is what the install directory keeps of the farm's updates across restarts.
type updateRecord struct {
	// Refused are the builds the farm refused, oldest first, at most a fixed number of them.
	Refused []refusedBuild `json:"refused_builds,omitempty"`
}

// refusedBuild is one build the farm refused.
// It is refused for good, unless the fault was the farm machine's: a newer release may then bring it again.
type refusedBuild struct {
	// Build is the build id of the refused update.
	Build string `json:"build"`
	// Cause says why the farm refused it, with the way forward.
	Cause string `json:"cause"`
	// Serial is the serial of the release the build is the lym of, 0 for a build that came with no release.
	Serial uint64 `json:"serial,omitempty"`
	// MachineFault says the farm machine was at fault, not the build.
	MachineFault bool `json:"machine_fault,omitempty"`
}

// refusal returns why the record refuses build for good, whatever release brings it, "" when it does not.
func (r updateRecord) refusal(build string) string {
	for _, refused := range r.Refused {
		if refused.Build == build && !refused.MachineFault {
			return refused.Cause
		}
	}
	return ""
}

// releaseRefusal returns why the record refuses the release with serial whose lym is build, "" when it does not.
// A build refused for a fault of the farm machine is refused no longer in a release newer than the refused one.
func (r updateRecord) releaseRefusal(build string, serial uint64) string {
	for _, refused := range r.Refused {
		mayBeMended := refused.MachineFault && serial > refused.Serial
		if refused.Serial == serial || refused.Build == build && !mayBeMended {
			return refused.Cause
		}
	}
	return ""
}

// markMachineFault records that build, refused before, was refused for a fault of the farm machine.
func (r *updateRecord) markMachineFault(build string) {
	for i := range r.Refused {
		if r.Refused[i].Build == build {
			r.Refused[i].MachineFault = true
		}
	}
}

// refuse records build, with no release's serial, as refused for cause.
// The refusal is for good unless the entry is marked as a fault of the farm machine.
// A build refused before takes the new cause and becomes the newest;
// past the bound on refused builds the oldest are dropped.
func (r *updateRecord) refuse(build, cause string) {
	r.refuseRelease(build, 0, cause)
}

// refuseRelease records build, the lym of the release with serial, as refused for cause.
// The refusal is for good unless the entry is marked as a fault of the farm machine.
// A build refused before takes the new cause and serial and becomes the newest;
// past the bound on refused builds the oldest are dropped.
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
// The caller's connection is to close at that time, for a retry.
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

	// mu guards pending, blocked and the received state and release of each update.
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
	// digest and size are those of what arrived so far.
	digest hash.Hash
	size   int64
	// arrived is set, and whole closed, once the binary arrived whole and matched build.
	arrived bool
	whole   chan struct{}
	// over is closed once the update is given up.
	over chan struct{}
	// lift ends the update's own hold on new grants, and no later update's.
	lift func()
}

// begin takes c's request to update the farm to build, and returns the update it receives.
// It returns why the farm takes no update instead.
// While it takes one, every new grant of every caller waits for the update.
// A build the farm refused for good stays refused.
func (u *updater) begin(c *connection, build string) (*incomingUpdate, string) {
	u.mu.Lock()
	defer u.mu.Unlock()
	facts := updateBeginFacts{recordRefusal: readUpdateRecord(u.opts.InstallDir).refusal(build)}
	if p := u.pending; p != nil {
		facts.pending, facts.installed, facts.shared, facts.pendingBuild = true, p.installed, p.shared, p.build
	}
	refusal, blocked := updateBeginRefusal(facts)
	if blocked {
		u.blocked = append(u.blocked, c)
	}
	if refusal != "" {
		return nil, refusal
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
	idle, lift := u.sched.holdForUpdate("update: the farm takes lym build " + shortBuild(build) +
		" once its active runs end; new runs wait for it")
	p.lift = lift
	netlog.Info("farmserve: taking an update", "hub", c.served.key, "build", build)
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
// When it gives the update up, it closes the caller's connection, so its next one sends the binary again.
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
		p.conn.served.running.Go(func() {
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

// giveUp ends p without putting it in place.
// It removes the received file and the release's plugin spool, and lifts p's own hold on new grants.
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
	p.lift()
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

// swap puts p's binary at the installed server's path and makes p's release the stored one, once the probe passes.
// It keeps a copy of the server's own binary as the previous one, with the record of the release the farm ran.
// A server that runs as the previous binary already is not copied.
// An installed server stays at its path until p's binary replaces it, so that path is never empty.
// A farm that ran no release keeps neither, except a previous binary the server runs as.
// It returns the binary to restart as, or else why the farm refused the update, with the way forward.
// A failed probe's refusal is recorded, with whether the farm machine was at fault.
// A release below the stored one's serial is refused too, and not recorded.
// A failed rename or store is not recorded either.
// A failed rename leaves the binaries and both releases' records as they were.
// A failed store leaves the previous binary and the records so, and the server's own binary at the installed path.
// Then retryAt is when the caller's connection is to close for a retry.
// A server that ends during the probe returns neither.
func (u *updater) swap(p *incomingUpdate) (binary, refusal string, retryAt time.Time) {
	if cause, machineFault := u.probe(p.path); cause != "" {
		if u.ctx.Err() != nil {
			return "", "", time.Time{}
		}
		refusal = "the farm refused lym build " + shortBuild(p.build) + ": " + cause
		changeUpdateRecord(u.opts.InstallDir, func(record *updateRecord) {
			record.refuseRelease(p.build, p.release.manifest.Serial, refusal)
			if machineFault {
				record.markMachineFault(p.build)
			}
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
	dropOwnCopy := func() {
		if keepsOwn {
			removeStaged(previous)
		}
	}
	if keepsOwn {
		if err := copyBinary(own, previous); err != nil {
			restoreRecords()
			return retry("keep its own binary as the previous one", err)
		}
	}
	if err := os.Rename(p.path, installed); err != nil {
		dropOwnCopy()
		restoreRecords()
		return retry("put lym build "+shortBuild(p.build)+" in place", err)
	}
	if err := u.releases.store(p.release, runsRelease || !keepsOwn); err != nil {
		var backErr error
		if keepsOwn {
			// Moving the copy needs no free space, which the failed store may have lacked.
			// The copy may be the only one left of the server's binary, so it stays when it cannot be moved.
			backErr = os.Rename(previous, installed)
		} else {
			backErr = copyBinary(own, installed)
		}
		if backErr != nil {
			netlog.Warn("farmserve: the update's binary stays in the installed server's place", "path", installed, "err", backErr)
		}
		restoreRecords()
		return retry("store the release of lym build "+shortBuild(p.build), err)
	}
	discardEarlier()
	p.release.discard()
	netlog.Info("farmserve: put an update in place", "build", p.build, "previous", previous)
	return installed, "", time.Time{}
}

// copyBinary makes the file at target a copy of the binary at source, which its owner may run.
// Target never holds part of the copy, and its directory is the install directory.
func copyBinary(source, target string) error {
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	defer file.Close()
	staged, err := stageCopy(file, filepath.Dir(target))
	if err != nil {
		return err
	}
	err = os.Chmod(staged, 0o700)
	if err == nil {
		err = os.Rename(staged, target)
	}
	if err != nil {
		removeStaged(staged)
	}
	return err
}

// probe runs the binary at path in its probe mode with the server's own flags.
// It returns "" once the probe passes and prints this server's handshake version.
// Otherwise it returns why the binary may not serve, with the way forward.
// machineFault then says the machine failed a start probe, or the probe did not end in time.
func (u *updater) probe(path string) (cause string, machineFault bool) {
	if err := os.Chmod(path, 0o700); err != nil {
		return fmt.Sprintf("it cannot be made executable: %v; way forward: %s", err, refusedWayForward), false
	}
	ctx, cancel := context.WithTimeout(u.ctx, updateProbeBound)
	defer cancel()
	printed, output, err := u.runProbeUntilStarted(ctx, path)
	var exited *exec.ExitError
	switch {
	case err == nil && printed == strconv.Itoa(u.opts.HandshakeVersion):
		return "", false
	case err == nil:
		return fmt.Sprintf("its probe prints handshake version %q, and this farm speaks %d; way forward: %s",
			printed, u.opts.HandshakeVersion, refusedWayForward), false
	case errors.As(err, &exited) && exited.ExitCode() == farmwire.ProbeMachineExit:
		return fmt.Sprintf("its start probes fail on this machine: %s; way forward: %s", output, newerReleaseWayForward), true
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Sprintf("its probe did not end within %s: %v: %s; way forward: %s",
			updateProbeBound, err, output, newerReleaseWayForward), true
	}
	return fmt.Sprintf("its probe failed: %v: %s; "+
		"way forward: deploy a lym whose `lym %s %s` passes, and the caller's next connection sends it",
		err, output, farmwire.FarmCommand, farmwire.ProbeMode), false
}

// runProbeUntilStarted runs the probe mode of the binary at path, and returns what it printed on stdout and stderr.
// A start refused because the binary is open for writing says nothing about the binary, which has not run;
// the function waits until every writer lets go and the binary starts, or until ctx ends.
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
// It records the start's own build as refused.
// When the machine failed a start probe, a newer release may bring that build again; otherwise it is refused for good.
// A start that runs the stored release also gives that release up, previous binary or not.
// It puts nothing back and returns an error when the release cannot be given up.
// It returns the binary to restart as, or "" when there is no previous binary.
func restorePrevious(opts Options, cause error) (string, error) {
	previous := filepath.Join(opts.InstallDir, netdirs.FarmPreviousServerName)
	_, statErr := os.Stat(previous)
	hasPrevious := !errors.Is(statErr, fs.ErrNotExist)
	_, _, runsRelease := newReleaseStore(opts).running()
	if !hasPrevious && !runsRelease {
		return "", nil
	}
	machineFault, wayForward := errors.Is(cause, ErrMachineProbe), refusedWayForward
	if machineFault {
		wayForward = newerReleaseWayForward
	}
	refusal := fmt.Sprintf("the farm refused lym build %s: its start probes failed once it was put in place: %v; "+
		"way forward: %s", shortBuild(opts.BuildID), cause, wayForward)
	if runsRelease {
		if err := refuseStoredRelease(opts.InstallDir, machineFault, refusal, hasPrevious); err != nil {
			return "", fmt.Errorf("farmserve: give up the release whose start probes failed; way forward: "+
				"free the install directory %s of whatever blocks the write, then start the farm again: %w", opts.InstallDir, err)
		}
	} else {
		recordFailedSwappedStart(opts, machineFault, refusal)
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

// recordFailedSwappedStart records the build of opts as refused for refusal, for a start that runs no stored release.
// When the stored release's lym is that build, the entry takes that release's serial.
// Otherwise an entry of the build that names a serial stays as it is, and refusal is not recorded.
// With machineFault the entry it writes is marked as a fault of the farm machine.
func recordFailedSwappedStart(opts Options, machineFault bool, refusal string) {
	stored, found, err := unverifiedRelease(releaseDirs(opts.InstallDir).ReleaseDir())
	if err != nil {
		netlog.Warn("farmserve: the stored release is not read", "dir", opts.InstallDir, "err", err)
	}
	changeUpdateRecord(opts.InstallDir, func(record *updateRecord) {
		namesSerial := func(refused refusedBuild) bool { return refused.Build == opts.BuildID && refused.Serial != 0 }
		switch {
		case found && stored.LymSHA256 == opts.BuildID:
			record.refuseRelease(opts.BuildID, stored.Serial, refusal)
		// An entry that names a release's serial stays as it is.
		case slices.ContainsFunc(record.Refused, namesSerial):
			return
		default:
			record.refuse(opts.BuildID, refusal)
		}
		if machineFault {
			record.markMachineFault(opts.BuildID)
		}
	})
}
