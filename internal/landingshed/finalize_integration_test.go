// finalize_integration_test.go drives Finalize over the real pairs of one hub, with a real shell command as its gate.
// The model seam is faked: resolutionShuttle writes the resolved content a conflict session would write.

package landingshed_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// finalizeConflictStencilFixture is a minimal, valid conflict stencil.
// The test's conflict-resolution session is a fake, so no model reads the stencil's prose.
const finalizeConflictStencilFixture = "# Conflict\n\n{{.parent_directive}}\n{{.edit_directive}}\n\nPaths:\n{{.conflicted_paths}}\n\nRecord: {{.decision_record_path}}\n\nReport: {{.report_path}}\n"

// seedConflictStencil returns a new temporary stencils directory that holds the conflict stencil fixture.
// The fixture is written to landing/landing-template-conflict.md under that directory.
func seedConflictStencil(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	stencilkit.SeedInto(t, root)
	dir := filepath.Join(root, "landing")
	if err := os.WriteFile(filepath.Join(dir, "landing-template-conflict.md"), []byte(finalizeConflictStencilFixture), 0o644); err != nil {
		t.Fatalf("WriteFile(conflict stencil): %v", err)
	}
	return root
}

// resolutionShuttle returns a merge shuttle fake that stands in for a conflict-resolution session.
// Each Run overwrites every path, joined onto worktreeRoot, with the resolved content.
// That content carries no conflict markers.
func resolutionShuttle(worktreeRoot, resolved string, paths ...string) *shedfake.MergeShuttle {
	return &shedfake.MergeShuttle{RunFn: func(shuttleengine.Spec) (shuttleengine.Result, error) {
		for _, p := range paths {
			if err := os.WriteFile(filepath.Join(worktreeRoot, p), []byte(resolved), 0o644); err != nil {
				return shuttleengine.Result{}, err
			}
		}
		return shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, nil
	}}
}

// locationAt returns the resolved location of the code worktree at path.
func locationAt(t *testing.T, path string) *lymcwd.Location {
	t.Helper()
	l, err := lymcwd.ResolveWorktree(path)
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(%s): %v", path, err)
	}
	return l
}

// openFabricAtLanding opens a *fabricengine.Fabric on the code worktree at path.
func openFabricAtLanding(t *testing.T, path string) *fabricengine.Fabric {
	t.Helper()
	f, err := fabricengine.Open(locationAt(t, path))
	if err != nil {
		t.Fatalf("fabricengine.Open(%s): %v", path, err)
	}
	return f
}

// readParentTipsAt returns the parent-tip read of the task pair at taskCode over the branch named `parent`.
func readParentTipsAt(t *testing.T, taskCode string) func(bool) (fabriclayout.ParentTips, error) {
	t.Helper()
	return func(fetch bool) (fabriclayout.ParentTips, error) {
		return openFabricAtLanding(t, taskCode).ReadParentTips("parent", fetch)
	}
}

// realHubDeps returns the Deps that land h's pair slug into its pair named `parent`, squashed and with no gate.
// The run holds no merge record of an earlier merge-in, and its conflict sessions change nothing.
func realHubDeps(t *testing.T, h *hubforge.Hub, slug string) landingshed.Deps {
	t.Helper()
	taskCode, parentCode := h.PairCodeWorktree(slug), h.PairCodeWorktree("parent")
	deps := landingshed.NewTestDeps(t)
	deps.WorktreeRoot = taskCode
	deps.TaskBranch, deps.Slug, deps.ParentBranch = slug, slug, "parent"
	deps.StencilsDir = seedConflictStencil(t)
	deps.DecisionRecordPath = filepath.Join(t.TempDir(), "decision-record.md")
	deps.OpenFabric = func() (*fabricengine.Fabric, error) { return openFabricAtLanding(t, taskCode), nil }
	deps.OpenParentFabric = func() (*fabricengine.Fabric, error) { return openFabricAtLanding(t, parentCode), nil }
	deps.ReadParentTips = readParentTipsAt(t, taskCode)
	deps.TaskHead = func() (string, error) { return openFabricAtLanding(t, taskCode).HeadSHA() }
	deps.BuildChain = func(base string, links []fabricengine.ChainLink) (fabricengine.ChainResult, error) {
		return openFabricAtLanding(t, taskCode).BuildLandingChain(base, links)
	}
	deps.MergeRecordPath = landingshed.MergeRecordPath(t.TempDir())
	deps.Shuttle = resolutionShuttle(taskCode, "")
	deps.LanguageSkills = []string{"scribe:golang-testing"}
	deps.Config = landingshed.Config{
		Squash:             true,
		Conflict:           "claude:test-model",
		ConflictTimeoutMin: 1,
		Credit:             true,
		CreditHeading:      "Created using",
		CreditLoomYard:     "LoomYard https://x/loomyard",
		CreditEngines: map[string]string{
			"claude": "Test Author <test@example.com>",
			"other":  "Other <other@example.com>",
		},
	}
	return deps
}

