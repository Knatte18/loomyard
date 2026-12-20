// resetflow_test.go drives the reset plan and the run record's archive over real state and real git.

package websterengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/websterengine"
)

// resetRun is a rig whose pair branch holds the commits first and head, with batch 1 recorded as started at first.
type resetRun struct {
	*webRig
	first, head string
	deps        websterengine.ResetDeps
}

func newResetRun(t *testing.T) *resetRun {
	t.Helper()
	r := newWebRig(t)
	first := r.commit(t, "a.txt", "one", "first")
	head := r.commit(t, "b.txt", "two", "second")
	st := &websterengine.State{}
	st.Batches = map[int]*websterengine.BatchState{1: {Slug: "one", Kind: "fork", StartSHA: first}}
	r.save(t, st)
	return &resetRun{webRig: r, first: first, head: head, deps: websterengine.ResetDeps{
		Geom:   r.geom,
		State:  st,
		Branch: hubforge.OpenFabric(t, r.hub).CurrentBranch,
	}}
}

// wantSHA requires a plan for to that moves to want.
func (r *resetRun) wantSHA(t *testing.T, to websterengine.ResetTarget, batch int, want string) {
	t.Helper()
	plan, err := websterengine.PlanReset(r.deps, to, batch)
	if err != nil || plan.ArchiveOnly || plan.Target != to || plan.SHA != want {
		t.Errorf("PlanReset(%s) = %+v, %v; want %s", to, plan, err, want)
	}
}

// wantRefusal requires a refusal of to.
func (r *resetRun) wantRefusal(t *testing.T, to websterengine.ResetTarget) {
	t.Helper()
	if plan, err := websterengine.PlanReset(r.deps, to, 0); err == nil {
		t.Errorf("PlanReset(%s) = %+v; want a refusal", to, plan)
	}
}

// commitAside commits path on a new branch off base and returns the commit, leaving the pair's branch checked out.
func (r *resetRun) commitAside(t *testing.T, base, path string) string {
	t.Helper()
	branch := gitkit.CurrentBranch(t, r.root)
	r.git(t, "checkout", "-b", "aside-"+path, base)
	commit := r.commit(t, path, path, path)
	r.git(t, "checkout", branch)
	return commit
}

