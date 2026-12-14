// update.go holds the farm server's self-update.
// A caller of another build sends its farm server binary, which the server probes, puts in place and restarts as.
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

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/state"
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
	"fix each cause it names, then deploy a new lym and lymfarm"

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
	r.Refused = slices.DeleteFunc(r.Refused, func(refused refusedBuild) bool { return refused.Build == build })
	r.Refused = append(r.Refused, refusedBuild{Build: build, Cause: cause})
	if excess := len(r.Refused) - maxRefusedBuilds; excess > 0 {
		r.Refused = r.Refused[excess:]
	}
}

// updateRecordPath returns the update record's path in installDir.
func updateRecordPath(installDir string) string {
	return filepath.Join(installDir, lymdirs.FarmUpdateRecordName)
}

// readUpdateRecord returns the update record of installDir.
// A record that cannot be read is warned about and reads as empty.
func readUpdateRecord(installDir string) updateRecord {
	path := updateRecordPath(installDir)
	record, _, err := state.ReadJSON[updateRecord](path, path+".lock")
	if err != nil {
		logger.Warn("farmserve: the update record is not read, so it reads as empty", "path", path, "err", err)
	}
	return record
}

// changeUpdateRecord applies change to the update record of installDir and writes it.
// A write that fails is warned about.
func changeUpdateRecord(installDir string, change func(*updateRecord)) {
	record := readUpdateRecord(installDir)
	change(&record)
	path := updateRecordPath(installDir)
	if err := state.WriteJSON(path, path+".lock", record); err != nil {
		logger.Warn("farmserve: the update record is not written", "path", path, "err", err)
	}
}

// removeUpdateLeftovers removes the files a server that ended left in installDir while it received an update's binary.
func removeUpdateLeftovers(installDir string) {
	leftovers, err := filepath.Glob(filepath.Join(installDir, lymdirs.FarmUpdatePrefix+"*"))
	if err != nil {
		logger.Warn("farmserve: the install directory's update leftovers are not listed", "dir", installDir, "err", err)
		return
	}
	for _, leftover := range leftovers {
		if err := os.Remove(leftover); err != nil {
			logger.Warn("farmserve: an update leftover stays", "path", leftover, "err", err)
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
	// connectedOnce removes the previous binary at a swapped start's first connection.
	connectedOnce sync.Once

	// mu guards pending, blocked and the received state of each update.
	mu      sync.Mutex
	pending *incomingUpdate
	// blocked are the connections refused while pending was taken.
	// Each is closed once pending ends, so its caller connects again and asks anew.
	blocked []*connection
}

// incomingUpdate is the binary one caller sends, from its request until the server put it in place or gave it up.
type incomingUpdate struct {
	build string
	conn  *connection
	path  string
	file  *os.File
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
		return nil, fmt.Sprintf("the farm takes lymfarm build %s from another caller; "+
			"way forward: this caller asks for its build again at its next connection, once that update has ended",
			shortBuild(u.pending.build))
	}
	file, err := os.CreateTemp(u.opts.InstallDir, lymdirs.FarmUpdatePrefix+"*")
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
	idle := u.sched.holdForUpdate("update: the farm takes lymfarm build " + shortBuild(build) +
		" once its active runs end; new runs wait for it")
	logger.Info("farmserve: taking an update", "hub", c.dialer.hub, "build", build)
	u.goroutines.Go(func() { u.await(p, idle) })
	return p, ""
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
		logger.Warn("farmserve: gave up an update", "build", p.build, "cause", cause)
		p.conn.dialer.running.Go(func() {
			u.giveUp(p, "the farm received no whole lymfarm build "+shortBuild(p.build)+": "+cause+
				"; way forward: the caller's next connection sends it again")
			p.conn.conn.Close()
		})
	}
}

// add writes chunk to p's file, and marks the binary arrived after the last chunk when it matches p's build.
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
	binary, refusal, retryAt := u.swap(p)
	if binary != "" {
		u.restart(binary)
		return
	}
	u.machine.releaseProvisions()
	u.giveUp(p, refusal)
	if !retryAt.IsZero() {
		p.conn.closeAt(retryAt)
	}
}

