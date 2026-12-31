// detachfront.go implements the front of a capped `lym gate test` call.
// It decides whether a call is capped, starts or joins its detached runner, and registers the runner.
// It answers once the run ended or the caller's cap passed.

package gatecli

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gatefixer"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/Knatte18/lymnet/cpuload"
)

// The production values of a front's bounds.
const (
	// defaultClaimBound is how long a front waits for the runner it started to claim its run.
	defaultClaimBound = 30 * time.Second
	// defaultLockMargin is the part of its cap a front keeps back from waiting for the key directory's lock.
	defaultLockMargin = 30 * time.Second
	// defaultGrace is how long a run's lease outlasts the deadline of the latest call that wrote it.
	defaultGrace = 120 * time.Second
)

// detachRunMaxAge is how long a finished run directory is kept before it is pruned.
const detachRunMaxAge = 14 * 24 * time.Hour

// frontPollPeriod is how often a production front tries the key directory's lock and looks for the runner's claim.
// It is never shorter than one second.
const frontPollPeriod = time.Second

// The files a front keeps beside a run's other files.
const (
	// keyLockFile is the key directory's lock, held while a front chooses, starts or joins the key's run.
	keyLockFile = "lock"
	// currentFile names the key's current run id.
	currentFile = "current.json"
	// treeFile holds the tree identity the run was started over.
	treeFile = "tree.json"
	// deliveredFile exists once a front printed the run's result.
	deliveredFile = "delivered"
	// runnerLogFile receives the runner process's own output.
	runnerLogFile = "runner.log"
)

// detachSeams are the bounds and the launcher of a capped call's front.
// They also hold the slot poll and the load probe of a `test` call.
// They are replaceable so that a test never waits out a production duration or re-executes its own binary,
// and so that its result never depends on the host's load.
type detachSeams struct {
	// keepWarm resolves the keep-warm cap of the strand named by its second argument.
	keepWarm func(configengine.Dirs, string) shuttleengines.KeepWarmAnswer
	// launch starts the detached runner over a run directory and returns its pid.
	launch func(runnerSpawn) (int, error)
	// claimBound is how long a front waits for the runner to claim its run.
	claimBound time.Duration
	// lockMargin is the part of its cap a front keeps back from waiting for the key directory's lock.
	lockMargin time.Duration
	// grace is how long a run's lease outlasts the deadline of the latest call that wrote it.
	grace time.Duration
	// pollPeriod is how often a front tries the key directory's lock, looks for the runner's claim and for the run's exit.
	// Zero takes the production period.
	pollPeriod time.Duration
	// slotPoll is the pause between a call's slot acquire attempts while every slot is held; zero takes the pool's own.
	slotPoll time.Duration
	// hostLoad reads this machine's load for a `test` call's budget re-run; nil reads none.
	hostLoad hostLoadProbe
	// leaseReadPeriod is how often a runner reads its lease; zero takes the production period.
	leaseReadPeriod time.Duration
	// cardFixer builds the kit a runner hands a red verdict to, and reports false for a request whose verdict stands.
	cardFixer func(detachRequest) (cardFixerKit, bool, error)
	// fixerStopper builds the stop of a fixer strand over the request's worktree, whether or not the request hands off.
	fixerStopper func(detachRequest) (func(guid string) error, error)
	// treeIdentity reads the tree identity at a worktree root.
	treeIdentity func(dir string) treeRecord
}

// defaultDetachSeams returns the seams of a production call.
func defaultDetachSeams() detachSeams {
	return detachSeams{
		keepWarm:     shuttleengines.KeepWarm,
		launch:       launchRunner,
		claimBound:   defaultClaimBound,
		lockMargin:   defaultLockMargin,
		grace:        defaultGrace,
		cardFixer:    newCardFixer,
		fixerStopper: newFixerStopper,
		treeIdentity: treeIdentityAt,
		hostLoad:     cpuload.BusyShare,

		pollPeriod:      frontPollPeriod,
		leaseReadPeriod: leaseReadPeriod,
	}
}

// frontPoll returns how often a front polls, the production period where the seams leave it unset.
func (s detachSeams) frontPoll() time.Duration {
	if s.pollPeriod <= 0 {
		return frontPollPeriod
	}
	return s.pollPeriod
}

// leaseRead returns how often a runner reads its lease, the production period where the seams leave it unset.
func (s detachSeams) leaseRead() time.Duration {
	if s.leaseReadPeriod <= 0 {
		return leaseReadPeriod
	}
	return s.leaseReadPeriod
}

// runnerSpawn is what a launcher needs to start a runner.
type runnerSpawn struct {
	// runDir is the run directory the runner runs.
	runDir string
	// dir is the directory the runner starts in.
	dir string
}

