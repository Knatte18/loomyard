// finalize_integration_test.go drives Finalize against a real two-worktree pair on the task side and the parent side.
// The pairs come from the standard hub fixture in internal/hubforge, and only the model seam is faked.
// resolutionShuttle stands in for a conflict-resolution session by writing resolved content to the conflicted file.
// No test in this file contacts a real service or a real model.
//
// The conflict is on the code side only.
// The byte-identical conflict shape is covered by internal/fabricengine's own tests.
// Duplicating that coverage here would couple this file to another package's checks.
// A second, non-conflicting file diverges on the records side instead.
// It lets the test check that the records side is not a merge participant:
// a file that exists only in the task pair's records must not reach the parent pair's records side.

package landingshed_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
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
// Its placeholders are `parent_directive`, `edit_directive`, `conflicted_paths` and `report_path`.
// The test's conflict-resolution session is a fake, so no model reads the stencil's prose.
const finalizeConflictStencilFixture = "# Conflict\n\n{{.parent_directive}}\n{{.edit_directive}}\n\nPaths:\n{{.conflicted_paths}}\n\nReport: {{.report_path}}\n"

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

// openFabricAtLanding opens a *fabricengine.Fabric on the code worktree at path.
// It opens through the only production constructor that producers' pair-opener closures may wrap.
func openFabricAtLanding(t *testing.T, path string) *fabricengine.Fabric {
	t.Helper()
	l, err := lymcwd.ResolveWorktree(path)
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(%s): %v", path, err)
	}
	f, err := fabricengine.Open(l)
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

// configNoticeSeams returns the two config-notice seams for a landing test on the real pair at taskCode.
// The first reads the loom config changes that the task branch commits against the branch named `parent`.
// The second appends every notice to `notices`.
func configNoticeSeams(t *testing.T, taskBranch, taskCode string, notices *[]string) (func() (fabriclayout.ConfigChanges, error), func(string) error) {
	t.Helper()
	l, err := lymcwd.ResolveWorktree(taskCode)
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(%s): %v", taskCode, err)
	}
	changes := func() (fabriclayout.ConfigChanges, error) {
		return fabricengine.ReadConfigChanges(l, taskBranch, "parent", []string{configengine.ConfigFileRel("loom")})
	}
	notify := func(line string) error {
		*notices = append(*notices, line)
		return nil
	}
	return changes, notify
}

