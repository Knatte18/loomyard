// redfirstcheckout.go runs a diff's changed tests in a checkout of the diff's base.
// It serves each red-first kind whose tier runs write JUnit files.
// There the changed test-side files keep their working-tree text, and the worktree's installed packages are linked in.
// When the worktree holds none, the hub's build step makes them in the worktree first.

package gatecli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gatecore"
	"github.com/Knatte18/loomyard/internal/gaterun"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// checkoutRedFirstCall is one run of a diff's changed tests in a checkout of its base, once the diff is resolved.
type checkoutRedFirstCall struct {
	request redFirstRequest
	cfg     gateslot.Config
	// tiers are the tier numbers of the gate key.
	tiers []int
	// root is the worktree root.
	root string
	// location is the worktree's place in its hub, whose gate slots the build in the worktree holds.
	location *lymcwd.Location
	// hubEnv holds the hub env module's variables, which the build in the worktree gets.
	hubEnv envconfig.Config
	// base is the commit whose code the tests run on.
	base string
	// changed are the worktree-relative slash paths that differ between base and the working tree.
	changed []string
	// baseTree reads the files of the base commit.
	baseTree sourceTree
	// exportBase writes every file of the base commit under its directory.
	exportBase func(dest string) error
	// runTiers runs the changed tests through one tier and returns the exit code.
	// A test replaces it to stand in for the real tier runs.
	runTiers func(ctx context.Context, out io.Writer, request testRequest) int
}

// checkoutCallOf returns the checkout run of diff's changed tests through the real tier runs.
func checkoutCallOf(diff redFirstDiff) checkoutRedFirstCall {
	return checkoutRedFirstCall{
		request: diff.request, cfg: diff.cfg, tiers: diff.tiers, root: diff.root, base: diff.base, changed: diff.changed, baseTree: diff.baseTree,
		location: diff.location, hubEnv: diff.hubEnv,
		exportBase: func(dest string) error { return diff.fabric.ExportCodeTreeAt(diff.base, dest) },
		runTiers:   runTest,
	}
}

// checkoutLanguage is what a checkout red-first kind supplies to the run its kinds share.
type checkoutLanguage struct {
	// testSide reports whether a changed file, by worktree-relative slash path, keeps its working-tree text in the checkout.
	testSide func(row langtable.Row, rel string) bool
	// packagesDir is the name of the directory of installed packages the checkout links from the worktree.
	packagesDir string
	// packagesAbout names that directory in a message, such as "virtual environment".
	packagesAbout string
	// buildWayForward says how to give the hub a build step that makes packagesDir.
	buildWayForward string
	// fits reports whether a tier can run the changed tests by target and write the JUnit file the verdict reads.
	fits func(tier gateslot.Tier) bool
	// noFitReason says why no tier of the key fits; its one %q takes the gate key.
	noFitReason string
	// targets returns the targets a run of tier takes in checkout; none skips the tier.
	targets func(tier gateslot.Tier, checkout string) []string
	// noCaseCause says why a run whose JUnit file holds no test case ran none of the changed tests; empty for no cause.
	noCaseCause string
	// judge judges one tier's run of tier from its exit code and the test cases of its JUnit file, at least one.
	judge func(tier gateslot.Tier, exitCode int, results junitResults) checkoutVerdict
	// unranNote follows the labels of the changed tests that no tier's run ran.
	unranNote string
}

// checkoutVerdict is the judgement of one tier's run of the changed tests in the base's checkout.
// A changed test is named by its label.
type checkoutVerdict struct {
	outcome redFirstOutcome
	// red are the changed tests that failed on the base; set for redFirstRed.
	red []string
	// noTestRan is set for an unjudged run that ran none of the changed tests, and cause says why when it is known.
	noTestRan bool
	cause     string
	// noTestCase is set when the run's JUnit file holds no test case at all.
	noTestCase bool
	// ran are the changed tests the run ran; set for redFirstGreen.
	ran []string
}

