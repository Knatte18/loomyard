// failurereport.go builds the failure report of a gate run: its failed tier, vet, guard and build runs,
// and the failed lint steps of its gate key.
// It also names the files the change touches and each failed run's log.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/commentlint"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/golint"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/patternlint"
	"github.com/Knatte18/loomyard/internal/tentrun"
	"github.com/Knatte18/loomyard/internal/tierlint"
)

const (
	// failureReportHeader opens the failure report.
	failureReportHeader = gateslot.FailureReportHeader
	// failureReportLines caps the lines below the header.
	// The closing line of a cut report says where the rest is.
	failureReportLines = 80
	// failureShownLines caps the lines one failure shows when the report would pass failureReportLines otherwise.
	// It is enough for an error with its got and want, or a panic with its first frames.
	failureShownLines = 8
	// failureReportLineBytes caps one report line so a long panic or diff line cannot crowd out later failures.
	failureReportLineBytes = 300
	// touchedFilesListed caps the files the report's touched-files line names.
	touchedFilesListed = 20
	// lintLabelPrefix opens the label of a lint step's failed run.
	// The rest of the label is the lint's name.
	lintLabelPrefix = "lint "
)

// lintWayForward is the fix each lint step's findings call for.
var lintWayForward = map[string]string{
	gateslot.LintComments: "write one sentence per line, and split a sentence too long for one line at a colon, semicolon or comma, or into shorter sentences",
	gateslot.LintPattern:  patternlint.WayForward,
	gateslot.LintTiers:    tierlint.WayForward,
	gateslot.LintGo:       golint.WayForward,
}

// branchBaseLints are the lint steps that read everything the branch changed, not only the changes since HEAD.
var branchBaseLints = []string{gateslot.LintComments, gateslot.LintPattern, gateslot.LintGo}

// bareGoFile matches a line that opens with a Go file's bare name and a line number.
// A test's own error lines print that form, with no directory.
var bareGoFile = regexp.MustCompile(`^[A-Za-z0-9_.\-]+\.go:[0-9]+`)

// runRelativeGoFile matches a line that opens with a Go file's path relative to the run directory.
// A path the go command prints for a compile error starts with `./` or has at least one directory.
// Either path separator is accepted, since a platform's own paths may use either.
var runRelativeGoFile = regexp.MustCompile(`^(\.[/\\]|[A-Za-z0-9_.\-]+[/\\])([A-Za-z0-9_.\-]+[/\\])*[A-Za-z0-9_.\-]+\.go:[0-9]+`)

// errorWord matches a log line that states an error.
// Its forms are `error:`, `error <code>:`, `error[<code>]:` and a host's `fatal error`.
// A name that ends in `error` counts as the word, as in `ModuleNotFoundError:`.
// A count line such as `1 Error(s)` is no match.
// Two lines of Microsoft.Testing.Platform match too, as the only ones to say why a run failed:
// `error run failed:`, and the closing line that gives a non-success exit code.
var errorWord = regexp.MustCompile(`(?i)\bfatal error\b|\b\w*error(\s+[A-Z]+[0-9]+|\[[A-Z]+[0-9]+\]|\s+run failed)?\s*:|^Test run completed with non-success exit code:`)

// errorPlace matches the trimmed line rustc prints under a diagnostic with the file, line and column it is about.
var errorPlace = regexp.MustCompile(`^--> \S`)

// noFailureReadLine is the report's line on a failed run that gave neither a failure, an output line nor a cause.
const noFailureReadLine = "no failing test or error line was read from its output; its log holds the cause"