// launchRunner starts `<this binary> gate run-detached <run dir>` detached and returns its pid.
// Its output goes to the run's runner log, and the strand name is dropped from its environment.
// It must not run under a test binary, since a test never re-executes its own binary.
func launchRunner(spawn runnerSpawn) (int, error) {
	if testing.Testing() {
		return 0, errors.New("gate: the detached runner is not started under go test")
	}
	exe, err := selfexec.LymBinary()
	if err != nil {
		return 0, fmt.Errorf("resolve this binary: %w", err)
	}
	logFile, err := os.OpenFile(filepath.Join(spawn.runDir, runnerLogFile), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return 0, fmt.Errorf("open the runner log: %w", err)
	}
	defer logFile.Close()

	cmd := exec.Command(exe, "gate", "run-detached", spawn.runDir)
	cmd.Dir = spawn.dir
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, agentname.StrandNameEnv+"=") })
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start %s: %w", exe, err)
	}
	pid := cmd.Process.Pid
	logger.Info("gate: started the detached runner", "exe", exe, "run", spawn.runDir, "pid", pid)
	// The runner outlives its front, so the wait only reaps it while the front lives.
	go func() { _ = cmd.Wait() }()
	return pid, nil
}

// frontCall is a capped call after the choice: where it runs, what it asks and how long it waits.
type frontCall struct {
	// verb is the gate verb the runner runs.
	verb string
	// words are the call's words after the verb.
	words []string
	// cwd is the absolute directory the call resolves against.
	cwd string
	// dir is the directory the call runs in: cwd, or the -C directory.
	dir string
	// location is the worktree that dir belongs to.
	location *lymcwd.Location
	// inHub is whether location is in a hub.
	inHub bool
	// plainRoot is the root of the plain git worktree of a hub's repository that dir is in, empty for any other dir.
	// location is then the hub's worktree that holds the repository's main worktree, and inHub is true.
	plainRoot string
	// pool is the hub's slot pool; nil outside a hub.
	pool *gateslot.Pool
	// cap is how long the call waits for its run before it answers that the run goes on.
	cap time.Duration
	// gateKey is the --gate value of the call, empty without one.
	gateKey string
	// longCap is the cap a call waits when the key's runs outlast its break-even.
	longCap time.Duration
	// maxReruns is the number of short waits one long wait is worth; 0 takes no long wait.
	maxReruns int
	// recordsDir is the directory the call's run records are in.
	recordsDir string
	// strand is the full name of the strand that made the call.
	strand string
	// role is the role part of strand, empty when the name does not parse.
	role string
	// restart is whether the call gave the restart flag: the front abandons the key's run over a changed tree.
	// It is no word of the call, so a restarting call keeps the key of the run it abandons.
	restart bool
}

// treeRecord is the tree identity a run was started over: HEAD's tree and the sorted paths `git status` reports.
type treeRecord struct {
	Tree  string   `json:"tree"`
	Dirty []string `json:"dirty"`
}

// currentRecord is the content of a key directory's current file.
type currentRecord struct {
	RunID string `json:"run_id"`
}

// joinState is what a front reads of a key's current run to decide whether it joins it.
type joinState struct {
	// lease is the run's lease deadline, zero when it has none.
	lease time.Time
	// delivered is whether a front already printed the run's result.
	delivered bool
	// current is the tree identity the front sees now.
	current treeRecord
	// recorded is the tree identity the run was started over, read only when hasRecorded.
	recorded    treeRecord
	hasRecorded bool
	// exit is the run's result, read only when hasExit.
	exit    detachExit
	hasExit bool
	// process is the runner's claim, read only when hasProcess.
	process    processRecord
	hasProcess bool
	// fixing is whether the run's phase is a cold fixer's; the tree changes under it, so no tree comparison holds.
	fixing bool
}

// String names the phase as its state followed by the tier and the line it is for, such as `running tier0`.
func (p runPhase) String() string {
	return gatecore.PhaseText(p.State, p.Tier, p.Line)
}

// cappedCall decides whether request is a capped call.
// When it is, the call comes back with its verb, words and directory filled.
// A call whose flags are malformed is never capped, so that it is refused in this process.
// A run agent's call that would start every tmux test of its scope is never capped either.
// Nor is its call of a tier3 that is not billed when that call names no single test.
// Only this process, which has the strand name, can refuse the two.
// Nor is a run agent's call that names tiers, or targets beside a gate key, capped while the gate config does not load.
func cappedCall(ctx context.Context, request testRequest, wait bool, seams detachSeams) (frontCall, bool) {
	cwd, err := lymcwd.CwdFrom(ctx)
	var dir string
	if err == nil {
		dir, err = absoluteDir(cwd, request.dir)
	}
	entry := callEntry(wait)
	entry.FlagShapeRefused = flagShapeRefusal(request) != ""
	entry.DirUnresolved = err != nil
	call, capped := frontDecision(dir, entry, seams)
	if !capped || answeredInProcess(dir, request) {
		return frontCall{}, false
	}
	call.verb, call.words, call.cwd, call.gateKey, call.restart = verbTest, request.words(), cwd, request.gate, request.restart
	return call, true
}

// callEntry returns the facts of a call that the strand name and the wait flag give.
func callEntry(wait bool) gatecore.CapEntryFacts {
	return gatecore.CapEntryFacts{Wait: wait, HasStrand: os.Getenv(agentname.StrandNameEnv) != ""}
}