// run runs the changed tests labels names once per tier of the call that language fits, in a checkout of the base.
// Each tier run writes a JUnit file of its own, outside the checkout, and the verdict reads it.
// It prints the verdict and returns the verb's exit code.
// It exits gateslot.RedFirstUnjudgedExit when no tier fits.
// It exits so too when no tier's run ran any of the changed tests.
// It exits so too when no test is red and no tier's run ran one of them.
// It exits 1 when the worktree holds no installed packages and no declared build step passes and makes them.
// It exits 1 too when a check start of tenter in the checkout fails.
// A run that judged none of its tests exits 1, as one that wrote no readable JUnit file or timed out.
// The build's and the tier runs' output and failure reports go to the verb's stderr as they come.
func (c checkoutRedFirstCall) run(ctx context.Context, out io.Writer, labels []string, language checkoutLanguage) int {
	var tiers []int
	for _, number := range c.tiers {
		if tier, err := c.cfg.Tier(number); err == nil && language.fits(tier) {
			tiers = append(tiers, number)
		}
	}
	if len(tiers) == 0 {
		return redFirstCannotJudge(out, fmt.Sprintf(language.noFitReason, c.request.gate))
	}
	stderr := c.request.run.stderr
	if stderr == nil {
		stderr = io.Discard
	}
	dirs := c.packageDirs(tiers)
	if refusal := c.ensurePackages(ctx, &lockedWriter{w: stderr}, dirs, language); refusal != "" {
		return output.Err(out, refusal)
	}

	dir, err := lymtemp.MkdirTemp("red-first-")
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: cannot make the checkout directory: %v; way forward: re-run the same command", redFirstVerb, err))
	}
	defer os.RemoveAll(dir)
	checkout := filepath.Join(dir, "base")
	if err := c.exportBase(checkout); err != nil {
		return output.Err(out, fmt.Sprintf("%s: cannot check out the base %s: %v; way forward: re-run the same command", redFirstVerb, c.base, err))
	}
	kept, err := c.keepHeadTestSide(checkout, language)
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: %v; way forward: re-run the same command", redFirstVerb, err))
	}
	links, err := c.linkPackages(checkout, dirs, language)
	defer removeLinks(links)
	if err != nil {
		return output.Err(out, fmt.Sprintf("%s: %v; way forward: re-run the same command", redFirstVerb, err))
	}
	if refusal := checkoutReachRefusal(c.request.run.confinement, checkout); refusal != "" {
		return output.Err(out, refusal)
	}

	printLine(&lockedWriter{w: stderr}, fmt.Sprintf("%s: running %s on the code of %s in a checkout of it; "+
		"%d changed test-side files keep their working-tree text, and %d worktree directories link their %s in",
		redFirstVerb, strings.Join(labels, ", "), c.base, kept, len(links), language.packagesDir))

	runCtx, caught, stop := catchTerminatingSignals(ctx)
	defer stop()
	var red, noTestRan, ranLabels []string
	ran := false
	unjudgedCode := 0
	for _, number := range tiers {
		tier, _ := c.cfg.Tier(number)
		targets := language.targets(tier, checkout)
		if len(targets) == 0 {
			noTestRan = append(noTestRan, fmt.Sprintf("the dir %s of %s holds none of them", tier.Dir, tierName(number)))
			continue
		}
		sink := &lockedWriter{w: stderr}
		junitPath := filepath.Join(dir, tierName(number)+".xml")
		run := c.request.run
		run.tiers = []int{number}
		run.targets = targets
		run.checkoutRoot = checkout
		run.noCarry = true
		run.junitFile = junitPath
		run.stderr = sink
		code := c.runTiers(runCtx, sink, run)
		if caught.Load() != 0 {
			output.Err(out, redFirstVerb+": the call was cancelled; way forward: re-run the same command")
			return exitAfterSignal(caught, 1)
		}
		verdict := judgeCheckoutRun(tier, code, junitPath, language)
		for _, label := range verdict.red {
			if !slices.Contains(red, label) {
				red = append(red, label)
			}
		}
		switch {
		case verdict.noTestRan:
			reason := fmt.Sprintf("the run of %s ran none of them", tierName(number))
			switch {
			case code == 0:
			case verdict.noTestCase:
				reason = fmt.Sprintf("the run of %s exited %d before any test ran", tierName(number), code)
			default:
				reason = fmt.Sprintf("the run of %s exited %d and ran none of them", tierName(number), code)
			}
			if verdict.cause != "" {
				reason += ": " + verdict.cause
			}
			noTestRan = append(noTestRan, reason)
		case verdict.outcome == redFirstUnjudged:
			if unjudgedCode == 0 {
				unjudgedCode = cmp.Or(code, 1)
			}
		default:
			ran = true
			ranLabels = append(ranLabels, verdict.ran...)
		}
	}
	if len(red) == 0 && unjudgedCode == 0 {
		if !ran {
			return redFirstCannotJudge(out, strings.Join(noTestRan, "; "))
		}
		unran := slices.DeleteFunc(slices.Clone(labels), func(label string) bool { return slices.Contains(ranLabels, label) })
		if len(unran) > 0 {
			return redFirstCannotJudge(out, "no tier's run ran "+strings.Join(unran, ", ")+language.unranNote)
		}
	}
	return redFirstVerdictExit(out, c.base, labels, red, unjudgedCode, nil)
}