// failedRun is one failed run of a gate call: a tier, vet, guard or build run, or a lint step.
type failedRun struct {
	// label names the run as the closing line of failed runs does, such as `tier0`, `vet tier1`, `build` or `lint comments`.
	label string
	// outcome says how the run failed, such as `exit 1`, `timed out` or `2 findings`.
	outcome string
	// wayForward is the fix a lint step's findings call for, empty for any other run.
	wayForward string
	// recheck is the command that lists a lint step's findings again.
	// It is empty where the plain `lym loom lint-<name>` does, and for any other run.
	recheck string
	// unjudged are the reasons a lint step judged no code, none for any other run.
	unjudged []gateslot.Unjudged
	// log is the run's log path, empty for a lint step.
	log string
	// host is the farm machine the run failed on, empty for a failure on this machine and a lint step.
	host string
	// modulePath and moduleDir are the run's module path and worktree-relative directory; both empty when unknown.
	modulePath, moduleDir string
	failures              []runFailure
	// causes are the lines the gate states the run's failure with, such as a timeout, listed even without a read failure.
	causes []string
	// unparsed are the lines of the run's output its counter kept outside any test, listed when no failure was read.
	// A silent run that read no test lists its log's error lines instead.
	unparsed []string
	// buildErrors are the error lines of the run's output that its failures do not explain, listed after them.
	buildErrors []string
	// unrun are the lines naming the tests the failure kept from running.
	unrun []string
	// notes are lines listed with the run that state no cause of its failure.
	notes []string
}

// tierFailedRun returns the failed run of the tier, vet or guard run that ended as result.
// logPath is the run's log, and root is the worktree root.
// language is the row of the run's tier, which decides whether the run's module path is read from its go.mod.
// A run that read no test, and gave no failure or output line, gets its log's error lines as its output.
func tierFailedRun(run tierRun, result tierResult, logPath, root string, language langtable.Row) failedRun {
	outcome := fmt.Sprintf("exit %d", result.record.ExitCode)
	if result.record.TimedOut {
		outcome = "timed out"
	}
	failed := failedRun{label: runLabel(run), outcome: outcome, log: logPath, host: result.record.Host, failures: result.failures, causes: result.causes, unparsed: result.unparsed, buildErrors: result.buildErrors, unrun: result.unrun, notes: result.notes}
	if result.failedHere {
		failed.host = ""
	}
	if result.record.RunDir != "" {
		if rel, err := filepath.Rel(root, result.record.RunDir); err == nil {
			failed.modulePath, failed.moduleDir = impactset.HubModulePath(language, result.record.RunDir), filepath.ToSlash(rel)
		}
	}
	silent := len(failed.failures) == 0 && len(failed.unparsed) == 0
	if result.record.Discovered == 0 && silent {
		failed.unparsed = errorLines(result.log)
	}
	return failed
}

// statedErrors collects the distinct lines of an output that state an error, trimmed and in order.
// Each place a compiler prints under an error follows that error, which is repeated for a second place.
type statedErrors struct {
	// lines are the last of those lines, at most unparsedLines of them.
	lines []string
	// latest is the error the output's last line stated, empty when it stated none.
	latest string
}

// add takes up line as the output's next one.
func (e *statedErrors) add(line string) {
	text := strings.TrimSpace(line)
	if e.latest != "" && errorPlace.MatchString(text) && !slices.Contains(e.lines, text) {
		if e.lines[len(e.lines)-1] != e.latest {
			e.lines = append(e.lines, e.latest)
		}
		e.lines = append(e.lines, text)
		e.lines = e.lines[max(0, len(e.lines)-unparsedLines):]
	}
	e.lines = addErrorLine(e.lines, text)
	e.latest = ""
	if errorWord.MatchString(text) {
		e.latest = text
	}
}

// errorLines returns the distinct lines of log that state an error, each with its places, or nil when none does.
// It returns the last unparsedLines of them when there are more.
func errorLines(log []byte) []string {
	var stated statedErrors
	for line := range strings.Lines(string(log)) {
		stated.add(line)
	}
	return stated.lines
}

// addErrorLine returns lines with line added, trimmed, when it states an error and lines does not hold it.
// The first of more than unparsedLines lines is dropped.
func addErrorLine(lines []string, line string) []string {
	text := strings.TrimSpace(line)
	if !errorWord.MatchString(text) || slices.Contains(lines, text) {
		return lines
	}
	lines = append(lines, text)
	return lines[max(0, len(lines)-unparsedLines):]
}

