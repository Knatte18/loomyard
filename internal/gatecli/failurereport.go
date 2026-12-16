// failurereport.go builds the failure report a failing `lym gate test` call prints before its closing line:
// every failure of its tier, vet, guard and build runs and of its gate key's lint steps.
// It also names the files the change touches and each failed run's log.

package gatecli

import (
	"context"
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
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/patternlint"
	"github.com/Knatte18/loomyard/internal/tierlint"
)

const (
	// failureReportHeader opens the failure report.
	failureReportHeader = gateslot.FailureReportHeader
	// failureReportLines caps the lines below the header; the closing line of a cut report says where the rest is.
	failureReportLines = 80
	// failureShownLines caps the lines one failure shows when the report would pass failureReportLines otherwise.
	// It is enough for an error with its got and want, or a panic with its first frames.
	failureShownLines = 8
	// failureReportLineBytes caps one report line so a long panic or diff line cannot crowd out later failures.
	failureReportLineBytes = 300
	// touchedFilesListed caps the files the report's touched-files line names.
	touchedFilesListed = 20
	// lintLabelPrefix opens the label of a lint step's failed run; the rest of the label is the lint's name.
	lintLabelPrefix = "lint "
)

// lintWayForward is the fix each lint step's findings call for.
var lintWayForward = map[string]string{
	gateslot.LintComments: "break each wrapped comment at its sentence boundaries, one sentence per line, and split each over-long one into shorter sentences",
	gateslot.LintPattern:  patternlint.WayForward,
	gateslot.LintTiers:    tierlint.WayForward,
}

// branchBaseLints are the lint steps that read everything the branch changed, not only the changes since HEAD.
var branchBaseLints = []string{gateslot.LintComments, gateslot.LintPattern}

// bareGoFile matches a line that opens with a Go file's bare name and a line number.
// A test's own error lines print that form, so the report can prefix the package's directory.
var bareGoFile = regexp.MustCompile(`^[A-Za-z0-9_.\-]+\.go:[0-9]+`)

// runRelativeGoFile matches a line that opens with a Go file's path relative to the run directory.
// The path starts with `./` or has at least one directory, as the go command prints a compile error.
// Either path separator is accepted, since the go command prints the platform's own.
var runRelativeGoFile = regexp.MustCompile(`^(\.[/\\]|[A-Za-z0-9_.\-]+[/\\])([A-Za-z0-9_.\-]+[/\\])*[A-Za-z0-9_.\-]+\.go:[0-9]+`)

// errorWord matches a log line that states an error, as `error:`, `error <code>:` or a host's `fatal error`.
// A count line such as `1 Error(s)` is no match.
var errorWord = regexp.MustCompile(`(?i)\bfatal error\b|\berror(\s+[A-Z]+[0-9]+)?\s*:`)

// failedRun is one failed run of a call as the failure report lists it: a tier, vet, guard or build run, or a lint step.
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
	// log is the run's log path, empty for a lint step.
	log string
	// host is the farm machine the run failed on, empty for a failure on this machine and a lint step.
	host string
	// modulePath and moduleDir are the run's module path and worktree-relative directory; both empty when unknown.
	modulePath, moduleDir string
	failures              []runFailure
	// causes are the lines the gate states the run's failure with, such as a timeout, listed even without a read failure.
	causes []string
	// unparsed are the first lines of the run's output no test event carried, listed when no failure was read.
	// A silent farm run lists its log's last error line instead.
	unparsed []string
}

// tierFailedRun returns the failed run the report lists for the tier, vet or guard run that ended as result.
// logPath is its log, and root is the worktree root its run directory resolves against.
// language is the hub's row, which decides whether the run directory's go.mod names the run's module.
// A farm run that read no test, and gave no failure or output line, lists its log's last error line as its output.
// The log is otherwise the only place that shows why the run ended on the farm.
func tierFailedRun(run tierRun, result tierResult, logPath, root string, language langtable.Row) failedRun {
	outcome := fmt.Sprintf("exit %d", result.record.ExitCode)
	if result.record.TimedOut {
		outcome = "timed out"
	}
	failed := failedRun{label: runLabel(run), outcome: outcome, log: logPath, host: result.record.Host, failures: result.failures, causes: result.causes, unparsed: result.unparsed}
	if result.failedHere {
		failed.host = ""
	}
	if result.record.RunDir != "" {
		if rel, err := filepath.Rel(root, result.record.RunDir); err == nil {
			failed.modulePath, failed.moduleDir = impactset.HubModulePath(language, result.record.RunDir), filepath.ToSlash(rel)
		}
	}
	silent := len(failed.failures) == 0 && len(failed.unparsed) == 0
	if failed.host != "" && result.record.Discovered == 0 && silent {
		if line := lastErrorLine(result.log); line != "" {
			failed.unparsed = []string{line}
		}
	}
	return failed
}

