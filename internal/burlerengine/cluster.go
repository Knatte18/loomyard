// cluster.go holds the fail-loud policy that Engine.Review enforces over a cluster round's shuttleengine.ForkAudit.
// It covers the fork-count contract and the per-fork violations a disobedient fork reviewer can trigger.
// auditClusterRound is the single place that turns the raw audit facts into burler's hard-error and warning split.
// auditFixRound applies the same per-fork checks to a twill fixer's self-check forks.
// A wrong fork count there is a warning.

package burlerengine

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitmark"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// ErrClusterForksMissing is the sentinel error for a cluster round's fork audit.
// It marks an audit that does not carry exactly the requested number of fork reviewers.
var ErrClusterForksMissing = errors.New("the cluster round did not produce exactly the requested number of fork reviewers")

// auditClusterRound enforces the cluster-round fail-loud policy.
// Checks run in a fixed order; the first violation is returned as a hard error.
// The error is wrapped with its way forward, which says when the target did not change.
// The warnings come back beside a violation too, a wrong fork count included.
// A fresh subagent is no fork reviewer, so it is not counted, but it must leave the target unchanged too.
func auditClusterRound(audit *shuttleengine.ForkAudit, wantN int) ([]string, error) {
	if audit == nil {
		return nil, fmt.Errorf("burler: %w (requested %d, spawned 0)", ErrClusterForksMissing, wantN)
	}

	// The reviewer changes nothing in the target either, so what changed by the end of its run counts too.
	warnings, violation := judgeForks(audit, true)
	forks, _ := splitForks(audit.Forks)
	warnings = append(warnings, unreturnedForkWarnings(forks)...)
	if gotN := len(forks); gotN != wantN {
		return warnings, fmt.Errorf("burler: %w (requested %d, spawned %d)", ErrClusterForksMissing, wantN, gotN)
	}
	if violation != nil {
		return warnings, fmt.Errorf("burler: %w", violation)
	}
	return warnings, nil
}

// splitForks separates the forks among reports from the delegates, each in the order of reports.
// A subagent belongs to whichever subagent the session itself spawned at the head of its spawner chain.
// Under a fresh subagent it is a delegate, a fork included.
// Under a fork it is held to the fork's rules, a fresh subagent included.
func splitForks(reports []shuttleengine.ForkReport) (forks, delegates []shuttleengine.ForkReport) {
	byPath := map[string]shuttleengine.ForkReport{}
	for _, report := range reports {
		byPath[report.TranscriptPath] = report
	}
	for _, report := range reports {
		head := report
		for head.SpawnerTranscriptPath != "" {
			head = byPath[head.SpawnerTranscriptPath]
		}
		if head.FreshSubagent {
			delegates = append(delegates, report)
		} else {
			forks = append(forks, report)
		}
	}
	return forks, delegates
}

// CountForks returns the number of audit's subagents that are held to a fork's rules, 0 for a nil audit.
// A fresh subagent the session spawned, and whatever it spawned, is not counted.
func CountForks(audit *shuttleengine.ForkAudit) int {
	if audit == nil {
		return 0
	}
	forks, _ := splitForks(audit.Forks)
	return len(forks)
}

// reportName words report by its kind and its transcript.
func reportName(report shuttleengine.ForkReport) string {
	if report.FreshSubagent {
		return fmt.Sprintf("subagent %q", report.TranscriptPath)
	}
	return fmt.Sprintf("fork %q", report.TranscriptPath)
}

// targetVerdict is what the audit concludes about the target the forks had to leave unchanged.
type targetVerdict struct {
	// edited words the edit tool calls by which each delegate wrote into the target, whenever it did so.
	edited []string
	// changed words each change held against the forks.
	changed []string
	// strayFiles holds the new untracked files and nested repositories.
	// It is empty unless they are all that is held against the forks.
	strayFiles []string
	// writers words who ran which command behind the changes held against the forks.
	writers string
	// bySession reports whether a command of the session itself is named for a change held against the forks.
	bySession bool
	// passed reports whether untracked files came and went.
	passed bool
	// warnings words each change held against no fork, and each point that was not compared.
	warnings []string
	// unattributed words each change that no fork command accounts for.
	unattributed []string
	// compared reports whether every point of the target was compared.
	compared bool
}