// buildFailedRun returns the failed run of the build step named name that exited with code, or timed out.
// logPath is its log. Of output, it keeps the last non-empty lines, where a build states its errors.
func buildFailedRun(name string, code int, timedOut bool, logPath string, output []byte) failedRun {
	outcome := fmt.Sprintf("exit %d", code)
	if timedOut {
		outcome = "timed out"
	}
	var lines []string
	for _, line := range strings.Split(string(output), "\n") {
		if text := strings.TrimSpace(line); text != "" {
			lines = append(lines, text)
		}
	}
	if len(lines) > unparsedLines {
		lines = lines[len(lines)-unparsedLines:]
	}
	return failedRun{label: name, outcome: outcome, log: logPath, unparsed: lines}
}

// runLints runs the lint steps in names, in order, over the worktree at root.
// It returns the steps that found something or could not run, as failed runs.
// The comments, pattern and go steps lint the working tree from branchBase, or from HEAD when it is empty.
// The pattern step reads PATTERN.md at anchor, or at root when anchor holds none.
// The tiers step always lints from HEAD.
// The comments step lints the source files whose extension is in commentExtensions, and none when that list is empty.
// The go step is a call of lintGo with the base, which may be nil when names holds no go step.
// With a branchBase, a step with findings that lints from it names, in its way forward,
// the lint command that checks a fix from there.
func runLints(root, anchor string, names []string, branchBase string, commentExtensions []string, lintGo func(base string) ([]string, error)) []failedRun {
	var failed []failedRun
	for _, name := range names {
		var findings []string
		var err error
		switch name {
		case gateslot.LintComments:
			var found []commentlint.Finding
			found, err = commentlint.Lint(root, branchBase, commentExtensions)
			for _, finding := range found {
				findings = append(findings, finding.String())
			}
		case gateslot.LintPattern:
			finding, found, lintErr := patternlint.Lint(root, anchor, branchBase)
			err = lintErr
			if found {
				findings = []string{"PATTERN.md: " + finding.Message}
			}
		case gateslot.LintTiers:
			findings, err = tierlint.Lint(root, "")
		case gateslot.LintGo:
			findings, err = lintGo(branchBase)
		}
		run, ok := lintFailedRun(name, findings, err)
		if !ok {
			continue
		}
		if branchBase != "" && slices.Contains(branchBaseLints, name) {
			run.recheck = "lym loom lint-" + name + " --base " + branchBase
			if err == nil {
				run.wayForward += "; check a fix with `" + run.recheck + "`, the base this step lints from"
			}
		}
		failed = append(failed, run)
	}
	return failed
}

// runKeyLints runs the lint steps in names, which are the steps of request's gate key, in order over its root.
// It returns the steps that found something or could not run, as failed runs.
// The anchor is location's anchor below the root, or the root itself with no location.
// commentExtensions are the extensions of the source files the comments step reads.
// It writes a line to stderr when the gate key lists no comments step, naming the command that checks them.
// It writes a line to stderr when the gate key lists a comments step but commentExtensions is empty,
// since that step then reads no file.
// When the merge base cannot be read, it writes a line to stderr for each step that lints from it,
// and those steps then lint from HEAD.
// The go step waits for its slot under limits, those of the call's start, when the hub's no longer read.
// A cancelled ctx stops the go step.
func runKeyLints(ctx context.Context, request testRequest, names []string, location *lymcwd.Location, inHub bool, commentExtensions []string, limits gateslot.Limits) []failedRun {
	base, err := branchLintBase(location, inHub)
	if err != nil {
		for _, name := range names {
			if slices.Contains(branchBaseLints, name) {
				printLine(request.stderr, fmt.Sprintf("gate test: lint %s lints only the changes since HEAD, since the merge base with the parent could not be read: %v", name, err))
			}
		}
	}
	if !slices.Contains(names, gateslot.LintComments) {
		check := "lym loom lint-comments"
		if base != "" {
			check += " --base " + base
		}
		line := fmt.Sprintf("gate test: --gate %q lints no comments, so this call checked none; check them with `%s`", request.gate, check)
		if err != nil {
			line += fmt.Sprintf(", which reads only the changes since HEAD, since the merge base with the parent could not be read: %v", err)
		}
		printLine(request.stderr, line)
	} else if len(commentExtensions) == 0 {
		printLine(request.stderr, fmt.Sprintf("gate test: --gate %q lists the comments lint, but no language row of the hub takes Go's gate extras, so it read no file", request.gate))
	}
	anchor := request.root
	if location != nil {
		anchor = filepath.Join(request.root, location.AnchorRel)
	}
	return runLints(request.root, anchor, names, base, commentExtensions, func(base string) ([]string, error) {
		lint := golint.Request{Worktree: request.root, Base: base, Tent: func() (*tentrun.Tent, error) { return request.tents.tent, nil }}
		if inHub {
			lint.Slots = hubgeom.GateSlots(location)
			lint.Slots.KeepLimits(limits)
			lint.Limits = limits
			lint.Priority = gateslot.SlotPriority(request.gate, holdsParentLock(location, originSlug(location)))
			lint.WaitDir = gateslot.WaitDir(location.AnchorPath())
		}
		return golint.Lint(ctx, lint)
	})
}

