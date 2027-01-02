// cluster_test.go tests the cluster-round and fix-round fork audits, violations and warnings alike,
// including a fresh subagent, which neither audit counts and only the cluster-round audit checks,
// and the pushes read from a fork's Bash commands.

package burlerengine

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitmark"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// cleanFork returns a ForkReport that breaks no cluster-audit rule.
func cleanFork(path string) shuttleengine.ForkReport {
	return shuttleengine.ForkReport{
		TranscriptPath: path,
		ReportReturned: true,
	}
}

// forkRunning returns a clean ForkReport that ran commands.
func forkRunning(path string, commands ...string) shuttleengine.ForkReport {
	fork := cleanFork(path)
	fork.BashCommands = commands
	return fork
}

const (
	// revertWayForward is a fork-audit halt's way forward when a fork may have changed the target.
	revertWayForward = "way forward: inspect the target's working tree, HEAD, branches, tags and remotes for what was changed there, undo it, and resume the run"
	// untouchedWayForward is a fork-audit halt's way forward when the target did not change.
	untouchedWayForward = "no target change was found; way forward: resume the run"
	// untouchedPushWayForward is the way forward after a push that left the target unchanged.
	untouchedPushWayForward = "no target change was found; way forward: check the remotes of the repository the push ran in for what it changed there, undo it, and resume the run"
)