// callRealFinalize runs one Finalize call over deps.
func callRealFinalize(t *testing.T, deps landingshed.Deps) (shedengine.Outcome, shedengine.OutputPointer, error) {
	t.Helper()
	fz, err := landingshed.NewFinalize(deps)
	if err != nil {
		t.Fatalf("NewFinalize() error = %v", err)
	}
	return fz.Call(context.Background())
}

// requireRealDone runs one Finalize call over deps and fails unless it is Done.
func requireRealDone(t *testing.T, deps landingshed.Deps) {
	t.Helper()
	if outcome, ptr, err := callRealFinalize(t, deps); err != nil || outcome != shedengine.Done {
		t.Fatalf("Call() = %q, %+v, %v; want Done", outcome, ptr, err)
	}
}

// requireStuckAndParentUnmoved runs one Finalize call over deps and returns its pointer.
// It fails unless the call is Stuck with a reason holding every fragment and leaves the parent's head where it was.
func requireStuckAndParentUnmoved(t *testing.T, h *hubforge.Hub, deps landingshed.Deps, fragments ...string) shedengine.OutputPointer {
	t.Helper()
	before := gitkit.RevParse(t, h.PairCodeWorktree("parent"), "HEAD")
	outcome, ptr, err := callRealFinalize(t, deps)
	if err != nil || outcome != shedengine.Stuck {
		t.Fatalf("Call() = %q, %+v, %v; want Stuck", outcome, ptr, err)
	}
	for _, want := range fragments {
		if !strings.Contains(ptr.Reason, want) {
			t.Errorf("stuck reason %q does not carry %q", ptr.Reason, want)
		}
	}
	if got := gitkit.RevParse(t, h.PairCodeWorktree("parent"), "HEAD"); got != before {
		t.Errorf("parent head = %s after a Stuck; want it unmoved at %s", got, before)
	}
	return ptr
}

// gateWith makes command the landing gate of deps, with no earlier run of it on record.
func gateWith(t *testing.T, deps *landingshed.Deps, command string) {
	t.Helper()
	deps.VerifyCommand = func(string) (string, error) { return command, nil }
	deps.VerifyDir = t.TempDir()
}

// recordLandings makes deps record its landing in the scratch directory of h's prime and returns the read of that record.
// It also makes deps read changed paths and merge bases from its task pair.
func recordLandings(t *testing.T, h *hubforge.Hub, deps *landingshed.Deps) func() shedrun.LandedCommit {
	t.Helper()
	prime, slug, taskCode := locationAt(t, h.PrimeWorktree()), deps.Slug, deps.WorktreeRoot
	deps.ChangedPaths = func(from, to string) ([]string, error) {
		return openFabricAtLanding(t, taskCode).ChangedPaths(from, to)
	}
	deps.MergeBase = func(ref string) (string, error) { return openFabricAtLanding(t, taskCode).MergeBase(ref) }
	deps.RecordLanding = func(commit string, emptyDiff bool) error {
		return shedrun.RecordLandedCommit(prime, slug, shedrun.LandedCommit{Commit: commit, EmptyDiff: emptyDiff})
	}
	return func() shedrun.LandedCommit {
		landed, err := shedrun.ReadLandedCommit(prime, slug)
		if err != nil {
			t.Fatalf("ReadLandedCommit(%s) error = %v", slug, err)
		}
		return landed
	}
}

// reportConfigChange commits a loom config change on the records side of deps' pair and wires its notice seams.
// Every notice is appended to notices.
func reportConfigChange(t *testing.T, h *hubforge.Hub, deps *landingshed.Deps, notices *[]string) {
	t.Helper()
	slug, l := deps.Slug, locationAt(t, deps.WorktreeRoot)
	gitkit.CommitFile(t, h.PairRecordsSibling(slug), configengine.ConfigFileRel("loom"), "task_setting: "+slug+"\n", slug+": change loom config")
	deps.ConfigChanges = func() (fabriclayout.ConfigChanges, error) {
		return fabricengine.ReadConfigChanges(l, slug, "parent", []string{configengine.ConfigFileRel("loom")})
	}
	deps.NotifyLanded = func(line string) error {
		*notices = append(*notices, line)
		return nil
	}
}

// readParentLoomConfig returns the parent pair's loom config file bytes, or nil when the parent has none.
func readParentLoomConfig(t *testing.T, h *hubforge.Hub) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(h.PairRecordsSibling("parent"), configengine.ConfigFileRel("loom")))
	if err != nil && !os.IsNotExist(err) {
		t.Fatalf("read parent loom config: %v", err)
	}
	return b
}

