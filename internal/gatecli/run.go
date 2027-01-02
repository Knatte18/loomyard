// run.go runs one `lym gate test` call.
// It loads the gate config, plans the tiers and runs them in turn, and closes the call with its exit code.
// It turns a terminating signal into a clean exit.

package gatecli

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/lymnet/farmcore"
)

// buildRoot returns the directory whose `cmd/lym` a run builds: the worktree root inside a hub, dir outside one.
func buildRoot(location *lymcwd.Location, dir string) string {
	if location != nil {
		return location.WorktreePath()
	}
	return dir
}

// runTest runs request in this process and returns the verb's exit code.
// The code is the first failing run's own, or 1 for a refusal or a timed-out tier.
// After a terminating signal it is 128 plus the signal number.
func runTest(ctx context.Context, out io.Writer, request testRequest) int {
	if refusal := flagShapeRefusal(request); refusal != "" {
		return output.Err(out, refusal)
	}
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate test: cannot read the working directory: %v; way forward: re-run the same command", err))
	}
	dir, err := absoluteDir(cwd, request.dir)
	if err != nil {
		return output.Err(out, err.Error())
	}
	if request.dir != "" {
		request.dir = dir
	}

	runCtx, caught, stop := catchTerminatingSignals(ctx)
	defer stop()
	preCtx, cancelPre := context.WithTimeout(runCtx, request.preTierCeiling)
	defer cancelPre()

	location, inHub, plainRoot, cfg, refusal, loadErr := loadGate(dir)
	if loadErr != nil {
		printLine(request.stderr, gateslot.Unjudged{Cause: gateslot.CauseConfigRefused, Named: loadErr.Error()}.Line())
	}
	if refusal != "" {
		return output.Err(out, refusal)
	}
	kind := gatecore.ClassifyCall(gatecore.CallFacts{PlainWorktree: plainRoot != "", Targets: len(request.targets), GateKeySet: request.gate != "", HubTiers: len(cfg.Tiers)})
	if kind == gatecore.CallPlainNeedsTargets {
		return output.Err(out, fmt.Sprintf("gate test: %s is a plain git worktree of the hub's repository, where a call runs explicit targets only; way forward: name the targets to run, for example lym gate test -C %s %s, then re-run the command",
			plainRoot, plainRoot, cmp.Or(strings.Join(langtable.ExampleTargets(cfg.HubLanguageRows()), " or "), "<target>")))
	}
	root := buildRoot(location, dir)
	if plainRoot != "" {
		root = plainRoot
	}
	hubEnv, err := envconfig.LoadConfig(configDirs(location, inHub))
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate test: cannot read the env config: %v; way forward: take the step it names, then re-run the same command", err))
	}
	request.tents, err = loadGateTents(location, inHub, plainRoot)
	if err != nil {
		printLine(request.stderr, gateslot.Unjudged{Cause: gateslot.CauseConfigRefused, Named: err.Error()}.Line())
		return output.Err(out, fmt.Sprintf("gate test: cannot read whether the gate runs in a tent: %v; way forward: take the step it names, then re-run the same command", err))
	}
	// The records of earlier passes lie behind the worktree's links.
	if inHub && plainRoot == "" {
		if err := hubgeom.PairCheck(location)(); err != nil {
			return output.Err(out, fmt.Sprintf("gate test: %v", err))
		}
	}
	if refusal := preTierExpiry(preCtx, runCtx, request, "loading the gate config"); refusal != "" {
		return output.Err(out, refusal)
	}
	if refusal := gateKeyRefusal(cfg, request); refusal != "" {
		return output.Err(out, refusal)
	}
	if refusal := runAgentRefusal(cfg, request); refusal != "" {
		return output.Err(out, refusal)
	}
	if kind == gatecore.CallKeyLintsOnly {
		printLine(request.stderr, fmt.Sprintf("gate test: the hub declares no tier, so --gate %q runs no tier, only its lints; once the repository has tests, declare tier0 with \"lym config gate\" from the prime", request.gate))
		request.root = root
		lints := runKeyLints(runCtx, request, cfg.Gates[request.gate].Lints, location, inHub, cfg.CommentLintExtensions(), cfg.Limits())
		if len(lints) == 0 {
			return 0
		}
		var failed callFailures
		for _, lint := range lints {
			failed.addLint(lint.label, lint.outcome, lint.unjudged)
		}
		exe := &execution{ctx: runCtx, request: request, location: location, failed: lints}
		exe.printReport(inHub)
		failed.printClosing(request.stderr, false)
		if line := failed.unjudged.closingLine(); line != "" {
			printLine(request.stderr, line)
		}
		return exitAfterSignal(caught, failed.code)
	}
	cfg = cfg.WithDefaultDir(location.AnchorRel)
	request.root = root
	request.busyQuit = cfg.Limits().BusyQuit
	request.memoryQuit = cfg.MemoryQuit()
	request.goNotices = cfg.GoExtras()
	request.hubEnv = hubEnv
	// The tiers' environment is compared with this one, so both lack the session's own PATH entries.
	request.sessionEnv = shuttleengines.WithoutSessionPath(os.Environ())
	request.machineZone = timeZoneName(localZoneFile, "/etc/timezone")
	request.tierTestsUnread = !scopeKindOf(cfg.ExtrasView()).readsTierTests

	// The green record lives in the wait dir of location, the hub's worktree, beside the hub's record in its gate dir.
	// A plain worktree's call therefore neither reads nor writes either.
	var green *greenRun
	var uncommitted bool
	// judging is the clean tree the call judges as a whole, and zero for a call that judges part of one.
	var judging startTree
	// The words as typed decide this, so it is read before they are expanded.
	ownScope := request.computesOwnScope()
	if plainRoot == "" {
		if start, read := readStartTree(request.root, request.frontTree); read {
			uncommitted = len(start.dirty) > 0
			if !uncommitted && ownScope {
				judging = start
			}
			green = openGreen(gateslot.WaitDir(location.AnchorPath()), hubGateDirOf(location, inHub), start, request.goBinary, cfg, request.gate)
			// A checkout root builds another tree's code, whose stamp the worktree's tree does not give.
			if request.checkoutRoot == "" {
				request.lymStamp = start.lymStamp()
			}
		}
	}
	if request.checkoutRoot != "" {
		request.root = request.checkoutRoot
	}
	request, err = withOnlyTests(preCtx, cfg, withTouchedTiers(preCtx, cfg, location, withDotSlashTargets(cfg, request)))
	if refusal := preTierExpiry(preCtx, runCtx, request, "scanning the //lym:only tests"); refusal != "" {
		return output.Err(out, refusal)
	}
	if err != nil {
		return refuseScope(out, err)
	}
	// The diff base depends on the nested modules, so they are read before the scope.
	// Their notes are held back, so a call the scope refuses prints its refusal alone.
	var nestedNotes bytes.Buffer
	nested, unrunNested := nestedModuleDirs(cfg, request.root, &nestedNotes)
	if green != nil {
		green.nested = nested
	}
	sc, err := computeScope(preCtx, cfg, location, request.root, request, green)
	if refusal := preTierExpiry(preCtx, runCtx, request, "computing the scope"); refusal != "" {
		return output.Err(out, refusal)
	}
	if err != nil {
		return refuseScope(out, err)
	}
	sc.nested, sc.unrunNested = nested, unrunNested
	if nestedNotes.Len() > 0 {
		printLine(request.stderr, strings.TrimSuffix(nestedNotes.String(), "\n"))
	}
	if sc, err = withoutOtherLanguages(cfg, request, sc); err != nil {
		return refuseScope(out, err)
	}
	sc = withoutPackages(preCtx, cfg, location, request, withoutCode(cfg, location, request, sc))
	if refusal := preTierExpiry(preCtx, runCtx, request, "listing the packages"); refusal != "" {
		return output.Err(out, refusal)
	}

	// The guard groups come from the scan's tiers, so the scan runs before the plan.
	if (request.guards || sc.guardStep) && cfg.GoExtras() && sc.guards == nil {
		if sc.guardDir, err = guardScanDir(cfg, request, sc); err != nil {
			return refuseScope(out, err)
		}
		sc, err = scanGuards(preCtx, sc, request.root)
		if refusal := preTierExpiry(preCtx, runCtx, request, "scanning the guard tests"); refusal != "" {
			return output.Err(out, refusal)
		}
		if err != nil {
			return refuseScope(out, err)
		}
	}
	// A marked scope's guards are already the call's own tests per directory.
	// Dropping by bare name would lose one that shares its name with a held test elsewhere.
	if sc.form != scopeMarked {
		sc.guards = withoutHeld(sc.guards, request.held)
	}
	plan, err := planTierRuns(cfg, request, sc)
	if err != nil {
		return output.Err(out, err.Error())
	}
	if refusal := request.tents.doorRefusal(plan, ownScope); refusal != "" {
		return output.Err(out, refusal)
	}
	plan, err = withOwnerTargets(preCtx, cfg, withRerootedTargets(plan, request), request)
	if refusal := preTierExpiry(preCtx, runCtx, request, "finding what owns the targets"); refusal != "" {
		return output.Err(out, refusal)
	}
	if err != nil {
		return refuseScope(out, err)
	}
	if (request.guards || sc.guardStep) && len(sc.guards) == 0 {
		logger.Info("gate test: no guard test is left for the guard step; it runs nothing")
	}

	// Every farm path of the call reaches the peers chosen here.
	var peer farmcore.PeerChoice
	var keptOff []string
	if inHub && plainRoot == "" && cfg.Farm.Enabled {
		peer = choosePeerFarm()
		keptOff = recordedKeepOffs()
		// The token comes before the listener's start below, so this call already goes on as paired.
		if peer.Bar == farmcore.PeerChosen {
			readyHubForFarm(location, request.stderr)
		}
	}

	exe := &execution{
		ctx:       runCtx,
		out:       out,
		request:   request,
		cfg:       cfg,
		location:  location,
		inHub:     inHub,
		plain:     plainRoot != "",
		peer:      peer,
		keptOff:   keptOff,
		runLogDir: runLogDirOf(location, inHub),
		tierList:  tierNumbers(plan),
		guards:    sc.guards,
		callID:    fmt.Sprintf("%d-%d", time.Now().UnixNano(), os.Getpid()),
		budget:    newBudgetPolicy(cfg, request),
		ratchet:   newRatchetPolicy(cfg, request, hubGateDirOf(location, inHub), time.Now()),

		uncommitted: uncommitted,
	}
	if inHub {
		exe.pool = hubgeom.GateSlots(location)
		// The slot waits keep the limits of the config loaded above when a later read fails.
		// That happens after a newer lym build reconciles the hub's gate.yaml during the call.
		exe.pool.KeepLimits(cfg.Limits())
		exe.pool.Poll = request.slotPoll
		exe.request.prebuiltStore = exe.pool.PrebuiltDir()
		exe.slug = originSlug(location)
		exe.priority = gateslot.SlotPriority(request.gate, holdsParentLock(location, exe.slug))
		if inherited := os.Getenv(gateslot.InheritEnv); inherited != "" && exe.pool.Inherited(inherited) {
			logger.Info("gate test: running inside the slot an enclosing gate run holds", "slot", inherited, "dir", dir)
			exe.inherited = true
		}
	} else {
		logger.Info("gate test: no hub bound applies; running unslotted", "dir", dir)
	}

	if gatecore.UsesGreen(request.copies) {
		exe.green = green
	}
	exe.request.farmSendings = &farmSendings{}
	exe.request.runsLive = gatecore.RunsLive(gatecore.LiveFacts{NoCarry: request.noCarry, Copies: request.copies, GateKeySet: request.gate != "", KeyReuses: cfg.Gates[request.gate].Reuses()})

	exe.paired = inHub && FarmPaired(location)
	if exe.mayStartListener() {
		exe.placeOn = gateHost(location, request)
		if exe.placeOn != beamsetting.GateHostLocal {
			if err := ensureFarmListener(location); err != nil {
				consequence := "so the tiers run on this machine"
				if slices.ContainsFunc(plan, exe.noLocalCandidate) {
					consequence = "so the tier runs that may leave this machine and may not run on it fail"
				}
				printLine(request.stderr, fmt.Sprintf("gate test: cannot start the farm listener, %s: %v", consequence, err))
			}
		}
	}

	env := gateEnv(os.Environ(), hubEnv)
	if inHub && plainRoot == "" {
		exe.accounts = worktreeAccounts(location)
		if request.ownCall {
			env = withWorktreeAccount(env, hubEnv, exe.accounts, request.stderr)
		} else {
			env = withSessionAccount(env, os.Environ(), exe.accounts)
		}
	}
	tempDir := os.TempDir()
	// Windows takes its directory for temporary files from other variables.
	if runtime.GOOS != "windows" {
		tempDir = cmp.Or(hubEnv.Vars[gateslot.TempDirEnv], tempDir)
	}
	if temp := openCallTemp(location, inHub, hubEnv); temp != nil {
		temp.clear()
		defer temp.clear()
		env, tempDir = gateslot.WithTempDir(env, temp.dir), temp.dir
	}
	exe.tempSpace = watchTempSpace(tempDir, tempSpaceInterval, readTempSpace)
	defer exe.tempSpace.stop()
	watching, reason := gaterun.WatchdogApplies(request.busyQuit, request.args, os.Getenv(enclosingGateEnv), proc.IsAncestor)
	logger.Info("gate test: CPU watchdog decision", "applies", watching, "reason", reason)
	exe.request.watching = watching
	guarding, guardReason := gaterun.MemoryGuardApplies(request.memoryQuit, os.Getenv(enclosingGateEnv), proc.IsAncestor)
	logger.Info("gate test: memory guard decision", "applies", guarding, "reason", guardReason)
	exe.request.memoryGuarding = guarding
	exe.request.earlierPeaks = exe.earlierPeaks
	// A nested `lym gate test` reads the variable to learn this run's watchdog already sees its test binaries.
	exe.env = append(slices.DeleteFunc(env, func(entry string) bool { return strings.HasPrefix(entry, enclosingGateEnv+"=") }), runMarkerEntry(os.Getpid()))
	exe.tentEnv = request.tents.environ(hubEnv)

	// Without --stop-on-fail a failed run does not stop the call, so every later tier and guard run stays checked.
	// That holds even when the change under test did not cause the failure.
	var failed callFailures
	var budget budgetRuns
	closeHalted := func(end runEnd) int {
		exe.printReport(inHub)
		failed.printClosing(request.stderr, true)
		stoppedByCause := slices.ContainsFunc([]gateslot.UnjudgedCause{gateslot.CauseFarmFault, gateslot.CauseFarmLack, gateslot.CauseTentRefused},
			func(cause gateslot.UnjudgedCause) bool { return len(failed.unjudged.labelsOf(cause)) > 0 })
		if line := failed.unjudged.closingLine(); line != "" && stoppedByCause && exe.ctx.Err() == nil {
			printLine(request.stderr, line)
		}
		budget.printLine(request.stderr)
		return exitAfterSignal(caught, haltExitCode(end, failed.code))
	}
	if run, end, halted := exe.awaitPeersAhead(plan); halted {
		failed.addRun(run, end)
		return closeHalted(end)
	}
	// reached are the runs of the plan the call got to, which --stop-on-fail cuts short.
	reached := plan
	for i, run := range plan {
		var end runEnd
		if run.guardStep {
			end = exe.runGuard(run)
		} else {
			end = exe.runListed(run)
		}
		budget.add(end)
		failed.addRun(run, end)
		if end.halt {
			if end.ran && failed.code == 0 {
				printLine(request.stderr, "gate test: the call was cancelled while its last run ended without a failure, so it exits 1; way forward: re-run the same command")
			}
			return closeHalted(end)
		}
		if request.stopOnFail && stopsCall(end) && i+1 < len(plan) {
			printLine(request.stderr, stopOnFailLine(cmp.Or(end.blockedBy, runLabel(run)), plan[i+1:]))
			reached = plan[:i+1]
			break
		}
	}
	// The lint steps run after the tiers, so a call that fails both reports the two in one go.
	if request.gate != "" && runCtx.Err() == nil {
		for _, lint := range runKeyLints(runCtx, request, cfg.Gates[request.gate].Lints, location, inHub, cfg.CommentLintExtensions(), cfg.Limits()) {
			budget.othersStand = true
			exe.failed = append(exe.failed, lint)
			failed.addLint(lint.label, lint.outcome, lint.unjudged)
		}
	}
	if unselected, fails := failed.addNoTestSelected(request); fails {
		exe.failed = append(exe.failed, unselected)
	}
	exe.printReport(inHub)
	failed.printClosing(request.stderr, false)
	if line := failed.unjudged.closingLine(); line != "" {
		printLine(request.stderr, line)
	}
	budget.printLine(request.stderr)
	code := failed.code
	if len(reached) == len(plan) && len(failed.unjudged.runs) == 0 && runCtx.Err() == nil {
		recordJudgedTree(gateslot.WaitDir(location.AnchorPath()), judging)
	}
	exe.keepMeasurements()
	// A --card scope and a --gate key of scope own read the change's files, so both name the changed tests they leave unrun.
	printLines(request.stderr, unrunEditedTestLines(cfg.ExtrasView(), request.root, sc, reached))
	if sc.form == scopeCard && code == 0 {
		printNotRunTiers(request.stderr, notRunTiers(cfg, plan))
	}
	printLines(request.stderr, languageClosingLines(cfg, request, plan, reached, sc))
	if code == 0 && plainRoot == "" {
		printLines(request.stderr, untestedChangeLines(runCtx, cfg, location, request, sc, plan))
	}
	return exitAfterSignal(caught, code)
}