func TestAuditClusterRound(t *testing.T) {
	tiergate.Require(t, 0)
	headMoved := gitmark.Change{What: "HEAD moved from task at 1 to task at 2", Head: true}
	notesWritten := gitmark.Change{What: "the working tree changed: internal/notes.md", Paths: []string{"internal/notes.md"}}
	branchMade := gitmark.Change{What: "branch probe was created at 1", Ref: "refs/heads/probe"}
	sideMade := gitmark.Change{What: "branch side was created at 1", Ref: "refs/heads/side"}
	gluedBranchMade := gitmark.Change{What: "branch glued was created at 1", Ref: "refs/heads/glued"}
	joinedMade := gitmark.Change{What: "branch joined was created at 1", Ref: "refs/heads/joined"}
	trackedMade := gitmark.Change{What: "branch tracked was created at 1", Ref: "refs/heads/tracked"}
	copiedMade := gitmark.Change{What: "branch copied was created at 1", Ref: "refs/heads/copied"}
	longMade := gitmark.Change{What: "branch long was created at 1", Ref: "refs/heads/long"}
	orphanMade := gitmark.Change{What: "branch orphaned was created at 1", Ref: "refs/heads/orphaned"}
	tagMade := gitmark.Change{What: "tag v1.0 was created at 1", Ref: "refs/tags/v1.0"}
	gluedTagMade := gitmark.Change{What: "tag v1.1 was created at 1", Ref: "refs/tags/v1.1"}
	stashed := gitmark.Change{What: "the stash was created at 1", Ref: "refs/stash"}
	const unattributed = " while the forks ran, and no fork command accounts for it"
	heldMade := gitmark.Change{What: branchMade.What, Ref: branchMade.Ref, CheckedOut: true}
	tests := []struct {
		name  string
		forks []shuttleengine.ForkReport
		// session holds the Bash commands of the session itself.
		session []string
		// sessionRefused holds the indexes into session of the calls a hook refused.
		sessionRefused []int
		// target is what became of the target;
		// nil stands for one that was compared and did not change.
		target *shuttleengine.ForkTarget
		// noAudit runs the case on a nil audit, and unrecorded on an audit with no comparison of the target.
		noAudit, unrecorded bool
		namedForkSpawns     int
		wantN               int
		// wantErr is text the error must hold, empty for a round that stands.
		wantErr   string
		wantErrIs error
		// wantWarnings are the audit's warnings;
		// a case that also wants an error checks them only when it names some.
		wantWarnings []string
		// fix runs the case through the fix-round audit,
		// and wantForks is the fork count that audit must report.
		fix       bool
		wantForks int
		// wantWayForward is the text a violation's error ends with.
		wantWayForward string
	}{
		{name: "fix: exact count is clean", forks: []shuttleengine.ForkReport{cleanFork("a"), cleanFork("b")}, wantN: 2, fix: true, wantForks: 2},
		{name: "fix: a nil audit is a count warning", noAudit: true, wantN: 2, wantWarnings: []string{"twill fixer spawned 0 fork(s) for 2 lens(es)"}, fix: true},
		{name: "fix: no forks is a count warning alone", unrecorded: true, wantN: 2, wantWarnings: []string{"twill fixer spawned 0 fork(s) for 2 lens(es)"}, fix: true},
		{name: "fix: fewer forks than lenses is a count warning", forks: []shuttleengine.ForkReport{cleanFork("a")}, wantN: 3, wantWarnings: []string{"twill fixer spawned 1 fork(s) for 3 lens(es)"}, fix: true, wantForks: 1},
		{name: "fix: more forks than lenses is a count warning", forks: []shuttleengine.ForkReport{cleanFork("a"), cleanFork("b")}, wantN: 1, wantWarnings: []string{"twill fixer spawned 2 fork(s) for 1 lens(es)"}, fix: true, wantForks: 2},
		{
			name:         "fix: a report not returned is a warning",
			forks:        []shuttleengine.ForkReport{cleanFork("a"), {TranscriptPath: "b"}},
			wantN:        2,
			wantWarnings: []string{`fork "b" never returned a final report`},
			fix:          true, wantForks: 2,
		},
		{
			name:    "fix: a write call in a fork is the twill fixer violation",
			forks:   []shuttleengine.ForkReport{cleanFork("a"), {TranscriptPath: "b", ReportReturned: true, WriteCalls: 2}},
			wantN:   2,
			wantErr: `twill fixer fork "b" attempted 2 write/edit tool call(s)`,
			fix:     true, wantWayForward: untouchedWayForward,
		},
		{
			name:    "fix: a nested spawn beside a changed target keeps the revert way forward",
			forks:   []shuttleengine.ForkReport{{TranscriptPath: "a", ReportReturned: true, AgentCalls: 1}},
			target:  &shuttleengine.ForkTarget{Changes: []gitmark.Change{headMoved}},
			wantN:   1,
			wantErr: `twill fixer fork "a" attempted 1 nested spawn call(s)`,
			fix:     true, wantWayForward: revertWayForward,
		},
		{
			name:    "fix: a target that changed under the forks is the twill fixer violation",
			forks:   []shuttleengine.ForkReport{cleanFork("a")},
			target:  &shuttleengine.ForkTarget{Changes: []gitmark.Change{headMoved}},
			wantN:   1,
			wantErr: "twill fixer fork(s) or subagent(s) changed the target: " + headMoved.What,
			fix:     true, wantWayForward: revertWayForward,
		},
		{
			name:         "fix: the fixer's own later commit is no change of its forks",
			forks:        []shuttleengine.ForkReport{cleanFork("a")},
			target:       &shuttleengine.ForkTarget{EndUnmarked: true, ChangesByRunEnd: []gitmark.Change{headMoved}},
			wantN:        1,
			wantWarnings: []string{"the target was not compared: its git state was not recorded when the forks finished, and the session's own later changes hide theirs"},
			fix:          true, wantForks: 1,
		},
		{
			name:  "fix: a fresh subagent that wrote and pushed is neither a violation nor a fork",
			forks: []shuttleengine.ForkReport{cleanFork("a"), {TranscriptPath: "fresh", WriteCalls: 5, BashCommands: []string{"git push"}, FreshSubagent: true}, cleanFork("b")},
			wantN: 2, fix: true, wantForks: 2,
		},
		{
			name: "fix: the forks under a fresh subagent are neither violations nor self-check forks",
			forks: []shuttleengine.ForkReport{
				cleanFork("a"),
				{TranscriptPath: "deeper", WriteCalls: 1, SpawnerTranscriptPath: "nested"},
				{TranscriptPath: "fresh", AgentCalls: 1, FreshSubagent: true},
				{TranscriptPath: "nested", AgentCalls: 1, WriteCalls: 1, SpawnerTranscriptPath: "fresh"},
				cleanFork("b"),
			},
			wantN: 2, fix: true, wantForks: 2,
		},
		{
			name: "fix: a push by a fresh subagent a self-check fork spawned is checked like the fork",
			forks: []shuttleengine.ForkReport{
				cleanFork("a"),
				{TranscriptPath: "fresh", BashCommands: []string{"git push origin main"}, FreshSubagent: true, SpawnerTranscriptPath: "a"},
			},
			wantN:   1,
			wantErr: `twill fixer subagent "fresh" attempted a git push`,
			fix:     true, wantWayForward: untouchedPushWayForward,
		},
		{
			name:            "fix: a named fork spawn is the twill fixer violation",
			forks:           []shuttleengine.ForkReport{cleanFork("a")},
			namedForkSpawns: 1,
			wantN:           1,
			wantErr:         "twill fixer 1 fork(s) were spawned with a name",
			fix:             true, wantWayForward: untouchedWayForward,
		},
		{name: "exact N passes clean", forks: []shuttleengine.ForkReport{cleanFork("a"), cleanFork("b")}, wantN: 2},
		{name: "nil audit", noAudit: true, wantN: 3, wantErr: "requested 3, spawned 0", wantErrIs: ErrClusterForksMissing},
		{name: "zero forks against a positive want", wantN: 2, wantErr: "requested 2, spawned 0", wantErrIs: ErrClusterForksMissing},
		{name: "shortfall", forks: []shuttleengine.ForkReport{cleanFork("a")}, wantN: 3, wantErr: "requested 3, spawned 1", wantErrIs: ErrClusterForksMissing},
		{name: "overshoot", forks: []shuttleengine.ForkReport{cleanFork("a"), cleanFork("b")}, wantN: 1, wantErr: "requested 1, spawned 2", wantErrIs: ErrClusterForksMissing},
		{
			name: "a fresh subagent and what it spawned are no fork reviewers and break no fork's rule",
			forks: []shuttleengine.ForkReport{
				cleanFork("a"),
				{TranscriptPath: "fresh", FreshSubagent: true, AgentCalls: 1, WriteCalls: 1, WritePaths: []string{"/tmp/notes.md"}},
				{TranscriptPath: "nested", SpawnerTranscriptPath: "fresh"},
				cleanFork("b"),
			},
			wantN: 2,
		},
		{
			name:      "a fresh subagent does not stand in for a missing fork",
			forks:     []shuttleengine.ForkReport{cleanFork("a"), {TranscriptPath: "fresh", ReportReturned: true, FreshSubagent: true}},
			wantN:     2,
			wantErr:   "requested 2, spawned 1",
			wantErrIs: ErrClusterForksMissing,
		},
		{
			name: "a fresh subagent's edit of the target is a hard error, also when the comparison found no change",
			forks: []shuttleengine.ForkReport{
				cleanFork("a"),
				{TranscriptPath: "fresh", FreshSubagent: true, WriteCalls: 1, TargetWritePaths: []string{"internal/notes.md"}},
			},
			wantN:          1,
			wantErr:        `subagent "fresh" attempted to edit the target: internal/notes.md`,
			wantWayForward: revertWayForward,
		},
		{
			name: "a fresh subagent's shell write into the target is a hard error",
			forks: []shuttleengine.ForkReport{
				cleanFork("a"),
				{TranscriptPath: "fresh", FreshSubagent: true, BashCommands: []string{"echo x > internal/notes.md"}},
			},
			target:         &shuttleengine.ForkTarget{Changes: []gitmark.Change{notesWritten}},
			wantN:          1,
			wantErr:        notesWritten.What + ` (subagent "fresh" ran "echo x > internal/notes.md")`,
			wantWayForward: revertWayForward,
		},
		{
			name:      "a wrong count still warns of an unplaced push and a report not returned",
			forks:     []shuttleengine.ForkReport{forkRunning("a", "git -C $d push origin main"), {TranscriptPath: "b"}},
			wantN:     3,
			wantErr:   "requested 3, spawned 2",
			wantErrIs: ErrClusterForksMissing,
			wantWarnings: []string{
				`fork "a" attempted a git push ("git -C $d push origin main"), and the audit cannot tell which repository it ran in`,
				`fork "b" never returned a final report`,
			},
		},
		{
			name:    "agent call in fork is a hard error even when denied",
			forks:   []shuttleengine.ForkReport{cleanFork("a"), {TranscriptPath: "b", ReportReturned: true, AgentCalls: 1}},
			wantN:   2,
			wantErr: "nested spawn call",
		},
		{
			name:    "write call in fork",
			forks:   []shuttleengine.ForkReport{cleanFork("a"), {TranscriptPath: "b", ReportReturned: true, WriteCalls: 2}},
			wantN:   2,
			wantErr: "write/edit tool call",
		},
		{
			name:  "a commit in a directory held in a variable the audit cannot read stands when the target did not change",
			forks: []shuttleengine.ForkReport{forkRunning("a", "for d in .scratch/r; do git init $d && git -C $d commit --allow-empty -m x; done")},
			wantN: 1,
		},
		{
			name: "a push between two throwaway repositories after ln stands when the target did not change",
			forks: []shuttleengine.ForkReport{forkRunning("a",
				"mkdir -p .scratch/exp2 && git init -q .scratch/exp2/r && git init -q --bare .scratch/exp2/o.git && ln -s o.git .scratch/exp2/link.git && git -C .scratch/exp2/r remote add origin ../link.git && git -C .scratch/exp2/r push origin HEAD",
			)},
			wantN: 1,
		},
		{
			name:           "a changed target names every change",
			forks:          []shuttleengine.ForkReport{forkRunning("a", "git status")},
			target:         &shuttleengine.ForkTarget{Changes: []gitmark.Change{headMoved, {What: "the index changed"}}},
			wantN:          1,
			wantErr:        "fork(s) or subagent(s) changed the target: " + headMoved.What + "; the index changed",
			wantWayForward: revertWayForward,
		},
		{
			name: "a changed file names each fork and command that wrote it",
			forks: []shuttleengine.ForkReport{
				forkRunning("a", "echo x > .scratch/trial-a/notes.md", "cp internal/notes.md .scratch/trial-a/", "cat notes.md",
					"mv .scratch/trial-a/notes.md /work/tree/"),
				forkRunning("b", "ls", "cd internal && echo x > notes.md"),
				forkRunning("c", "(echo x > notes.md)", "echo x >| notes.md", "chmod -x notes.md", "chmod --reference=r notes.md",
					"sed -i.pre s/a/b/ notes.md", `echo x > "report (1)"`),
			},
			target: &shuttleengine.ForkTarget{Root: "/work/tree", Changes: []gitmark.Change{
				notesWritten, {What: "the working tree changed: report (1)", Paths: []string{"report (1)"}},
			}},
			wantN: 3,
			wantErr: notesWritten.What + `; the working tree changed: report (1) (fork "a" ran "mv .scratch/trial-a/notes.md /work/tree/"; ` +
				`fork "b" ran "cd internal && echo x > notes.md"; ` +
				`fork "c" ran "(echo x > notes.md)"; fork "c" ran "echo x >| notes.md"; fork "c" ran "chmod -x notes.md"; ` +
				`fork "c" ran "chmod --reference=r notes.md"; fork "c" ran "sed -i.pre s/a/b/ notes.md"; ` +
				`fork "c" ran "echo x > \"report (1)\"") — `,
			wantWayForward: revertWayForward,
		},
		{
			name: "a changed path no command accounts for is reported beside the one a command wrote",
			forks: []shuttleengine.ForkReport{
				forkRunning("a", "cd internal && echo x > notes.md"),
				forkRunning("b", "go generate ./...", "git add -A", "git read-tree HEAD"),
			},
			target: &shuttleengine.ForkTarget{Changes: []gitmark.Change{
				{What: "the working tree changed: internal/notes.md, internal/made.go", Paths: []string{"internal/notes.md", "internal/made.go"}},
			}},
			wantN: 2,
			wantErr: `(fork "a" ran "cd internal && echo x > notes.md"; no fork command and no file write of the session ` +
				`is seen to account for this: the change of internal/made.go; read the transcripts of: fork "a", fork "b") — `,
			wantWayForward: revertWayForward,
		},
		{
			name: "a stray file named like a file descriptor names each command whose quoted redirect made it and how to remove it",
			forks: []shuttleengine.ForkReport{
				forkRunning("a", `bash -c "echo x >\&2"`, `out="$(go vet ./x 2>\&2)"`, `awk '{print > "&2"}' f`, "bash <<'E'\necho x > '&2'\nE",
					`bash -c "echo x > './&2'"`, `bash -c 'echo x >./\&2'`),
				forkRunning("b", "echo x >&2", "bash -c 'echo x >&2'", `bash -c "echo x > '.scratch/t/&2'"`, `rg "a -> '&2'" f`, `bash -c "grep 'x>' t/&2"`),
			},
			target: &shuttleengine.ForkTarget{Changes: []gitmark.Change{
				{What: "the working tree changed: &2", Paths: []string{"&2"}, Added: []string{"&2"}},
			}},
			wantN: 2,
			wantErr: `&2 (fork "a" ran "bash -c \"echo x >\\&2\""; fork "a" ran "out=\"$(go vet ./x 2>\\&2)\""; ` +
				`fork "a" ran "awk '{print > \"&2\"}' f"; fork "a" ran "bash <<'E'\necho x > '&2'\nE"; ` +
				`fork "a" ran "bash -c \"echo x > './&2'\""; fork "a" ran "bash -c 'echo x >./\\&2'") — `,
			wantWayForward: "way forward: only new untracked file(s) or nested repositories are left in the target; unless someone needs them, remove them from its root with `rm -r -- '&2'`, and resume the run",
		},
		{
			name: "a moved HEAD names each fork whose git command can move it and ran",
			forks: []shuttleengine.ForkReport{
				{TranscriptPath: "a", ReportReturned: true, BashCommands: []string{"git commit -m a", "git commit -m a"}, RefusedBashCalls: []int{0}},
				forkRunning("b", "git stash list", "git -C .scratch/gitcheck-b commit -m x", "git add -A", "git commit -m b",
					"git stash pop", "git stash branch side"),
				{TranscriptPath: "r", ReportReturned: true, BashCommands: []string{"git commit -m r"}, RefusedBashCalls: []int{0}},
			},
			target:         &shuttleengine.ForkTarget{Changes: []gitmark.Change{headMoved}},
			wantN:          3,
			wantErr:        headMoved.What + ` (fork "a" ran "git commit -m a"; fork "b" ran "git commit -m b"; fork "b" ran "git stash branch side") — `,
			wantWayForward: revertWayForward,
		},
		{
			name: "a changed file no command accounts for names every transcript by its kind",
			forks: []shuttleengine.ForkReport{
				forkRunning("a", "make", "go test ./x 2>&1", "sed -i s/a/b/ f", "chmod 644 g", "cp y internal/", "mv y internal/", "sed -i.safe s/a/b/ h"),
				{TranscriptPath: "fresh", FreshSubagent: true},
				cleanFork("b"),
			},
			target: &shuttleengine.ForkTarget{Changes: []gitmark.Change{
				{What: "the working tree changed: 1, b, 644, internal/other.go", Paths: []string{"1", "b", "644", "internal/other.go"}},
			}},
			wantN:          2,
			wantErr:        `account for this: the change of 1, b, 644, internal/other.go; read the transcripts of: fork "a", subagent "fresh", fork "b") — `,
			wantWayForward: revertWayForward,
		},
		{
			name:           "a change the session's own command made is named as the session's",
			forks:          []shuttleengine.ForkReport{forkRunning("a", "git status")},
			session:        []string{"echo x > internal/notes.md"},
			target:         &shuttleengine.ForkTarget{Changes: []gitmark.Change{notesWritten}},
			wantN:          1,
			wantErr:        "session, fork(s) or subagent(s) changed the target: " + notesWritten.What + ` (the session ran "echo x > internal/notes.md")`,
			wantWayForward: revertWayForward,
		},
		{
			name:           "a session command that undid a change does not account for it",
			forks:          []shuttleengine.ForkReport{forkRunning("a", "go run ./fix")},
			session:        []string{"git checkout -- internal/notes.md"},
			target:         &shuttleengine.ForkTarget{Changes: []gitmark.Change{notesWritten}},
			wantN:          1,
			wantErr:        `(the session ran "git checkout -- internal/notes.md"; no fork command and no file write of the session is seen to account for this: the change of internal/notes.md; read the transcripts of: fork "a", the session) — `,
			wantWayForward: revertWayForward,
		},
		{
			name:    "untracked files that came and went are a warning that names their makers and no removal",
			forks:   []shuttleengine.ForkReport{forkRunning("a", "echo x > f")},
			session: []string{"rm '&2' f 2>/dev/null", "echo x > g", "touch '&2'", "mv f elsewhere/"}, sessionRefused: []int{2},
			target: &shuttleengine.ForkTarget{PassedFiles: []string{"&2", "f", "g"}},
			wantN:  1,
			wantWarnings: []string{`untracked file(s) came and went in the target around the forks, and none is left: &2, f, g ` +
				`(fork "a" ran "echo x > f"; the session ran "echo x > g"; no fork command and no file write of the session ` +
				`is seen to account for this: the change of &2; read the transcripts of: fork "a", the session)`},
		},
		{
			name:         "a shared branch the session's own command made is named as the session's",
			forks:        []shuttleengine.ForkReport{cleanFork("a")},
			session:      []string{"git branch probe"},
			target:       &shuttleengine.ForkTarget{Changes: []gitmark.Change{branchMade}},
			wantN:        1,
			wantWarnings: []string{branchMade.What + unattributed + `; the session ran "git branch probe"`},
		},
		{
			name:           "a target that changed by the end of a review whose forks' end was not marked is a hard error",
			forks:          []shuttleengine.ForkReport{cleanFork("a")},
			target:         &shuttleengine.ForkTarget{EndUnmarked: true, ChangesByRunEnd: []gitmark.Change{headMoved}},
			wantN:          1,
			wantErr:        headMoved.What,
			wantWayForward: revertWayForward,
		},
		{
			name:           "a shared branch and stash a fork's commands write are changes of the fork",
			forks:          []shuttleengine.ForkReport{forkRunning("a", "git branch probe", "git stash")},
			target:         &shuttleengine.ForkTarget{Changes: []gitmark.Change{branchMade, stashed}},
			wantN:          1,
			wantErr:        branchMade.What + "; " + stashed.What,
			wantWayForward: revertWayForward,
		},
		{
			name:         "a shared branch and stash no fork wrote are another session's",
			forks:        []shuttleengine.ForkReport{forkRunning("a", "git branch --list probe", "git stash list", "git log probe", "git -C .scratch/r branch probe")},
			target:       &shuttleengine.ForkTarget{Changes: []gitmark.Change{branchMade, stashed}},
			wantN:        1,
			wantWarnings: []string{branchMade.What + unattributed, stashed.What + unattributed},
		},
		{
			name:           "a ref written by its full name is a change of the fork",
			forks:          []shuttleengine.ForkReport{forkRunning("a", "git update-ref refs/heads/probe HEAD")},
			target:         &shuttleengine.ForkTarget{Changes: []gitmark.Change{branchMade}},
			wantN:          1,
			wantErr:        branchMade.What,
			wantWayForward: revertWayForward,
		},
		{
			name:           "a tag written behind a cluster of short options is a change of the fork",
			forks:          []shuttleengine.ForkReport{forkRunning("a", `git tag -am "release" v1.0`, "git tag -mam v1.1")},
			target:         &shuttleengine.ForkTarget{Changes: []gitmark.Change{tagMade, gluedTagMade}},
			wantN:          1,
			wantErr:        tagMade.What + "; " + gluedTagMade.What,
			wantWayForward: revertWayForward,
		},
		{
			name: "a branch a clustered, glued or long option names is a change of the fork",
			forks: []shuttleengine.ForkReport{forkRunning("a",
				"git switch -qc probe", "git worktree add -fb side .scratch/w",
				"git switch -cglued", "git worktree add -fbjoined .scratch/j",
				"git switch -tdirect -c tracked", "git branch -qc old copied",
				"git switch --create long", "git checkout --orphan=orphaned")},
			target: &shuttleengine.ForkTarget{Changes: []gitmark.Change{branchMade, sideMade, gluedBranchMade, joinedMade, trackedMade, copiedMade, longMade, orphanMade}},
			wantN:  1,
			wantErr: strings.Join([]string{
				branchMade.What, sideMade.What, gluedBranchMade.What, joinedMade.What, trackedMade.What, copiedMade.What, longMade.What, orphanMade.What,
			}, "; "),
			wantWayForward: revertWayForward,
		},
		{
			name:           "a ref written through a variable in the target is a change of the fork",
			forks:          []shuttleengine.ForkReport{forkRunning("a", "b=probe; git branch $b")},
			target:         &shuttleengine.ForkTarget{Changes: []gitmark.Change{branchMade}},
			wantN:          1,
			wantErr:        branchMade.What,
			wantWayForward: revertWayForward,
		},
		{
			name:           "a checked-out branch a worktree add derives from its path is a change of the fork",
			forks:          []shuttleengine.ForkReport{forkRunning("a", `git worktree add --lock --reason "- held" .scratch/probe`)},
			target:         &shuttleengine.ForkTarget{Changes: []gitmark.Change{heldMade}},
			wantN:          1,
			wantErr:        branchMade.What,
			wantWayForward: revertWayForward,
		},
		{
			name:   "a checked-out branch no fork writes is its worktree's own",
			forks:  []shuttleengine.ForkReport{forkRunning("a", "git fetch origin probe", "git worktree add --detach .scratch/w probe", "git worktree add -fd .scratch/probe")},
			target: &shuttleengine.ForkTarget{Changes: []gitmark.Change{heldMade}},
			wantN:  1,
		},
		{
			name: "a checked-out branch only read, or named outside the target, is its worktree's own",
			forks: []shuttleengine.ForkReport{forkRunning("a",
				"git -C $d branch -f probe", "git tag x probe", "git branch other probe", "git checkout probe -- a.go",
				"git init .scratch/r && git -C .scratch/r push ../o.git probe")},
			target: &shuttleengine.ForkTarget{Changes: []gitmark.Change{heldMade}},
			wantN:  1,
		},
		{
			name: "a push of every ref between throwaway repositories and a fetch through a variable warn only",
			forks: []shuttleengine.ForkReport{forkRunning("a",
				"git init .scratch/r && git -C .scratch/r push --mirror origin", `git fetch origin "$b"`)},
			target:       &shuttleengine.ForkTarget{Changes: []gitmark.Change{branchMade}},
			wantN:        1,
			wantWarnings: []string{branchMade.What + unattributed},
		},
		{
			name:           "a push of every ref from a clone of the target is a change of the fork",
			forks:          []shuttleengine.ForkReport{forkRunning("a", "git clone . .scratch/c && git -C .scratch/c push --mirror origin")},
			target:         &shuttleengine.ForkTarget{Changes: []gitmark.Change{branchMade}},
			wantN:          1,
			wantErr:        branchMade.What,
			wantWayForward: revertWayForward,
		},
		{
			name:         "a stash in a directory the audit cannot read warns only",
			forks:        []shuttleengine.ForkReport{forkRunning("a", "git -C $d stash")},
			target:       &shuttleengine.ForkTarget{Changes: []gitmark.Change{stashed}},
			wantN:        1,
			wantWarnings: []string{stashed.What + unattributed},
		},
		{
			name:           "a nested spawn beside another fork's push names the push",
			forks:          []shuttleengine.ForkReport{{TranscriptPath: "a", ReportReturned: true, AgentCalls: 1}, forkRunning("b", "git push origin main")},
			wantN:          2,
			wantErr:        "nested spawn call",
			wantWayForward: untouchedPushWayForward,
		},
		{
			name:         "a target that was never recorded is a warning",
			forks:        []shuttleengine.ForkReport{cleanFork("a")},
			unrecorded:   true,
			wantN:        1,
			wantWarnings: []string{"the target was not compared: its git state was not recorded before the forks started"},
		},
		{
			name:         "a point that could not be compared is a warning",
			forks:        []shuttleengine.ForkReport{cleanFork("a")},
			target:       &shuttleengine.ForkTarget{Uncompared: []string{"the head of branch task on origin: no route"}},
			wantN:        1,
			wantWarnings: []string{"the target was not wholly compared: the head of branch task on origin: no route"},
		},
		{
			name:           "a push from the target is a hard error",
			forks:          []shuttleengine.ForkReport{cleanFork("a"), forkRunning("b", "git push origin main")},
			wantN:          2,
			wantErr:        `fork "b" attempted a git push outside a throwaway repository ("git push origin main")`,
			wantWayForward: untouchedPushWayForward,
		},
		{
			name:         "a push the audit cannot place is a warning",
			forks:        []shuttleengine.ForkReport{forkRunning("a", "git -C $d push origin main")},
			wantN:        1,
			wantWarnings: []string{`fork "a" attempted a git push ("git -C $d push origin main"), and the audit cannot tell which repository it ran in`},
		},
		{name: "named spawns", forks: []shuttleengine.ForkReport{cleanFork("a")}, namedForkSpawns: 1, wantN: 1, wantErr: "spawned with a name"},
		{
			name:         "report not returned is a warning, not a failure",
			forks:        []shuttleengine.ForkReport{cleanFork("a"), {TranscriptPath: "b"}},
			wantN:        2,
			wantWarnings: []string{`fork "b" never returned a final report`},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var audit *shuttleengine.ForkAudit
			if !tt.noAudit {
				audit = &shuttleengine.ForkAudit{Forks: tt.forks, NamedForkSpawns: tt.namedForkSpawns, ParentBashCommands: tt.session, ParentRefusedBashCalls: tt.sessionRefused, Target: tt.target}
				if tt.target == nil && !tt.unrecorded {
					audit.Target = &shuttleengine.ForkTarget{}
				}
			}
			var warnings []string
			var err error
			if tt.fix {
				var forks int
				warnings, forks, err = auditFixRound(audit, tt.wantN)
				if tt.wantErr == "" && forks != tt.wantForks {
					t.Errorf("auditFixRound() forks = %d; want %d", forks, tt.wantForks)
				}
			} else {
				warnings, err = auditClusterRound(audit, tt.wantN)
			}

			if tt.wantErr != "" {
				if err == nil {
					t.Fatalf("audit error = nil; want one containing %q", tt.wantErr)
				}
				if !strings.HasPrefix(err.Error(), "burler: ") || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("audit error = %q; want a burler: error containing %q", err, tt.wantErr)
				}
				if tt.wantWayForward != "" && !strings.HasSuffix(err.Error(), "; "+tt.wantWayForward) {
					t.Errorf("audit error = %q; want it to end with %q", err, tt.wantWayForward)
				}
				if tt.wantErrIs != nil && !errors.Is(err, tt.wantErrIs) {
					t.Errorf("errors.Is(%v, %v) = false; want true", err, tt.wantErrIs)
				}
				if tt.wantWarnings != nil && !slices.Equal(warnings, tt.wantWarnings) {
					t.Errorf("audit warnings beside the error = %q; want %q", warnings, tt.wantWarnings)
				}
				return
			}
			if err != nil {
				t.Fatalf("audit error = %v; want nil", err)
			}
			if !slices.Equal(warnings, tt.wantWarnings) {
				t.Errorf("audit warnings = %q; want %q", warnings, tt.wantWarnings)
			}
		})
	}
}

