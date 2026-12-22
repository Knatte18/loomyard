//go:build !windows

// broadrig_test.go is the hub rig of the package's external tests.
// It holds the hub templates, the fixtures over their copies and the pair assertions.
// It also holds the live processes that hold a pair's locks.

package pairteardown_test

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/runproc"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
)

// plainPairShape is the start hub of a test that needs one plain pair under the template's slug.
var plainPairShape = hubforge.Shape{Anchor: ".", Pairs: []string{hubforge.TemplatePairSlug}}

// primedPair is a hub holding the template pair, pushed once, with a code and a records commit origin lacks.
// A step that hands a run over takes a copy of it, so no step adds a pair or pushes one of its own.
var primedPair = &hubforge.Registration{
	Key:  "pairteardown-primed-pair",
	Base: plainPairShape,
	Build: func(tb testing.TB, h *hubforge.Hub) {
		const slug = hubforge.TemplatePairSlug
		pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
		if err != nil {
			tb.Fatalf("ResolveWorktree: %v", err)
		}
		if _, err := fabricengine.PushPairAnchored(pair, fabricengine.EnvSyncOptions(), fabriclayout.PairPush{LockWait: fabriclayout.LockWaitUnbounded}); err != nil {
			tb.Fatalf("priming push error = %v", err)
		}
		gitkit.CommitFile(tb, h.PairCodeWorktree(slug), "code-file.txt", "code\n", "code transition")
		gitkit.CommitFile(tb, h.PairRecordsSibling(slug), "records-file.txt", "records\n", "records transition")
	},
}

// copyTeardownHub returns a copy of a hub with an origin that holds one plain pair under the template's slug.
func copyTeardownHub(t *testing.T) *hubforge.Hub {
	t.Helper()

	return hubforge.CopyHub(t, plainPairShape)
}

// orphanHub copies the primed hub and gives its template pair a local commit origin lacks and an uncommitted file.
func orphanHub(t *testing.T) *hubforge.Hub {
	t.Helper()

	h := hubforge.CopyRegistered(t, primedPair)
	code := h.PairCodeWorktree(hubforge.TemplatePairSlug)
	gitkit.CommitFile(t, code, "local.txt", "local\n", "a commit origin lacks")
	if err := os.WriteFile(filepath.Join(code, "uncommitted.txt"), []byte("uncommitted\n"), 0o644); err != nil {
		t.Fatalf("write the uncommitted file: %v", err)
	}
	return h
}

// requirePairState fails the test unless both worktrees and both local branches of the pair slug stand, or none does.
// stands says which of the two is wanted.
func requirePairState(t *testing.T, h *hubforge.Hub, slug string, stands bool) {
	t.Helper()

	for _, path := range []string{h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)} {
		_, err := os.Stat(path)
		if err != nil && !os.IsNotExist(err) {
			t.Fatalf("stat %s: %v", path, err)
		}
		if got := err == nil; got != stands {
			t.Errorf("worktree %s stands = %v; want %v", path, got, stands)
		}
	}
	branches := map[string]string{
		h.Location.WorktreePath(): slug,
		h.PrimeRecords():          fabriclayout.RecordsBranchName(slug),
	}
	for dir, branch := range branches {
		if got := gitkit.Git(t, dir, "branch", "--list", branch) != ""; got != stands {
			t.Errorf("branch %s stands = %v; want %v", branch, got, stands)
		}
	}
}

// requirePairGone fails the test unless neither the code worktree nor the records sibling of slug is on disk.
func requirePairGone(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	for _, path := range []string{h.PairCodeWorktree(slug), h.PairRecordsSibling(slug)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("stat %s error = %v; want the pair gone", path, err)
		}
	}
}

// ownerArchiveTags returns the owner archive tags of slug on the bare repository bare.
func ownerArchiveTags(t *testing.T, bare, slug string) []string {
	t.Helper()

	return strings.Fields(gitkit.Git(t, bare, "tag", "--list", fabriclayout.OwnerArchiveTagPrefix+slug+"/*"))
}

// registerLiveProcess starts a sleeping process and registers it under slug in the hub's process registry.
// The process inherits the open files in inherited.
// The process group is killed when the test ends.
func registerLiveProcess(t *testing.T, h *hubforge.Hub, slug string, inherited ...*os.File) {
	t.Helper()

	sleeper := execkit.Command("sleep", "300")
	sleeper.ExtraFiles = inherited
	sleeper.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := sleeper.Start(); err != nil {
		t.Fatalf("start the sleeping process: %v", err)
	}
	t.Cleanup(func() {
		_ = syscall.Kill(-sleeper.Process.Pid, syscall.SIGKILL)
		_ = sleeper.Wait()
	})
	record := runproc.ChildRecord(sleeper.Process.Pid, runproc.RoleBatten, []string{"sleep", "300"})
	if err := runproc.Register(fabriclayout.RunProcDir(h.Path), slug, record); err != nil {
		t.Fatalf("register the sleeping process: %v", err)
	}
}

// holdRunLockFromLiveProcess takes the run lock of the pair slug.
// It leaves the lock held by a registered sleeping process alone.
func holdRunLockFromLiveProcess(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	pair, err := lymcwd.NamedWorktree(h.Path, slug)
	if err != nil {
		t.Fatalf("locate the pair %s: %v", slug, err)
	}
	lockPath := shedrun.RunLock(pair, shedrun.SelfRunID)
	if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
		t.Fatalf("create the run lock's directory: %v", err)
	}
	file, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		t.Fatalf("open the run lock: %v", err)
	}
	// The flock belongs to the open file, so it stays with the child that inherits it once this handle is closed.
	defer file.Close()
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		t.Fatalf("take the run lock: %v", err)
	}
	registerLiveProcess(t, h, slug, file)
}