// checkoutProbeLine fails in a shell that may not list its working directory or write in the directory above it.
// A tier run reads the checkout and writes under lym's temp root, in the checkout or beside it.
const checkoutProbeLine = "ls . >/dev/null && : >../probe"

// checkoutReachRefusal makes a check start of tenter under confinement in checkout that runs checkoutProbeLine.
// It returns the refusal of a start that fails, and "" when it passes or confinement is none.
// tenter starts a program in a directory its policy grants nothing of, so an empty line would pass there.
func checkoutReachRefusal(confinement tenting.Confinement, checkout string) string {
	if confinement.Tenter == "" {
		return ""
	}
	report, err := confinement.CheckLine(checkout, checkoutProbeLine)
	if err != nil {
		// With no config directory of a hub, tenter looks for one in the checkout itself, which no approval covers.
		wayForward := "run the command in a worktree of a hub, or turn " + shuttleengine.TentingKey + " of the shuttle config off"
		if confinement.ConfigDir != "" {
			wayForward = "grant that root in the hub's _tenter policy and approve it with " + confinement.ApproveLine()
		}
		if errors.Is(err, tenting.ErrCheckTimedOut) {
			wayForward = "wait until the machine is less busy"
		}
		return fmt.Sprintf("%s: %v, so the base's checkout under lym's temp root runs no test; way forward: %s, then re-run the same command",
			redFirstVerb, err, wayForward)
	}
	if report.NotEnforced != "" {
		logger.Warn("gate red-first: the base's checkout runs under "+tenting.Program+", which does not enforce: "+report.NotEnforced, "checkout", checkout, "layers", report.NotEnforced)
	}
	return ""
}

// judgeCheckoutRun judges one tier's run of tier from its exitCode and the JUnit file it wrote at junitPath.
// It reads the file whatever the exit code, since a tier's exit can read 0 for a run that collected no test.
// A file that cannot be read judged none of the tests, and one that holds no test case ran none of them.
// language judges any other.
func judgeCheckoutRun(tier gateslot.Tier, exitCode int, junitPath string, language checkoutLanguage) checkoutVerdict {
	results, err := readJUnitResults(junitPath)
	if err != nil {
		return checkoutVerdict{outcome: redFirstUnjudged}
	}
	if results.counts.discovered == 0 {
		return checkoutVerdict{outcome: redFirstUnjudged, noTestRan: true, noTestCase: true, cause: language.noCaseCause}
	}
	return language.judge(tier, exitCode, results)
}

// packageDirs returns the worktree-relative slash directories the checkout links installed packages from:
// the worktree root, then the dir of each of tiers that is not absolute.
func (c checkoutRedFirstCall) packageDirs(tiers []int) []string {
	dirs := []string{"."}
	for _, number := range tiers {
		tier, err := c.cfg.Tier(number)
		if err != nil || filepath.IsAbs(tier.Dir) {
			continue
		}
		if dir := path.Clean(filepath.ToSlash(tier.Dir)); !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// ensurePackages makes sure one of dirs in the worktree holds language's directory of installed packages.
// When none does, as in a fresh worktree whose tiers ran only on the farm, it runs the hub's build step once.
// The build runs in the worktree on this machine, with its output to stderr.
// It returns a refusal when the hub declares no build step, or when the build does not pass.
// It returns one too when the build makes no such directory.
func (c checkoutRedFirstCall) ensurePackages(ctx context.Context, stderr io.Writer, dirs []string, language checkoutLanguage) string {
	if c.holdsPackages(dirs, language) {
		return ""
	}
	buildKeyName := keyName(buildKey)
	if c.cfg.Build.Command == "" {
		return fmt.Sprintf("%s: the worktree holds no %s %s to link into the base's checkout, and the hub declares no %s to make one; way forward: %s, then re-run the same command",
			redFirstVerb, language.packagesAbout, language.packagesDir, buildKeyName, language.buildWayForward)
	}
	printLine(stderr, fmt.Sprintf("%s: the worktree holds no %s %s, so %s runs in the worktree first", redFirstVerb, language.packagesAbout, language.packagesDir, buildKeyName))
	if refusal := c.buildInWorktree(ctx, stderr, language); refusal != "" {
		return refusal
	}
	if !c.holdsPackages(dirs, language) {
		return fmt.Sprintf("%s: %s passed in the worktree but made no %s %s there to link into the base's checkout; way forward: %s, then re-run the same command",
			redFirstVerb, buildKeyName, language.packagesAbout, language.packagesDir, language.buildWayForward)
	}
	return ""
}

// holdsPackages reports whether one of dirs in the worktree holds language's directory of installed packages.
func (c checkoutRedFirstCall) holdsPackages(dirs []string, language checkoutLanguage) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool {
		info, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(dir), language.packagesDir))
		return err == nil && info.IsDir()
	})
}