// branchLintBase returns the commit the branch's changes are linted from, so a lint reads everything the branch changed.
// Inside a hub that is the merge base of HEAD with the parent tip the run's merge record names.
// The record is preferred because the local parent branch can lag a tip the task merged.
// With no such record, or an unreadable one, it is the merge base with the pair's parent branch.
// Outside a hub it is "" for HEAD, with no error, since no parent applies.
func branchLintBase(location *lymcwd.Location, inHub bool) (string, error) {
	if !inHub {
		return "", nil
	}
	recordPath := landingshed.MergeRecordPath(loomengine.LoomScratchDir(location))
	record, found, err := landingshed.ReadMergeRecord(recordPath)
	if err != nil {
		logger.Warn("gate test: could not read the merge record; the branch is linted from the merge base with the parent branch", "path", recordPath, "cause", err)
	}
	if !found || record.MergedTip == "" {
		base, _, err := parentMergeBase(location)
		return base, err
	}
	fabric, err := fabricengine.Open(location)
	if err != nil {
		return "", err
	}
	base, err := fabric.MergeBase(record.MergedTip)
	if err != nil {
		return "", fmt.Errorf("merge base with %s: %w", record.MergedTip, err)
	}
	return base, nil
}

// lintFailedRun returns the failed run of the lint step name when it found findings or failed to run with err.
// It returns false when the step found nothing and ran.
// A step that got no tent, or whose program the machine lacks, judged no code.
func lintFailedRun(name string, findings []string, err error) (failedRun, bool) {
	label := lintLabelPrefix + name
	if err != nil {
		logger.Warn("gate test: a lint step could not run", "lint", name, "cause", err)
		failed := failedRun{label: label, outcome: "could not run", unparsed: []string{err.Error()}}
		switch {
		case tentrun.IsRefusal(err):
			failed.unjudged = []gateslot.Unjudged{{Cause: gateslot.CauseTentRefused}}
		case errors.Is(err, golint.ErrProgramMissing):
			failed.unjudged = []gateslot.Unjudged{{Cause: gateslot.CauseMissingToolchain}}
		}
		// An error that names its own way forward gets no second one.
		if failed.unjudged == nil && !strings.Contains(err.Error(), "way forward: ") {
			failed.wayForward = "re-run the same command"
		}
		return failed, true
	}
	if len(findings) == 0 {
		return failedRun{}, false
	}
	outcome := fmt.Sprintf("%d findings", len(findings))
	if len(findings) == 1 {
		outcome = "1 finding"
	}
	failures := make([]runFailure, len(findings))
	for i, finding := range findings {
		failures[i] = runFailure{lines: []string{finding}}
	}
	return failedRun{label: label, outcome: outcome, wayForward: lintWayForward[name], failures: failures}, true
}

// touchedFiles returns the files the change under test touches, sorted and worktree-relative.
// They are the paths that differ between the working tree, untracked files included, and the base.
// The base is the merge base with the pair's parent branch inside a hub, or HEAD where no parent applies.
// A nil result means no list is available.
// The list only orients the reader.
func touchedFiles(ctx context.Context, location *lymcwd.Location, root string, inHub bool) []string {
	base := "HEAD"
	if inHub {
		mergeBase, found, err := parentMergeBase(location)
		switch {
		case err != nil:
			logger.Warn("gate test: could not read the merge base for the failure report; it lists the files changed since HEAD", "cause", err)
		case found:
			base = mergeBase
		}
	}
	paths, err := impactset.ChangedPaths(ctx, root, base)
	if err != nil {
		logger.Warn("gate test: could not list the changed files for the failure report", "base", base, "cause", err)
		return nil
	}
	slices.Sort(paths)
	return slices.Compact(paths)
}