// frontDecision decides whether a call running in dir is capped, given the entry facts the caller read.
// A capped call runs in a detached runner it starts or joins,
// and it answers when the caller's keep-warm cap passes.
// A resolver fallback is logged and still caps.
func frontDecision(dir string, entry gatecore.CapEntryFacts, seams detachSeams) (call frontCall, capped bool) {
	if !gatecore.MayCap(entry) {
		return frontCall{}, false
	}
	strand := os.Getenv(agentname.StrandNameEnv)
	location, plainRoot, pool, placement := placeCall(dir)
	// A call that is refused for its worktree stays in this process, so no run file is kept where an agent can write.
	if placement.Bar != gatecore.CapBarNone || hubgeom.CheckDoorWorktree(location) != nil {
		return frontCall{}, false
	}
	answer := seams.keepWarm(fabricengine.ConfigDirs(location), strand)
	verdict := gatecore.CapByKeepWarm(gatecore.KeepWarmFacts{Cap: answer.Cap, Fallback: answer.Fallback != nil})
	if verdict.WarnFallback {
		logger.Warn("gate test: the keep-warm resolver fell back, so the call waits the default cap", "strand", strand, "cause", answer.Fallback)
	}
	if !verdict.Capped {
		return frontCall{}, false
	}
	return frontCall{
		dir: dir, location: location, inHub: placement.InHub, plainRoot: plainRoot, pool: pool,
		cap: answer.Cap, longCap: answer.LongCap, maxReruns: answer.MaxReruns, recordsDir: runLogDirOf(location, placement.InHub),
		strand: strand, role: strandRole(strand),
	}, true
}

// placeCall returns what a call in dir runs under:
// its location, the root of its plain worktree, its slot pool and its placement.
// A plain worktree of a hub's repository runs under the hub's slots, config and run records.
// The pool is nil outside a hub.
func placeCall(dir string) (location *lymcwd.Location, plainRoot string, pool *gateslot.Pool, placement gatecore.Placement) {
	location, inHub, err := resolveHub(dir)
	facts := gatecore.PlacementFacts{HubUnresolved: err != nil, InHub: inHub}
	if err == nil && !inHub {
		if location, err = lymcwd.ResolveWorktree(dir); err != nil {
			facts.WorktreeUnresolved = true
		} else if hubLocation, found := hubOfRepository(dir); found {
			plainRoot, location, facts.PlainOfHub = location.WorktreePath(), hubLocation, true
		}
	}
	if inHub || facts.PlainOfHub {
		pool = hubgeom.GateSlots(location)
		inherited := os.Getenv(gateslot.InheritEnv)
		facts.InheritedSlot = inherited != "" && pool.Inherited(inherited)
	}
	return location, plainRoot, pool, gatecore.PlaceCall(facts)
}

// strandRole returns the role part of a strand name, and "" for a name that does not parse.
func strandRole(strand string) string {
	name, err := agentname.Parse(strand)
	if err != nil {
		return ""
	}
	return name.Role
}

// callKeyDir returns the key directory of a call.
// A call from a fixer strand has a key that is its strand's own,
// so its own gate call never joins the run that waits on it and two fixer strands never share one.
func callKeyDir(call frontCall) string {
	words := call.words
	if gatefixer.IsFixerRole(call.role) {
		words = append(slices.Clone(words), call.strand)
	}
	// The runner trusts its run files, so those of a call from inside a tent lie where no tent can write.
	if os.Getenv(agentname.DoorEnv) != "" {
		return keyDirUnder(fabriclayout.TentRunsDir(call.location.HubPath, call.location.WorktreeName), call.verb, call.dir, words)
	}
	return detachKeyDir(call.location.AnchorPath(), call.verb, call.dir, words)
}

// words returns the call's words after the verb in a fixed order that the runner parses to the same call:
// flags as `--name=value`, the targets, and `--` with the arguments after it.
func (r testRequest) words() []string {
	var words []string
	add := func(flag, value string) { words = append(words, "--"+flag+"="+value) }
	if r.dir != "" {
		add("dir", r.dir)
	}
	if r.gate != "" {
		add("gate", r.gate)
	}
	for _, tier := range r.tiers {
		add("tier", strconv.Itoa(tier))
	}
	if r.uptoGiven {
		add("upto", strconv.Itoa(r.upto))
	}
	for _, card := range r.cards {
		add("card", card)
	}
	if r.mainPackages {
		words = append(words, "--"+gateslot.MainPackagesFlag)
	}
	if r.base != "" {
		add("base", r.base)
	}
	if r.all {
		words = append(words, "--all")
	}
	if r.guards {
		words = append(words, "--guards")
	}
	if r.noCarry {
		words = append(words, "--"+gateslot.NoCarryFlag)
	}
	if r.diff {
		words = append(words, "--"+gateslot.DiffFlag)
	}
	if r.tier0Base != "" {
		add(gateslot.Tier0BaseFlag, r.tier0Base)
	}
	if r.copies > 0 {
		add("copies", strconv.Itoa(r.copies))
	}
	if r.host != "" {
		add(hostFlag, r.host)
	}
	words = append(words, r.targets...)
	if len(r.args) > 0 {
		words = append(words, "--")
		words = append(words, r.args...)
	}
	return words
}