// handOverFixture is a hub pair with local transitions on both sides and a registered sleeping process.
// Another machine's takeover entry for the pair's run may sit on origin's records branch.
type handOverFixture struct {
	h        *hubforge.Hub
	slug     string
	pair     *lymcwd.Location
	entry    shedengine.Takeover
	sleeper  *exec.Cmd
	sleeperG chan struct{}
}

// newHandOverFixture copies the primed hub.
// It builds the fixture around the hub's pair and registers a sleeping process under the pair's slug.
// The takeover entry is on the pair's records branch only when plantTakeover is set.
func newHandOverFixture(t *testing.T, plantTakeover bool) *handOverFixture {
	t.Helper()

	h := hubforge.CopyRegistered(t, primedPair)
	const slug = hubforge.TemplatePairSlug
	pair, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(slug))
	if err != nil {
		t.Fatalf("ResolveWorktree: %v", err)
	}
	f := &handOverFixture{h: h, slug: slug, pair: pair, entry: shedengine.Takeover{Machine: "oslo-takeover-test", Subject: "sub", At: "2026-11-16T10:00:00Z"}}

	if plantTakeover {
		f.plantRunRecord(t, fabriclayout.RecordsBranchName(gitkit.CurrentBranch(t, h.PairCodeWorktree(slug))), slug, shedengine.Status{State: shedengine.StateRunning}, &f.entry)
	}

	sleeper := execkit.Command("sleep", "300")
	sleeper.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := sleeper.Start(); err != nil {
		t.Fatalf("start the sleeping process: %v", err)
	}
	f.sleeper, f.sleeperG = sleeper, make(chan struct{})
	go func() {
		_ = sleeper.Wait()
		close(f.sleeperG)
	}()
	t.Cleanup(func() { _ = syscall.Kill(-sleeper.Process.Pid, syscall.SIGKILL) })
	if err := runproc.Register(fabriclayout.RunProcDir(h.Path), slug, runproc.ChildRecord(sleeper.Process.Pid, runproc.RoleBatten, []string{"sleep", "300"})); err != nil {
		t.Fatalf("register the sleeping process: %v", err)
	}
	return f
}

// plantRunRecord commits the status file of the run slug on branch from a second clone of the records origin.
// It then pushes the commit.
// A non-nil takeover is written as the record's takeover entry.
func (f *handOverFixture) plantRunRecord(t *testing.T, branch, slug string, status shedengine.Status, takeover *shedengine.Takeover) {
	t.Helper()

	_, statusRel, err := shedrun.TreeRunFileRels(slug)
	if err != nil {
		t.Fatalf("TreeRunFileRels(%q): %v", slug, err)
	}
	status.Takeover = takeover
	content, err := json.Marshal(status)
	if err != nil {
		t.Fatalf("marshal the status: %v", err)
	}
	other := filepath.Join(t.TempDir(), "other")
	gitkit.Git(t, filepath.Dir(other), "clone", "--branch", branch, f.h.RecordsBare, other)
	gitkit.CommitFile(t, other, statusRel, string(content), "run record of "+slug)
	gitkit.Git(t, other, "push", "origin", branch)
}

// writeLocalBattenRecord writes the local batten record of the fixture's run, held at Land and holding a pause intent.
func (f *handOverFixture) writeLocalBattenRecord(t *testing.T) shedengine.Status {
	t.Helper()

	status := shedengine.Status{State: shedengine.StatePaused, CurrentProducer: "Land", PauseIntent: &shedengine.PauseIntent{By: "test", At: "2026-11-16T09:00:00Z"}}
	if err := state.WriteJSON(shedrun.StatusFile(f.h.Location, f.slug), shedrun.StatusLock(f.h.Location, f.slug), status); err != nil {
		t.Fatalf("write the local batten record: %v", err)
	}
	return status
}

// requireProcessEnded fails the test unless the sleeping process exits.
func (f *handOverFixture) requireProcessEnded(t *testing.T) {
	t.Helper()

	select {
	case <-f.sleeperG:
	case <-time.After(30 * time.Second):
		t.Fatalf("the registered process %d is still running; want it ended by the hand-over", f.sleeper.Process.Pid)
	}
}

// requireHandedOver fails the test unless err wraps ErrHandedOver and names the entry's machine.
func (f *handOverFixture) requireHandedOver(t *testing.T, err error) {
	t.Helper()

	if !errors.Is(err, fabricengine.ErrHandedOver) || !strings.Contains(err.Error(), f.entry.Machine) {
		t.Fatalf("PushRun() error = %v; want one wrapping ErrHandedOver and naming %q", err, f.entry.Machine)
	}
}

// requireMark fails the test unless the hub holds this machine's hand-over mark naming the entry's machine.
func (f *handOverFixture) requireMark(t *testing.T) {
	t.Helper()

	mark, found, err := fabricengine.ReadHandOverMark(f.h.Path, f.slug)
	if err != nil || !found || mark.Machine != f.entry.Machine {
		t.Errorf("ReadHandOverMark() = %+v, %v, %v; want a mark naming %q", mark, found, err, f.entry.Machine)
	}
}