// newFinalizeAt builds a `Finalize` that lands the task pair at taskCode into the parent pair at parentCode.
// Its conflict-resolution sessions run through `shuttle`, a fake.
// `configChanges` and `notify` fill the config-notice seams and may be nil.
func newFinalizeAt(t *testing.T, taskBranch, taskCode, parentCode string, shuttle *shedfake.MergeShuttle, squash bool, configChanges func() (fabriclayout.ConfigChanges, error), notify func(string) error) *landingshed.Finalize {
	t.Helper()
	deps := landingshed.NewTestDeps(t)
	deps.WorktreeRoot = taskCode
	deps.TaskBranch = taskBranch
	deps.Slug = taskBranch
	deps.ParentBranch = "parent"
	deps.StencilsDir = seedConflictStencil(t)
	deps.OpenFabric = func() (*fabricengine.Fabric, error) { return openFabricAtLanding(t, taskCode), nil }
	deps.OpenParentFabric = func() (*fabricengine.Fabric, error) { return openFabricAtLanding(t, parentCode), nil }
	deps.ReadParentTips = readParentTipsAt(t, taskCode)
	deps.Shuttle = shuttle
	deps.ConfigChanges = configChanges
	deps.Notify = notify
	deps.LanguageSkills = []string{"scribe:golang-testing"}
	deps.Config = landingshed.Config{
		Squash:             squash,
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
	deps.EnginesRun = func() ([]string, error) { return []string{"claude"}, nil }
	fz, err := landingshed.NewFinalize(deps)
	if err != nil {
		t.Fatalf("NewFinalize() error = %v; want nil", err)
	}
	return fz
}

// TestFinalize_OverRealHub lands tasks into a parent pair of one hub, a step at a time.
//
// The first step builds a task pair and a parent pair off the hub.
// Both pairs diverge on conflict.txt, a genuine code-side conflict.
// The task pair alone also diverges on a second, clean records-side file.
// `Finalize` runs with a fake session that writes a real resolution to the conflicted file and lands in one call.
// The first step asserts three things:
// the parent pair's code side carries the resolved content, and the squash setting took effect there;
// the parent pair's records side stays byte-identical;
// and no merge record is left behind on either pair.
//
// The second step lands a second task into the same parent once, then calls `Finalize` again on the same pair.
// It asserts that the second call is `Done`, with no second landing commit.
// A fresh `Finalize` over a parent that already carries the task's squashed diff behaves the same way.
// Both `Finalize` calls of the step report the task's committed loom config change through the notice seam,
// and the parent's own copy of the file stays byte-identical.
//
// The third step lands a fresh task with squash off.
// It asserts the same notice and the same untouched parent config.
//
// The steps share one hub and one parent pair.
// The later steps rely on the first having landed into that parent, so no step runs in parallel.
// The top-level test calls `t.Parallel`, because it owns its hub.
func TestFinalize_OverRealHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPair(t, h, "task")
	hubforge.AddPair(t, h, "parent")
	parentCode, parentRecords := h.PairCodeWorktree("parent"), h.PairRecordsSibling("parent")
	// The steps commit to the parent and push nothing, so the parent branch tracks no upstream.
	gitkit.Git(t, parentCode, "branch", "--unset-upstream")

	if !t.Run("resolves a conflict and squash merges into the parent", func(t *testing.T) {
		taskCode, taskRecords := h.PairCodeWorktree("task"), h.PairRecordsSibling("task")

		// The genuine code-side conflict:
		// both branches add conflict.txt independently, off a common ancestor where it does not exist.
		gitkit.CommitFile(t, taskCode, "conflict.txt", "task content\n", "task: add conflict.txt")
		gitkit.CommitFile(t, parentCode, "conflict.txt", "parent content\n", "parent: add conflict.txt")

		// A clean, non-conflicting records-side divergence on the task pair alone gives the records check below a concrete fact.
		gitkit.CommitFile(t, taskRecords, "task-note.txt", "task records note\n", "task: add task-note.txt")

		shuttle := resolutionShuttle(taskCode, "resolved content\n", "conflict.txt")
		fz := newFinalizeAt(t, "task", taskCode, parentCode, shuttle, true, nil, nil)

		// The parent records HEAD is captured before the landing, so the assertion below has a value to compare.
		parentRecordsBefore := gitkit.RevParse(t, parentRecords, "HEAD")

		// One Finalize call resolves the conflict with one conflict session under the parent lock and lands.
		shedfake.RequireOutcome(t, fz, shedengine.Done)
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

		codeContent, err := os.ReadFile(filepath.Join(parentCode, "conflict.txt"))
		if err != nil {
			t.Fatalf("read parent code conflict.txt: %v", err)
		}
		if string(codeContent) != "resolved content\n" {
			t.Errorf("parent code conflict.txt = %q; want the resolved content %q", codeContent, "resolved content\n")
		}

		// The parent records side stays byte-identical, because the records side is not a merge participant:
		// the task pair's records-only task-note.txt reaches it neither in the file tree nor in the commit graph.
		if _, err := os.Stat(filepath.Join(parentRecords, "task-note.txt")); !os.IsNotExist(err) {
			t.Errorf("os.Stat(parent records task-note.txt) error = %v; want a not-exist error -- the records side is not a merge participant", err)
		}
		if got := gitkit.RevParse(t, parentRecords, "HEAD"); got != parentRecordsBefore {
			t.Errorf("parent records HEAD = %q; want byte-identical %q -- the records side is not a merge participant", got, parentRecordsBefore)
		}

		// The squash setting took effect on the parent pair's code side: a single-parent commit.
		codeHEAD := gitkit.RevParse(t, parentCode, "HEAD")
		if got := len(strings.Fields(gitkit.Git(t, parentCode, "log", "-1", "--format=%P", codeHEAD))); got != 1 {
			t.Errorf("parent code HEAD %s has %d parents; want exactly 1 (a squash commit)", codeHEAD, got)
		}

		// The landing commit's subject is the description title, and its body is the description body.
		// Its credit block is plain lines with no trailer:
		// the heading, the LoomYard line, and the line of the one engine that ran.
		msgCmd := exec.Command("git", "log", "-1", "--format=%B")
		msgCmd.Dir = parentCode
		msgOut, err := msgCmd.Output()
		if err != nil {
			t.Fatalf("git log -1 --format=%%B in %s: %v", parentCode, err)
		}
		wantMsg := "A landing title\n\nA landing body.\n\nCreated using\n - LoomYard https://x/loomyard\n - Test Author <test@example.com>\n\nLym-Landing: task"
		if got := strings.TrimSpace(string(msgOut)); got != wantMsg {
			t.Errorf("landing commit message = %q; want %q", got, wantMsg)
		}

		// No merge record is left behind on either pair.
		// The record reader is exported only to its own package's tests, so this test checks each pair's `MergeInProgress`.
		taskHandle := openFabricAtLanding(t, taskCode)
		if inProgress, err := taskHandle.MergeInProgress(); err != nil || inProgress {
			t.Errorf("task pair MergeInProgress() = (%v, %v); want (false, nil)", inProgress, err)
		}
		parentHandle := openFabricAtLanding(t, parentCode)
		if inProgress, err := parentHandle.MergeInProgress(); err != nil || inProgress {
			t.Errorf("parent pair MergeInProgress() = (%v, %v); want (false, nil)", inProgress, err)
		}
	}) {
		return
	}

	// Relies on the first step having landed into the parent pair,
	// so this task's merge-in carries that landing in cleanly.
	if !t.Run("an already landed parent is idempotent", func(t *testing.T) {
		hubforge.AddPair(t, h, "second-task")
		secondCode := h.PairCodeWorktree("second-task")
		gitkit.CommitFile(t, secondCode, "feature.txt", "task feature\n", "task: add feature.txt")
		commitTaskLoomConfig(t, h, "second-task")
		parentConfigBefore := readParentLoomConfig(t, h)

		var notices []string
		changes, notify := configNoticeSeams(t, "second-task", secondCode, &notices)
		shedfake.RequireOutcome(t, newFinalizeAt(t, "second-task", secondCode, parentCode, resolutionShuttle(secondCode, ""), true, changes, notify), shedengine.Done)
		requireOneConfigNotice(t, notices, "second-task")
		headAfterFirst := gitkit.RevParse(t, parentCode, "HEAD")

		// A second Finalize over an already-landed parent queues the notice again.
		shedfake.RequireOutcome(t, newFinalizeAt(t, "second-task", secondCode, parentCode, resolutionShuttle(secondCode, ""), true, changes, notify), shedengine.Done)
		if got := gitkit.RevParse(t, parentCode, "HEAD"); got != headAfterFirst {
			t.Errorf("parent code HEAD = %q after second Finalize; want unchanged %q (no second landing commit)", got, headAfterFirst)
		}
		if len(notices) != 2 {
			t.Errorf("notices = %q after the second Finalize; want one per Finalize", notices)
		}
		requireParentLoomConfigUnchanged(t, h, parentConfigBefore)
	}) {
		return
	}

	// Lands a fresh task with squash off, after the idempotent step so the parent already carries the earlier landing.
	if !t.Run("a non-squash landing reports the config change", func(t *testing.T) {
		hubforge.AddPair(t, h, "third-task")
		thirdCode := h.PairCodeWorktree("third-task")
		gitkit.CommitFile(t, thirdCode, "third.txt", "third feature\n", "task: add third.txt")
		commitTaskLoomConfig(t, h, "third-task")
		parentConfigBefore := readParentLoomConfig(t, h)

		var notices []string
		changes, notify := configNoticeSeams(t, "third-task", thirdCode, &notices)
		shedfake.RequireOutcome(t, newFinalizeAt(t, "third-task", thirdCode, parentCode, resolutionShuttle(thirdCode, ""), false, changes, notify), shedengine.Done)
		requireOneConfigNotice(t, notices, "third-task")
		requireParentLoomConfigUnchanged(t, h, parentConfigBefore)
	}) {
		return
	}

	// Relies on the third step's merge-in having carried the earlier landings in cleanly.
	t.Run("a dirty parent code checkout is Stuck naming it and its path until the dirt is discarded", func(t *testing.T) {
		hubforge.AddPair(t, h, "fourth-task")
		fourthCode := h.PairCodeWorktree("fourth-task")
		gitkit.CommitFile(t, fourthCode, "fourth.txt", "fourth feature\n", "task: add fourth.txt")
		gitkit.CommitFile(t, parentCode, "dirty.txt", "committed\n", "parent: add dirty.txt")
		if err := os.WriteFile(filepath.Join(parentCode, "dirty.txt"), []byte("modified\n"), 0o644); err != nil {
			t.Fatalf("modify parent dirty.txt: %v", err)
		}

		ptr := shedfake.RequireOutcome(t, newFinalizeAt(t, "fourth-task", fourthCode, parentCode, resolutionShuttle(fourthCode, ""), true, nil, nil), shedengine.Stuck)
		resolvedParent, err := filepath.EvalSymlinks(parentCode)
		if err != nil {
			t.Fatalf("EvalSymlinks(%s): %v", parentCode, err)
		}
		for _, want := range []string{resolvedParent, `"dirty.txt"`} {
			if !strings.Contains(ptr.Reason, want) {
				t.Errorf("stuck reason %q does not carry %q", ptr.Reason, want)
			}
		}

		gitkit.Git(t, parentCode, "checkout", "--", "dirty.txt")
		shedfake.RequireOutcome(t, newFinalizeAt(t, "fourth-task", fourthCode, parentCode, resolutionShuttle(fourthCode, ""), true, nil, nil), shedengine.Done)
	})
}