// lastErrorLine returns the last line of log that states an error, trimmed, or "" when no line does.
func lastErrorLine(log []byte) string {
	last := ""
	for line := range strings.Lines(string(log)) {
		if text := strings.TrimSpace(line); errorWord.MatchString(text) {
			last = text
		}
	}
	return last
}

// buildFailedRun returns the failed run the report lists for the build step that exited with code, or timed out.
// logPath is its log. Of output, it keeps the last non-empty lines, where a build states its errors.
func buildFailedRun(code int, timedOut bool, logPath string, output []byte) failedRun {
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
	return failedRun{label: "build", outcome: outcome, log: logPath, unparsed: lines}
}

// runLints runs the lint steps in names over the worktree at root, in order.
// The comments and pattern steps lint the working tree from branchBase, or from HEAD when it is empty.
// The pattern step reads PATTERN.md at anchor, and at root when the anchor holds none.
// The tiers step always lints from HEAD.
// The comments step reads the source files whose extension is in commentExtensions, and none when that list is empty.
// It returns the steps that found something or could not run, as failed runs.
// The way forward of a step that lints from branchBase names the `lym loom` call that checks a fix from there.
func runLints(root, anchor string, names []string, branchBase string, commentExtensions []string) []failedRun {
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

// runKeyLints runs the lint steps in names, those of the --gate key of request, over its root.
// The anchor the pattern step reads first is location's anchor below that root, or the root itself with no location.
// commentExtensions are the extensions of the source files the comments step reads.
// It returns the steps that found something or could not run, as failed runs.
// For a key that lists no comments step it prints a line to stderr that says so and names the command that checks them.
// For a key that lists one while commentExtensions is empty it prints a line saying the step read no file.
// A merge base that cannot be read is named on stderr too, and the steps that lint from it then lint only against HEAD.
func runKeyLints(request testRequest, names []string, location *lymcwd.Location, inHub bool, commentExtensions []string) []failedRun {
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
		printLine(request.stderr, fmt.Sprintf("gate test: --gate %q lists the comments lint, but the hub's language row takes no Go gate extras, so it read no file", request.gate))
	}
	anchor := request.root
	if location != nil {
		anchor = filepath.Join(request.root, location.AnchorRel)
	}
	return runLints(request.root, anchor, names, base, commentExtensions)
}

// branchLintBase returns the commit the branch's changes are linted from, so a lint reads everything the branch changed.
// Inside a hub that is the merge base of HEAD with the parent tip the run's merge record names.
// The record comes first because the local parent branch can lag a tip the task merged.
// With no such record, or an unreadable one, it is the merge base with the pair's parent branch.
// It is "" for HEAD outside a hub, where no parent applies and beside an error.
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
func lintFailedRun(name string, findings []string, err error) (failedRun, bool) {
	label := lintLabelPrefix + name
	if err != nil {
		logger.Warn("gate test: a lint step could not run", "lint", name, "cause", err)
		return failedRun{label: label, outcome: "could not run", unparsed: []string{err.Error()}, wayForward: "re-run the same command"}, true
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
// A read that fails is logged and returns nil, since the list only orients the reader.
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

// renderFailureReport returns the failure report's lines for runs, given the files the change touches.
// It returns nil when no run failed.
// Each run names its outcome and its log.
// A run on the farm also names the farm machine and the flag that runs it there again.
// Then each failure names its package and test.
// A failure the counter read no package for names its test alone.
// A failure outside any test names its package alone.
// Each failure shows every line its counter kept while every failure shown whole fits failureReportLines;
// otherwise each shows its first failureShownLines.
// A line then counts the lines a failure does not show, the counter's dropped ones included, and points at the log.
// A path a run printed relative to its directory is prefixed with the directory's worktree-relative path.
// A run lists its cause lines, such as a timeout.
// Then, when no failure was read, it lists the first lines of output no test event carried,
// or a silent farm run's last error line from its log,
// or it says that its log holds the cause.
// Past failureReportLines lines the report stops with a line saying how many lines each run lost and where to read them.
// The touched-files line closes it, naming at most touchedFilesListed files.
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
			lines = append(lines, capLine(line))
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
// The output no test event carried follows them.
// shortened caps each failure at failureShownLines lines.
// A failure with lines not shown, or lines its counter dropped, gets a line counting them.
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
	switch {
	case len(run.failures) > 0:
	case len(run.unparsed) > 0:
		body = append(body, "  "+gateslot.ReportOutputLine)
		for _, line := range run.unparsed {
			body = append(body, "    "+line)
		}
	case len(run.causes) == 0:
		body = append(body, "  no failing test or error line was read from its output; its log holds the cause")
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
// A failure outside any test prints a compile error's path relative to the run directory,
// so a path with a leading `./` or a directory is relative to that directory.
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
