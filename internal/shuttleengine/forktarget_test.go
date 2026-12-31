// forktarget_test.go checks which changes to a real worktree the audit of a run's forks names.

package shuttleengine

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestForkAuditNamesOnlyWhatChangedWhileTheForksRan(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const guid = "strand-1"
	root := t.TempDir()
	target, runDir := filepath.Join(root, "target"), filepath.Join(root, "runs", "run-1")
	output := filepath.Join(target, "review.md")
	for _, dir := range []string{runDir, filepath.Join(target, ".scratch", "gitcheck-x")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path string) {
		t.Helper()
		if err := os.WriteFile(path, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	gitkit.Git(t, target, "init", "-b", "task")
	gitkit.Git(t, target, "commit", "--allow-empty", "-m", "first")

	record := RunState{RunID: "run-1", StrandGUID: guid, SessionID: "session-1", Outcome: runOutcomeRunning, OutputFiles: []string{output}, ForkTargetDir: target}
	if err := saveRunState(runDir, record); err != nil {
		t.Fatal(err)
	}
	engine := &forkReaderEngine{}
	runner := NewDetachedRunner(&fakeReed{}, singleEngineSet(engine), target, filepath.Join(root, "standalone-worktree"), target, Config{RunDir: filepath.Join(root, "runs")})
	runner.SetClock(&awaitClock{fakeClock: newFakeClock(time.Unix(0, 0))})
	run := &Run{runner: runner, runDir: runDir, state: record}

	start := func() {
		t.Helper()
		if err := MarkForkStart(runDir, target); err != nil {
			t.Fatalf("MarkForkStart() = %v", err)
		}
	}
	await := func() {
		t.Helper()
		if _, ready, err := runner.AwaitForks(context.Background(), guid, 0); err != nil || !ready {
			t.Fatalf("AwaitForks() = ready %v, %v; want ready", ready, err)
		}
	}
	audited := func() ForkTarget {
		t.Helper()
		audit, err := run.auditForks(engine)
		if err != nil || audit.Target == nil {
			t.Fatalf("auditForks() = target %+v, %v; want a target", audit.Target, err)
		}
		if len(audit.Target.Uncompared) != 0 {
			t.Errorf("uncompared = %q; want every point compared", audit.Target.Uncompared)
		}
		return *audit.Target
	}

	await()
	engine.AuditForksResult = ForkAudit{Forks: []ForkReport{{WritePaths: []string{
		output, filepath.Join(target, "review.lens-scope.md"), filepath.Join(target, ".scratch", "a.txt"),
		filepath.Join(root, "outside.txt"), filepath.Join(target, "internal", "a.go"),
	}}}}
	audit, err := run.auditForks(engine)
	if err != nil || audit.Target == nil || len(audit.Target.Uncompared) != 1 || len(audit.Target.Changes) != 0 {
		t.Fatalf("auditForks() before any mark = target %+v, %v; want one that says nothing was compared", audit.Target, err)
	}
	if got := audit.Forks[0].TargetWritePaths; !slices.Equal(got, []string{"internal/a.go"}) {
		t.Errorf("written paths in the target = %q; want internal/a.go alone", got)
	}

	start()
	write(filepath.Join(target, ".scratch", "gitcheck-x", "a.txt"))
	write(output)
	write(filepath.Join(target, "review.lens-scope.md"))
	await()
	gitkit.Git(t, target, "commit", "--allow-empty", "-m", "by the session between two waves")
	start()
	await()
	if got := audited(); len(got.Changes) != 0 || got.EndUnmarked {
		t.Errorf("target after two clean waves = %+v; want no change and every end marked", got)
	}

	start()
	write(filepath.Join(target, "new.txt"))
	start()
	await()
	if got := audited(); len(got.Changes) != 1 || !slices.Equal(got.Changes[0].Paths, []string{"new.txt"}) || got.EndUnmarked {
		t.Errorf("target after a fork wrote new.txt = %+v; want that one change, kept by the second fork's mark", got)
	}

	start()
	gitkit.Git(t, target, "commit", "--allow-empty", "-m", "after an unawaited wave")
	if got := audited(); len(got.Changes) != 1 || !got.EndUnmarked || len(got.ChangesByRunEnd) != 1 || !strings.HasPrefix(got.ChangesByRunEnd[0].What, "HEAD moved") {
		t.Errorf("target after an unawaited wave = %+v; want the moved HEAD apart, as a change by the end of the run", got)
	}

	// Without its marks the run starts over.
	remove := func(path string) {
		t.Helper()
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
	}
	tracked, stray, late := filepath.Join(target, "tracked.txt"), filepath.Join(target, "stray.txt"), filepath.Join(target, "late.txt")
	write(tracked)
	gitkit.Git(t, target, "add", "tracked.txt")
	gitkit.Git(t, target, "commit", "-m", "a tracked file")
	remove(filepath.Join(runDir, forkTargetFileName))
	changedPaths := func() []string {
		t.Helper()
		var paths []string
		for _, change := range audited().Changes {
			paths = append(paths, change.Paths...)
		}
		return paths
	}

	start()
	write(stray)
	await()
	if got := changedPaths(); !slices.Equal(got, []string{"stray.txt"}) {
		t.Errorf("changed paths with a stray file still there = %q; want stray.txt", got)
	}
	remove(stray)
	if got := changedPaths(); len(got) != 0 {
		t.Errorf("changed paths once the stray file is gone again = %q; want none", got)
	}
	write(late)
	start()
	remove(late)
	remove(tracked)
	await()
	write(tracked)
	if got := changedPaths(); !slices.Equal(got, []string{"tracked.txt"}) {
		t.Errorf("changed paths after an undone edit of a tracked file = %q; want tracked.txt alone", got)
	}
	if got := audited().PassedFiles; !slices.Equal(got, []string{"late.txt", "stray.txt"}) {
		t.Errorf("files that came and went = %q; want late.txt and stray.txt", got)
	}
	gitkit.Git(t, target, "commit", "--allow-empty", "-m", "after the forks")
	if got := changedPaths(); !slices.Equal(got, []string{"stray.txt", "late.txt", "tracked.txt"}) {
		t.Errorf("changed paths beside a moved HEAD = %q; want every one", got)
	}
}