// requireParentLoomConfigUnchanged fails unless the parent pair's loom config file is byte-identical to before.
func requireParentLoomConfigUnchanged(t *testing.T, h *hubforge.Hub, before []byte) {
	t.Helper()
	if got := readParentLoomConfig(t, h); string(got) != string(before) {
		t.Errorf("parent loom config = %q after landing; want byte-identical %q -- landing never carries a config change", got, before)
	}
}

// requireConfigNotice fails unless the last of notices names taskBranch, its config change and every extra fragment.
func requireConfigNotice(t *testing.T, notices []string, taskBranch string, extra ...string) {
	t.Helper()
	if len(notices) == 0 {
		t.Fatal("no notice queued; want one naming the changed config file")
	}
	last := notices[len(notices)-1]
	for _, want := range append([]string{taskBranch, "loom.yaml", "loom.task_setting: base absent, tip " + taskBranch}, extra...) {
		if !strings.Contains(last, want) {
			t.Errorf("notice %q does not carry %q", last, want)
		}
	}
}

// writeWithParents writes content to path, making its parent directories first.
func writeWithParents(tb testing.TB, path, content string) {
	tb.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		tb.Fatalf("MkdirAll(%s): %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		tb.Fatalf("WriteFile(%s): %v", path, err)
	}
}

// requirePresence fails unless each of paths under root exists exactly when present is set.
func requirePresence(t *testing.T, root string, present bool, paths ...string) {
	t.Helper()
	for _, path := range paths {
		_, err := os.Lstat(filepath.Join(root, path))
		if got := err == nil; got != present {
			t.Errorf("%s present = %v (%v); want %v", path, got, err, present)
		}
	}
}

func TestFinalize_OverRealHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	// Every pair forks from the prime, so each holds the directory proj, whose own rules ignore its build output.
	writeWithParents(t, filepath.Join(h.PrimeWorktree(), "proj", ".gitignore"), "bin/\nobj/\n")
	writeWithParents(t, filepath.Join(h.PrimeWorktree(), "proj", "src.txt"), "source\n")
	writeWithParents(t, filepath.Join(h.PrimeWorktree(), "both.bin"), "base\x00\n")
	writeWithParents(t, filepath.Join(h.PrimeWorktree(), "gone.txt"), "a file the parent deletes\n")
	gitkit.Git(t, h.PrimeWorktree(), "add", "-f", "proj", "both.bin", "gone.txt")
	gitkit.Git(t, h.PrimeWorktree(), "commit", "-q", "-m", "add proj, both.bin and gone.txt")
	// A push of a pair starts a git process to list the commits its parent has not pushed, so the prime owes none.
	gitkit.Git(t, h.PrimeWorktree(), "push", "-q", "origin", "HEAD")
	hubforge.AddPair(t, h, "parent")
	// The steps commit to the parent and push nothing, so the parent branch tracks no upstream.
	gitkit.Git(t, h.PairCodeWorktree("parent"), "branch", "--unset-upstream")

	// A later step relies on what an earlier one landed, so the steps run in order and stop at the first that fails.
	for _, step := range []struct {
		name string
		run  func(*testing.T, *hubforge.Hub)
	}{
		{"halts on a conflict handed back, then resolves it and squash merges into the parent", stepSquashesAResolvedConflict},
		{"a task commit made during the gate is gated before it lands, and a landed parent is idempotent", stepLandsOnce},
		{"a non-squash landing with pushes off keeps the history and marks the task done", stepLandsUnsquashedWithPushesOff},
		{"a dirty parent, a failing gate and a gate that dirties the tree land nothing", stepRefusesDirtAndTheGate},
		{"a parent ahead of or diverged from its upstream is never merged into", stepRefusesAnUnsyncedParent},
		{"a clean push to the parent after the gate is merged and gated before it lands", stepGatesTheMovedParent},
		{"ignored leftovers of a deleted directory are removed and nothing else is", stepRemovesIgnoredLeftovers},
	} {
		if !t.Run(step.name, func(t *testing.T) { step.run(t, h) }) {
			return
		}
	}
}