// buildInWorktree runs the hub's build step in its dir under the worktree root.
// It returns a refusal when the build does not pass, and "" when it does.
// The build holds one gate slot, or runs inside the slot an enclosing gate run holds.
// It runs as a tied child of the platform shell, with the gate's child environment and the build's own env.
// Its output goes to stderr, and the build is bounded by its own timeout_min counted from the slot hold.
// It records no run, since it serves the one red-first call alone.
func (c checkoutRedFirstCall) buildInWorktree(ctx context.Context, stderr io.Writer, language checkoutLanguage) string {
	step := c.cfg.Build
	dir := resolveRunDir(c.root, step.Dir)
	buildKeyName := keyName(buildKey)
	noPackages := fmt.Sprintf("so the base's checkout has no %s %s to link", language.packagesAbout, language.packagesDir)

	lease, tier0Parallel, err := c.holdBuildSlot(ctx)
	if err != nil {
		return fmt.Sprintf("%s: cannot hold a gate slot for %s: %v, %s; way forward: re-run the same command", redFirstVerb, buildKeyName, err, noPackages)
	}
	if lease != nil {
		defer releaseSlot(lease, dir)
	}

	timeout := time.Duration(step.TimeoutMin) * c.request.run.timeoutUnit
	buildCtx, cancel := withTimeoutMin(ctx, timeout, elapsedSinceNow(), time.After)
	defer cancel()
	buildEnv := gateslot.HolderEnv(slices.Concat(gateEnv(os.Environ(), c.hubEnv), renderBuildEnv(step)), lease, tier0Parallel)
	cmd := gaterun.NewShellChild(buildCtx, step.Command, c.request.run.confinement, confinedEnv(buildEnv, c.hubEnv.Entries(), renderBuildEnv(step)))
	cmd.Dir = dir
	cmd.Env = buildEnv
	cmd.Stdout = stderr
	cmd.Stderr = stderr
	logger.Info("gate red-first: spawning the build in the worktree", "dir", dir, "command", step.Command)
	_, _, runErr := gaterun.RunTiedChild(cmd, c.request.run.pipeWaitDelay, c.request.run.niceness, 0, nil)
	exit := exitCodeOf(runErr)
	logger.Info("gate red-first: the build in the worktree ended", "exit", exit, "error", runErr)

	timedOut := gatecore.TimedOut(gatecore.TimeoutFacts{
		CallCancelled: ctx.Err() != nil, CauseIsTimeout: errors.Is(context.Cause(buildCtx), errTimeoutMinPassed), Exit: exit,
	})
	switch {
	case ctx.Err() != nil:
		return redFirstVerb + ": the call was cancelled; way forward: re-run the same command"
	case errors.Is(runErr, proc.ErrMemoryCap):
		return fmt.Sprintf("%s: the build in %s did not start in a scope of its own: %v, %s; "+
			"way forward: run from a session that reaches the systemd user manager, which must hand the memory controller to its scopes, then re-run the same command",
			redFirstVerb, dir, runErr, noPackages)
	case cmd.Process == nil:
		return fmt.Sprintf("%s: could not start the shell for the build in %s: %v, %s; way forward: make the dir of %s an existing directory and put the platform shell on PATH, then re-run the same command",
			redFirstVerb, dir, runErr, noPackages, buildKeyName)
	case timedOut:
		return fmt.Sprintf("%s: %s ran past its timeout of %s in the worktree, %s; way forward: find the hang in the build's output above; "+
			"when the build is slow but healthy, raise its timeout with \"lym config gate\" from the prime, then re-run the same command",
			redFirstVerb, buildKeyName, timeout, noPackages)
	case exit != 0:
		return fmt.Sprintf("%s: %s exited %d in the worktree, %s; way forward: read the build's output above, fix what it names, then re-run the same command",
			redFirstVerb, buildKeyName, exit, noPackages)
	}
	return ""
}