// detachKeyDir returns the key directory of a call under the detach directory of anchor's gate directory.
func detachKeyDir(anchor, verb, runDir string, words []string) string {
	return keyDirUnder(filepath.Join(gateslot.WaitDir(anchor), detachDirName), verb, runDir, words)
}

// keyDirUnder returns the key directory of a call under root: a hash of the verb, the run directory and the words.
// Calls with the same key share one current run.
func keyDirUnder(root, verb, runDir string, words []string) string {
	hash := sha256.New()
	for _, part := range append([]string{verb, runDir}, words...) {
		hash.Write([]byte(part))
		hash.Write([]byte{0})
	}
	return filepath.Join(root, hex.EncodeToString(hash.Sum(nil))[:16])
}

// joinable reports whether a front can join the run state describes.
// It joins only a run whose lease holds at now and whose result no front printed, and only when the front read its tree.
// A run that has ended joins only if it was not abandoned and its recorded tree is the one the front sees,
// so no call takes the result of an earlier tree as its own.
// A run still going joins whatever tree it started over:
// its runner's pid must be live, with the start reading the runner recorded, so a reused pid is no runner.
func joinable(run joinState, now time.Time) bool {
	switch {
	case !run.lease.After(now), run.delivered, run.current.Tree == "":
		return false
	case run.hasExit:
		return !run.exit.Abandoned && run.hasRecorded && !run.treeChanged()
	}
	return runnerLive(run.process, run.hasProcess)
}

// treeChanged reports whether the tree identity the front sees differs from the one the run started over.
// A run with no recorded tree reports no change, since the tree it runs over is unknown.
// A run in the fixing phase that has not ended reports no change: a cold fixer is changing the tree the run joins.
func (js joinState) treeChanged() bool {
	if !js.hasRecorded || (js.fixing && !js.hasExit) {
		return false
	}
	return js.current.Tree != js.recorded.Tree || !slices.Equal(js.current.Dirty, js.recorded.Dirty)
}

// runnerLive reports whether the runner a claimed process file names is live with the recorded start.
// A reused pid is no runner, and neither is a process whose record holds no start.
func runnerLive(process processRecord, claimed bool) bool {
	return claimed && process.Start != "" && proc.RecordedProcessRuns(process.PID, process.Start)
}

// front is one capped call's wait on the run of its key.
type front struct {
	call   frontCall
	seams  detachSeams
	out    io.Writer
	stderr io.Writer
	keyDir string
	start  time.Time
	// deadline is when the call answers that the run goes on.
	deadline time.Time
	// treeChanged is whether the run the front joined started over a tree that changed since.
	treeChanged bool
}

// runFront starts or joins the run of a capped call and answers.
// It prints the run's result once the run ended before the call's cap.
// When the cap passed first, it answers ok with done false and SlotBusyExit.
// A terminating signal ends the front alone, with 128 plus the signal number, and the runner goes on.
func runFront(ctx context.Context, out, stderr io.Writer, call frontCall, seams detachSeams) int {
	runCtx, caught, stop := catchTerminatingSignals(ctx)
	defer stop()

	start := time.Now()
	f := &front{
		call: call, seams: seams, out: out, stderr: stderr,
		keyDir:   callKeyDir(call),
		start:    start,
		deadline: start.Add(chooseCap(call, start, gateslot.ReadRunRecordsSince)),
	}
	return exitAfterSignal(caught, f.run(runCtx))
}

// run starts or joins the key's run and waits for the run's result.
func (f *front) run(ctx context.Context) int {
	if err := os.MkdirAll(f.keyDir, 0o755); err != nil {
		return output.Err(f.out, fmt.Sprintf("%s: cannot create the run directory %s: %v; %s", gateVerbName(f.call.verb), f.keyDir, err, noRunnerWayForward(f.call.verb)))
	}
	run, code, done := f.startOrJoin(ctx)
	if done {
		return code
	}
	defer run.recordCallWait(f.call.strand, f.start, f.deadline.Add(f.seams.grace))()

	// The wait may last the whole cap and needs nothing the call has read,
	// so the front returns what its git reads loaded, and its garbage, before it waits.
	gitrepo.ReleaseObjectMemory()
	exitPath := run.path(exitFile)
	_, ended, err := shuttleengine.AwaitAnyEvery(ctx, []string{exitPath}, time.Until(f.deadline), f.seams.frontPoll())
	if ctx.Err() != nil {
		return 1
	}
	if err != nil {
		return output.Err(f.out, fmt.Sprintf("%s: cannot wait for the run: %v; way forward: run the same command again", gateVerbName(f.call.verb), err))
	}
	var exit detachExit
	if ended {
		if exit, err = run.readExit(); err != nil {
			return output.Err(f.out, fmt.Sprintf("%s: cannot read the run's result: %v; way forward: run the same command again", gateVerbName(f.call.verb), err))
		}
	}
	if gatecore.DecideReply(gatecore.AwaitFacts{Ended: ended, Abandoned: exit.Abandoned}) == gatecore.ReplyGoing {
		return f.answerGoing(run)
	}
	return f.replay(run, exit)
}

