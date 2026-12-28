// run.go runs one `lym gate test` call.
// It refuses a malformed call, loads the gate config, and plans the tiers.
// It takes each tier's gate slots in turn, runs the tier inside them, and turns a terminating signal into a clean exit.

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
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/lymnet/farmcore"
)

// siteLabelPrefix starts the site label of every holder and wait record this verb writes,
// so that a record names the command that holds or waits for a slot.
const siteLabelPrefix = "lym gate test"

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
		printLine(request.stderr, gateslot.ConfigRefusalLine(loadErr.Error()))
	}
	if refusal != "" {
		return output.Err(out, refusal)
	}
	kind := gatecore.ClassifyCall(gatecore.CallFacts{PlainWorktree: plainRoot != "", Targets: len(request.targets), GateKeySet: request.gate != "", HubTiers: len(cfg.Tiers)})
	if kind == gatecore.CallPlainNeedsTargets {
		return output.Err(out, fmt.Sprintf("gate test: %s is a plain git worktree of the hub's repository, where a call runs explicit targets only; way forward: name the packages to run, for example lym gate test -C %s ./internal/x, then re-run the command", plainRoot, plainRoot))
	}
	root := buildRoot(location, dir)
	if plainRoot != "" {
		root = plainRoot
	}
	hubEnv, err := envconfig.LoadConfig(configDirs(location, inHub))
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate test: cannot read the env config: %v; way forward: take the step it names, then re-run the same command", err))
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
		lints := runKeyLints(request, cfg.Gates[request.gate].Lints, location, inHub, cfg.CommentLintExtensions())
		if len(lints) == 0 {
			return 0
		}
		labels := make([]string, len(lints))
		for i, lint := range lints {
			labels[i] = fmt.Sprintf("%s (%s)", lint.label, lint.outcome)
		}
		exe := &execution{ctx: runCtx, request: request, location: location, failed: lints}
		exe.printReport(inHub)
		printFailedRuns(request.stderr, labels, lints[0].label, false)
		return exitAfterSignal(caught, 1)
	}
	cfg = cfg.WithDefaultDir(location.AnchorRel)
	request.root = root
	request.busyQuit = cfg.Limits().BusyQuit
	request.memoryQuit = cfg.MemoryQuit()
	request.goNotices = cfg.GoExtras()
	request.hubEnv = hubEnv
	// The tiers' environment is compared with this one, so both lack the session's own PATH entries.
	request.sessionEnv = shuttleengines.WithoutSessionPath(os.Environ())
	request.tierTestsUnread = !scopeKindOf(cfg.ExtrasView()).readsTierTests

	// The green record lives in the wait dir of location, the hub's worktree, beside the hub's record in its gate dir.
	// A plain worktree's call therefore neither reads nor writes either.
	var green *greenRun
	var uncommitted bool
	if plainRoot == "" {
		if start, read := readStartTree(request.root, request.frontTree); read {
			uncommitted = len(start.dirty) > 0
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
	request, err = withOnlyTests(preCtx, cfg, withTouchedTiers(preCtx, cfg, location, request))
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
	sc = withoutPackages(preCtx, cfg, location, request, withoutCode(cfg, location, request, sc))
	if refusal := preTierExpiry(preCtx, runCtx, request, "listing the packages"); refusal != "" {
		return output.Err(out, refusal)
	}

	// The guard groups come from the scan's tiers, so the scan runs before the plan.
	if (request.guards || sc.guardStep) && cfg.GoExtras() && sc.guards == nil {
		if sc.guardDir, err = guardScanDir(cfg, request, sc); err != nil {
			return refuseScope(out, err)
		}
		if sc, err = scanGuards(sc, request.root); err != nil {
			return refuseScope(out, err)
		}
		if refusal := preTierExpiry(preCtx, runCtx, request, "scanning the guard tests"); refusal != "" {
			return output.Err(out, refusal)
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
	plan = withRerootedTargets(plan, request)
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
			readyHubForFarm(location, peer.Live, request.stderr)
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
	exe.request.runsLive = gatecore.RunsLive(gatecore.LiveFacts{NoCarry: request.noCarry, Copies: request.copies, GateKeySet: request.gate != "", KeyReuses: cfg.Gates[request.gate].Reuses()})

	// A plain worktree's tiers run on this machine, so its call starts no farm listener.
	exe.paired = inHub && FarmPaired(location)
	listener := farmcore.ListenerFacts{InHub: inHub, Plain: plainRoot != "", FarmEnabled: cfg.Farm.Enabled, Paired: exe.paired}
	if farmcore.MayStartListener(listener) {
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
	watching, reason := gaterun.WatchdogApplies(request.busyQuit, request.args, os.Getenv(enclosingGateEnv), proc.IsAncestor)
	logger.Info("gate test: CPU watchdog decision", "applies", watching, "reason", reason)
	exe.request.watching = watching
	guarding, guardReason := gaterun.MemoryGuardApplies(request.memoryQuit, os.Getenv(enclosingGateEnv), proc.IsAncestor)
	logger.Info("gate test: memory guard decision", "applies", guarding, "reason", guardReason)
	exe.request.memoryGuarding = guarding
	// A nested `lym gate test` reads the variable to learn this run's watchdog already sees its test binaries.
	exe.env = append(slices.DeleteFunc(env, func(entry string) bool { return strings.HasPrefix(entry, enclosingGateEnv+"=") }), runMarkerEntry(os.Getpid()))

	// Without --stop-on-fail a failed run does not stop the call, so every later tier and guard run stays checked.
	// That holds even when the change under test did not cause the failure.
	var failed callFailures
	var budget budgetRuns
	closeHalted := func(end runEnd) int {
		exe.printReport(inHub)
		failed.printClosing(request.stderr, true)
		if line := failed.unjudged.closingLine(); line != "" && len(failed.unjudged.faulted) > 0 && exe.ctx.Err() == nil {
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
		for _, lint := range runKeyLints(request, cfg.Gates[request.gate].Lints, location, inHub, cfg.CommentLintExtensions()) {
			budget.othersStand = true
			exe.failed = append(exe.failed, lint)
			failed.addLint(lint.label, lint.outcome)
		}
	}
	exe.printReport(inHub)
	failed.printClosing(request.stderr, false)
	if line := failed.unjudged.closingLine(); line != "" {
		printLine(request.stderr, line)
	}
	budget.printLine(request.stderr)
	code := failed.code
	exe.keepMeasurements()
	// A --card scope and a --gate key of scope own read the change's files, so both name the changed tests they leave unrun.
	printLines(request.stderr, unrunEditedTestLines(cfg.ExtrasView(), request.root, sc, reached))
	if sc.form == scopeCard && code == 0 {
		printNotRunTiers(request.stderr, notRunTiers(cfg, plan))
	}
	printLines(request.stderr, languageClosingLines(cfg, plan, sc))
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

// flagShapeRefusal returns the refusal for a malformed combination of flags, or "" when the call is well-formed.
// It needs neither a config nor a hub.
func flagShapeRefusal(request testRequest) string {
	if request.copies < 0 {
		return fmt.Sprintf("gate test: --copies %d names no count; way forward: pass 1 or more copies, or drop --copies, then re-run the same command", request.copies)
	}
	if request.copies > 0 && request.gate == "" {
		return "gate test: --copies runs the copies of one gate key's tier; way forward: name the gate key with --gate, then re-run the same command"
	}
	if request.copies > 0 && len(request.targets) == 0 {
		return "gate test: --copies runs the same explicit targets in every copy; way forward: name the packages to run as targets, then re-run the same command"
	}
	if request.diff && request.gate == "" {
		return fmt.Sprintf("gate test: --%s runs a --gate key of scope all over the diff scope, and the call names no key; way forward: name a key of scope all with --gate, or drop --%s, then re-run the same command", gateslot.DiffFlag, gateslot.DiffFlag)
	}
	if request.tier0Base != "" && request.gate == "" {
		return fmt.Sprintf("gate test: --%s runs tier0 of a --gate key of scope all over the diff from a revision, and the call names no key; way forward: name a key of scope all with --gate, or drop --%s, then re-run the same command", gateslot.Tier0BaseFlag, gateslot.Tier0BaseFlag)
	}
	if request.tier0Base != "" && request.diff {
		return fmt.Sprintf("gate test: --%s and --%s each narrow a key of scope all, and a call takes one; way forward: keep one of --%s and --%s, then re-run the same command", gateslot.DiffFlag, gateslot.Tier0BaseFlag, gateslot.DiffFlag, gateslot.Tier0BaseFlag)
	}
	if request.tags != "" {
		return fmt.Sprintf("gate test: --tags %q is refused, since a tier's own command sets its build tags; way forward: name the tier that compiles them with --tier, for example --tier 1, and re-run the same command", request.tags)
	}
	if request.gate != "" {
		for _, other := range []struct {
			flag  string
			given bool
		}{{"--tier", len(request.tiers) > 0}, {"--upto", request.uptoGiven}, {"--all", request.all}, {"--base", request.base != ""}} {
			if other.given {
				return fmt.Sprintf("gate test: --gate %q takes its tiers and scope from gate.yaml, so it goes with none of --tier, --upto, --all and --base; way forward: drop %s, then re-run the same command", request.gate, other.flag)
			}
		}
	}
	if request.uptoGiven && request.upto < 0 {
		return fmt.Sprintf("gate test: --upto %d names no tier; way forward: pass the highest tier number to run, 0 or more, then re-run the same command", request.upto)
	}
	forms := 0
	for _, given := range []bool{len(request.targets) > 0, request.all, request.base != "", len(request.cards) > 0} {
		if given {
			forms++
		}
	}
	if request.dir != "" && len(request.targets) == 0 {
		return "gate test: -C goes with explicit targets only; way forward: name the packages to run after -C, or drop -C and let the tier's own dir apply, then re-run the same command"
	}
	if forms > 1 {
		return "gate test: explicit targets, --all, --base and --card are each one scope form, and a call takes one; way forward: keep one scope form, then re-run the same command"
	}
	if request.mainPackages && len(request.cards) == 0 {
		return fmt.Sprintf("gate test: --%s adds to a --card scope, and the call names no card; way forward: pass --card <id> once per card, or drop --%s, then re-run the same command", gateslot.MainPackagesFlag, gateslot.MainPackagesFlag)
	}
	if request.host != "" && !slices.Contains(beamsetting.GateHostValues(), request.host) {
		return fmt.Sprintf("gate test: --%s %q names no host; way forward: pass one of %s, or drop --%s so %s decides, then re-run the same command",
			hostFlag, request.host, strings.Join(beamsetting.GateHostValues(), ", "), hostFlag, gateHostKeyName())
	}
	return ""
}

// tmuxTierRefusal returns the refusal for a run agent's call that would start every tmux test of its scope.
// It returns "" for any other call, an orch's included, and for every call on a hub that names no tmux tier.
// A call that runs a tmux tier and names no package is refused.
// A call that asks for the farm is refused too:
// tests a passing farm run skipped for what the farm lacks still run on this machine.
// The refusal names the parent as the way to a whole run of the tier,
// so an agent that needs one hands it on instead of stalling.
func tmuxTierRefusal(cfg gateslot.Config, request testRequest) string {
	if !request.runAgent || request.orch || namesPackage(request) {
		return ""
	}
	numbers := cfg.TierNumbers()
	at := slices.IndexFunc(numbers, func(number int) bool {
		return cfg.Tiers[tierName(number)].Tmux && startsTier(cfg, request, number)
	})
	if at < 0 {
		return ""
	}
	return fmt.Sprintf("gate test: a run agent's call of tier%d, the tmux tier, names no package, so it would start every tmux test of its scope, and a run agent's call of this form is refused on this machine and the farm alike; way forward: run one test with lym gate test --tier %d <the package that holds the test> -- <a filter selecting one test>, and when a whole run of the tier is needed, ask your parent for it", numbers[at], numbers[at])
}

// startsTier reports whether the call runs tier number of cfg's hub.
// An --upto range passes over a manual tier.
func startsTier(cfg gateslot.Config, request testRequest, number int) bool {
	return slices.Contains(request.tiers, number) || (runsTier(request, number) && !cfg.Tiers[tierName(number)].Manual)
}

// runsTier reports whether the call's flags list tier number, through --tier or an --upto range that reaches it.
func runsTier(request testRequest, number int) bool {
	return slices.Contains(request.tiers, number) || (request.uptoGiven && request.upto >= number)
}

// namesPackage reports whether the call's explicit targets include one that is no wildcard.
// A wildcard such as ./... stands for many packages, so it names none.
func namesPackage(request testRequest) bool {
	return slices.ContainsFunc(request.targets, func(target string) bool { return !strings.Contains(target, "...") })
}

// gateKeyRefusal returns the refusal for a --gate key the config cannot run, or "" for a runnable key or none.
// An unknown key, an empty tier list and an undeclared tier carry the config's own way forward.
// A key of scope card with no --card and no explicit targets is refused, and the refusal names the key.
// So is --copies beside a key of scope marked, whose tests run only in the guard step, which runs no copies.
func gateKeyRefusal(cfg gateslot.Config, request testRequest) string {
	if request.gate == "" {
		return ""
	}
	key, err := cfg.Gate(request.gate)
	if err != nil {
		return fmt.Sprintf("gate test: %v", err)
	}
	if key.Scope == scopeCard && len(request.cards) == 0 && len(request.targets) == 0 {
		return fmt.Sprintf("gate test: --gate %q has scope card, which runs the packages of the cards named; way forward: pass --card <id> once per card, then re-run the same command", request.gate)
	}
	if request.diff && key.Scope != scopeAll {
		return fmt.Sprintf("gate test: --%s runs a key of scope all over the diff scope, and --gate %q has scope %s; way forward: drop --%s, or name a key of scope all, then re-run the same command", gateslot.DiffFlag, request.gate, key.Scope, gateslot.DiffFlag)
	}
	if request.tier0Base != "" && key.Scope != scopeAll {
		return fmt.Sprintf("gate test: --%s runs tier0 of a key of scope all over the diff from a revision, and --gate %q has scope %s; way forward: drop --%s, or name a key of scope all, then re-run the same command", gateslot.Tier0BaseFlag, request.gate, key.Scope, gateslot.Tier0BaseFlag)
	}
	if request.copies > 0 && key.Scope == gateslot.ScopeMarked {
		return fmt.Sprintf("gate test: --copies runs copies of a listed tier's run, and --gate %q has scope marked, whose tests run only in the guard step, which runs no copies; way forward: drop --copies, or name a key of scope diff, own or all, then re-run the same command", request.gate)
	}
	if request.copies > 0 && (len(key.Tiers) > 1 || slices.ContainsFunc(key.Tiers, cfg.BillsTier)) {
		return fmt.Sprintf("gate test: --copies runs one tier that is not billed, and --gate %q names tiers %v; way forward: set the key to one tier that is not billed with lym config gate --set from the prime%s", request.gate, key.Tiers, roleClause)
	}
	return ""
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

// execution holds the state of one call's tier runs after planning.
// It records where slots come from, the environment the tiers get, and where their records go.
type execution struct {
	ctx      context.Context
	out      io.Writer
	request  testRequest
	cfg      gateslot.Config
	location *lymcwd.Location
	// inHub is whether the call runs inside a hub.
	inHub bool
	// plain is whether the call runs in a plain git worktree of a hub's repository, made outside the hub.
	plain bool
	// paired is whether the hub holds a farm token.
	paired bool
	// peer is the peer the call's farm paths go to, chosen once at the call's start.
	// The zero choice counts as chosen, so a call that resolved none is barred by no peer.
	peer farmcore.PeerChoice
	// keptOff are the entries of this machine's peer record that keep a language row, or every row, off it, empty for none.
	// A run whose tier is of such a row waits for a peer when it may leave this machine, and never runs here.
	keptOff []string
	// faultedMachine is the farm machine that gave the attempt a rerun repeats no standing result, empty outside a rerun.
	// It takes that rerun only while no other peer can.
	faultedMachine string
	// waitedForPeers is how long the runs of a finalize call that prefers the farm have waited for peers in all.
	waitedForPeers time.Duration
	// passedOver holds the refusing peers the call has named as passed over, each with the cause it named.
	passedOver map[string]string
	// startListener starts the hub's farm listener again once a drain has ended; nil means the default start.
	startListener func(location *lymcwd.Location) error
	// reportLag is how long a failed lease request waits for its farm's queue report to show a refusal.
	// 0 means the default bound.
	reportLag time.Duration
	// pool is the hub's slot pool; nil outside a hub, where the tiers run unslotted.
	pool *gateslot.Pool
	// inherited is whether an enclosing gate run's slot is held, so no tier acquires one.
	inherited bool
	// placeOn is where the call's tier runs go: auto, local, farm or farm-first.
	// It is empty, read as auto, unless the call runs in the hub's own worktree with the farm on.
	placeOn string
	env     []string
	// accounts keeps the provider accounts of the worktree's sessions; nil outside a hub's own worktree.
	accounts  shuttleengine.AccountKeeper
	runLogDir string
	slug      string
	// priority is the rank every tier of the call waits for its slots with.
	priority gateslot.Priority
	tierList []int
	// guards maps tier to directory to guard names, which the plan's guard runs are built over.
	guards map[int]map[string][]string
	// green is the green record the call uses; nil when the worktree is dirty or it cannot apply, so every tier runs.
	green *greenRun
	// uncommitted is whether the worktree was read and held uncommitted changes when the call started.
	uncommitted bool
	// builds holds how each build step whose shell started ended, so only the first opted-in tier that starts one runs it.
	// Later tiers that opt into a step that failed run no command.
	builds map[gateslot.BuildID]buildOutcome
	// callID identifies this call; every record the call writes carries it.
	callID string
	// failed holds the call's failed runs in plan order, its lint steps last, for the failure report.
	failed []failedRun
	// slotClock reads the times that bound a tier's wait for its slots; nil reads time.Now.
	slotClock func() time.Time
	// choiceClock reads the moment a weighing of the two machines counts the expected waits from; nil reads time.Now.
	choiceClock func() time.Time
	// buildClock starts the clock that one run of the build is timed out by.
	// elapsed reads the time passed since the start, and after waits as time.After does.
	// Nil starts the monotonic clock.
	buildClock func() (elapsed func() time.Duration, after func(time.Duration) <-chan time.Time)
	// executor runs each attempt of a tier run inside its slots; nil runs it locally.
	executor executor
	// farmLeaser asks for farm slots; nil asks the hub's farm listener.
	farmLeaser farmLeaser
	// peerLeasers asks for the slots of the live peer each key names; a peer it does not name asks the hub's farm listener.
	peerLeasers map[string]farmLeaser
	// choicePeriod is how often a run that waits for slots weighs the two machines and reads a redialing farm;
	// 0 means the default interval.
	choicePeriod time.Duration
	// startReported is set when a farm run that ran nothing has told the observer the tier run started.
	// The run of it on local slots then reports no second start.
	startReported bool
	// listUntracked lists the untracked files a local attempt is checked against; nil means the default listing.
	listUntracked func(root string) (map[string]bool, error)
	// budget is the call's package time budget.
	budget budgetPolicy
	// ratchet is the call's cost ratchet.
	ratchet ratchetPolicy
	// measured are the costs of the packages that passed in a finalize call's runs, kept once the call's runs have ended.
	measured []gateslot.Measurement
	// touched holds the directories of the packages the change under test touches, once a budget check read them.
	touched map[string]bool
	// touchedTests holds those of touched that hold a test or fixture file the change touches, read with touched.
	touchedTests map[string]bool
	// commitsLacked maps each landing commit read for a cost finding to whether the branch lacks it.
	// A commit the parent branch does not hold maps to false.
	commitsLacked map[string]bool
	// host is this machine's name, once a budget check read it.
	host string
	// placement is how the tier run under way was placed, which its records keep; nil outside a placed run.
	placement *gateslot.PlacementRecord
	// builtHere is whether the tier run under way ran its build step on this machine.
	builtHere bool
	// farmReads holds what the call has read of the worktree for the farm, by the farm language of a tier.
	farmReads farmReads
	// throttleWarning guards the one warning of a farm machine's throttle that cannot be read.
	throttleWarning sync.Once
}

// slotWait is when a tier's wait for its gate slots started, and when it ended with the tier free to run.
type slotWait struct {
	start, held time.Time
}

// slotNow returns the moment a tier's wait for its slots is timed by.
func (e *execution) slotNow() time.Time {
	if e.slotClock != nil {
		return e.slotClock()
	}
	return time.Now()
}

// choiceNow returns the moment a weighing of the two machines counts the expected waits from.
func (e *execution) choiceNow() time.Time {
	if e.choiceClock != nil {
		return e.choiceClock()
	}
	return time.Now()
}

// printReport writes the failure report of the call's failed runs to stderr, and nothing when no run failed.
// The report names the files the change touches.
func (e *execution) printReport(inHub bool) {
	if len(e.failed) == 0 {
		return
	}
	printFailureReport(e.request.stderr, e.failed, touchedFiles(e.ctx, e.location, e.request.root, inHub))
}

// runListed runs one listed tier with its slots held, and returns how it ended.
// A tier with no invocation takes no slot.
// A tier the green record holds green for the current tree takes no slot either.
// It is reported as carried, naming the earlier run it reuses.
// A tier the record holds green in part runs only the rest, and a pass is recorded.
// A tier with only a build to run takes its slots for the build,
// and a tier that opts into a build that failed is reported blocked.
func (e *execution) runListed(run tierRun) runEnd {
	if e.buildPlan(run).Blocked {
		return e.reportBlocked(run)
	}
	if len(run.invocations) == 0 && !run.buildOnly {
		// A tier with no code to test already has its own line.
		if !run.noCode {
			printLine(e.request.stderr, fmt.Sprintf("gate test: the scope is empty, so %s runs no command", tierName(run.number)))
		}
		return e.runWithSlots(run, true, nil, func(env []string, _ slotWait) tierResult {
			return runTier(e.ctx, e.out, run, env, e.request)
		})
	}
	return e.runGreenAware(run)
}

// runGuard runs one guard group with its tier's slots held, unless the green record holds the group green.
// It returns how the run ended.
func (e *execution) runGuard(planned tierRun) runEnd {
	moduleDir := resolveRunDir(e.request.root, planned.invocations[0].dir)
	run, err := guardStepRun(e.cfg, moduleDir, planned.number, e.guards[planned.number], e.request)
	if err != nil {
		return runEnd{code: output.Err(e.out, err.Error()), halt: true}
	}
	return e.runGreenAware(run)
}

// runGreenAware subtracts what the green record holds green from run.
// It reports run as carried when nothing is left.
// Otherwise it runs the rest and records a pass.
// The rest runs on the farm when the run may go there, and inside the tier's local slots when not.
// The records of its attempts keep how its machine was decided.
// A module carried over an inert-only diff gets its whole entry for the current tree before the run goes on.
// The first slotted tier that opts into a build step runs it inside its slots, before its own command.
// A pass in which a test skipped for a program or host capability its host lacks is not recorded.
// Nor is one whose budget re-run neither machine could run, so a later call measures its packages again.
func (e *execution) runGreenAware(run tierRun) runEnd {
	defer func() { e.placement, e.builtHere = nil, false }()
	var plan greenPlan
	if e.green != nil && !run.buildOnly {
		plan = e.green.subtract(e.ctx, run, e.env)
		e.green.recordInertCarried(run, plan, time.Now())
		if len(plan.invocations) == 0 {
			return e.reportCarried(run, plan.reusedFrom)
		}
		run.invocations = plan.invocations
		run.reusedFrom = plan.reusedFrom
	}
	end, done, held := e.placeRun(run)
	if !done {
		end = e.runWithSlots(run, false, held, func(env []string, wait slotWait) tierResult {
			if e.buildPlan(run).Runs {
				if result, ok := e.runBuild(run, env); !ok {
					return result
				}
			}
			before, listed, warning := e.untrackedFiles(run)
			result := retryTier(e.ctx, e.request.stderr, runLabel(run), e.request.rerunDelay, func() tierResult {
				return withUncheckedWarning(e.attempter().attempt(e.ctx, e.out, run, env, e.request, before, listed), warning)
			}, func(first tierResult) {
				first.record.WaitStart, first.record.SlotsHeld = wait.start, wait.held
				first.record.ReusedFrom = run.reusedFrom
				e.writeRecord(first.record, first.log, tierName(run.number))
			})
			return e.checkBudget(run, result, e.rerunInSlots(env))
		})
	}
	if gatecore.RecordsPass(gatecore.PassFacts{
		ExitCode: end.code, Halted: end.halt, ToolSkipped: end.toolSkipped, BudgetUnconfirmed: end.budgetUnconfirmed, GreenOpen: e.green != nil,
	}) {
		e.green.recordPass(e.ctx, run, slices.Concat(run.invocations, run.packageless), plan, e.env, end.log, time.Now())
	}
	return end
}

// reportCarried writes the run record and summary line of a tier the green record held green.
// reusedFrom are the log paths of the earlier passes it reuses; the record carries them.
// A line saying the tier is carried, naming them and --no-carry, precedes the summary line.
// The tier took no slot and ran no command, and reportCarried returns its pass.
func (e *execution) reportCarried(run tierRun, reusedFrom []string) runEnd {
	now := time.Now()
	record := gateslot.RunRecord{Tier: run.number, ScopeForm: run.scopeForm, Slots: run.tier.Slots, GuardStep: run.guardStep, Start: now, End: now, Outcome: "passed", Carried: true, ReusedFrom: reusedFrom, Uncounted: run.tier.CountsNoTests()}
	printLine(e.request.stderr, carriedLine(runLabel(run), reusedFrom))
	return e.report(run, tierResult{record: record}, slotWait{start: now, held: now})
}

// heldSlots is a local lease a tier run already holds and the wait that took it.
type heldSlots struct {
	lease *gateslot.Lease
	wait  slotWait
}

// runWithSlots takes the slots of run's tier unless the call is unslotted, inherited or the run empty.
// A non-nil held gives the slots and the wait already taken in place of an acquire.
// It runs body inside them with the environment the slots give and the times the wait for them started and ended.
// It releases the slots and reports the tier's outcome.
// A wait that does not end with the slots held halts the call.
// A --copies call takes one lease of the copies' slots together and runs the copies the pool holds inside it.
// A vet-step or guard-step run of a copies call runs once, in the slots of its own tier.
// It refuses to run inside a slot an enclosing gate run holds, since it needs a lease of its own.
func (e *execution) runWithSlots(run tierRun, empty bool, held *heldSlots, body func(env []string, wait slotWait) tierResult) runEnd {
	startReported := e.startReported
	e.startReported = false
	if held != nil {
		defer releaseSlot(held.lease, e.request.root)
		return e.runInSlots(run, held.lease.InheritEnv(e.env), held.wait, 0, startReported, body)
	}
	wait := slotWait{start: e.slotNow()}
	env := e.env
	copying := e.request.copies > 0 && !empty && !run.vetStep && !run.guardStep
	if copying && e.inherited {
		return runEnd{code: output.Err(e.out, "gate test: --copies needs a lease of its own, and this call runs inside a slot an enclosing gate run holds; way forward: run the call outside a held gate slot, then re-run the same command"), halt: true}
	}
	copiesRun := 0
	if copying {
		copiesRun = e.request.copies
	}
	if e.pool != nil && !e.inherited && !empty {
		count := run.tier.Slots
		if copying {
			limits, err := e.pool.Limits()
			if err != nil {
				return runEnd{code: output.Err(e.out, fmt.Sprintf("gate test: cannot read the gate slot limits: %v; way forward: re-run the same command", err)), halt: true}
			}
			count, copiesRun = copyLease(e.request.copies, run.tier.Slots, limits.Slots)
		}
		lease, code := acquireSlot(e.ctx, e.out, e.pool, e.location, e.request, tierName(run.number), count, e.priority)
		if lease == nil {
			return runEnd{code: code, halt: true}
		}
		defer releaseSlot(lease, e.request.root)
		env = lease.InheritEnv(env)
	}
	wait.held = e.slotNow()
	if copying && copiesRun < e.request.copies {
		printLine(e.request.stderr, copiesClampLine(e.request.copies, copiesRun, tierName(run.number)))
	}
	return e.runInSlots(run, env, wait, copiesRun, startReported, body)
}

// runInSlots runs body for run inside slots already held, with env and the wait that took them, and reports the outcome.
// copiesRun is the number of copies the slots hold, 0 for a call without copies.
// startReported says the observer already heard the tier run start.
func (e *execution) runInSlots(run tierRun, env []string, wait slotWait, copiesRun int, startReported bool, body func(env []string, wait slotWait) tierResult) runEnd {
	e.request.copiesRun = copiesRun
	defer func() { e.request.copiesRun = 0 }()
	if e.request.phase != nil {
		e.request.phase(runPhase{State: phaseRunning, Tier: tierName(run.number)})
	}
	if e.request.observer.Started != nil && !startReported {
		e.request.observer.Started(run.number)
	}
	return e.report(run, body(env, wait), wait)
}

// report writes the tier's run record and log, and prints its summary line to stderr.
// It also prints the tier's `-trimpath` line when it has one.
// For a tier Go's extras act on, it prints a started line for the tier run, or for each copy.
// A run whose tests skipped for a missing program or host capability names them in a line after its summary line.
// It returns the tier's exit code.
// A refusal is answered instead, so its stdout stays one JSON envelope, and it halts the call.
// A run that a terminating signal cancelled halts the call as well.
// A record that cannot be written is logged and decides nothing.
func (e *execution) report(run tierRun, result tierResult, wait slotWait) runEnd {
	if result.refusal != "" {
		return runEnd{code: output.Err(e.out, result.refusal), halt: true}
	}
	if result.buildFailed {
		return e.reportBlocked(run)
	}
	record := result.record
	record.WaitStart, record.SlotsHeld = wait.start, wait.held
	// The summary line shows the wait the call spent on the tier's slots, a rerun's line included, and its placement.
	shown := record
	shown.Placement = e.placement
	if record.Rerun {
		// The first run's record holds its slot wait.
		// The rerun's record holds a wait only when the rerun took slots of its own.
		record.WaitStart, record.SlotsHeld = record.Start, time.Time{}
		if result.rerunWait != (slotWait{}) {
			record.WaitStart, record.SlotsHeld = result.rerunWait.start, result.rerunWait.held
			// The line shows both waits of the call: the first attempt's and this one.
			shown.SlotsHeld = shown.SlotsHeld.Add(result.rerunWait.held.Sub(result.rerunWait.start))
		}
	}
	// A carried record already names its passes; a run of the rest takes them from the run.
	if !record.Carried {
		record.ReusedFrom = run.reusedFrom
	}
	logPath := e.writeRecord(record, result.log, tierName(run.number))
	if result.trimpathNote != "" {
		printLine(e.request.stderr, result.trimpathNote)
	}
	printLine(e.request.stderr, gateslot.TierSummaryLine(shown, logPath))
	printLines(e.request.stderr, result.toolSkipLines(runLabel(run)))
	if run.getsGoNotices(e.request) {
		e.printStartedLines(run, result)
	}
	if record.ExitCode != 0 {
		e.addFailedRuns(run, result, logPath)
	}
	if e.request.observer.Ended != nil {
		e.request.observer.Ended(record)
	}
	endLog := logPath
	if endLog == recordNotWritten {
		endLog = ""
	}
	budget, behind := findingPackages(record)
	return runEnd{
		code: record.ExitCode, halt: e.ctx.Err() != nil, ran: true, shortage: result.shortage, crash: result.crash, pressureStop: result.pressureStop, log: endLog,
		prebuiltLost: result.prebuiltLost && record.ExitCode != 0,
		farmFault:    faultedOnFarm(result) && e.ctx.Err() == nil,
		restoreError: nugetRestoreError(result.log),
		stayedHere:   e.stayedHereCause(record),
		budget:       budget, testsChanged: e.testsChangedOf(run, budget), baselinesBehind: behind, budgetOnly: result.budgetOnly, toolSkipped: len(result.toolSkips) > 0, farmSkips: result.farmSkipTally(),
		budgetUnconfirmed: len(record.CostUnconfirmed) > 0 || slices.ContainsFunc(record.BudgetNotices, func(notice gateslot.BudgetNotice) bool {
			return notice.Kind == gateslot.BudgetNoticeRerunVoid || notice.Kind == gateslot.BudgetNoticeRerunLoaded
		}),
	}
}

// recordNotWritten stands where a log path is printed for a run record that could not be written.
const recordNotWritten = "(not written)"

// writeRecord adds the call's worktree, slug, tier list, gate key and call id to record.
// It adds the run's placement and the letter of its account too.
// It marks the record hand-picked when the call picks its tests by hand or runs copies.
// It marks the record abandoned when the call's context is cancelled.
// It writes the record with log under a stamp later than the previous record's.
// It returns the log's path, or recordNotWritten when the write failed.
// run names the record in a failure.
func (e *execution) writeRecord(record gateslot.RunRecord, log []byte, run string) string {
	record.Worktree = e.request.root
	record.Slug = e.slug
	record.TierList = e.tierList
	record.GateKey = e.request.gate
	record.HandPicked = picksTests(e.cfg.Tiers[tierName(record.Tier)], e.request)
	record.CallID = e.callID
	record.Placement = e.placement
	record.AccountLetter = e.recordedAccountLetter(record)
	record.Abandoned = e.ctx.Err() != nil

	path, err := gateslot.WriteRunRecord(e.runLogDir, record, log, runRecordStamps.next(time.Now()))
	if err != nil {
		logger.Warn("gate test: could not write the run record", "run", run, "cause", err)
		return recordNotWritten
	}
	return strings.TrimSuffix(path, ".json") + ".log"
}

// runMarkerEntry returns the environment entry that every process the tier run of pid starts carries,
// so a process can be traced to the run after it has left the run's process tree.
// A nested `lym gate test` replaces the entry for the processes it starts.
func runMarkerEntry(pid int) string {
	return enclosingGateEnv + "=" + strconv.Itoa(pid)
}

// acquireSlot takes count slots of pool for tier, waiting with priority.
// It keeps a wait record in the worktree's wait directory until the acquire returns.
// The wait has no cap of its own: it ends when the slots free or ctx is cancelled.
// It returns the held lease, or a nil lease and the exit code to return, 1 for any failure, a cancelled ctx included.
func acquireSlot(ctx context.Context, out io.Writer, pool *gateslot.Pool, location *lymcwd.Location, request testRequest, tier string, count int, priority gateslot.Priority) (*gateslot.Lease, int) {
	if request.phase != nil {
		request.phase(runPhase{State: phaseSlots, Tier: tier})
	}
	waitPath, err := gateslot.WriteWait(gateslot.WaitDir(location.AnchorPath()), gateslot.Wait{Site: tierSite(request, tier), PID: os.Getpid(), Started: time.Now()})
	if err != nil {
		logger.Warn("gate test: could not write the gate wait record", "cause", err)
	} else {
		defer os.Remove(waitPath)
	}

	lease, err := pool.AcquireSlots(ctx, tierHolder(location, request, tier, priority), count)
	switch gatecore.AcquireOutcome(err != nil, ctx.Err() != nil) {
	case gatecore.SlotHeld:
		return lease, 0
	case gatecore.SlotCancelled:
		return nil, 1
	default:
		return nil, output.Err(out, fmt.Sprintf("gate test: cannot acquire a gate slot: %v; way forward: re-run the same command", err))
	}
}

// tierSite returns the site label that a wait for tier's slots and its holder record name.
func tierSite(request testRequest, tier string) string {
	site := strings.TrimSpace(siteLabelPrefix + " " + tier + " " + renderTargetList(request.targets, " ", "targets"))
	return strings.TrimSpace(site + " " + request.siteNote)
}

// tierHolder returns the holder record of a tier run of request that waits with priority.
func tierHolder(location *lymcwd.Location, request testRequest, tier string, priority gateslot.Priority) gateslot.Holder {
	return gateslot.Holder{
		Worktree: location.WorktreePath(), Site: tierSite(request, tier), Tier: tier, GateKey: request.gate,
		Marker: runMarkerEntry(os.Getpid()), Priority: priority,
	}
}

// releaseSlot releases lease.
// A failure is only logged, naming dir.
func releaseSlot(lease *gateslot.Lease, dir string) {
	if err := lease.Release(); err != nil {
		logger.Warn("gate test: could not release the gate slot", "dir", dir, "cause", err)
	}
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
