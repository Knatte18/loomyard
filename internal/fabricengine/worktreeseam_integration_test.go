// worktreeseam_integration_test.go checks where fabric fires its worktree seam.
// It also checks that a seam failure is a warning and never fails a verb.
// It installs the process-wide seam, so it runs without t.Parallel;
// a recorder reports only the events under the hub a subtest asks about, and the fake seam it wraps refuses on request.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/fabrickit"
	"github.com/Knatte18/loomyard/internal/testkit/logcapture"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// seamHeal is the way forward every seam warning names.
const seamHeal = "lym heddle render"

// excludeLinesCheck names the recorded check that every excluded path had its exclude line when the event fired.
const excludeLinesCheck = "exclude lines"

// fakeWorktreeSeam fails the events under a directory it was told to fail and takes every other.
type fakeWorktreeSeam struct {
	mu        sync.Mutex
	failUnder string
}

func (s *fakeWorktreeSeam) Made(event fabriclayout.WorktreeEvent) error {
	return s.hear(event)
}

func (s *fakeWorktreeSeam) TookIn(event fabriclayout.WorktreeEvent) error {
	return s.hear(event)
}

func (s *fakeWorktreeSeam) hear(event fabriclayout.WorktreeEvent) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failUnder != "" && within(event.Root, s.failUnder) {
		return errors.New("the fake seam refuses")
	}
	return nil
}

// failWithin makes the seam fail every event under dir; an empty dir heals it.
func (s *fakeWorktreeSeam) failWithin(dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.failUnder = dir
}

// within reports whether path is dir or lies under it.
func within(path, dir string) bool {
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// excludeLinesPresent reports whether every path the event excludes has its anchored line in the exclude file.
// The exclude file is the one of the repository checked out at the event's root.
func excludeLinesPresent(t *testing.T, event fabriclayout.WorktreeEvent) bool {
	t.Helper()
	commonDir := strings.TrimSpace(gitkit.Git(t, event.Root, "rev-parse", "--git-common-dir"))
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(event.Root, commonDir)
	}
	content, err := os.ReadFile(filepath.Join(commonDir, "info", "exclude"))
	if err != nil {
		return false
	}
	lines := strings.Split(string(content), "\n")
	for _, path := range event.Excluded {
		if !slices.Contains(lines, "/"+path) {
			return false
		}
	}
	return true
}