// renderFailureReport returns the report's lines for runs, or nil when no run failed, given the files the change touches.
// Each run names its outcome, its log where it has one, and on the farm its machine and how to repeat it there.
// A failure names its package and test, its test alone when it has no package, or its package alone outside any test.
// A Go file path that opens a failure's line is made relative to the worktree root where its directory can be told.
// A run lists its cause lines, such as a timeout.
// A run lists the packages and targets whose tests its failure kept from running.
// A long line is cut, but never a budget finding's, whose figures a halt reason quotes.
// Nor is one that names unrun targets, which a rerun reads.
// With no failure read, a run lists the output lines kept outside any test.
// With one, it lists the build errors the failures do not explain.
// A silent run that read no test lists its log's error lines instead.
// With no such lines and no cause, it says that its log holds the cause.
// The lines a failure does not show are counted, with where to read them.
// Past the line limit, a line counts the lines each run lost and says where to read them.
// When there are touched files, the last line names a capped number of them and a count of the rest.
func renderFailureReport(runs []failedRun, touched []string) []string {
	if len(runs) == 0 {
		return nil
	}
	blocks := make([][]string, len(runs))
	total := 0
	for i, run := range runs {
		blocks[i] = run.reportLines(false)
		total += len(blocks[i])
	}
	if total > failureReportLines {
		for i, run := range runs {
			blocks[i] = run.reportLines(true)
		}
	}
	lines := []string{failureReportHeader}
	budget := failureReportLines
	var cut []cutRun
	for i, run := range runs {
		block := blocks[i]
		kept := min(len(block), budget)
		for _, line := range block[:kept] {
			if !gateslot.IsBudgetFindingLine(line) && !gateslot.IsUnrunLine(line) {
				line = capLine(line)
			}
			lines = append(lines, line)
		}
		budget -= kept
		if kept < len(block) {
			cut = append(cut, cutRun{label: run.label, recheck: run.recheck, lines: len(block) - kept})
		}
	}
	if len(cut) > 0 {
		// Uncapped: its hints are the only place a cut lint step's findings can be recovered from.
		lines = append(lines, cutLine(cut))
	}
	if len(touched) > 0 {
		named := touched
		suffix := ""
		if len(named) > touchedFilesListed {
			named = named[:touchedFilesListed]
			suffix = fmt.Sprintf(" and %d more", len(touched)-touchedFilesListed)
		}
		lines = append(lines, capLine("gate test: the change touches "+strings.Join(named, ", ")+suffix))
	}
	return lines
}

// cutRun is how many lines of the failed run labelled label the report cut.
type cutRun struct {
	label, recheck string
	lines          int
}

// reportLines returns the report's lines for the run: its header, its failures, then its causes.
// The output lines kept outside any test follow them, and then the lines on unrun tests and the notes.
// shortened caps each failure at failureShownLines lines.
// A failure with lines not shown, or with dropped lines, gets a line counting them.
func (run failedRun) reportLines(shortened bool) []string {
	header := fmt.Sprintf("%s (%s)", run.label, run.outcome)
	if run.host != "" {
		header += fmt.Sprintf(" on the farm machine %s; repeat it there with --%s %s", run.host, hostFlag, beamsetting.GateHostFarm)
	}
	if run.wayForward != "" {
		header += "; way forward: " + run.wayForward
	}
	if run.log != "" {
		header += ", log " + run.log
	}
	body := []string{header + ":"}
	for _, failure := range run.failures {
		indent := "  "
		switch {
		case failure.test != "":
			body = append(body, "  "+strings.TrimSpace(failure.pkg+" "+failure.test)+":")
			indent = "    "
		case failure.pkg != "":
			body = append(body, fmt.Sprintf("  %s%s:", failure.pkg, gateslot.ReportOutsideAnyTestSuffix))
			indent = "    "
		}
		shown, hidden := failure.lines, failure.dropped
		if shortened && len(shown) > failureShownLines {
			hidden += len(shown) - failureShownLines
			shown = shown[:failureShownLines]
		}
		for _, line := range shown {
			body = append(body, indent+run.qualify(failure, line))
		}
		if hidden > 0 {
			body = append(body, indent+hiddenLinesLine(hidden, run.log))
		}
	}
	for _, cause := range run.causes {
		body = append(body, "  "+cause)
	}
	outputLines := run.unparsed
	if len(run.failures) > 0 {
		outputLines = run.buildErrors
	}
	switch {
	case len(outputLines) > 0:
		body = append(body, "  "+gateslot.ReportOutputLine)
		for _, line := range outputLines {
			body = append(body, "    "+line)
		}
	case len(run.failures) == 0 && len(run.causes) == 0:
		body = append(body, "  "+noFailureReadLine)
	}
	for _, line := range slices.Concat(run.unrun, run.notes) {
		body = append(body, "  "+line)
	}
	return body
}

