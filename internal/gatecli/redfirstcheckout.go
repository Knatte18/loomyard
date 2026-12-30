// redfirstcheckout.go makes the checkout of a diff's base that a red-first run tests in.
// It also runs a diff's changed tests there, for each red-first kind whose tier runs write JUnit files:
// the changed test-side files keep their working-tree text, and the worktree's installed packages are linked in.
// A test counts as red only when it passes in such a checkout that holds every change.

package gatecli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// maxIgnoredNamed is how many ignored paths a message lists before it only counts the rest.
const maxIgnoredNamed = 20

// checkoutRedFirstCall is one run of a diff's changed tests in a checkout of its base.
type checkoutRedFirstCall struct {
	redFirstDiff
	// exportBase writes every file of the base commit under its directory.
	exportBase func(dest string) error
	// runTiers runs changed tests through the tiers of a request and returns the exit code.
	runTiers func(ctx context.Context, out io.Writer, request testRequest) int
	// everyChange gives every changed file its working-tree text in the checkout, not the test-side ones alone.
	everyChange bool
	// exitRed are the changed tests whose failure on the base showed in a tier run's exit code alone.
	// It is read only with everyChange set.
	exitRed []string
}

// checkoutCallOf returns the checkout run of diff's changed tests, which runs them on the real tiers.
func checkoutCallOf(diff redFirstDiff) checkoutRedFirstCall {
	return checkoutRedFirstCall{
		redFirstDiff: diff,
		exportBase:   func(dest string) error { return diff.fabric.ExportCodeTreeAt(diff.base, dest) },
		runTiers:     runTest,
	}
}

// baseCheckout is a checkout of a base commit in which some changed files have their working-tree text.
type baseCheckout struct {
	// dir is the temporary directory that holds the checkout; whoever holds the value removes it.
	dir string
	// checkout is the directory of the base's files, under dir.
	checkout string
	// kept is how many changed files were given their working-tree text, a removed file among them.
	kept int
}

// checkOutBase makes a checkout of the base in a temporary directory of its own.
// Each changed file that keepsText admits, by worktree-relative slash path, has its working-tree text there.
// In a call with everyChange set every changed file has.
// Such a file is gone from the checkout when the working tree no longer holds it.
// A changed path that is a directory in the working tree, or a link to one, is not copied itself.
// Every other file has the base's text.
// refusal is why no checkout was made, or "" when one was; a refused call leaves no directory.
func (c checkoutRedFirstCall) checkOutBase(keepsText func(rel string) bool) (base baseCheckout, refusal string) {
	dir, err := c.tent.MkdirTemp("red-first-")
	if err != nil {
		return baseCheckout{}, fmt.Sprintf("cannot make the checkout directory: %v; way forward: re-run the same command", err)
	}
	defer func() {
		if refusal != "" {
			os.RemoveAll(dir)
		}
	}()
	base = baseCheckout{dir: dir, checkout: filepath.Join(dir, "base")}
	if err := c.exportBase(base.checkout); err != nil {
		return baseCheckout{}, fmt.Sprintf("cannot check out the base %s: %v; way forward: re-run the same command", c.base, err)
	}
	kept := slices.DeleteFunc(slices.Clone(c.changed), func(rel string) bool { return !c.everyChange && !keepsText(rel) })
	// Every old file goes before the first copy, so none stands where a copy needs a directory.
	for _, rel := range kept {
		if err := removeCheckoutFile(base.checkout, rel); err != nil {
			return baseCheckout{}, fmt.Sprintf("%v; way forward: re-run the same command", err)
		}
	}
	for _, rel := range kept {
		if err := keepWorkingTreeText(c.root, base.checkout, rel); err != nil {
			return baseCheckout{}, fmt.Sprintf("%v; way forward: re-run the same command", err)
		}
	}
	base.kept = len(kept)
	return base, ""
}