// stepSquashesAResolvedConflict lands a task whose code conflicts with the parent's.
// Git leaves no marker in two of the conflicts: a binary file both changed, and a file the parent deleted.
// The first call's session hands the conflict back, the second call's sessions say nothing of those two,
// and the third call's session resolves every conflict.
// The records side is no merge participant, so a file only the task's records hold must not reach the parent's.
func stepSquashesAResolvedConflict(t *testing.T, h *hubforge.Hub) {
	hubforge.AddPair(t, h, "task")
	taskCode, parentCode, parentRecords := h.PairCodeWorktree("task"), h.PairCodeWorktree("parent"), h.PairRecordsSibling("parent")
	gitkit.CommitFile(t, taskCode, "conflict.txt", "task content\n", "task: add conflict.txt")
	gitkit.CommitFile(t, parentCode, "conflict.txt", "parent content\n", "parent: add conflict.txt")
	gitkit.CommitFile(t, taskCode, "both.bin", "task\x00\n", "task: change both.bin")
	gitkit.CommitFile(t, parentCode, "both.bin", "parent\x00\n", "parent: change both.bin")
	gitkit.CommitFile(t, taskCode, "gone.txt", "a file the task changes\n", "task: change gone.txt")
	gitkit.Git(t, parentCode, "rm", "-q", "gone.txt")
	gitkit.Git(t, parentCode, "commit", "-q", "-m", "parent: delete gone.txt")
	gitkit.CommitFile(t, h.PairRecordsSibling("task"), "task-note.txt", "task records note\n", "task: add task-note.txt")
	parentRecordsBefore := gitkit.RevParse(t, parentRecords, "HEAD")
	deps := realHubDeps(t, h, "task")
	handingBack := &shedfake.MergeShuttle{RunFn: func(spec shuttleengine.Spec) (shuttleengine.Result, error) {
		report := "## Open conflict\n\nThe task asks for task content, the parent for parent content.\n"
		return shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}, os.WriteFile(spec.OutputFiles[0], []byte(report), 0o644)
	}}
	deps.Shuttle = handingBack
	taskBefore := gitkit.RevParse(t, taskCode, "HEAD")
	ptr := requireStuckAndParentUnmoved(t, h, deps, "The task asks for task content, the parent for parent content.",
		"way forward: settle the conflict on the task branch, then `lym loom resume`")
	if !landingshed.HandsBack("Finalize", ptr.Reason) || !ptr.Halt || ptr.HaltKind != string(landingshed.HaltOpenConflict) {
		t.Errorf("pointer after a conflict handed back = %+v; want a landing halt for the run's parent", ptr)
	}
	if len(handingBack.Specs) != 1 || !strings.Contains(handingBack.Specs[0].Prompt, deps.DecisionRecordPath) {
		t.Errorf("conflict sessions = %+v; want exactly one, told the decision record %s", handingBack.Specs, deps.DecisionRecordPath)
	}
	if got := gitkit.RevParse(t, taskCode, "HEAD"); got != taskBefore {
		t.Errorf("task head = %s after a conflict handed back; want it unmoved at %s", got, taskBefore)
	}

	deps.Shuttle = resolutionShuttle(taskCode, "resolved content\n", "conflict.txt")
	requireStuckAndParentUnmoved(t, h, deps, "both.bin", "gone.txt")

	resolving := resolutionShuttle(taskCode, "resolved content\n", "conflict.txt", "both.bin")
	shuttle := &shedfake.MergeShuttle{RunFn: func(spec shuttleengine.Spec) (shuttleengine.Result, error) {
		if err := os.Remove(filepath.Join(taskCode, "gone.txt")); err != nil {
			return shuttleengine.Result{}, err
		}
		report := "- `both.bin`: edited — holds both changes\n- `gone.txt`: deleted — nothing reads it\n"
		if err := os.WriteFile(spec.OutputFiles[0], []byte(report), 0o644); err != nil {
			return shuttleengine.Result{}, err
		}
		return resolving.Run(spec)
	}}
	deps.Shuttle = shuttle

	requireRealDone(t, deps)

	if len(shuttle.Specs) != 1 {
		t.Errorf("fake shuttle Run() called %d time(s); want exactly 1 (one conflict-resolution session)", len(shuttle.Specs))
	} else {
		if got := shuttle.Specs[0].ConfigRole; got != agentconfig.RoleConflictResolver {
			t.Errorf("conflict session ConfigRole = %q; want %q", got, agentconfig.RoleConflictResolver)
		}
		if want := []string{"scribe:golang-testing"}; !slices.Equal(shuttle.Specs[0].Skills, want) {
			t.Errorf("conflict session Skills = %v; want %v", shuttle.Specs[0].Skills, want)
		}
	}
	for _, name := range []string{"conflict.txt", "both.bin"} {
		codeContent, err := os.ReadFile(filepath.Join(parentCode, name))
		if err != nil || string(codeContent) != "resolved content\n" {
			t.Errorf("parent code %s = %q, %v; want the resolved content", name, codeContent, err)
		}
	}
	requirePresence(t, parentCode, false, "gone.txt")
	requirePresence(t, parentRecords, false, "task-note.txt")
	if got := gitkit.RevParse(t, parentRecords, "HEAD"); got != parentRecordsBefore {
		t.Errorf("parent records HEAD = %q; want it unmoved at %q", got, parentRecordsBefore)
	}

	parents, message, _ := strings.Cut(gitkit.Git(t, parentCode, "log", "-1", "--format=%P%n%B"), "\n")
	if got := len(strings.Fields(parents)); got != 1 {
		t.Errorf("landing commit has %d parents; want exactly 1 (a squash commit)", got)
	}
	const wantMessage = "A landing title\n\nA landing body.\n\nCreated using\n - LoomYard https://x/loomyard\n - Test Author <test@example.com>\n\nLym-Landing: task"
	if got := strings.TrimSpace(message); got != wantMessage {
		t.Errorf("landing commit message = %q; want %q", got, wantMessage)
	}
	for _, code := range []string{taskCode, parentCode} {
		if inProgress, err := openFabricAtLanding(t, code).MergeInProgress(); err != nil || inProgress {
			t.Errorf("MergeInProgress() at %s = %v, %v; want false, nil", code, inProgress, err)
		}
	}
}