// TestWorktreeSeam_Events covers when fabric fires its worktree seam and what the events hold.
// It also covers that a failing seam is a warning and never a failed verb.
// It runs without t.Parallel because it installs the process-wide seam and captures the logger.
func TestWorktreeSeam_Events(t *testing.T) {
	tiergate.Require(t, 1)
	logs := logcapture.Capture(t)

	t.Run("With no seam installed a pull that fast-forwards warp carries no warning", func(t *testing.T) {
		hub := newOriginHub(t)
		originCommitFile(t, hub.CodeBare, hub.primeBranch, "AGENTS.md", "moved")

		result, err := hubforge.OpenFabric(t, hub.Hub).Pull(fabricengine.SyncOptions{})
		if err != nil {
			t.Fatalf("Pull() error = %v", err)
		}
		if !result.WarpAdvanced || result.SeamWarning != "" {
			t.Errorf("Pull() WarpAdvanced = %v, SeamWarning = %q; want warp advanced with no warning", result.WarpAdvanced, result.SeamWarning)
		}
		if warning := fabricengine.NotifyWorktreeMadeAt(hub.PrimeWorktree()); warning != "" {
			t.Errorf("NotifyWorktreeMadeAt() with no seam = %q; want none", warning)
		}
	})

	// Every later subtest's template copy is taken before the seam is installed:
	// a template's first build must not run under the fake seam.
	// The reconcile fixtures copy the "." shape inside buildReconcileFixture, so one copy here builds that template first.
	hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	boltOnlyOrigin := newOriginHub(t)
	parentPairOrigin := newOriginHub(t)
	reconcilePair := newMovesPair(t)

	fake := &fakeWorktreeSeam{}
	seam := &fabrickit.WorktreeSeamRecorder{
		Inner: fake,
		Checks: map[string]func(string, fabriclayout.WorktreeEvent) bool{
			excludeLinesCheck: func(_ string, event fabriclayout.WorktreeEvent) bool { return excludeLinesPresent(t, event) },
		},
	}
	t.Cleanup(fabricengine.InstallWorktreeSeam(seam))

	hub := hubforge.NewHub(t, ".")
	second := hubforge.CloneSecond(t, hub)
	fab := hubforge.OpenFabric(t, hub)

	t.Run("A hub made through the clone and a pair added to it each fire one made event", func(t *testing.T) {
		made := fabrickit.RequireCloneMadeWorktreeEvent(t, seam, hub.Path)
		if made.Event.Root != hub.PrimeWorktree() {
			t.Errorf("clone made event root = %q; want the prime worktree %q", made.Event.Root, hub.PrimeWorktree())
		}
		if !made.BoltPresent || !made.Checks[excludeLinesCheck] || len(made.Event.Excluded) == 0 || len(made.Event.Paths) != 0 {
			t.Errorf("clone made event = %+v; want the Bolt checkout present, the exclude lines seeded, a non-empty exclude list and no paths", made)
		}

		hubforge.AddPair(t, hub, "p1")
		pair := seam.Under(hub.Path, fabrickit.WorktreeMade)
		if len(pair) != 3 {
			t.Fatalf("made events after the add = %d; want 3, the clone's and its walk's for the prime and the pair's", len(pair))
		}
		added := pair[2]
		wantScratch := filepath.Join(hub.PairRecordsSibling("p1"), lymdirs.DotLymDirName)
		if added.Event.Root != hub.PairCodeWorktree("p1") || added.Event.ScratchDir != wantScratch || added.Event.BoltDir != hub.BoardDir() {
			t.Errorf("added made event = %+v; want root %q, scratch dir %q and Bolt dir %q", added.Event, hub.PairCodeWorktree("p1"), wantScratch, hub.BoardDir())
		}
		if !added.BoltPresent || !added.Checks[excludeLinesCheck] {
			t.Errorf("added made event = %+v; want the Bolt checkout present and the exclude lines seeded", added)
		}
	})

	t.Run("NotifyWorktreeMadeAt fires one made event for a hub worktree and only a warning for a path in none", func(t *testing.T) {
		prime := hub.PrimeWorktree()
		before := len(seam.Under(prime, fabrickit.WorktreeMade))
		if warning := fabricengine.NotifyWorktreeMadeAt(prime); warning != "" {
			t.Errorf("NotifyWorktreeMadeAt(prime) = %q; want none", warning)
		}
		if got := len(seam.Under(prime, fabrickit.WorktreeMade)); got != before+1 {
			t.Errorf("made events under the prime after NotifyWorktreeMadeAt = %d; want %d", got, before+1)
		}

		outside := t.TempDir()
		total := seam.Count()
		fabrickit.RequireWorktreeSeamWarning(t, "NotifyWorktreeMadeAt(outside)", fabricengine.NotifyWorktreeMadeAt(outside), outside, seamHeal)
		if got := seam.Count(); got != total {
			t.Errorf("events after NotifyWorktreeMadeAt on a path in no worktree = %d; want %d", got, total)
		}
	})

	t.Run("A failing seam leaves the added pair standing and logs a warning naming it", func(t *testing.T) {
		fake.failWithin(hub.Path)
		t.Cleanup(func() { fake.failWithin("") })
		logs.Reset()

		result := hubforge.AddPair(t, hub, "p2")
		if _, err := os.Stat(result.Path); err != nil {
			t.Errorf("added pair %s is missing: %v; want it standing despite the seam failure", result.Path, err)
		}
		fabrickit.RequireWorktreeSeamWarning(t, "log after the add", logs.String(), hub.PairCodeWorktree("p2"), seamHeal)
	})

	t.Run("A pull that fast-forwards warp fires one took-in event over the changed paths", func(t *testing.T) {
		for _, rel := range []string{"AGENTS.md", "src/x.go"} {
			before := len(seam.Under(hub.Path, fabrickit.WorktreeTookIn))
			moveOrigin(t, second.PrimeWorktree(), rel)

			result, err := fab.Pull(fabricengine.SyncOptions{})
			if err != nil {
				t.Fatalf("Pull() over %s error = %v", rel, err)
			}
			events := seam.Under(hub.Path, fabrickit.WorktreeTookIn)
			if len(events) != before+1 || !slices.Equal(events[before].Event.Paths, []string{rel}) || events[before].Event.Root != hub.PrimeWorktree() {
				t.Fatalf("took-in events after pulling %s = %+v; want one more, at the prime worktree, over exactly [%s]", rel, events, rel)
			}
			if result.SeamWarning != "" {
				t.Errorf("Pull() SeamWarning = %q; want none", result.SeamWarning)
			}
		}
	})

	t.Run("A pull over rewritten warp history fires one took-in event over the paths between the old and new head", func(t *testing.T) {
		fixturesDir := t.TempDir()
		f, warpPath, bareDir, weftFixture, _, warpSHAs, _ := buildReconcileFixture(t, fixturesDir, 3)
		oldHead := warpSHAs[2]
		newTip := rewriteWarpRemoteHistory(t, fixturesDir, bareDir, warpSHAs[1])

		if _, err := f.Pull(fabricengine.SyncOptions{}); err != nil {
			t.Fatalf("Pull() error = %v", err)
		}
		want := strings.Fields(gitkit.Git(t, warpPath, "diff", "--name-only", "--no-renames", oldHead, newTip))
		slices.Sort(want)
		got := fabrickit.RequireOneWorktreeEvent(t, seam, weftFixture.Path, fabrickit.WorktreeTookIn).Event.Paths
		slices.Sort(got)
		if !slices.Equal(got, want) || len(want) == 0 {
			t.Errorf("took-in paths after the rewrite = %v; want the paths between the old and new head %v", got, want)
		}
	})

	t.Run("A Bolt pull and a weft-only fast-forward fire nothing", func(t *testing.T) {
		origin := boltOnlyOrigin
		originCommitFile(t, origin.RecordsBare, "main", "moved.txt", "moved")
		originCommitFile(t, origin.RecordsBare, origin.primeRecords, "moved.txt", "moved")

		if _, _, err := fabricengine.NewBolt(origin.BoardDir()).Pull(fabricengine.SyncOptions{}, fabricengine.NewMutations(origin.Path)); err != nil {
			t.Fatalf("Bolt Pull() error = %v", err)
		}
		result, err := hubforge.OpenFabric(t, origin.Hub).Pull(fabricengine.SyncOptions{})
		if err != nil {
			t.Fatalf("Pull() error = %v", err)
		}
		if !result.WeftPulled || result.WarpAdvanced {
			t.Fatalf("Pull() WeftPulled = %v, WarpAdvanced = %v; want only the weft moved", result.WeftPulled, result.WarpAdvanced)
		}
		if events := append(seam.Under(origin.Path, fabrickit.WorktreeTookIn), seam.Under(origin.Path, fabrickit.WorktreeMade)...); len(events) != 0 {
			t.Errorf("events under the hub = %+v; want none", events)
		}
	})

	t.Run("A hub config that cannot be read keeps the event from being built and the pull still moves warp", func(t *testing.T) {
		fixturesDir := t.TempDir()
		f, _, bareDir, weftFixture, _, warpSHAs, _ := buildReconcileFixture(t, fixturesDir, 2)
		if err := os.WriteFile(configengine.ConfigFile(weftFixture.BoardDir(), "fabric"), []byte("branch_prefix: [unclosed\n"), 0o644); err != nil {
			t.Fatalf("write the broken fabric config: %v", err)
		}
		newTip := rewriteWarpRemoteHistory(t, fixturesDir, bareDir, warpSHAs[0])

		result, err := f.Pull(fabricengine.SyncOptions{})
		if err != nil {
			t.Fatalf("Pull() error = %v", err)
		}
		if !result.WarpAdvanced || result.NewWarpHEAD != newTip {
			t.Errorf("Pull() WarpAdvanced = %v, NewWarpHEAD = %q; want warp advanced to %q", result.WarpAdvanced, result.NewWarpHEAD, newTip)
		}
		fabrickit.RequireWorktreeSeamWarning(t, "SeamWarning", result.SeamWarning, weftFixture.PrimeWorktree(), seamHeal)
		if events := seam.Under(weftFixture.Path, fabrickit.WorktreeTookIn); len(events) != 0 {
			t.Errorf("took-in events = %+v; want none, since the event could not be built", events)
		}
	})

	t.Run("The parent-pair fast-forward fires one took-in event, and a failing seam still returns the new head", func(t *testing.T) {
		origin := parentPairOrigin
		fab := hubforge.OpenFabric(t, origin.Hub)
		head := originCommitFile(t, origin.CodeBare, origin.primeBranch, "AGENTS.md", "moved")

		result, err := fab.FastForwardPair(fabricengine.SyncOptions{SkipGit: true})
		if err != nil {
			t.Fatalf("FastForwardPair() error = %v", err)
		}
		event := fabrickit.RequireOneWorktreeEvent(t, seam, origin.Path, fabrickit.WorktreeTookIn).Event
		if result.NewHead != head || !slices.Equal(event.Paths, []string{"AGENTS.md"}) {
			t.Errorf("FastForwardPair() NewHead = %q, took-in paths = %v; want %q over [AGENTS.md]", result.NewHead, event.Paths, head)
		}

		fake.failWithin(origin.Path)
		t.Cleanup(func() { fake.failWithin("") })
		logs.Reset()
		head = originCommitFile(t, origin.CodeBare, origin.primeBranch, "AGENTS.md", "moved again")
		result, err = fab.FastForwardPair(fabricengine.SyncOptions{SkipGit: true})
		if err != nil || result.NewHead != head {
			t.Errorf("FastForwardPair() with a failing seam = (%q, %v); want NewHead %q and no error", result.NewHead, err, head)
		}
		fabrickit.RequireWorktreeSeamWarning(t, "log", logs.String(), origin.PrimeWorktree(), seamHeal)
	})

	t.Run("A reconcile that fast-forwards a pair's code branch fires one took-in event while its records branch and Bolt fire none, and a failing seam sets the outcome's warning", func(t *testing.T) {
		pair := reconcilePair
		originCommitFile(t, pair.CodeBare, pair.codeBranch, "moved/code.txt", "moved")
		originCommitFile(t, pair.RecordsBare, pair.recordsName, "moved/records.txt", "moved")
		originCommitFile(t, pair.RecordsBare, "main", "moved/bolt.txt", "moved")

		report := moveReconcile(t, pair.originHub, fabriclayout.ReconcileScope{}, fabricengine.OriginSeams{})
		for _, row := range []struct{ repo, branch string }{{"code", pair.codeBranch}, {"records", pair.recordsName}, {"bolt", "main"}} {
			if outcome := requireState(t, report, row.repo, row.branch, fabriclayout.BranchLevel); !outcome.Moved || outcome.Warning != "" {
				t.Errorf("%s outcome = %+v; want it moved with no warning", row.repo, outcome)
			}
		}
		event := fabrickit.RequireOneWorktreeEvent(t, seam, pair.Path, fabrickit.WorktreeTookIn).Event
		if event.Root != pair.code || !slices.Equal(event.Paths, []string{"moved/code.txt"}) {
			t.Errorf("took-in event = %+v; want root %q over [moved/code.txt]", event, pair.code)
		}

		fake.failWithin(pair.Path)
		t.Cleanup(func() { fake.failWithin("") })
		logs.Reset()
		originCommitFile(t, pair.CodeBare, pair.codeBranch, "moved/again.txt", "moved")
		report = moveReconcile(t, pair.originHub, fabriclayout.ReconcileScope{}, fabricengine.OriginSeams{})
		outcome := requireState(t, report, "code", pair.codeBranch, fabriclayout.BranchLevel)
		if !outcome.Moved {
			t.Errorf("code outcome = %+v; want it moved despite the seam failure", outcome)
		}
		fabrickit.RequireWorktreeSeamWarning(t, "outcome Warning", outcome.Warning, pair.code, seamHeal)
		fabrickit.RequireWorktreeSeamWarning(t, "log", logs.String(), pair.code, seamHeal)
		if !strings.Contains(report.Summary(), "warning: "+pair.codeBranch+": "+outcome.Warning) {
			t.Errorf("Summary() = %q; want the line %q", report.Summary(), "warning: "+pair.codeBranch+": "+outcome.Warning)
		}
	})
}