func TestReadForkCommandsNotesEachPushThatMayLeaveTheThrowawayRepositories(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		passes   = "passes"
		outside  = "outside"
		unplaced = "unplaced"
	)
	tests := []struct {
		name     string
		commands []string
		want     string
	}{
		{"plain push", []string{"git push"}, outside},
		{"push by a path to git, after a chain", []string{"cd internal/burler && /usr/bin/git push origin main"}, outside},
		{"push on a later line", []string{"git status\ngit push"}, outside},
		{"push behind global options", []string{"git -c user.name='A B' --namespace ns push"}, outside},
		{"push in a substitution", []string{"out=$(git push origin main 2>&1)"}, outside},
		{"push closed by a parenthesis", []string{"(git push)"}, outside},
		{"push behind a condition and an assignment", []string{"if GIT_TRACE=1 git push; then :; fi"}, outside},
		{"push over a continued line", []string{"git \\\npush"}, outside},
		{"push after an escaped apostrophe", []string{`echo it\'s; git push`}, outside},
		{"push after an apostrophe in a comment", []string{"# don't\ngit push"}, outside},
		{"push from a named directory", []string{"git -C /srv/target push /tmp/r main"}, outside},
		{"push from a sibling sharing a created name", []string{"git init /tmp/r", "git -C /tmp/r2 push"}, outside},
		{"push from a worktree the target added under .scratch", []string{"git worktree add .scratch/w", "git -C .scratch/w push origin HEAD"}, outside},
		{"push after git init of the starting directory", []string{"git init && git push"}, outside},
		{"push after git init above the starting directory", []string{"git init .. && git -C .. push"}, outside},

		{"no push", []string{"git log --grep push; git help push; git push --help; git stash push; echo git push"}, passes},
		{"push from a repository made under .scratch", []string{"git init /wt/.scratch/gitcheck-x && git -C /wt/.scratch/gitcheck-x push origin main"}, passes},
		{"push from a directory under .scratch", []string{"git -C /wt/.scratch/gitcheck-x push origin main"}, unplaced},
		{"push from the scratch directory", []string{"cd .scratch && git push origin HEAD"}, unplaced},
		{"push after a group that holds a cd", []string{"(true; cd .scratch/r; git init); git push origin main"}, unplaced},
		{"push behind a wrapper", []string{"timeout 60 git push origin main"}, unplaced},
		{"push in the code a shell is given", []string{"bash -c 'git push'"}, unplaced},
		{"push in a substitution after another word", []string{"echo $(git push)"}, unplaced},
		{"push in a quoted substitution that opens a word", []string{`out="$(git push origin main 2>&1)"`}, unplaced},
		{"push after a cd into a created repository", []string{"git init /tmp/r && cd /tmp/r && git push ../o main"}, passes},
		{"push after git init inside a cd", []string{"cd /tmp/r && git init && git push"}, passes},
		{"push from a clone in its derived directory", []string{"cd /tmp/p && git clone ../b/src.git && git -C src push origin HEAD"}, passes},
		{"push from a worktree of a created repository", []string{"git init /tmp/r", "git -C /tmp/r worktree add -b br /tmp/w", "git -C /tmp/w push origin br"}, passes},
		{"push from a repository git init makes behind a cluster", []string{"git init -qb main /tmp/r && git -C /tmp/r push ../o main"}, passes},
		{"push to a file URL", []string{"git init /tmp/r", "git -C /tmp/r push file:///tmp/o main"}, passes},
		{"push after a bare cd and an anchored one", []string{"git init /tmp/r && cd && cd /tmp/r && git push"}, passes},

		{"push from a directory held in a variable", []string{"d=.scratch/r; git init $d; git -C $d push origin main"}, unplaced},
		{"push after a cd into a variable", []string{"cd $S && git push"}, unplaced},
		{"push after a bare cd", []string{"cd && git push"}, unplaced},
		{"push after a cd inside a subshell", []string{"(cd .scratch/r; git push)"}, unplaced},
		{"push under --git-dir", []string{"git --git-dir=.scratch/r/.git push origin main"}, unplaced},
		{"push under --work-tree as a separate word", []string{"git --work-tree x push"}, unplaced},
		{"push under GIT_DIR", []string{"GIT_DIR=.scratch/r/.git git push"}, unplaced},
		{"push from a throwaway repository to a URL", []string{"git init .scratch/r && git -C .scratch/r push https://example.org/r.git main"}, unplaced},
		{"push from a throwaway repository to a host", []string{"git init .scratch/r && git -C .scratch/r push --repo=git@example.org:r.git"}, unplaced},

		{"here-document read as data", []string{"cat <<EOF > notes.txt\ndon't\ngit push\nEOF\ngit status"}, passes},
		{"tab-indented here-document", []string{"cat <<-E\n\tgit push\n\tE"}, passes},
		{"two here-documents on one line", []string{"cat <<A - <<B\ngit push\nA\ngit push\nB"}, passes},
		{"substitution in a quoted here-document", []string{"cat <<'E'\n$(:; git push)\nE"}, passes},
		{"directory argument . runs no here-document", []string{"find . -name x\ncat <<E\ngit push\nE"}, passes},
		{"push after a here-document's end line", []string{"cat <<E\ngit status\nE\ngit push"}, outside},
		{"here-document fed to bash", []string{"bash <<'E'\ngit push\nE"}, unplaced},
		{"here-document piped into a shell on a later line", []string{"cat <<E |\ngit push\nE\nsh"}, unplaced},
		{"here-document fed to an unreadable command", []string{"$SHELL <<E\ngit push\nE"}, unplaced},
		{"here-document fed to a shell sudo starts", []string{"sudo -s <<E\ngit push\nE"}, unplaced},
		{"here-document written into a shell's process substitution", []string{"cat <<E > >(bash)\ngit push\nE"}, unplaced},
		{"substitution in an unquoted here-document", []string{"cat <<E\n$(:; git push)\nE"}, unplaced},
		{"here-document ended by a parenthesis", []string{"x=$(cat <<E\nfoo\nE)\ngit push"}, unplaced},
		{"push on the line that opens a here-document", []string{"git push <<E\n`x`\nE"}, outside},
		{"arithmetic shift opens no here-document", []string{"echo $((1 << 2))\ngit push"}, outside},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			pushes := readForkCommands(tt.commands, nil, "").pushes
			got := passes
			if len(pushes) > 0 {
				got = outside
				if pushes[0].unplaced != "" {
					got = unplaced
				}
			}
			if got != tt.want {
				t.Errorf("readForkCommands(%q) pushes = %+v, so the first %s; want %s", tt.commands, pushes, got, tt.want)
			}
		})
	}
}