// runLabel names a run by its tier.
// A guard run's label starts with `guard`, and a vet run's with `vet`.
func runLabel(run tierRun) string {
	switch {
	case run.guardStep:
		return "guard " + tierName(run.number)
	case run.vetStep:
		return "vet " + tierName(run.number)
	}
	return tierName(run.number)
}

// preTierExpiry returns the refusal for the work before the first tier outliving request.preTierCeiling at step.
// It returns "" when the ceiling has not passed.
// A call a terminating signal ended is no expiry.
func preTierExpiry(preCtx, runCtx context.Context, request testRequest, step string) string {
	if !gatecore.PreTierExpired(runCtx.Err() != nil, errors.Is(preCtx.Err(), context.DeadlineExceeded)) {
		return ""
	}
	return fmt.Sprintf("gate test: the work before the first tier outlived its %s ceiling while %s; way forward: run the same command again, which a transient hang such as a stalled \"go list\" passes", request.preTierCeiling, step)
}

// tierNumbers returns the tier numbers of the listed runs of plan, each once, leaving out the vet and guard steps.
func tierNumbers(plan []tierRun) []int {
	var numbers []int
	for _, run := range plan {
		if !run.guardStep && !run.vetStep && !slices.Contains(numbers, run.number) {
			numbers = append(numbers, run.number)
		}
	}
	return numbers
}

// runMarkerEntry returns the environment entry that every process the tier run of pid starts carries,
// so a process can be traced to the run after it has left the run's process tree.
// A nested `lym gate test` replaces the entry for the processes it starts.
func runMarkerEntry(pid int) string {
	return enclosingGateEnv + "=" + strconv.Itoa(pid)
}

// catchTerminatingSignals returns a context that the first terminating signal cancels.
// It also returns the signal's number once one was caught (zero before), and the function that stops the catching.
func catchTerminatingSignals(ctx context.Context) (context.Context, *atomic.Int32, func()) {
	runCtx, cancel := context.WithCancel(ctx)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, gaterun.TerminatingSignals...)
	var caught atomic.Int32
	go func() {
		select {
		case received := <-signals:
			if number, ok := received.(syscall.Signal); ok {
				caught.Store(int32(number))
			}
			cancel()
		case <-runCtx.Done():
		}
	}()
	return runCtx, &caught, func() {
		signal.Stop(signals)
		cancel()
	}
}

// exitAfterSignal returns 128 plus the caught signal's number when a terminating signal ended the run.
// Otherwise it returns code.
func exitAfterSignal(caught *atomic.Int32, code int) int {
	return gatecore.ExitAfterSignal(int(caught.Load()), code)
}