// trackedFile is a path and its content, committed on a hub's prime.
type trackedFile struct{ path, content string }

// plainTrackedFiles give the directory proj its own ignore rules and one tracked file.
// One more tracked file stands at the top.
var plainTrackedFiles = []trackedFile{{"proj/.gitignore", "bin/\nobj/\n"}, {"proj/src.txt", "source\n"}, {"top.txt", "top\n"}}

// plainTrackedHub is a hub whose prime commits plainTrackedFiles before the pairs task and parent are added.
var plainTrackedHub = &hubforge.Registration{
	Key:  "landingshed-plain-tracked",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		commitTrackedFilesAndAddPairs(tb, h, plainTrackedFiles)
	},
}

// commitTrackedFilesAndAddPairs commits tracked on h's prime in order, then adds the pairs task and parent.
// The pairs fork after the commits, so both carry the files.
func commitTrackedFilesAndAddPairs(tb testing.TB, h *hubforge.Hub, tracked []trackedFile) {
	tb.Helper()
	for _, f := range tracked {
		writeWithParents(tb, filepath.Join(h.PrimeWorktree(), f.path), f.content)
		gitkit.Git(tb, h.PrimeWorktree(), "add", "-f", f.path)
		gitkit.Git(tb, h.PrimeWorktree(), "commit", "-q", "-m", "add "+f.path)
	}
	hubforge.AddPair(tb, h, "task")
	hubforge.AddPair(tb, h, "parent")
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

// TestFinalize_RemovesIgnoredLeftoversOfADeletedDirectory lands a task whose parent deleted the directory proj.
// The task worktree holds files that only proj's own ignore rules ignored.
func TestFinalize_RemovesIgnoredLeftoversOfADeletedDirectory(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	type scene struct {
		task  string
		deps  landingshed.Deps
		first bool
	}
	// setup gives the task and the parent pair the tracked files, copying plainTrackedHub when tracked is nil.
	// It deletes proj on the parent and leaves leftovers in the task worktree.
	// A fastForward task has no commit of its own, so its merge-in is a fast-forward.
	// A first task has no merge record of an earlier merge-in.
	setup := func(t *testing.T, tracked []trackedFile, leftovers []string, fastForward, first bool) scene {
		t.Helper()
		var h *hubforge.Hub
		if tracked == nil {
			h = hubforge.CopyRegistered(t, plainTrackedHub)
		} else {
			h = hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
			commitTrackedFilesAndAddPairs(t, h, tracked)
		}
		task, parent := h.PairCodeWorktree("task"), h.PairCodeWorktree("parent")
		// The test commits to the parent and pushes nothing, so the parent branch tracks no upstream.
		gitkit.Git(t, parent, "branch", "--unset-upstream")
		if !fastForward {
			gitkit.CommitFile(t, task, "task.txt", "task\n", "the work of the task")
		}
		gitkit.Git(t, parent, "rm", "-r", "-q", "proj")
		gitkit.Git(t, parent, "commit", "-q", "-m", "delete proj")
		for _, leftover := range leftovers {
			writeWithParents(t, filepath.Join(task, leftover), "leftover\n")
		}

		l, err := lymcwd.ResolveWorktree(task)
		if err != nil {
			t.Fatalf("ResolveWorktree(%s): %v", task, err)
		}
		deps := landingshed.NewTestDeps(t)
		deps.WorktreeRoot = task
		deps.TaskBranch, deps.Slug, deps.ParentBranch = "task", "task", "parent"
		deps.StencilsDir = seedConflictStencil(t)
		deps.OpenFabric = func() (*fabricengine.Fabric, error) { return openFabricAtLanding(t, task), nil }
		deps.OpenParentFabric = func() (*fabricengine.Fabric, error) { return openFabricAtLanding(t, parent), nil }
		deps.ReadParentTips = readParentTipsAt(t, task)
		deps.Shuttle = resolutionShuttle(task, "")
		deps.Config = landingshed.Config{Squash: true, Conflict: "claude:test-model", ConflictTimeoutMin: 1}
		deps.TaskHead = func() (string, error) { return openFabricAtLanding(t, task).HeadSHA() }
		deps.MergeInBasePath = shedrun.MergeInBaseFile(l, shedrun.SelfRunID)
		deps.RemoveLeftovers = func(base string) ([]string, error) { return fabricengine.RemoveIgnoredLeftovers(l, base) }
		if first {
			deps.MergeRecordPath = landingshed.MergeRecordPath(t.TempDir())
		}
		return scene{task: task, deps: deps, first: first}
	}
	finalize := func(t *testing.T, deps landingshed.Deps) *landingshed.Finalize {
		t.Helper()
		fz, err := landingshed.NewFinalize(deps)
		if err != nil {
			t.Fatalf("NewFinalize() error = %v", err)
		}
		return fz
	}
	require := func(t *testing.T, task string, present bool, paths ...string) {
		t.Helper()
		for _, path := range paths {
			_, err := os.Lstat(filepath.Join(task, path))
			if got := err == nil; got != present {
				t.Errorf("%s present = %v (%v); want %v", path, got, err, present)
			}
		}
	}

	leftovers := []string{"proj/bin/x", "proj/obj/y"}
	lands := []struct {
		name string
		// tracked is nil for the plain tracked files of plainTrackedHub.
		tracked     []trackedFile
		leftovers   []string
		fastForward bool
		first       bool
		// killed stops the first call right after the merge-in, before the merge record is written.
		killed bool
	}{
		{name: "ATrueMergeInRemovesThemAndLands", leftovers: leftovers},
		{name: "AFastForwardMergeInRemovesThemAndLands", leftovers: leftovers, fastForward: true},
		{name: "ATasksFirstMergeInRemovesThem", leftovers: leftovers, first: true},
		{name: "AResumeAfterAStopBehindAFirstMergeInRemovesThem", leftovers: leftovers, first: true, killed: true},
		{name: "AResumeAfterAStopBehindALaterMergeInRemovesThem", leftovers: leftovers, killed: true},
		{
			// Git re-includes no file under an excluded directory, so the nested negation keeps nothing.
			name:      "ANegationUnderAnIgnoredDirectoryKeepsNothing",
			tracked:   []trackedFile{{"proj/sub/.gitignore", "!keep.txt\n"}, {"proj/.gitignore", "sub/\n"}},
			leftovers: []string{"proj/sub/keep.txt"},
		},
	}
	for _, tt := range lands {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := setup(t, tt.tracked, tt.leftovers, tt.fastForward, tt.first)
			if tt.killed {
				before := gitkit.RevParse(t, s.task, "HEAD")
				stopped := s.deps
				stopped.RemoveLeftovers = func(string) ([]string, error) { return nil, errors.New("stopped") }
				if _, _, err := finalize(t, stopped).Call(context.Background()); err == nil {
					t.Fatal("Call() = nil error; want the stop")
				}
				base, err := os.ReadFile(s.deps.MergeInBasePath)
				if err != nil || strings.TrimSpace(string(base)) != before {
					t.Fatalf("merge-in base = %q, %v; want the pre-merge head %s", base, err, before)
				}
			}

			shedfake.RequireOutcome(t, finalize(t, s.deps), shedengine.Done)

			require(t, s.task, false, tt.leftovers...)
			if _, err := os.Stat(s.deps.MergeInBasePath); !os.IsNotExist(err) {
				t.Errorf("merge-in base file stat = %v; want it removed", err)
			}
		})
	}

	t.Run("AFileNoRuleIgnoredASymlinkAndANestedRepositoryStay", func(t *testing.T) {
		t.Parallel()
		s := setup(t, nil, []string{"proj/bin/x", "proj/obj/repo/inner.txt"}, false, false)
		gitkit.Git(t, filepath.Join(s.task, "proj", "obj", "repo"), "init", "-q")
		if err := os.Symlink("x", filepath.Join(s.task, "proj", "bin", "link")); err != nil {
			t.Skipf("no symlink on this host: %v", err)
		}
		stopped := s.deps
		stopped.RemoveLeftovers = func(string) ([]string, error) { return nil, errors.New("stopped") }
		if _, _, err := finalize(t, stopped).Call(context.Background()); err == nil {
			t.Fatal("Call() = nil error; want the stop")
		}
		// A file no rule ignored would halt the first call before its merge-in, so it appears behind the stop.
		writeWithParents(t, filepath.Join(s.task, "proj", "notes.txt"), "notes\n")

		pointer := shedfake.RequireOutcome(t, finalize(t, s.deps), shedengine.Stuck)

		// Git names a directory that holds no tracked file by itself, not the files in it.
		const want = "the task worktree has uncommitted changes before the merge-in: proj/; " +
			"commit or remove them on the task branch, then resume"
		if pointer.Reason != want {
			t.Errorf("reason = %q; want %q", pointer.Reason, want)
		}
		require(t, s.task, false, "proj/bin/x")
		require(t, s.task, true, "proj/notes.txt", "proj/bin/link", "proj/obj/repo/inner.txt")
	})

	t.Run("ATrackedChangeStillHalts", func(t *testing.T) {
		t.Parallel()
		s := setup(t, nil, leftovers, false, false)
		writeWithParents(t, filepath.Join(s.task, "top.txt"), "changed\n")

		pointer := shedfake.RequireOutcome(t, finalize(t, s.deps), shedengine.Stuck)

		if !strings.Contains(pointer.Reason, "before the merge-in") {
			t.Errorf("reason = %q; want the dirty tree before the merge-in", pointer.Reason)
		}
		require(t, s.task, true, leftovers...)
		if content, err := os.ReadFile(filepath.Join(s.task, "top.txt")); err != nil || string(content) != "changed\n" {
			t.Errorf("top.txt = %q, %v; want the change untouched", content, err)
		}
	})
}

// commitTaskLoomConfig commits a loom config change on the task pair's tracked side.
// That is the change Finalize reports and never carries.
func commitTaskLoomConfig(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()
	gitkit.CommitFile(t, h.PairRecordsSibling(slug), configengine.ConfigFileRel("loom"), "task_setting: "+slug+"\n", slug+": change loom config")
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

// requireOneConfigNotice fails unless notices holds a notice naming taskBranch and the loom config file.
func requireOneConfigNotice(t *testing.T, notices []string, taskBranch string) {
	t.Helper()
	if len(notices) == 0 {
		t.Fatal("no notice queued; want one naming the changed config file")
	}
	last := notices[len(notices)-1]
	for _, want := range []string{taskBranch, "loom.yaml", "loom.task_setting: base absent, tip " + taskBranch} {
		if !strings.Contains(last, want) {
			t.Errorf("notice %q does not carry %q", last, want)
		}
	}
}