func TestResetFlow(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("a merge in progress refuses", func(t *testing.T) {
		t.Parallel()
		r := newResetRun(t)
		side := r.commitAside(t, r.first, "side.txt")
		r.git(t, "merge", "--no-ff", "--no-commit", side)
		// A standalone reset refuses no tracked change, so only the merge itself can refuse the staged side file.
		r.deps.Standalone = true
		r.wantRefusal(t, websterengine.ResetToStart)
	})

	t.Run("no recorded target and a missing commit refuse", func(t *testing.T) {
		t.Parallel()
		r := newResetRun(t)
		r.wantRefusal(t, websterengine.ResetToPreFix)
		r.deps.State.PreFixHead = strings.Repeat("ab", 20)
		r.wantRefusal(t, websterengine.ResetToPreFix)
	})

	t.Run("a tracked change the run did not write refuses and an untracked file is no dirt", func(t *testing.T) {
		t.Parallel()
		r := newResetRun(t)
		if err := os.WriteFile(filepath.Join(r.root, "scratch.txt"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.wantSHA(t, websterengine.ResetToStart, 0, r.first)
		if err := os.WriteFile(filepath.Join(r.root, "b.txt"), []byte("edited"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.wantRefusal(t, websterengine.ResetToStart)
		// A standalone reset leaves tracked changes to git's keep form, so they refuse nothing.
		r.deps.Standalone = true
		r.wantSHA(t, websterengine.ResetToStart, 0, r.first)
	})

	t.Run("start resolves the oldest start and the merge base of diverging starts", func(t *testing.T) {
		t.Parallel()
		r := newResetRun(t)
		r.deps.State.Batches[2] = &websterengine.BatchState{Slug: "two", StartSHA: r.head}
		r.wantSHA(t, websterengine.ResetToStart, 0, r.first)

		r.deps.State.Batches[1].StartSHA = r.commitAside(t, r.first, "s1.txt")
		r.deps.State.Batches[2].StartSHA = r.commitAside(t, r.first, "s2.txt")
		r.wantSHA(t, websterengine.ResetToStart, 0, r.first)
	})

	t.Run("starts with no common ancestor archive without moving", func(t *testing.T) {
		t.Parallel()
		r := newResetRun(t)
		const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"
		r.deps.State.Batches = map[int]*websterengine.BatchState{
			1: {Slug: "one", StartSHA: r.git(t, "commit-tree", emptyTree, "-m", "orphan 1")},
			2: {Slug: "two", StartSHA: r.git(t, "commit-tree", emptyTree, "-m", "orphan 2")},
		}
		plan, err := websterengine.PlanReset(r.deps, websterengine.ResetToStart, 0)
		if err != nil || !plan.ArchiveOnly || plan.SHA != "" || r.head != gitkit.RevParse(t, r.root, "HEAD") {
			t.Errorf("PlanReset(start) = %+v, %v; want an archive-only plan and HEAD left at %s", plan, err, r.head)
		}
	})

	t.Run("the batch targets resolve their recorded commits", func(t *testing.T) {
		t.Parallel()
		r := newResetRun(t)
		r.wantSHA(t, websterengine.ResetToBatchStart, 1, r.first)

		report := filepath.Join(r.geom.ReportsDir, websterengine.ReportFileName(1, "one"))
		if err := os.MkdirAll(r.geom.ReportsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := websterengine.WriteReport(report, &websterengine.Report{Status: websterengine.ReportStatusOK, HeadSHA: r.head[:9]}); err != nil {
			t.Fatal(err)
		}
		r.wantSHA(t, websterengine.ResetToReportHead, 1, r.head)

		if err := websterengine.WriteReport(report, &websterengine.Report{Status: websterengine.ReportStatusOK, HeadSHA: "abcdef123"}); err != nil {
			t.Fatal(err)
		}
		if plan, err := websterengine.PlanReset(r.deps, websterengine.ResetToReportHead, 1); err == nil {
			t.Errorf("PlanReset(report-head) over a head naming no commit = %+v; want a refusal", plan)
		}

		bs := r.deps.State.Batches[1]
		bs.Terminal, bs.Digest = true, &websterengine.Digest{HeadSHA: r.head}
		r.wantSHA(t, websterengine.ResetToLastBatchHead, 0, r.head)

		aside := r.commitAside(t, r.first, "diverged.txt")
		r.deps.State.Batches[2] = &websterengine.BatchState{Slug: "two", Terminal: true, Digest: &websterengine.Digest{HeadSHA: aside}}
		r.wantRefusal(t, websterengine.ResetToLastBatchHead)
	})

	t.Run("a reset to start archives the run record", func(t *testing.T) {
		t.Parallel()
		r := newResetRun(t)
		plan, err := websterengine.PlanReset(r.deps, websterengine.ResetToStart, 0)
		if err != nil {
			t.Fatalf("PlanReset(start) error = %v", err)
		}
		r.git(t, "reset", "--hard", plan.SHA)
		prompt := filepath.Join(r.geom.PromptsDir, "01.md")
		if err := os.MkdirAll(r.geom.PromptsDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(prompt, []byte("p"), 0o644); err != nil {
			t.Fatal(err)
		}

		warnings, err := websterengine.ArchiveRunAfterReset(nil, r.geom, r.deps.State)

		if err != nil || len(warnings) != 0 {
			t.Fatalf("ArchiveRunAfterReset() = %q, %v; want the record archived with no warning", warnings, err)
		}
		st, err := websterengine.LoadState(r.geom.WebsterDir, r.geom.ScratchDir)
		if err != nil || st != nil {
			t.Errorf("LoadState() after the archive = %+v, %v; want no state", st, err)
		}
		if archived, _ := filepath.Glob(filepath.Join(r.geom.WebsterDir, "state-*.json")); len(archived) != 1 {
			t.Errorf("archived state files = %v; want one", archived)
		}
		if _, err := os.Stat(prompt); !os.IsNotExist(err) {
			t.Errorf("stat(prompt) = %v; want the rendered prompts cleared", err)
		}
		if _, err := os.Stat(r.geom.ReportsDir); err != nil {
			t.Errorf("stat(reports dir) = %v; want it recreated", err)
		}
	})

	t.Run("a run with no state refuses", func(t *testing.T) {
		t.Parallel()
		r := newResetRun(t)
		r.deps.State = nil
		r.wantRefusal(t, websterengine.ResetToStart)
	})

	t.Run("a pending finding whose suspect path differs blocks the archive until restored", func(t *testing.T) {
		t.Parallel()
		r := newResetRun(t)
		suspect := filepath.Join(r.root, "b.txt")
		r.deps.State.PendingAuditFindings = []websterengine.PendingAuditFinding{{ID: "f1", Class: "parent-write", Detail: "d", Paths: []string{suspect}}}
		if err := os.WriteFile(suspect, []byte("edited"), 0o644); err != nil {
			t.Fatal(err)
		}

		_, err := websterengine.ArchiveRunAfterReset(nil, r.geom, r.deps.State)
		if !errors.Is(err, websterengine.ErrPendingAuditFindings) {
			t.Errorf("ArchiveRunAfterReset() = %v; want ErrPendingAuditFindings", err)
		}
		r.load(t)

		r.git(t, "checkout", "--", "b.txt")

		planFile := filepath.Join(r.geom.PlanDir, "01-new.md")
		if err := os.MkdirAll(r.geom.PlanDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(planFile, []byte("new"), 0o644); err != nil {
			t.Fatal(err)
		}
		r.deps.State.PlanFileHashes = map[string]string{"00-overview.md": "recorded"}
		r.deps.State.PendingAuditFindings[0].Paths = []string{planFile}
		if _, err := websterengine.ArchiveRunAfterReset(nil, r.geom, r.deps.State); !errors.Is(err, websterengine.ErrPendingAuditFindings) {
			t.Errorf("ArchiveRunAfterReset() over a changed plan file = %v; want ErrPendingAuditFindings", err)
		}
		r.deps.State.PendingAuditFindings[0].Paths = []string{suspect}

		warnings, err := websterengine.ArchiveRunAfterReset(nil, r.geom, r.deps.State)
		if err != nil || len(warnings) != 1 {
			t.Errorf("ArchiveRunAfterReset() = %q, %v; want one dropped-finding warning", warnings, err)
		}
	})

	t.Run("a held run lock refuses the reset and the record archive", func(t *testing.T) {
		t.Parallel()
		r := newResetRun(t)
		if err := os.MkdirAll(r.geom.ScratchDir, 0o755); err != nil {
			t.Fatal(err)
		}
		held, locked, err := lock.TryAcquireWriteLock(filepath.Join(r.geom.ScratchDir, "run.lock"))
		if err != nil || !locked {
			t.Fatalf("hold run.lock: %v, %v", locked, err)
		}
		t.Cleanup(func() { _ = held.Release() })
		dest := filepath.Join(t.TempDir(), "record")

		if _, err := websterengine.PlanReset(r.deps, websterengine.ResetToStart, 0); !errors.Is(err, websterengine.ErrRunBusy) {
			t.Errorf("PlanReset(start) under a held run lock = %v; want ErrRunBusy", err)
		}

		if err := websterengine.ArchiveRunRecord(r.geom, dest); !errors.Is(err, websterengine.ErrRunBusy) {
			t.Errorf("ArchiveRunRecord() under a held run lock = %v; want ErrRunBusy", err)
		}
		if st := r.load(t); st.Batches[1] == nil {
			t.Error("a refused archive moved the run record")
		}
		if _, err := websterengine.PlanReset(r.deps, websterengine.ResetToReportHead, 1); errors.Is(err, websterengine.ErrRunBusy) {
			t.Errorf("PlanReset(report-head) under a held run lock = %v; Master runs it inside its run", err)
		}
		if err := held.Release(); err != nil {
			t.Fatal(err)
		}

		taken := filepath.Join(dest, "state.json")
		if err := os.MkdirAll(dest, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(taken, []byte("stale"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := websterengine.ArchiveRunRecord(r.geom, dest); err == nil {
			t.Error("ArchiveRunRecord() over a destination holding state.json = nil; want a refusal")
		}
		if st := r.load(t); st.Batches[1] == nil {
			t.Error("a colliding archive moved the run record")
		}
		if err := os.Remove(taken); err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if err := websterengine.ArchiveRunRecord(r.geom, dest); err != nil {
				t.Fatalf("ArchiveRunRecord() = %v", err)
			}
		}
		if _, err := os.Stat(taken); err != nil {
			t.Errorf("archived state.json: %v", err)
		}
	})
}