// giveUp ends p without putting it in place.
// It removes the received file and lifts the hold on new grants.
// It closes the connections refused meanwhile, so their callers ask anew.
// A non-empty refusal is why the farm takes no run of p's caller, and the caller is told it.
func (u *updater) giveUp(p *incomingUpdate, refusal string) {
	u.mu.Lock()
	if u.pending != p {
		u.mu.Unlock()
		return
	}
	u.pending = nil
	blocked := u.blocked
	u.blocked = nil
	close(p.over)
	u.mu.Unlock()
	// A file closed after the last chunk refuses a second close, which removes nothing.
	_ = p.file.Close()
	if err := os.Remove(p.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		logger.Warn("farmserve: an update's binary stays in the install directory", "path", p.path, "err", err)
	}
	u.sched.endUpdateHold()
	for _, c := range blocked {
		c.conn.Close()
	}
	if refusal != "" {
		p.conn.refuseRuns(refusal)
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

// connected removes the previous binary once a swapped start has connected to a caller for the first time.
func (u *updater) connected() {
	if !u.opts.Swapped {
		return
	}
	u.connectedOnce.Do(func() {
		previous := filepath.Join(u.opts.InstallDir, lymdirs.FarmPreviousServerName)
		if err := os.Remove(previous); err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("farmserve: the previous binary stays after the first connection", "path", previous, "err", err)
			return
		}
		logger.Info("farmserve: removed the previous binary after the first connection", "path", previous)
	})
}

// swap probes p's binary.
// Once the probe passes, it puts p's at the installed server's path.
// It keeps the server's own binary as the previous one, unless that is the binary it runs as already.
// It returns the binary to restart as.
// Otherwise it returns why the farm refused the update, with the way forward.
// A failed probe's refusal is recorded for good.
// A failed rename of the server's own binary or of the received one is not.
// Then retryAt is when the caller's connection is to close for a retry.
// A server that ends during the probe returns neither.
func (u *updater) swap(p *incomingUpdate) (binary, refusal string, retryAt time.Time) {
	if cause := u.probe(p.path); cause != "" {
		if u.ctx.Err() != nil {
			return "", "", time.Time{}
		}
		refusal = "the farm refused lymfarm build " + shortBuild(p.build) + ": " + cause
		changeUpdateRecord(u.opts.InstallDir, func(record *updateRecord) { record.refuse(p.build, refusal) })
		logger.Warn("farmserve: refused an update", "build", p.build, "cause", cause)
		return "", refusal, time.Time{}
	}
	own := u.opts.RunnerBinary
	installed := filepath.Join(u.opts.InstallDir, selfexec.FarmBinaryName)
	previous := filepath.Join(u.opts.InstallDir, lymdirs.FarmPreviousServerName)
	// A server that the start script started as the previous binary is that binary already.
	keepsOwn := own != previous
	if keepsOwn {
		if err := os.Rename(own, previous); err != nil {
			clause, at := u.retryClause()
			return "", fmt.Sprintf("the farm could not keep its own binary as the previous one: %v; "+
				"way forward: fix the cause on the farm machine; %s", err, clause), at
		}
	}
	if err := os.Rename(p.path, installed); err != nil {
		if keepsOwn {
			if restoreErr := os.Rename(previous, own); restoreErr != nil {
				logger.Warn("farmserve: the server's own binary stays as the previous one", "path", previous, "err", restoreErr)
			}
		}
		clause, at := u.retryClause()
		return "", fmt.Sprintf("the farm could not put lymfarm build %s in place: %v; "+
			"way forward: fix the cause on the farm machine; %s", shortBuild(p.build), err, clause), at
	}
	logger.Info("farmserve: put an update in place", "build", p.build, "previous", previous)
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
		"way forward: deploy a lym and lymfarm whose `lymfarm %s` passes, and the caller's next connection sends it",
		err, output, farmwire.ProbeMode)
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
		cmd := exec.CommandContext(ctx, path, append([]string{farmwire.ProbeMode}, withoutFlag(u.opts.Args, farmwire.SwappedFlag)...)...)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		cmd.WaitDelay = updateProbeOutputDelay
		logger.Info("farmserve: spawn the probe of an update", "binary", path, "attempt", attempt)
		err = cmd.Run()
		logger.Info("farmserve: the probe of an update ended", "binary", path, "err", err)
		printed, output = strings.TrimSpace(stdout.String()), strings.TrimSpace(stderr.String())
		if !proc.IsSpawnBusy(err) {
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
// It returns the binary to restart as, or "" when there is no previous binary.
func restorePrevious(opts Options, cause error) (string, error) {
	previous := filepath.Join(opts.InstallDir, lymdirs.FarmPreviousServerName)
	if _, err := os.Stat(previous); errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	refusal := fmt.Sprintf("the farm refused lymfarm build %s: its start probes failed once it was put in place: %v; "+
		"way forward: %s", shortBuild(opts.BuildID), cause, refusedWayForward)
	changeUpdateRecord(opts.InstallDir, func(record *updateRecord) { record.refuse(opts.BuildID, refusal) })
	if err := os.Rename(previous, opts.RunnerBinary); err != nil {
		return "", fmt.Errorf("farmserve: put the previous binary back: %w", err)
	}
	logger.Warn("farmserve: put the previous binary back, since the updated server's start probes failed", "err", cause)
	return opts.RunnerBinary, nil
}