// judgeTarget concludes what audit's comparison of the target says about its forks, whose commands are read.
// countsToRunEnd says that changes up to the end of the run count when the end of the forks was not marked.
// A changed branch, tag or stash counts only when a fork's command writes it:
// every worktree of the repository shares those refs, so another session may have changed it.
// A checked-out branch no fork writes is moved by its worktree, and its change warns of nothing.
// Untracked files that came and went are a warning.
func judgeTarget(audit *shuttleengine.ForkAudit, read []forkCommands, countsToRunEnd bool) targetVerdict {
	target := audit.Target
	switch {
	case len(audit.Forks) == 0:
		return targetVerdict{}
	case target == nil:
		return targetVerdict{warnings: []string{"the target was not compared: its git state was not recorded before the forks started"}}
	}
	verdict := targetVerdict{compared: len(target.Uncompared) == 0}
	for _, point := range target.Uncompared {
		verdict.warnings = append(verdict.warnings, "the target was not wholly compared: "+point)
	}
	changes := target.Changes
	switch {
	case target.EndUnmarked && countsToRunEnd:
		changes = slices.Concat(changes, target.ChangesByRunEnd)
	case target.EndUnmarked:
		verdict.compared = false
		verdict.warnings = append(verdict.warnings, "the target was not compared: its git state was not recorded when the forks finished, and the session's own later changes hide theirs")
	}
	session := readForkCommands(audit.ParentBashCommands, audit.ParentRefusedBashCalls, target.Root)
	runners := commandRunners(audit, read, session)
	var held []gitmark.Change
	for _, change := range changes {
		written := slices.ContainsFunc(read, func(commands forkCommands) bool {
			_, found := commands.refWriter(change.Ref, change.CheckedOut)
			return found
		})
		switch {
		case change.Ref == "" || written:
			held = append(held, change)
			verdict.changed = append(verdict.changed, change.What)
		case !change.CheckedOut:
			verdict.unattributed = append(verdict.unattributed, change.What)
			warning := change.What + " while the forks ran, and no fork command accounts for it"
			if command, found := session.refWriter(change.Ref, change.CheckedOut); found {
				warning += fmt.Sprintf("; %s ran %q", sessionName, command)
			}
			verdict.warnings = append(verdict.warnings, warning)
		}
	}
	verdict.strayFiles = onlyNewFiles(held)
	verdict.writers = describeWriters(held, runners)
	verdict.bySession = slices.ContainsFunc(held, func(change gitmark.Change) bool { return len(session.writers(change)) > 0 })
	if len(target.PassedFiles) > 0 {
		verdict.passed = true
		verdict.warnings = append(verdict.warnings, passedFilesWarning(target.PassedFiles, runners))
	}
	return verdict
}

// onlyNewFiles returns the files changes added to the working tree, none when a change did anything else.
func onlyNewFiles(changes []gitmark.Change) []string {
	var files []string
	for _, change := range changes {
		if len(change.Paths) == 0 || len(change.Added) != len(change.Paths) {
			return nil
		}
		files = append(files, change.Added...)
	}
	slices.Sort(files)
	return slices.Compact(files)
}

// sessionName is what a message calls the session that spawned the forks.
const sessionName = "the session"

// commandRunners returns the runner of each of audit's forks, whose commands are read in the same order.
// The session itself is the last one when it ran a command.
func commandRunners(audit *shuttleengine.ForkAudit, read []forkCommands, session forkCommands) []commandRunner {
	var runners []commandRunner
	for i, fork := range audit.Forks {
		runners = append(runners, commandRunner{name: reportName(fork), commands: read[i]})
	}
	if len(audit.ParentBashCommands) > 0 {
		runners = append(runners, commandRunner{name: sessionName, commands: session, session: true})
	}
	return runners
}