// hiddenLinesLine returns the line counting the hidden lines of one failure and naming where they are.
// log is the failed run's log, empty when it has none.
func hiddenLinesLine(hidden int, log string) string {
	where := "its run's output held them"
	if log != "" {
		where = "the log named above holds them"
	}
	return fmt.Sprintf("%s%d%s %s", gateslot.ReportCutPrefix, hidden, gateslot.HiddenLinesMid, where)
}

// cutLine returns the line that closes a report which lost the lines of the runs in cut.
// The line counts the lost lines of each run: a run with a log points to the logs.
// A lint step, which has no log, points to the lint command to re-run for its findings.
func cutLine(cut []cutRun) string {
	total := 0
	var counts, hints []string
	logged := false
	for _, run := range cut {
		total += run.lines
		counts = append(counts, fmt.Sprintf("%s: %d", run.label, run.lines))
		if lint, isLint := strings.CutPrefix(run.label, lintLabelPrefix); isLint {
			recheck := run.recheck
			if recheck == "" {
				recheck = "lym loom lint-" + lint
			}
			hints = append(hints, fmt.Sprintf("%s has no log, so re-run `%s` for its findings", run.label, recheck))
		} else {
			logged = true
		}
	}
	if logged {
		hints = slices.Insert(hints, 0, "the logs named above hold the cut lines of a run with a log")
	}
	return fmt.Sprintf("%s%d more lines cut (%s); %s", gateslot.ReportCutPrefix, total, strings.Join(counts, ", "), strings.Join(hints, "; "))
}

// qualify prefixes the Go file path line opens with by the worktree-relative module directory.
// It returns line unchanged when line opens with no Go file path.
// A bare file name is relative to the directory of the failure's package, which must lie inside the run's module.
// A path outside any test, such as a compile error's, is relative to the run directory
// when it starts with `./` or has a directory.
func (run failedRun) qualify(failure runFailure, line string) string {
	if run.modulePath == "" {
		return line
	}
	if failure.test == "" {
		if matched := runRelativeGoFile.FindString(line); matched != "" {
			if run.moduleDir == "." || run.moduleDir == "" {
				return line
			}
			located := strings.TrimPrefix(strings.ReplaceAll(matched, `\`, "/"), "./")
			return run.moduleDir + "/" + located + line[len(matched):]
		}
	}
	pkg := failure.pkg
	if pkg == "" || !bareGoFile.MatchString(line) {
		return line
	}
	rest, inModule := strings.CutPrefix(pkg, run.modulePath)
	if !inModule || (rest != "" && !strings.HasPrefix(rest, "/")) {
		return line
	}
	dir := path.Join(run.moduleDir, strings.TrimPrefix(rest, "/"))
	if dir == "." {
		return line
	}
	return dir + "/" + line
}

// capLine returns line cut to failureReportLineBytes at a rune boundary, marked with an ellipsis when cut.
func capLine(line string) string {
	if len(line) <= failureReportLineBytes {
		return line
	}
	cut := failureReportLineBytes
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return line[:cut] + "..."
}

// printFailureReport writes the failure report of runs to stderr, with touched naming the files the change touches.
// It writes nothing when no run failed.
func printFailureReport(stderr io.Writer, runs []failedRun, touched []string) {
	for _, line := range renderFailureReport(runs, touched) {
		printLine(stderr, line)
	}
}
