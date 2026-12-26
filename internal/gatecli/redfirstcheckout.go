// redfirstcheckout.go runs a diff's changed tests in a checkout of the diff's base,
// for each red-first kind whose tier runs write JUnit files.
// There the changed test-side files keep their working-tree text, and the worktree's installed packages are linked in.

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

	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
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
	// hubEnv holds the hub's environment variables, which the build in the worktree gets.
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
	runTiers func(ctx context.Context, out io.Writer, request testRequest) int
}

// checkoutCallOf returns the checkout run of diff's changed tests, which runs them on the real tiers.
func checkoutCallOf(diff redFirstDiff) checkoutRedFirstCall {
	return checkoutRedFirstCall{
		request: diff.request, cfg: diff.cfg, tiers: diff.tiers, root: diff.root, base: diff.base, changed: diff.changed, baseTree: diff.baseTree,
		location: diff.location, hubEnv: diff.hubEnv,
		exportBase: func(dest string) error { return diff.fabric.ExportCodeTreeAt(diff.base, dest) },
		runTiers:   runTest,
	}
}

// checkoutLanguage holds the parts of a checkout run that differ between red-first kinds.
type checkoutLanguage struct {
	// testSide reports whether a changed file, by worktree-relative slash path, keeps its working-tree text in the checkout.
	testSide func(row langtable.Row, rel string) bool
	// packagesDir is the name of the directory of installed packages the checkout links from the worktree.
	packagesDir string
	// packagesAbout names that directory in a message, such as "virtual environment".
	packagesAbout string
	// buildWayForward says how to give the hub a build step that makes packagesDir;
	// key names the config key or keys that declare the step.
	buildWayForward func(key string) string
	// fits reports whether a tier can run the changed tests by target and write the JUnit file the verdict reads.
	fits func(tier gateslot.Tier) bool
	// noFitReason says why no tier of the key fits; its one %q takes the gate key.
	noFitReason string
	// targets returns the targets a run of tier takes in checkout; none skips the tier.
	targets func(tier gateslot.Tier, checkout string) []string
	// noCaseCause says why a run whose JUnit file holds no test case ran none of the changed tests; empty for no cause.
	noCaseCause string
	// judge judges one run of tier from its exit code and the test cases of its JUnit file, at least one.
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

// run runs the changed tests that labels name once for each of the call's tiers that language fits,
// in a checkout of the base.
// The output of the build and of the tier runs goes to the verb's stderr as it comes,
// or is discarded when there is none.
func (c checkoutRedFirstCall) run(ctx context.Context, labels []string, language checkoutLanguage) redFirstReport {
	var tiers []int
	for _, number := range c.tiers {
		if tier, err := c.cfg.Tier(number); err == nil && language.fits(tier) {
			tiers = append(tiers, number)
		}
	}
	if len(tiers) == 0 {
		return redFirstCannotJudge(fmt.Sprintf(language.noFitReason, c.request.gate))
	}
	stderr := c.request.run.stderr
	if stderr == nil {
		stderr = io.Discard
	}
	dirs := c.packageDirs(tiers)
	if refusal := c.ensurePackages(ctx, &lockedWriter{w: stderr}, tiers, dirs, language); refusal != "" {
		return redFirstRefusal("%s", refusal)
	}

	dir, err := lymtemp.MkdirTemp("red-first-")
	if err != nil {
		return redFirstRefusal("cannot make the checkout directory: %v; way forward: re-run the same command", err)
	}
	defer os.RemoveAll(dir)
	checkout := filepath.Join(dir, "base")
	if err := c.exportBase(checkout); err != nil {
		return redFirstRefusal("cannot check out the base %s: %v; way forward: re-run the same command", c.base, err)
	}
	kept, err := c.keepHeadTestSide(checkout, language)
	if err != nil {
		return redFirstRefusal("%v; way forward: re-run the same command", err)
	}
	links, err := c.linkPackages(checkout, dirs, language)
	defer removeLinks(links)
	if err != nil {
		return redFirstRefusal("%v; way forward: re-run the same command", err)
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
			return redFirstCancelled(exitAfterSignal(caught, 1))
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
			return redFirstCannotJudge(strings.Join(noTestRan, "; "))
		}
		unran := slices.DeleteFunc(slices.Clone(labels), func(label string) bool { return slices.Contains(ranLabels, label) })
		if len(unran) > 0 {
			return redFirstCannotJudge("no tier's run ran " + strings.Join(unran, ", ") + language.unranNote)
		}
	}
	return redFirstJudged(c.base, labels, red, unjudgedCode, nil)
}

// judgeCheckoutRun judges one run of tier from its exitCode and the JUnit file at junitPath.
// The file is read whatever the exit code, since a tier can exit 0 when it collected no test.
// Unless the file can be read and holds at least one test case, the verdict judges none of the tests.
// Otherwise the language's judge gives the verdict.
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

// packageDirs returns the worktree-relative slash directories that may hold installed packages for tiers.
// The worktree root comes first, then each tier's directory that is not absolute.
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