// stepLandsOnce lands a task whose first gate leaves a new commit on the task branch.
// It then runs Finalize again over the parent that holds the task's squashed work.
func stepLandsOnce(t *testing.T, h *hubforge.Hub) {
	hubforge.AddPair(t, h, "second-task")
	parentCode := h.PairCodeWorktree("parent")
	gitkit.CommitFile(t, h.PairCodeWorktree("second-task"), "feature.txt", "task feature\n", "task: add feature.txt")
	parentConfigBefore, parentBefore := readParentLoomConfig(t, h), gitkit.RevParse(t, parentCode, "HEAD")
	deps := realHubDeps(t, h, "second-task")
	var notices, sizes []string
	reportConfigChange(t, h, &deps, &notices)
	landed := recordLandings(t, h, &deps)
	deps.RecordLandedSize = func(from, to string) error {
		sizes = append(sizes, from+".."+to)
		return nil
	}
	gatedTrees := filepath.Join(t.TempDir(), "gated-trees")
	gateWith(t, &deps, "git rev-parse 'HEAD^{tree}' >> '"+filepath.ToSlash(gatedTrees)+"' && "+
		"if ! test -e late.txt; then echo late > late.txt && git add late.txt && "+
		"git -c user.name=Test -c user.email=test@test.com commit -q -m late; fi")

	requireRealDone(t, deps)

	requireSecondGatedTreeLanded(t, parentCode, gatedTrees)
	requirePresence(t, parentCode, true, "feature.txt", "late.txt")
	requireConfigNotice(t, notices, "second-task")
	want := shedrun.LandedCommit{Commit: gitkit.RevParse(t, parentCode, "HEAD")}
	if got := landed(); got != want {
		t.Errorf("recorded landing = %+v; want %+v", got, want)
	}
	if wantSize := []string{parentBefore + ".." + want.Commit}; !slices.Equal(sizes, wantSize) {
		t.Errorf("landed size ranges = %q; want %q", sizes, wantSize)
	}

	deps.MergeRecordPath = landingshed.MergeRecordPath(t.TempDir())
	requireRealDone(t, deps)

	if got := gitkit.RevParse(t, parentCode, "HEAD"); got != want.Commit {
		t.Errorf("parent head = %q after the second Finalize; want no second landing commit on %q", got, want.Commit)
	}
	if got := landed(); got != want {
		t.Errorf("recorded landing = %+v after the second Finalize; want it kept at %+v", got, want)
	}
	if len(notices) != 2 {
		t.Errorf("notices = %q after the second Finalize; want one per Finalize", notices)
	}
	requireParentLoomConfigUnchanged(t, h, parentConfigBefore)
}