// confirmRed returns the report of the call whose run on the base ended with onBase.
// rerun runs the changed tests that red names through the call it is given, and returns that run's report.
// That call tests in a checkout of the base that holds every change of the working tree.
// A red test that does not pass there shows nothing about the bug, and is not red in the returned report.
// Such a test passes only when each tier that found it failing also ran it there.
// There a tier run's exit code alone counts against onBase's exitRed only.
// The call also takes the tests of onBase's skippedBesideExit.
// A report with no red test is returned as it is.
func (c checkoutRedFirstCall) confirmRed(onBase redFirstReport, rerun func(changed checkoutRedFirstCall, red []string) redFirstReport) redFirstReport {
	if onBase.exit != 0 {
		return onBase
	}
	changed := c
	changed.everyChange = true
	changed.exitRed = onBase.exitRed
	changed.base = c.base + " with every change of the working tree"
	report := rerun(changed, slices.Concat(onBase.red, labelsWithout(onBase.skippedBesideExit, onBase.red)))
	// An exit code above 128 is a terminating signal's, which ends the whole call.
	if report.exit > 128 {
		return report
	}
	var proven, unproven []string
	for _, label := range onBase.red {
		unranWhereRed := slices.ContainsFunc(onBase.redIn[label], func(number int) bool { return !slices.Contains(report.ranIn[label], number) })
		if slices.Contains(report.passed, label) && !unranWhereRed {
			proven = append(proven, label)
		} else {
			unproven = append(unproven, label)
		}
	}
	switch {
	case len(unproven) == 0:
		return onBase
	case len(proven) == 0 && report.exit == 1:
		return report
	case len(proven) == 0:
		return redFirstCannotJudge(c.unprovenReason(unproven))
	}
	onBase.red = proven
	onBase.reason = c.unprovenReason(unproven)
	return onBase
}

// unprovenReason says why the failure on the base of the tests labels name shows nothing about the bug.
// It names the files git ignores in the worktree, when it holds any.
func (c checkoutRedFirstCall) unprovenReason(labels []string) string {
	reason := fmt.Sprintf("%s failed on the base %s but did not pass in a checkout of it with every change of the working tree either, "+
		"so the failure does not show the bug", strings.Join(labels, ", "), c.base)
	ignored, err := gitrepo.New(c.root).Files(gitrepo.FileQuery{Untracked: true, Ignored: true, CollapseDirs: true})
	if err != nil {
		logger.Warn("gate red-first: could not list the ignored files of the worktree", "worktree", c.root, "cause", err)
		return reason
	}
	if len(ignored) == 0 {
		return reason
	}
	// Build output fills whole directories, so a single file is the likelier cause and comes first.
	isDir := func(rel string) bool { return strings.HasSuffix(rel, "/") }
	slices.SortStableFunc(ignored, func(a, b string) int {
		switch {
		case isDir(a) == isDir(b):
			return 0
		case isDir(a):
			return 1
		}
		return -1
	})
	more := ""
	if rest := len(ignored) - maxIgnoredNamed; rest > 0 {
		ignored = ignored[:maxIgnoredNamed]
		more = fmt.Sprintf(" and %d more", rest)
	}
	return reason + "; a checkout lacks the files git ignores, and the worktree holds " + strings.Join(ignored, ", ") + more
}

// checkoutLanguage holds the parts of a checkout run that differ between red-first kinds.
type checkoutLanguage struct {
	// testSide reports whether a changed file, by worktree-relative slash path, keeps its working-tree text in the checkout.
	testSide func(row langtable.Row, rel string) bool
	// packagesDir is the name of the directory of installed packages the checkout links from the worktree.
	packagesDir string
	// manifest is the base name of the file beside which every project of the worktree keeps a packagesDir of its own.
	// Such a directory may link to the worktree's own projects, and the checkout's links lead to its own copies of them.
	// It is empty for a language whose packagesDir is linked as it is, from the worktree root and the tiers' dirs alone.
	manifest string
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
	// byExit are the changed tests that an exit code other than 0 may by itself make red.
	judge func(tier gateslot.Tier, exitCode int, results junitResults, byExit []string) checkoutVerdict
	// unranNote follows the labels of the changed tests that no tier's run ran.
	unranNote string
}

// checkoutVerdict is the judgement of one tier's run of the changed tests in the base's checkout.
// A changed test is named by its label.
type checkoutVerdict struct {
	outcome redFirstOutcome
	// red are the changed tests that failed on the base; set for redFirstRed.
	red []string
	// redByExit is set when the run's exit code alone made the tests of red fail.
	redByExit bool
	// skippedBesideExit are the changed tests such a run held without running them.
	skippedBesideExit []string
	// noTestRan is set for an unjudged run that ran none of the changed tests, and cause says why when it is known.
	noTestRan bool
	cause     string
	// noTestCase is set when the run's JUnit file holds no test case at all.
	noTestCase bool
	// ran are the changed tests the run ran; set for redFirstGreen and redFirstRed.
	ran []string
}