// passedFilesWarning words the warning about files, untracked files that came and went, and who may have made them.
func passedFilesWarning(files []string, runners []commandRunner) string {
	makers := slices.Clone(runners)
	for i := range makers {
		makers[i].commands = makers[i].commands.withoutRemovals()
	}
	return fmt.Sprintf("untracked file(s) came and went in the target around the forks, and none is left: %s (%s)",
		gitmark.NameSome(files), describeWriters([]gitmark.Change{{Paths: files}}, makers))
}

// maxRemovedFiles bounds the new files a way forward names in the command that removes them.
const maxRemovedFiles = 5

// wayForward words what the target holds after a violation and the way forward from it.
// It says when the target did not change, so the operator is never sent to undo a change nobody made.
// For a few new files or nested repositories and nothing else it gives the command that removes them.
// pushed reports whether a fork or subagent attempted a push outside a throwaway repository.
// The comparison does not cover such a push.
func (v targetVerdict) wayForward(pushed bool) string {
	isStray := len(v.strayFiles) > 0 && len(v.strayFiles) <= maxRemovedFiles
	if isStray && v.compared && len(v.edited) == 0 && !pushed {
		quoted := make([]string, len(v.strayFiles))
		for i, file := range v.strayFiles {
			quoted[i] = shell.Posix().Quote(file)
		}
		left := "only new untracked file(s) or nested repositories are left in the target"
		if len(v.unattributed) > 0 {
			left = "new untracked file(s) or nested repositories are left in the target, beside changes no fork command accounts for (" +
				strings.Join(v.unattributed, "; ") + ")"
		}
		return "way forward: " + left + "; unless someone needs them, remove them from its root with `rm -r -- " +
			strings.Join(quoted, " ") + "`, and resume the run"
	}
	if !v.compared || len(v.changed) > 0 || len(v.edited) > 0 {
		return "way forward: inspect the target's working tree, HEAD, branches, tags and remotes for what was changed there, undo it, and resume the run"
	}
	found := "no target change was found"
	switch {
	case len(v.unattributed) > 0:
		found = "no fork command accounts for these changes of the target: " + strings.Join(v.unattributed, "; ")
	case v.passed:
		found = "no target change is left"
	}
	if pushed {
		return found + "; way forward: check the remotes of the repository the push ran in for what it changed there, undo it, and resume the run"
	}
	return found + "; way forward: resume the run"
}

// judgeForks returns the audit's warnings, and the first violation of audit with its way forward when it holds one.
// Of several violations, the first in this order is returned:
// a fork's nested spawn call, a fork's write or edit call, a delegate's edit of the target;
// then a changed target, a push from a repository that is no throwaway one, and a named fork spawn.
// A delegate, a fresh subagent of the session or one under it, may spawn, take a name and write outside the target.
// The error carries no burler prefix.
func judgeForks(audit *shuttleengine.ForkAudit, countsToRunEnd bool) (warnings []string, violation error) {
	root := ""
	if audit.Target != nil {
		root = audit.Target.Root
	}
	read := make([]forkCommands, len(audit.Forks))
	for i, fork := range audit.Forks {
		read[i] = readForkCommands(fork.BashCommands, fork.RefusedBashCalls, root)
	}
	target := judgeTarget(audit, read, countsToRunEnd)
	forks, delegates := splitForks(audit.Forks)
	for _, delegate := range delegates {
		if len(delegate.TargetWritePaths) > 0 {
			target.edited = append(target.edited, fmt.Sprintf("subagent %q attempted to edit the target: %s", delegate.TranscriptPath, strings.Join(delegate.TargetWritePaths, ", ")))
		}
	}
	warnings = target.warnings
	// outsidePush names the first report that pushed outside a throwaway repository.
	// outsideCommand is the command it ran.
	outsidePush, outsideCommand := "", ""
	for i, fork := range audit.Forks {
		for _, push := range read[i].pushes {
			switch {
			case push.unplaced != "":
				warnings = append(warnings, fmt.Sprintf("%s attempted a git push (%q), and %s", reportName(fork), push.command, push.unplaced))
			case outsideCommand == "":
				outsidePush, outsideCommand = reportName(fork), push.command
			}
		}
	}
	broken := func(format string, args ...any) error {
		return fmt.Errorf(format+"; %s", append(args, target.wayForward(outsideCommand != ""))...)
	}

	for _, fork := range forks {
		if fork.AgentCalls > 0 {
			return warnings, broken("%s attempted %d nested spawn call(s) — forks cannot nest and must never spawn a fork or subagent, even when the attempt was denied", reportName(fork), fork.AgentCalls)
		}
	}
	for _, fork := range forks {
		if fork.WriteCalls > 0 {
			return warnings, broken("%s attempted %d write/edit tool call(s) — a fork must never mutate a file", reportName(fork), fork.WriteCalls)
		}
	}
	if len(target.edited) > 0 {
		return warnings, broken("%s — a subagent of a review must never change the target", strings.Join(target.edited, "; "))
	}
	if len(target.changed) > 0 {
		changers, rule := "fork(s) or subagent(s)", "neither may change the target"
		if target.bySession {
			changers, rule = "session, fork(s) or subagent(s)", "none may change the target while the forks run"
		}
		return warnings, broken("%s changed the target: %s (%s) — %s", changers, strings.Join(target.changed, "; "), target.writers, rule)
	}
	if outsideCommand != "" {
		return warnings, broken("%s attempted a git push outside a throwaway repository (%q) — neither a fork nor a subagent may push to a remote", outsidePush, outsideCommand)
	}
	if audit.NamedForkSpawns > 0 {
		return warnings, broken("%d fork(s) were spawned with a name — named forks silently lose inherited context, which is a silent quality-degradation defect, not an advisory", audit.NamedForkSpawns)
	}
	return warnings, nil
}