// stepLandsUnsquashedWithPushesOff lands a task with squash and pushes off.
// Its local PATTERN changes cannot be written, which takes nothing from the landing.
// The landed paths cannot be read and the first done mark fails, so a second Finalize makes the mark.
func stepLandsUnsquashedWithPushesOff(t *testing.T, h *hubforge.Hub) {
	hubforge.AddPair(t, h, "third-task")
	gitkit.CommitFile(t, h.PairCodeWorktree("third-task"), "third.txt", "third feature\n", "task: add third.txt")
	parentConfigBefore := readParentLoomConfig(t, h)
	deps := realHubDeps(t, h, "third-task")
	deps.Config.Squash = false
	deps.PushSkipped = true
	var notices, ledger []string
	reportConfigChange(t, h, &deps, &notices)
	marked, markFailure := 0, errors.New("board unavailable")
	deps.MarkTaskDone = func() error {
		if marked++; marked == 1 {
			return markFailure
		}
		return nil
	}
	deps.LandLocally = func(tip string) error { ledger = append(ledger, tip); return nil }
	deps.ApplyLocalPattern = func() error { return errors.New("no such entry") }
	landed := recordLandings(t, h, &deps)
	parentCode := h.PairCodeWorktree("parent")
	parentBefore := gitkit.RevParse(t, parentCode, "HEAD")
	readPaths := deps.ChangedPaths
	// Only the read of the landed diff ends at a parent head the landing made.
	deps.ChangedPaths = func(from, to string) ([]string, error) {
		if to != parentBefore && to == gitkit.RevParse(t, parentCode, "HEAD") {
			return nil, errors.New("paths unreadable")
		}
		return readPaths(from, to)
	}

	if _, _, err := callRealFinalize(t, deps); !errors.Is(err, markFailure) {
		t.Fatalf("Call() error = %v; want it to wrap %v", err, markFailure)
	}
	if want := (shedrun.LandedCommit{Commit: gitkit.RevParse(t, parentCode, "HEAD")}); landed() != want {
		t.Errorf("recorded landing = %+v after a failed path read; want %+v", landed(), want)
	}

	deps.ChangedPaths = readPaths
	deps.MergeRecordPath = landingshed.MergeRecordPath(t.TempDir())
	requireRealDone(t, deps)

	requireConfigNotice(t, notices, "third-task", "no such entry", "lym heddle set")
	if marked != 2 || len(ledger) != 0 {
		t.Errorf("done mark tried %d time(s), landings owed a push = %q; want 2 and none with pushes off", marked, ledger)
	}
	if got := len(strings.Fields(gitkit.Git(t, parentCode, "log", "-1", "--format=%P"))); got != 2 {
		t.Errorf("landing commit has %d parents; want 2 with squash off", got)
	}
	requireParentLoomConfigUnchanged(t, h, parentConfigBefore)
}

// stepRefusesDirtAndTheGate stops one task on a dirty parent checkout, then on each way its gate refuses the merged tree.
func stepRefusesDirtAndTheGate(t *testing.T, h *hubforge.Hub) {
	hubforge.AddPair(t, h, "fourth-task")
	taskCode, parentCode := h.PairCodeWorktree("fourth-task"), h.PairCodeWorktree("parent")
	gitkit.CommitFile(t, taskCode, "fourth.txt", "fourth feature\n", "task: add fourth.txt")
	gitkit.CommitFile(t, parentCode, "dirty.txt", "committed\n", "parent: add dirty.txt")

	writeWithParents(t, filepath.Join(parentCode, "dirty.txt"), "modified\n")
	resolvedParent, err := filepath.EvalSymlinks(parentCode)
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", parentCode, err)
	}
	requireStuckAndParentUnmoved(t, h, realHubDeps(t, h, "fourth-task"), resolvedParent, `"dirty.txt"`)
	gitkit.Git(t, parentCode, "checkout", "--", "dirty.txt")

	failing := realHubDeps(t, h, "fourth-task")
	gateWith(t, &failing, "echo '"+gateslot.TierSummaryLine(gateslot.RunRecord{ExitCode: 1}, "/runs/tier0.log")+"'; exit 1")
	ptr := requireStuckAndParentUnmoved(t, h, failing)
	if !ptr.Halt || ptr.HaltKind != string(landingshed.HaltFixerSpent) || !strings.HasPrefix(ptr.Reason, landingshed.LandingStopPrefix) {
		t.Errorf("pointer after a failing gate = %+v; want a %s halt behind %q", ptr, landingshed.HaltFixerSpent, landingshed.LandingStopPrefix)
	}

	dirtying := realHubDeps(t, h, "fourth-task")
	gateWith(t, &dirtying, "touch stray.txt")
	requireStuckAndParentUnmoved(t, h, dirtying, "after the verify", "stray.txt")
	if err := os.Remove(filepath.Join(taskCode, "stray.txt")); err != nil {
		t.Fatalf("remove the gate's stray file: %v", err)
	}
}