// run judges the changed tests that labels name in a checkout of the base.
// languageOf returns the parts of a checkout run that runs the tests its labels name alone.
// The output of the build and of the tier runs goes to the verb's stderr as it comes,
// or is discarded when there is none.
func (c checkoutRedFirstCall) run(ctx context.Context, labels []string, languageOf func(labels []string) checkoutLanguage) redFirstReport {
	onBase := c.runInCheckout(ctx, labels, languageOf(labels))
	return c.confirmRed(onBase, func(changed checkoutRedFirstCall, red []string) redFirstReport {
		return changed.runInCheckout(ctx, red, languageOf(red))
	})
}

// runInCheckout runs the changed tests that labels name once for each of the call's tiers that language fits,
// in one checkout of the base.
func (c checkoutRedFirstCall) runInCheckout(ctx context.Context, labels []string, language checkoutLanguage) redFirstReport {
	var tiers []int
	for _, number := range c.tiers {
		if tier, err := c.cfg.Tier(number); err == nil && language.fits(tier) {
			tiers = append(tiers, number)
		}
	}
	if len(tiers) == 0 {
		return redFirstCannotJudge(fmt.Sprintf(language.noFitReason, c.request.gate))
	}
	stderr := c.stderr()
	dirs := c.packageDirs(tiers)
	if refusal := c.ensurePackages(ctx, &lockedWriter{w: stderr}, tiers, dirs, language); refusal != "" {
		return redFirstRefusal("%s", refusal)
	}

	row := c.cfg.Language()
	base, refusal := c.checkOutBase(func(rel string) bool { return language.testSide(row, rel) })
	if refusal != "" {
		return redFirstRefusal("%s", refusal)
	}
	defer os.RemoveAll(base.dir)
	checkout := base.checkout
	links, linkedDirs, err := c.linkPackages(checkout, dirs, language)
	defer removeLinks(links)
	if err != nil {
		return redFirstRefusal("%v; way forward: re-run the same command", err)
	}

	printLine(&lockedWriter{w: stderr}, fmt.Sprintf("%s: running %s on the code of %s in a checkout of it; "+
		"%d changed files keep their working-tree text, and %d worktree directories link their %s in",
		redFirstVerb, strings.Join(labels, ", "), c.base, base.kept, linkedDirs, language.packagesDir))

	runCtx, caught, stop := catchTerminatingSignals(ctx)
	defer stop()
	byExit := labels
	if c.everyChange {
		byExit = c.exitRed
	}
	var red, exitRed, skippedBesideExit, noTestRan, ranLabels []string
	redIn, ranIn := map[string][]int{}, map[string][]int{}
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
		junitPath := filepath.Join(base.dir, tierName(number)+".xml")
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
		verdict := judgeCheckoutRun(tier, code, junitPath, language, byExit)
		if verdict.redByExit {
			exitRed = append(exitRed, verdict.red...)
			skippedBesideExit = append(skippedBesideExit, labelsWithout(verdict.skippedBesideExit, skippedBesideExit)...)
		}
		for _, label := range verdict.red {
			redIn[label] = append(redIn[label], number)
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
			for _, label := range verdict.ran {
				ranIn[label] = append(ranIn[label], number)
			}
		}
	}
	if len(red) == 0 && unjudgedCode == 0 {
		if !ran {
			return redFirstCannotJudge(strings.Join(noTestRan, "; "))
		}
		if unran := labelsWithout(labels, ranLabels); len(unran) > 0 {
			report := redFirstCannotJudge("no tier's run ran " + strings.Join(unran, ", ") + language.unranNote)
			report.passed, report.ranIn = ranLabels, ranIn
			return report
		}
	}
	report := redFirstJudged(c.base, labels, red, unjudgedCode, nil)
	report.passed = labelsWithout(ranLabels, red)
	report.redIn, report.ranIn = redIn, ranIn
	report.exitRed, report.skippedBesideExit = exitRed, skippedBesideExit
	return report
}

// labelsWithout returns those of labels that dropped does not hold.
func labelsWithout(labels, dropped []string) []string {
	return slices.DeleteFunc(slices.Clone(labels), func(label string) bool { return slices.Contains(dropped, label) })
}