// unreturnedForkText ends the warning about a fork that gave no report.
const unreturnedForkText = "never returned a final report"

// IsUnreturnedForkWarning reports whether warning, one of an audit's warnings, says a fork never returned a final report.
func IsUnreturnedForkWarning(warning string) bool {
	return strings.HasSuffix(warning, unreturnedForkText)
}

// unreturnedForkWarnings returns one warning per fork of forks that never returned a final report.
// Such a fork is sloppiness, not a failure.
func unreturnedForkWarnings(forks []shuttleengine.ForkReport) []string {
	var warnings []string
	for _, fork := range forks {
		if !fork.ReportReturned {
			warnings = append(warnings, fmt.Sprintf("%s %s", reportName(fork), unreturnedForkText))
		}
	}
	return warnings
}

// auditFixRound checks the fork audit of a twill fixer that spawned self-check forks for wantN lenses.
// A fork violation is a hard error, wrapped with its way forward, which says when the target did not change.
// A fork count other than wantN, zero included, is a warning.
// The fix is already on disk; failing the half would redo a finished fix.
// It returns the warnings, beside a violation too, including one per fork that never returned a report.
// It also returns the audited fork count, which is 0 for a nil audit.
// A fresh subagent the fixer started to make its fixes writes on the fixer's behalf:
// it is no self-check fork, so this audit neither checks nor counts it.
// The same holds for whatever that subagent spawned.
// A name given to it is no named-fork violation.
func auditFixRound(audit *shuttleengine.ForkAudit, wantN int) (warnings []string, forks int, err error) {
	if audit == nil {
		return []string{fmt.Sprintf("twill fixer spawned 0 fork(s) for %d lens(es)", wantN)}, 0, nil
	}
	selfCheck := *audit
	selfCheck.Forks, _ = splitForks(audit.Forks)
	forks = len(selfCheck.Forks)
	// The fixer commits its judged findings after its forks, so a change by the end of its run is not theirs.
	judged, violation := judgeForks(&selfCheck, false)
	if forks != wantN {
		warnings = append(warnings, fmt.Sprintf("twill fixer spawned %d fork(s) for %d lens(es)", forks, wantN))
	}
	warnings = append(warnings, judged...)
	warnings = append(warnings, unreturnedForkWarnings(selfCheck.Forks)...)
	if violation != nil {
		return warnings, forks, fmt.Errorf("burler: twill fixer %w", violation)
	}
	return warnings, forks, nil
}