// stepRefusesAnUnsyncedParent stops the fourth task on a parent ahead of its upstream, then on one that diverged.
// It leaves the parent and the task where it found them, and the parent level with its upstream.
func stepRefusesAnUnsyncedParent(t *testing.T, h *hubforge.Hub) {
	taskCode, parentCode := h.PairCodeWorktree("fourth-task"), h.PairCodeWorktree("parent")
	taskBefore, parentBefore := gitkit.RevParse(t, taskCode, "HEAD"), gitkit.RevParse(t, parentCode, "HEAD")
	gitkit.Git(t, parentCode, "push", "-q", "-u", "origin", "parent")

	resolvedParent, err := filepath.EvalSymlinks(parentCode)
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", parentCode, err)
	}
	gitkit.CommitFile(t, parentCode, "unpushed.txt", "unpushed\n", "parent: a commit origin lacks")
	ahead := realHubDeps(t, h, "fourth-task")
	gateWith(t, &ahead, "true")
	requireStuckAndParentUnmoved(t, h, ahead, "is ahead of its upstream; way forward: run `lym fabric push` in "+resolvedParent, "lym loom resume")

	gitkit.CommitOnBare(t, h.CodeBare, "parent", "upstream.txt", "upstream\n", "a commit the local parent lacks")
	diverged := realHubDeps(t, h, "fourth-task")
	gateWith(t, &diverged, "true")
	requireStuckAndParentUnmoved(t, h, diverged, "has diverged from its upstream", "run `git merge origin/parent` in "+resolvedParent, "then run `lym fabric push` in "+resolvedParent, "lym loom resume")

	gitkit.Git(t, parentCode, "reset", "-q", "--hard", parentBefore)
	gitkit.Git(t, parentCode, "push", "-q", "--force", "origin", "parent")
	gitkit.Git(t, taskCode, "reset", "-q", "--hard", taskBefore)
}

// stepGatesTheMovedParent lands the fourth task over a parent that another machine pushes to twice.
// One push arrives after the merge made without the lock and conflicts with the task.
// The other arrives between the gate's last read of the parent and the landing, and merges cleanly.
func stepGatesTheMovedParent(t *testing.T, h *hubforge.Hub) {
	parentCode := h.PairCodeWorktree("parent")
	deps := realHubDeps(t, h, "fourth-task")
	deps.Shuttle = resolutionShuttle(deps.WorktreeRoot, "resolved content\n", "fourth.txt")
	gatedTrees := filepath.Join(t.TempDir(), "gated-trees")
	gateWith(t, &deps, "grep -q resolved fourth.txt && git rev-parse 'HEAD^{tree}' >> '"+filepath.ToSlash(gatedTrees)+"'")
	// The first fetching read precedes the merge made without the lock, and the second follows it.
	readTips, fetches := deps.ReadParentTips, 0
	deps.ReadParentTips = func(fetch bool) (fabriclayout.ParentTips, error) {
		if fetch {
			if fetches++; fetches == 2 {
				gitkit.CommitOnBare(t, h.CodeBare, "parent", "fourth.txt", "parent content\n", "a push that conflicts with the task")
			}
		}
		return readTips(fetch)
	}
	recordCommits := 0
	deps.CommitParentRecords = func() error {
		if recordCommits++; recordCommits == 1 {
			gitkit.CommitOnBare(t, h.CodeBare, "parent", "moved.txt", "moved\n", "a push that merges cleanly")
		}
		return nil
	}

	requireRealDone(t, deps)

	requireSecondGatedTreeLanded(t, parentCode, gatedTrees)
	requirePresence(t, parentCode, true, "moved.txt")
	if content, err := os.ReadFile(filepath.Join(parentCode, "fourth.txt")); err != nil || string(content) != "resolved content\n" {
		t.Errorf("parent fourth.txt = %q, %v; want the resolved content", content, err)
	}
	// The landing is pushed nowhere, so the next step lands on a parent that tracks no upstream.
	gitkit.Git(t, parentCode, "branch", "--unset-upstream")
}

// requireSecondGatedTreeLanded fails unless the file gatedTrees names two gated trees and the parent holds the second.
func requireSecondGatedTreeLanded(t *testing.T, parentCode, gatedTrees string) {
	t.Helper()
	data, err := os.ReadFile(gatedTrees)
	if err != nil {
		t.Fatalf("read the gated trees: %v", err)
	}
	gated := strings.Fields(string(data))
	landed := gitkit.RevParse(t, parentCode, "HEAD^{tree}")
	if len(gated) != 2 || landed != gated[1] {
		t.Fatalf("gated trees = %q, landed tree = %s; want two gated trees and the second landed", gated, landed)
	}
}