// judgeCheckoutRun judges one run of tier from its exitCode and the JUnit file at junitPath.
// The file is read whatever the exit code, since a tier can exit 0 when it collected no test.
// Unless the file can be read and holds at least one test case, the verdict judges none of the tests.
// Otherwise the language's judge gives the verdict.
func judgeCheckoutRun(tier gateslot.Tier, exitCode int, junitPath string, language checkoutLanguage, byExit []string) checkoutVerdict {
	results, err := readJUnitResults(junitPath)
	if err != nil {
		return checkoutVerdict{outcome: redFirstUnjudged}
	}
	if results.counts.discovered == 0 {
		return checkoutVerdict{outcome: redFirstUnjudged, noTestRan: true, noTestCase: true, cause: language.noCaseCause}
	}
	return language.judge(tier, exitCode, results, byExit)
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
// A refusal that no build is declared names the language's build.
func (c checkoutRedFirstCall) ensurePackages(ctx context.Context, stderr io.Writer, tiers []int, dirs []string, language checkoutLanguage) string {
	held := c.holdsPackages(dirs, language)
	var builds []gateslot.BuildStep
	if held {
		builds = c.ownBuildsLackingPackages(tiers, language)
	} else if builds = c.cfg.BuildsOf(tiers); len(builds) == 0 {
		missing := gateslot.LanguageBuildKeyName(c.cfg.Language().Name)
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
		return fmt.Sprintf("%s passed in the worktree but made no %s %s there to link into the base's checkout; way forward: %s, then re-run the same command",
			ran, language.packagesAbout, language.packagesDir, language.buildWayForward(ran))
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
		location: c.location, root: c.root, cfg: c.cfg, step: build, hubEnv: c.hubEnv, tent: c.tent,
		site: redFirstVerb + " build", gate: c.request.gate,
		timeoutUnit: c.request.run.timeoutUnit, pipeWaitDelay: c.request.run.pipeWaitDelay, niceness: c.request.run.niceness,
	}.run(ctx, stderr)
	switch {
	case end.slotErr != nil:
		return fmt.Sprintf("cannot hold a gate slot for %s: %v, %s; way forward: re-run the same command", buildKeyName, end.slotErr, noPackages)
	case ctx.Err() != nil:
		return redFirstCancelled(1).reason
	case tentrun.IsRefusal(end.runErr):
		printLine(stderr, gateslot.Unjudged{Cause: gateslot.CauseTentRefused, Named: buildKeyName + " (not run)"}.Line())
		return fmt.Sprintf("%s did not run in the worktree, %s: %v", buildKeyName, noPackages, end.runErr)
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

// linkPackages links into checkout language's directory of installed packages from each of dirs in the worktree.
// For a language with a manifest it does so from the directory of every tracked manifest too.
// There a link that leads to a project of the worktree leads to the same project of checkout instead.
// A directory that holds none, or whose checkout already holds the name, gets no link.
// It returns every link it made, also beside an error, and how many directories have their packages linked in.
func (c checkoutRedFirstCall) linkPackages(checkout string, dirs []string, language checkoutLanguage) (links []string, linkedDirs int, err error) {
	if language.manifest == "" {
		links, err = c.linkPackagesWhole(checkout, dirs, language)
		return links, len(links), err
	}
	tracked, err := gitrepo.New(c.root).Files(gitrepo.FileQuery{Tracked: true})
	if err != nil {
		return nil, 0, fmt.Errorf("list the %s files of the worktree: %w", language.manifest, err)
	}
	dirs = slices.Clone(dirs)
	for _, rel := range tracked {
		if dir := path.Dir(rel); path.Base(rel) == language.manifest && !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	worktree, err := filepath.EvalSymlinks(c.root)
	if err != nil {
		return nil, 0, fmt.Errorf("resolve the worktree %s: %w", c.root, err)
	}
	mirror := packageMirror{worktree: worktree, checkout: checkout, packagesDir: language.packagesDir}
	for _, dir := range dirs {
		source := filepath.Join(c.root, filepath.FromSlash(dir), language.packagesDir)
		if info, err := os.Stat(source); err != nil || !info.IsDir() {
			continue
		}
		target := filepath.Join(checkout, filepath.FromSlash(dir), language.packagesDir)
		if _, err := os.Lstat(target); err == nil {
			continue
		}
		if err := mirror.addDir(source, target); err != nil {
			return mirror.links, linkedDirs, fmt.Errorf("link the %s %s into the base's checkout: %w", language.packagesAbout, source, err)
		}
		linkedDirs++
	}
	return mirror.links, linkedDirs, nil
}

// packageMirror makes directories of installed packages in a checkout that hold a link per package of the worktree's.
type packageMirror struct {
	// worktree is the worktree root with every link in it resolved.
	worktree    string
	checkout    string
	packagesDir string
	// links are the links made so far.
	links []string
}

// binDirName is the directory of a node_modules that holds a link to each program of its packages.
const binDirName = ".bin"

// addDir makes the directory target with the entries of the worktree's directory source.
// A package is a link to the worktree's, and a file is a copy.
// A scope directory, such as `@types`, and the directory of programs are made the same way as source is.
func (m *packageMirror) addDir(source, target string) error {
	entries, err := os.ReadDir(source)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	for _, entry := range entries {
		from, to := filepath.Join(source, entry.Name()), filepath.Join(target, entry.Name())
		isLink, err := fslink.IsLink(from)
		switch {
		case err != nil:
		case isLink:
			err = m.addLink(from, to)
		case entry.IsDir() && (strings.HasPrefix(entry.Name(), "@") || entry.Name() == binDirName):
			err = m.addDir(from, to)
		case entry.IsDir():
			if err = fslink.CreateDirLink(to, from); err == nil {
				m.links = append(m.links, to)
			}
		case entry.Type().IsRegular():
			err = copyFile(from, to)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// addLink makes the link to, which leads where the worktree's link from leads.
// When that is in the worktree and in no directory of installed packages, it leads to the same path of the checkout.
// It does so also when the checkout holds nothing there.
// A link that leads nowhere is left out.
func (m *packageMirror) addLink(from, to string) error {
	target, err := fslink.PointsTo(from)
	if isMissing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	info, err := os.Stat(target)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(m.worktree, target)
	if err == nil && filepath.IsLocal(rel) && !slices.Contains(strings.Split(filepath.ToSlash(rel), "/"), m.packagesDir) {
		target = filepath.Join(m.checkout, rel)
	}
	create := fslink.CreateFileLink
	if info.IsDir() {
		create = fslink.CreateDirLink
	}
	if err := create(to, target); err != nil {
		return err
	}
	m.links = append(m.links, to)
	return nil
}

// copyFile writes the text of the file from to the new file to, with the same permissions.
func copyFile(from, to string) error {
	info, err := os.Stat(from)
	if err != nil {
		return err
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return err
	}
	return os.WriteFile(to, data, info.Mode().Perm())
}

// linkPackagesWhole links into checkout language's directory of installed packages from each of dirs, as one link each.
// A directory that holds none, or whose checkout already holds the name, gets no link.
// It returns every link it made, also beside an error.
func (c checkoutRedFirstCall) linkPackagesWhole(checkout string, dirs []string, language checkoutLanguage) ([]string, error) {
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

// removeCheckoutFile removes rel, a worktree-relative slash path, from checkout unless it is a directory there.
// A path that checkout lacks is no error.
func removeCheckoutFile(checkout, rel string) error {
	target := filepath.Join(checkout, filepath.FromSlash(rel))
	info, err := os.Lstat(target)
	if err == nil && !info.IsDir() {
		err = os.Remove(target)
	}
	if err != nil && !isMissing(err) {
		return fmt.Errorf("remove %s from the base's checkout: %w", rel, err)
	}
	return nil
}

// keepWorkingTreeText puts the working-tree text of rel, a worktree-relative slash path under root, into checkout.
// The copy lies at the same path there, with the file's permissions.
// It does nothing when the working tree holds no file there.
func keepWorkingTreeText(root, checkout, rel string) error {
	source, target := filepath.Join(root, filepath.FromSlash(rel)), filepath.Join(checkout, filepath.FromSlash(rel))
	info, err := os.Stat(source)
	if isMissing(err) || err == nil && info.IsDir() {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", rel, err)
	}
	data, err := os.ReadFile(source)
	if err != nil {
		return fmt.Errorf("read %s: %w", rel, err)
	}
	// The base may hold a directory where the working tree holds the file.
	if err := os.RemoveAll(target); err != nil {
		return fmt.Errorf("replace %s in the base's checkout: %w", rel, err)
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("write %s into the base's checkout: %w", rel, err)
	}
	if err := os.WriteFile(target, data, info.Mode().Perm()); err != nil {
		return fmt.Errorf("write %s into the base's checkout: %w", rel, err)
	}
	return nil
}

// isMissing reports whether err says that a path does not exist, also since a file stands where its directory would.
func isMissing(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}