// answerGoing answers that run goes on, with the phase it reports.
func (f *front) answerGoing(run detachRun) int {
	phase, found := readRunFile[runPhase](run.path(phaseFile))
	if !found {
		phase = runPhase{State: phaseStarting}
	}
	return answerRunGoing(f.out, f.call.verb, f.call.pool, phase, f.treeChanged, time.Since(f.start))
}

// replay prints the result of the ended run, marks it delivered and returns the call's exit code.
// A run whose output could not be copied in full is not marked delivered,
// so the next call over the same tree joins it again.
// A recorded SlotBusyExit is a test's own code, and replay exits 1 for it,
// since SlotBusyExit as the call's exit code means a run still going.
// A run started over a tree that changed since gets a stderr line saying the result is for that tree.
func (f *front) replay(run detachRun, exit detachExit) int {
	copyErr := errors.Join(replayStdout(f.out, f.stderr, f.call.verb, run.path(stdoutFile)), copyRunFile(f.stderr, run.path(stderrFile)))
	if copyErr != nil {
		logger.Warn("gate test: could not copy the run's output, so the run stays undelivered", "dir", run.dir, "cause", copyErr)
	}
	verdict := gatecore.DecideReplay(gatecore.ReplayFacts{Code: exit.Code, BusyExit: SlotBusyExit, CopyFailed: copyErr != nil, TreeChanged: f.treeChanged})
	if verdict.MarkDelivered {
		if err := os.WriteFile(run.path(deliveredFile), nil, 0o644); err != nil {
			logger.Warn("gate test: could not mark the run delivered", "dir", run.dir, "cause", err)
		}
	}
	if verdict.BusyLine {
		printLine(f.stderr, replayedBusyLine(f.call.verb))
	}
	if verdict.TreeChangedLine {
		printLine(f.stderr, replayedTreeChangedLine(f.call.verb))
	}
	return verdict.Exit
}

// replayedTreeChangedLine returns the line a replay of verb prints when the tree changed since its run started.
func replayedTreeChangedLine(verb string) string {
	return gateVerbName(verb) + ": the tree changed since this run started, so this result is for the tree it started over; " +
		"way forward: run the same command again to run over the current tree"
}

// replayStdoutBytes is the largest stdout a front prints in full, so its answer reads as one tool result;
// a longer stdout stays in the run's file, and the run's stderr carries the summary lines and the failure report.
const replayStdoutBytes = 4096