// stepRemovesIgnoredLeftovers merges a parent that deleted proj into tasks holding files only proj's rules ignored.
// The first merge is one made ahead of the landing.
// The second is made over a parked merge-in that already moved the task head,
// and its record holds the head from before that merge-in.
// Of the two landings, the first lands, and the second stops right after its merge-in and is resumed.
func stepRemovesIgnoredLeftovers(t *testing.T, h *hubforge.Hub) {
	gitkit.Git(t, h.PairCodeWorktree("parent"), "rm", "-r", "-q", "proj")
	gitkit.Git(t, h.PairCodeWorktree("parent"), "commit", "-q", "-m", "delete proj")
	leftoverDeps := func(slug string) landingshed.Deps {
		hubforge.AddPair(t, h, slug)
		writeWithParents(t, filepath.Join(h.PairCodeWorktree(slug), "proj", "bin", "x"), "leftover\n")
		deps, l := realHubDeps(t, h, slug), locationAt(t, h.PairCodeWorktree(slug))
		deps.MergeInBasePath = shedrun.MergeInBaseFile(l, shedrun.SelfRunID)
		deps.RemoveLeftovers = func(base string) ([]string, error) { return fabricengine.RemoveIgnoredLeftovers(l, base) }
		return deps
	}

	early := leftoverDeps("early-task")
	if tip, reason, err := landingshed.MergeParentIntoWork(context.Background(), early, "Code-Review"); err != nil || reason != "" || tip == "" {
		t.Fatalf("MergeParentIntoWork() = %q, %q, %v; want the parent merged", tip, reason, err)
	}
	requirePresence(t, early.WorktreeRoot, false, "proj/bin/x")
	if dirty := gitkit.Git(t, early.WorktreeRoot, "status", "--porcelain"); dirty != "" {
		t.Errorf("git status after the early merge = %q; want a clean tree", dirty)
	}
	if _, err := os.Stat(early.MergeInBasePath); !os.IsNotExist(err) {
		t.Errorf("merge-in base file stat after the early merge = %v; want it removed", err)
	}

	// A kill after the fast-forward leaves the head on the parent's tip with the merge-in still parked.
	killed := leftoverDeps("killed-task")
	unmerged := gitkit.RevParse(t, killed.WorktreeRoot, "HEAD")
	gitkit.Git(t, killed.WorktreeRoot, "merge", "-q", "--ff-only", "parent")
	parked := true
	killed.MergeState = func() (fabriclayout.MidMergeState, error) {
		if !parked {
			return fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeNone}, nil
		}
		return fabriclayout.MidMergeState{Kind: fabriclayout.MidMergeParked, Verb: fabriclayout.MergeVerbMergeIn, Source: "parent"}, nil
	}
	killed.AbortMerge = func() error {
		parked = false
		gitkit.Git(t, killed.WorktreeRoot, "reset", "-q", "--hard", unmerged)
		return nil
	}
	if tip, reason, err := landingshed.MergeParentIntoWork(context.Background(), killed, "Code-Review"); err != nil || reason != "" || tip == "" {
		t.Fatalf("MergeParentIntoWork() over a parked merge-in = %q, %q, %v; want the parent merged", tip, reason, err)
	}
	if record, _, err := landingshed.ReadMergeRecord(killed.MergeRecordPath); err != nil || record.TaskHead != unmerged {
		t.Errorf("merge record task head = %q, %v; want the head before the parked merge-in, %s", record.TaskHead, err, unmerged)
	}
	requirePresence(t, killed.WorktreeRoot, false, "proj/bin/x")

	landing := leftoverDeps("fifth-task")
	landed := recordLandings(t, h, &landing)
	requireRealDone(t, landing)
	requirePresence(t, landing.WorktreeRoot, false, "proj/bin/x")
	if _, err := os.Stat(landing.MergeInBasePath); !os.IsNotExist(err) {
		t.Errorf("merge-in base file stat = %v; want it removed", err)
	}
	if got := landed(); got.Commit == "" || !got.EmptyDiff {
		t.Errorf("recorded landing = %+v; want a task with no change of its own recorded as an empty diff", got)
	}

	resumed := leftoverDeps("sixth-task")
	before := gitkit.RevParse(t, resumed.WorktreeRoot, "HEAD")
	stopped := resumed
	stopped.RemoveLeftovers = func(string) ([]string, error) { return nil, errors.New("stopped") }
	if _, _, err := callRealFinalize(t, stopped); err == nil {
		t.Fatal("Call() = nil error; want the stop")
	}
	if base, err := os.ReadFile(resumed.MergeInBasePath); err != nil || strings.TrimSpace(string(base)) != before {
		t.Fatalf("merge-in base = %q, %v; want the head before the merge-in, %s", base, err, before)
	}
	// A file no rule ignored would stop the first call before its merge-in, so it appears after the stop.
	writeWithParents(t, filepath.Join(resumed.WorktreeRoot, "proj", "notes.txt"), "notes\n")
	nested := filepath.Join(resumed.WorktreeRoot, "proj", "obj", "repo")
	writeWithParents(t, filepath.Join(nested, "inner.txt"), "inner\n")
	gitkit.Git(t, nested, "init", "-q")

	requireStuckAndParentUnmoved(t, h, resumed, "before the merge-in", "proj/")

	requirePresence(t, resumed.WorktreeRoot, false, "proj/bin/x")
	requirePresence(t, resumed.WorktreeRoot, true, "proj/notes.txt", "proj/obj/repo/inner.txt")
}