// holdBuildSlot takes one gate slot for the build in the worktree, waiting until one frees or ctx is cancelled.
// It keeps a wait record in the worktree's wait directory until the acquire returns.
// The lease is nil, with no wait, inside the slot an enclosing gate run holds.
// It also returns the `-p` value of the pool's limits for the build's Go flags.
func (c checkoutRedFirstCall) holdBuildSlot(ctx context.Context) (*gateslot.Lease, int, error) {
	pool := hubgeom.GateSlots(c.location)
	pool.KeepLimits(c.cfg.Limits())
	limits, err := pool.Limits()
	if err != nil {
		logger.Warn("gate red-first: the gate limits did not read, so the build keeps those of the call's start", "cause", err)
		limits = c.cfg.Limits()
	}
	if inherited := os.Getenv(gateslot.InheritEnv); inherited != "" && pool.Inherited(inherited) {
		return nil, limits.Tier0Parallel, nil
	}
	site := redFirstVerb + " build"
	waitPath, err := gateslot.WriteWait(gateslot.WaitDir(c.location.AnchorPath()), gateslot.Wait{Site: site, PID: os.Getpid(), Started: time.Now()})
	if err != nil {
		logger.Warn("gate red-first: could not write the gate wait record", "cause", err)
	} else {
		defer os.Remove(waitPath)
	}
	lease, err := pool.Acquire(ctx, gateslot.Holder{
		Worktree: c.root, Site: site,
		Priority: gateslot.SlotPriority(c.request.gate, holdsParentLock(c.location, originSlug(c.location))),
	})
	return lease, limits.Tier0Parallel, err
}

// keepHeadTestSide puts the working-tree text of each changed test-side file into checkout.
// It removes from checkout such a file the working tree no longer holds.
// Every other file keeps the base's text there.
// It returns how many files it wrote or removed.
func (c checkoutRedFirstCall) keepHeadTestSide(checkout string, language checkoutLanguage) (int, error) {
	row := c.cfg.Language()
	kept := 0
	for _, rel := range c.changed {
		if !language.testSide(row, rel) {
			continue
		}
		if err := keepWorkingTreeText(c.root, checkout, rel); err != nil {
			return 0, err
		}
		kept++
	}
	return kept, nil
}

// linkPackages links into checkout language's directory of installed packages from each of dirs in the worktree.
// A directory that holds none, or whose checkout already holds the name, gets no link.
// The checkout holds only what git tracks, so its tests reach their packages through the link.
// It returns the links it made, the ones made before an error included.
func (c checkoutRedFirstCall) linkPackages(checkout string, dirs []string, language checkoutLanguage) ([]string, error) {
	var links []string
	for _, dir := range dirs {
		target := filepath.Join(c.root, filepath.FromSlash(dir), language.packagesDir)
		if info, err := os.Stat(target); err != nil || !info.IsDir() {
			continue
		}
		link := filepath.Join(checkout, filepath.FromSlash(dir), language.packagesDir)
		if _, err := os.Lstat(link); err == nil {
			continue
		}
		if err := fslink.CreateDirLink(link, target); err != nil {
			return links, fmt.Errorf("link the %s %s into the base's checkout: %w", language.packagesAbout, target, err)
		}
		links = append(links, link)
	}
	return links, nil
}

// removeLinks removes each of links, so the removal of the checkout never reaches through one into the worktree.
// A link that cannot be removed is logged.
func removeLinks(links []string) {
	for _, link := range links {
		if err := fslink.Remove(link); err != nil {
			logger.Warn("gate red-first: could not remove a link of installed packages", "link", link, "cause", err)
		}
	}
}

// exitCodeOf returns the exit code of a finished child.
// It is the child's own code, 1 for a child that did not exit normally, and 0 when runErr is nil.
func exitCodeOf(runErr error) int {
	if runErr == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if !errors.As(runErr, &exitErr) {
		return 1
	}
	if code := exitErr.ExitCode(); code >= 0 {
		return code
	}
	return 1
}