// replayStdout prints the run's stdout file at path to out when it is short enough to print in full.
// Otherwise it writes a line to stderr naming the file, its size and the verb's run.
// When the file's last line is a JSON envelope, such as a refusal, replayStdout prints that line to out too.
// A file that does not exist prints nothing and is no error.
func replayStdout(out, stderr io.Writer, verb, path string) error {
	info, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() <= replayStdoutBytes {
		return copyRunFile(out, path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	printLine(stderr, fmt.Sprintf("%s: the run's output, %d bytes, is too long to print and stays in %s; the lines below hold its summary and, on a failure, the failure report", gateVerbName(verb), info.Size(), path))
	trimmed := strings.TrimRight(string(data), "\n")
	if last := trimmed[strings.LastIndexByte(trimmed, '\n')+1:]; strings.HasPrefix(last, "{") {
		printLine(out, last)
	}
	return nil
}

// copyRunFile copies the run file at path to w;
// a file that does not exist is no error.
func copyRunFile(w io.Writer, path string) error {
	file, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	defer file.Close()
	_, err = io.Copy(w, file)
	return err
}

// startOrJoin returns the run the front waits on, under the key directory's lock:
// the key's current run when it is joinable, a run still going even over a changed tree, else a fresh one.
// A call that gave the restart flag starts a fresh one in place of a run over a changed tree.
// done is set when the front ends here, with code.
func (f *front) startOrJoin(ctx context.Context) (run detachRun, code int, done bool) {
	held, code, done := f.lockKey(ctx)
	if done {
		return detachRun{}, code, true
	}
	defer func() {
		if err := held.Release(); err != nil {
			logger.Warn("gate test: could not release the run directory's lock", "dir", f.keyDir, "cause", err)
		}
	}()

	identity := f.treeIdentity()
	current, found := f.currentRun()
	facts := gatecore.RunFacts{Found: found, Restart: f.call.restart}
	if found {
		state := f.readJoinState(current, identity)
		facts.Joinable, facts.TreeChanged = joinable(state, time.Now()), state.treeChanged()
	}
	switch choice := gatecore.ChooseRun(facts); choice {
	case gatecore.RunJoin, gatecore.RunJoinChangedTree:
		if err := current.writeLease(f.deadline.Add(f.seams.grace)); err != nil {
			logger.Warn("gate test: could not renew the joined run's lease", "dir", current.dir, "cause", err)
		}
		f.treeChanged = choice == gatecore.RunJoinChangedTree
		return current, 0, false
	case gatecore.RunSupersede:
		endStrayLine(current)
		// A runner of the superseded run ends at its next lease read.
		if err := current.expireLease(time.Now()); err != nil {
			logger.Warn("gate test: could not expire the superseded run's lease", "dir", current.dir, "cause", err)
		}
	}
	return f.startRun(ctx, identity)
}

// endStrayLine kills the process group a superseded card-verify run recorded in its line file.
// It acts only once the run's runner is gone.
// A dead runner's line shell dies with it through the parent-death signal,
// but the shell's descendants, a `--wait` gate child among them, do not.
func endStrayLine(run detachRun) {
	request, err := run.readRequest()
	facts := gatecore.StrayLineFacts{RequestRead: err == nil, Verb: request.Verb}
	var tree proc.TreeRecord
	// Only a card-verify run records a line, so no other run's files are read.
	if facts.RequestRead && facts.Verb == verbCardVerify {
		process, claimed := run.readProcessRecord()
		facts.RunnerLive = runnerLive(process, claimed)
		tree, facts.LineRecorded = readRunFile[proc.TreeRecord](run.path(lineFile))
	}
	if !gatecore.EndsStrayLine(facts) {
		return
	}
	killed, err := proc.KillTree(tree)
	if err != nil {
		logger.Warn("gate card-verify: could not end the dead runner's line", "dir", run.dir, "pgid", tree.PGID, "cause", err)
		return
	}
	if killed {
		logger.Info("gate card-verify: ended the dead runner's line", "dir", run.dir, "pgid", tree.PGID)
	}
}

// lockKey takes the key directory's lock, waiting for it while at least the lock margin of the call's cap remains.
// done is set when the front ends without the lock, with code;
// when the wait ran out, it has answered that the run goes on in the phase `starting`.
func (f *front) lockKey(ctx context.Context) (file *lock.FileLock, code int, done bool) {
	lockPath := filepath.Join(f.keyDir, keyLockFile)
	for {
		held, acquired, err := lock.TryAcquireWriteLock(lockPath)
		if err != nil {
			return nil, output.Err(f.out, fmt.Sprintf("%s: cannot take the lock of the run directory %s: %v; %s", gateVerbName(f.call.verb), f.keyDir, err, noRunnerWayForward(f.call.verb))), true
		}
		switch gatecore.DecideLockStep(acquired, time.Until(f.deadline), f.seams.lockMargin) {
		case gatecore.LockHold:
			return held, 0, false
		case gatecore.LockAnswerGoing:
			return nil, answerRunGoing(f.out, f.call.verb, f.call.pool, runPhase{State: phaseStarting}, false, time.Since(f.start)), true
		}
		select {
		case <-ctx.Done():
			return nil, 1, true
		case <-time.After(f.seams.frontPoll()):
		}
	}
}

// treeIdentity reads the identity of the tree the call runs over.
// A tree that cannot be read answers the zero identity, which no run is joined over.
func (f *front) treeIdentity() treeRecord {
	if f.call.plainRoot != "" {
		return treeIdentityAt(f.call.plainRoot)
	}
	return treeIdentityAt(f.call.location.WorktreePath())
}

// treeIdentityAt reads the identity of the worktree at dir: HEAD's tree and the sorted dirty paths.
// A tree that cannot be read answers the zero identity, which no run is joined over.
func treeIdentityAt(dir string) treeRecord {
	tree, _, err := headIdentity(dir)
	if err != nil {
		logger.Warn("gate test: could not read HEAD's tree, so the call joins no run", "root", dir, "cause", err)
		return treeRecord{}
	}
	dirty, err := verifytree.DirtyPaths(dir)
	if err != nil {
		logger.Warn("gate test: could not read the dirty paths, so the call joins no run", "root", dir, "cause", err)
		return treeRecord{}
	}
	slices.Sort(dirty)
	return treeRecord{Tree: tree, Dirty: dirty}
}

// currentRun returns the run the key directory names as current, and whether there is one.
func (f *front) currentRun() (detachRun, bool) {
	path := filepath.Join(f.keyDir, currentFile)
	record, found, err := state.ReadJSON[currentRecord](path, path+".lock")
	if err != nil {
		logger.Warn("gate test: could not read the current run", "dir", f.keyDir, "cause", err)
		return detachRun{}, false
	}
	if !found || record.RunID == "" {
		return detachRun{}, false
	}
	return detachRun{dir: filepath.Join(f.keyDir, record.RunID)}, true
}

// readJoinState reads the files of run into the state that decides whether the run can be joined.
func (f *front) readJoinState(run detachRun, identity treeRecord) joinState {
	leasePath := run.path(leaseFile)
	lease, _, err := state.ReadJSON[leaseRecord](leasePath, leasePath+".lock")
	if err != nil {
		lease = leaseRecord{}
	}
	js := joinState{lease: lease.Deadline, current: identity}
	_, err = os.Stat(run.path(deliveredFile))
	js.delivered = err == nil
	js.recorded, js.hasRecorded = readRunFile[treeRecord](run.path(treeFile))
	js.exit, js.hasExit = readRunFile[detachExit](run.path(exitFile))
	js.process, js.hasProcess = run.readProcessRecord()
	phase, _ := readRunFile[runPhase](run.path(phaseFile))
	js.fixing = phase.State == phaseFixing
	return js
}

// readRunFile decodes the JSON file at path, and reports false for a file that is absent or does not decode.
func readRunFile[T any](path string) (value T, found bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return value, false
	}
	if err := json.Unmarshal(data, &value); err != nil {
		var zero T
		return zero, false
	}
	return value, true
}

// readExit reads the run's result.
func (d detachRun) readExit() (detachExit, error) {
	data, err := os.ReadFile(d.path(exitFile))
	if err != nil {
		return detachExit{}, err
	}
	var exit detachExit
	return exit, json.Unmarshal(data, &exit)
}

// startRun makes a new run over identity, launches its runner and waits until the runner claimed it.
// done is set when the front ends here, with code.
func (f *front) startRun(ctx context.Context, identity treeRecord) (run detachRun, code int, done bool) {
	run, err := f.writeNewRun(identity)
	if err != nil {
		return detachRun{}, output.Err(f.out, fmt.Sprintf("%s: cannot prepare a run under %s: %v; %s", gateVerbName(f.call.verb), f.keyDir, err, noRunnerWayForward(f.call.verb))), true
	}
	pid, err := f.seams.launch(runnerSpawn{runDir: run.dir, dir: f.call.location.AnchorPath()})
	if err != nil {
		logger.Warn("gate test: could not start the detached runner", "run", run.dir, "cause", err)
		if claimErr := claimByFront(run); claimErr != nil {
			logger.Warn("gate test: could not claim the run that never started", "run", run.dir, "cause", claimErr)
		}
		return detachRun{}, f.failStart(run, err.Error()), true
	}
	f.pruneOldRuns(run)
	f.registerRunner(pid, run)
	if !f.awaitClaim(ctx, run, pid) {
		return detachRun{}, f.failStart(run, runnerLogText(run)), true
	}
	return run, 0, false
}

// pruneOldRuns removes the key directory's run directories that are past their keep time and whose runner is not live.
// It never removes keep, and a failure is only logged.
func (f *front) pruneOldRuns(keep detachRun) {
	entries, err := os.ReadDir(f.keyDir)
	if err != nil {
		logger.Warn("gate test: could not list the key directory for old runs", "dir", f.keyDir, "cause", err)
		return
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == filepath.Base(keep.dir) {
			continue
		}
		info, err := entry.Info()
		if err != nil || time.Since(info.ModTime()) < detachRunMaxAge {
			continue
		}
		old := detachRun{dir: filepath.Join(f.keyDir, entry.Name())}
		process, claimed := readRunFile[processRecord](old.path(processFile))
		if runnerLive(process, claimed) {
			continue
		}
		if err := os.RemoveAll(old.dir); err != nil {
			logger.Warn("gate test: could not remove an old run directory", "dir", old.dir, "cause", err)
		}
	}
}

// claimByFront claims run for the calling front, which no runner can claim after.
func claimByFront(run detachRun) error {
	start, _ := proc.StartReading(os.Getpid())
	return run.claim(os.Getpid(), start)
}

// writeNewRun creates a run directory under the key directory and writes its request, tree identity and lease there.
// It then points the key directory at the run.
func (f *front) writeNewRun(identity treeRecord) (detachRun, error) {
	run := detachRun{dir: filepath.Join(f.keyDir, fmt.Sprintf("%d-%d", time.Now().UnixNano(), os.Getpid()))}
	if err := os.Mkdir(run.dir, 0o755); err != nil {
		return detachRun{}, err
	}
	request, err := json.Marshal(detachRequest{Verb: f.call.verb, Args: f.call.words, Cwd: f.call.cwd, Role: f.call.role})
	if err != nil {
		return detachRun{}, err
	}
	recorded, err := json.Marshal(identity)
	if err != nil {
		return detachRun{}, err
	}
	if err := fsx.AtomicWriteBytes(run.path(requestFile), request); err != nil {
		return detachRun{}, err
	}
	if err := fsx.AtomicWriteBytes(run.path(treeFile), recorded); err != nil {
		return detachRun{}, err
	}
	if err := run.writeLease(f.deadline.Add(f.seams.grace)); err != nil {
		return detachRun{}, err
	}
	currentPath := filepath.Join(f.keyDir, currentFile)
	return run, state.WriteJSON(currentPath, currentPath+".lock", currentRecord{RunID: filepath.Base(run.dir)})
}

// registerRunner records the runner in the run-process owner record of the call's pair, so the pair's teardown ends it.
// The prime, a worktree outside every hub and a plain worktree of a hub's repository have no pair, and register nothing.
func (f *front) registerRunner(pid int, run detachRun) {
	var slug string
	if f.call.inHub && f.call.plainRoot == "" {
		slug = originSlug(f.call.location)
	}
	facts := gatecore.RegisterFacts{InHub: f.call.inHub, PlainWorktree: f.call.plainRoot != "", HasOriginSlug: slug != ""}
	if !gatecore.RegistersRunner(facts) {
		return
	}
	argv := []string{os.Args[0], "gate", "run-detached", run.dir}
	if err := runproc.Register(fabriclayout.RunProcDir(f.call.location.HubPath), slug, runproc.ChildRecord(pid, runproc.RoleGate, argv)); err != nil {
		logger.Warn("gate test: could not register the detached runner", "pid", pid, "slug", slug, "cause", err)
	}
}

// awaitClaim waits for the runner to claim run and reports whether it did within the claim bound.
// A runner that ended unclaimed, or none that claimed by the bound, is a failed start:
// the front claims the run itself so no runner can, and reports false.
// A cancelled ctx reports true, since the front is ending and the run stands as it is.
func (f *front) awaitClaim(ctx context.Context, run detachRun, pid int) bool {
	limit := time.Now().Add(f.seams.claimBound)
	for {
		select {
		case <-ctx.Done():
			return true
		case <-time.After(f.seams.frontPoll()):
		}
		_, statErr := os.Stat(run.path(processFile))
		step := gatecore.DecideClaimStep(gatecore.ClaimFacts{ProcessFile: statErr == nil, RunnerAlive: proc.IsAlive(pid), BoundPassed: !time.Now().Before(limit)})
		if step == gatecore.ClaimSeen {
			return true
		}
		if step == gatecore.ClaimGiveUp {
			break
		}
	}
	return errors.Is(claimByFront(run), os.ErrExist)
}

// failStart ends the front for a runner that never started, whose run the front claimed.
// It expires the lease so no call joins the run, prints detail to stderr and answers an error.
// A blank detail prints a cause in its place.
func (f *front) failStart(run detachRun, detail string) int {
	if err := run.expireLease(time.Now()); err != nil {
		logger.Warn("gate test: could not expire the lease of the run that never started", "dir", run.dir, "cause", err)
	}
	printLine(f.stderr, cmp.Or(strings.TrimSpace(detail), "the runner did not claim its run in time, or it ended first, and its log is empty"))
	return output.Err(f.out, gateVerbName(f.call.verb)+": the detached runner did not start; "+noRunnerWayForward(f.call.verb))
}

// noRunnerWayForward returns the way forward of a call of verb that got no detached run, with its opening words.
func noRunnerWayForward(verb string) string {
	again := "way forward: run the same command again, and when it fails again "
	if verb == verbCardVerify {
		return again + "clear the cause it prints, such as a full disk, then run it once more"
	}
	return again + "run it with --wait, which runs the tiers in this process and needs no runner"
}

// runnerLogText returns the text of the run's runner log, empty when it cannot be read.
func runnerLogText(run detachRun) string {
	data, err := os.ReadFile(run.path(runnerLogFile))
	if err != nil {
		return ""
	}
	return string(data)
}

// answerRunGoing answers ok with done false and the phase the run is in, and returns SlotBusyExit.
// A run waiting for its slots also answers slot_free false.
// It names each holder's worktree, site and tier, read from pool.
// A run waiting for a farm's slots names that farm instead, and no holder of this machine's.
// A run whose command prints nothing also answers quiet, the line naming what it still runs.
// A run started over a tree that changed since, as treeChanged says, also answers tree_changed true,
// and its message names the restart flag.
// The message tells the caller to run the same command again.
func answerRunGoing(out io.Writer, verb string, pool *gateslot.Pool, phase runPhase, treeChanged bool, waited time.Duration) int {
	facts := gatecore.GoingFacts{
		VerbName: gateVerbName(verb), State: phase.State, Tier: phase.Tier, Line: phase.Line, Farm: phase.Farm,
		Waited: waited, HasPool: pool != nil, TreeChanged: treeChanged, BusyExit: SlotBusyExit,
	}
	if phase.State == phaseSlots && phase.Farm == "" && pool != nil {
		holders, err := pool.Holders()
		if err != nil {
			logger.Warn("gate test: could not read the gate holders", "cause", err)
		}
		for _, holder := range holders {
			facts.Holders = append(facts.Holders, gatecore.Holder{Worktree: holder.Worktree, Site: holder.Site, Tier: holder.Tier})
		}
	}
	going := gatecore.DecideGoing(facts)

	fields := map[string]any{"done": false, "phase": going.Phase, "message": going.Message}
	if going.TreeChanged {
		fields["tree_changed"] = true
	}
	if phase.Quiet != "" {
		fields["quiet"] = phase.Quiet
	}
	switch going.Kind {
	case gatecore.GoingOnFarm:
		fields["slot_free"] = false
		fields["farm"] = going.Farm
	case gatecore.GoingOnSlots:
		named := make([]map[string]string, 0, len(going.Holders))
		for _, holder := range going.Holders {
			entry := map[string]string{"worktree": holder.Worktree, "site": holder.Site}
			if holder.Tier != "" {
				entry["tier"] = holder.Tier
			}
			named = append(named, entry)
		}
		fields["slot_free"] = false
		fields["holders"] = named
	}
	output.Ok(out, fields)
	return going.Exit
}