// ensurePackages makes sure the worktree holds language's directory of installed packages for tiers, in dirs.
// When none of dirs holds one, it runs each distinct build of tiers there and requires one to hold it afterwards.
// Otherwise it runs the own build of each of tiers that has a test to run and lacks packages.
// Such a tier's dir and the worktree root both hold none.
// The builds run once each, up to the first that does not pass.
// It returns "" when nothing is refused, and otherwise a refusal to print.
// In a hub of several languages a refusal that no build is declared names a tier's own build,
// so that the hub's build stays the other languages'.
// So does the way forward when a run of the hub's build made no packages for a language other than the hub's own.
func (c checkoutRedFirstCall) ensurePackages(ctx context.Context, stderr io.Writer, tiers []int, dirs []string, language checkoutLanguage) string {
	held := c.holdsPackages(dirs, language)
	var builds []gateslot.BuildStep
	if held {
		builds = c.ownBuildsLackingPackages(tiers, language)
	} else if builds = c.cfg.BuildsOf(tiers); len(builds) == 0 {
		missing := keyName(buildKey)
		if len(c.cfg.HubLanguages()) > 1 {
			missing = tierKeyName(tierName(tiers[0]), buildKey)
		}
		return fmt.Sprintf("the worktree holds no %s %s to link into the base's checkout, and the hub declares no %s to make one; way forward: %s, then re-run the same command",
			language.packagesAbout, language.packagesDir, missing, language.buildWayForward(missing))
	}
	var names []string
	for _, build := range builds {
		lacking := "the worktree"
		if held {
			lacking = "the dir of " + build.Tier
		}
		printLine(stderr, fmt.Sprintf("%s: %s holds no %s %s, so %s runs in the worktree first", redFirstVerb, lacking, language.packagesAbout, language.packagesDir, build.KeyName()))
		if refusal := c.buildInWorktree(ctx, stderr, build, language); refusal != "" {
			return refusal
		}
		names = append(names, build.KeyName())
	}
	if !held && !c.holdsPackages(dirs, language) {
		ran := strings.Join(names, " and ")
		change := ran
		if c.cfg.IsView() && slices.ContainsFunc(builds, func(build gateslot.BuildStep) bool { return build.Tier == "" }) {
			change = tierKeyName(tierName(tiers[0]), buildKey)
		}
		return fmt.Sprintf("%s passed in the worktree but made no %s %s there to link into the base's checkout; way forward: %s, then re-run the same command",
			ran, language.packagesAbout, language.packagesDir, language.buildWayForward(change))
	}
	return ""
}

// ownBuildsLackingPackages returns the distinct own builds of the tiers, among those numbered, that lack packages.
// Such a tier has no directory of installed packages of language in its dir or at the worktree root.
// A tier that declares no build of its own, has no target of language or has an absolute dir adds none.
func (c checkoutRedFirstCall) ownBuildsLackingPackages(tiers []int, language checkoutLanguage) []gateslot.BuildStep {
	var builds []gateslot.BuildStep
	for _, number := range tiers {
		tier, _ := c.cfg.Tier(number)
		// Whether a tier has a target does not depend on where the checkout is.
		if filepath.IsAbs(tier.Dir) || len(language.targets(tier, "")) == 0 || c.holdsPackages([]string{".", tier.Dir}, language) {
			continue
		}
		builds = append(builds, tier.Build)
	}
	return gateslot.DistinctBuilds(builds)
}

// holdsPackages reports whether one of dirs in the worktree holds language's directory of installed packages.
func (c checkoutRedFirstCall) holdsPackages(dirs []string, language checkoutLanguage) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool {
		info, err := os.Stat(filepath.Join(c.root, filepath.FromSlash(dir), language.packagesDir))
		return err == nil && info.IsDir()
	})
}

// buildInWorktree runs the build step build in the worktree, with its output to stderr.
// It returns a refusal when the build does not pass, and "" when it does.
func (c checkoutRedFirstCall) buildInWorktree(ctx context.Context, stderr io.Writer, build gateslot.BuildStep, language checkoutLanguage) string {
	buildKeyName := build.KeyName()
	noPackages := fmt.Sprintf("so the base's checkout has no %s %s to link", language.packagesAbout, language.packagesDir)
	end := worktreeBuild{
		location: c.location, root: c.root, cfg: c.cfg, step: build, hubEnv: c.hubEnv,
		site: redFirstVerb + " build", gate: c.request.gate,
		timeoutUnit: c.request.run.timeoutUnit, pipeWaitDelay: c.request.run.pipeWaitDelay, niceness: c.request.run.niceness,
	}.run(ctx, stderr)
	switch {
	case end.slotErr != nil:
		return fmt.Sprintf("cannot hold a gate slot for %s: %v, %s; way forward: re-run the same command", buildKeyName, end.slotErr, noPackages)
	case ctx.Err() != nil:
		return redFirstCancelled(1).reason
	case errors.Is(end.runErr, proc.ErrMemoryCap):
		return fmt.Sprintf("the build in %s did not start in a scope of its own: %v, %s; "+
			"way forward: run from a session that reaches the systemd user manager, which must hand the memory controller to its scopes, then re-run the same command",
			end.dir, end.runErr, noPackages)
	case !end.started:
		return fmt.Sprintf("could not start the shell for the build in %s: %v, %s; way forward: make the dir of %s an existing directory and put the platform shell on PATH, then re-run the same command",
			end.dir, end.runErr, noPackages, buildKeyName)
	case end.timedOut:
		return fmt.Sprintf("%s ran past its timeout of %s in the worktree, %s; way forward: find the hang in the build's output above; "+
			"when the build is slow but healthy, raise its timeout with \"lym config gate\" from the prime, then re-run the same command",
			buildKeyName, end.timeout, noPackages)
	case end.exit != 0:
		return fmt.Sprintf("%s exited %d in the worktree, %s; way forward: read the build's output above, fix what it names, then re-run the same command",
			buildKeyName, end.exit, noPackages)
	}
	return ""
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
// It returns every link it made.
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

// removeLinks removes each of links, so that a later removal of the checkout never reaches through one into the worktree.
// A failure to remove a link is only logged.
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
