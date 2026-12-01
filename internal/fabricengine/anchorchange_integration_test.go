// anchorchange_integration_test.go covers the change of a worktree's anchor over hubforge hubs.
// It tests the move, its refusals, the failures that undo it and the re-runs that finish a killed run's records.
// It also tests the integration of a change a second clone made.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// anchorKill is what the kill hook panics with, standing in for a process that dies in the middle of a change.
type anchorKill struct{ afterCommit bool }

// anchorMover is the slug of the pair anchorMoverTemplate adds, the pair most rows move.
const anchorMover = "mover"

// anchorTemplate is the "." hub whose prime warp tracks sub/ and other/ in unpushed commits, with no pair added.
var anchorTemplate = hubforge.Registration{
	Key:   "fabricengine-anchor",
	Base:  hubforge.Shape{Anchor: "."},
	Build: commitAnchorTargets,
}

// anchorMoverTemplate is anchorTemplate's hub with the pair anchorMover forked after sub/ and other/ were committed.
// A copy costs a file copy where adding the pair in each row costs a run of git processes.
var anchorMoverTemplate = hubforge.Registration{
	Key:  "fabricengine-anchor-mover",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		commitAnchorTargets(tb, h)
		hubforge.AddPair(tb, h, anchorMover)
	},
}

// commitAnchorTargets commits sub/ and other/ on the prime warp, the directories a pair's anchor may move to.
func commitAnchorTargets(tb testing.TB, h *hubforge.Hub) {
	tb.Helper()

	gitkit.CommitFile(tb, h.PrimeWorktree(), "sub/.keep", "", "track sub")
	gitkit.CommitFile(tb, h.PrimeWorktree(), "other/.keep", "", "track other")
}

// newAnchorHub returns a copy of anchorTemplate.
func newAnchorHub(t *testing.T) *hubforge.Hub {
	t.Helper()

	return hubforge.CopyRegistered(t, &anchorTemplate)
}

// newMoverHub returns a copy of anchorMoverTemplate.
func newMoverHub(t *testing.T) *hubforge.Hub {
	t.Helper()

	return hubforge.CopyRegistered(t, &anchorMoverTemplate)
}

// beginAnchorChange begins the change of slug's anchor to target from the anchor the hub records for slug.
func beginAnchorChange(t *testing.T, h *hubforge.Hub, slug, target string) (*fabricengine.AnchorChange, error) {
	t.Helper()

	pair, err := lymcwd.NamedWorktree(h.Path, slug)
	if err != nil {
		t.Fatalf("NamedWorktree(%s): %v", slug, err)
	}
	return h.Topology.BeginAnchorChange(pair, target)
}

// completeAnchorChange applies and finishes c, which must have landed, and closes it.
// The detached push the finish spawns is refused under test, which is no failure.
func completeAnchorChange(t *testing.T, c *fabricengine.AnchorChange) {
	t.Helper()

	completeAnchorChangeInto(t, c, fabricengine.NewMutations(""))
}

// completeAnchorChangeInto is completeAnchorChange recording into rec.
// It returns what Apply recorded, with the commit of each entry that names one blanked.
func completeAnchorChangeInto(t *testing.T, c *fabricengine.AnchorChange, rec *fabricengine.Mutations) []fabriclayout.Mutation {
	t.Helper()

	defer c.Close()
	landed, err := c.Apply(rec)
	if err != nil || !landed {
		t.Fatalf("Apply() = (landed %v, %v); want it landed with no error", landed, err)
	}
	applied := rec.Entries()
	for i, entry := range applied {
		if entry.Kind == fabriclayout.KindCommitCreated || entry.Kind == fabriclayout.KindRepoAdvanced {
			applied[i].Detail = ""
		}
	}
	if err := c.Finish(rec); err != nil && !errors.Is(err, fabricengine.ErrSpawnUnderTest) {
		t.Fatalf("Finish() error = %v; want nil", err)
	}
	return applied
}

// killAt sets a hook on h's topology that panics with anchorKill at the commit or the branch move.
// It panics before the step when afterCommit is false, and after it otherwise.
func killAt(h *hubforge.Hub, afterCommit bool) {
	fabricengine.SetAnchorFailHookForTest(h.Topology, func(after bool) error {
		if after == afterCommit {
			panic(anchorKill{afterCommit})
		}
		return nil
	})
}

// applyUntilKilled applies c, which the installed hook must kill, and closes c.
// It leaves the record standing and the move lock free, as a dead process does.
func applyUntilKilled(t *testing.T, c *fabricengine.AnchorChange) {
	t.Helper()

	defer c.Close()
	defer func() {
		switch r := recover(); r.(type) {
		case nil:
			t.Errorf("Apply() returned; want the hook to kill it")
		case anchorKill:
		default:
			panic(r)
		}
	}()
	_, _ = c.Apply(fabricengine.NewMutations(""))
}

// wiredAt reports whether the wired name sits as a link at anchor in slug's warp worktree.
func wiredAt(t *testing.T, h *hubforge.Hub, slug, anchor, name string) bool {
	t.Helper()

	isLink, err := fslink.IsLink(filepath.Join(h.PairCodeWorktree(slug), anchor, name))
	if err != nil {
		t.Fatalf("inspect %s at %s: %v", name, anchor, err)
	}
	return isLink
}

// requireNoMoveRecord fails the test when the weft at weftPath carries a move record.
func requireNoMoveRecord(t *testing.T, weftPath string) {
	t.Helper()

	if record, found, err := fabricengine.ReadMoveRecord(weftPath); err != nil || found {
		t.Errorf("ReadMoveRecord() = (%+v, %v, %v); want no record", record, found, err)
	}
}

// requireWiredOnlyAt fails the test unless slug's junctions and scratch link sit at anchor and nowhere in other.
func requireWiredOnlyAt(t *testing.T, h *hubforge.Hub, slug, anchor string, other ...string) {
	t.Helper()

	for _, name := range []string{lymdirs.LymDirName, lymdirs.DotLymDirName} {
		if !wiredAt(t, h, slug, anchor, name) {
			t.Errorf("%s of %s at %s is no link; want it wired there", name, slug, anchor)
		}
		for _, at := range other {
			if wiredAt(t, h, slug, at, name) {
				t.Errorf("%s of %s at %s is a link; want it unwired there", name, slug, at)
			}
		}
	}
	scratch := filepath.Join(h.PairCodeWorktree(slug), anchor, ".scratch")
	want := filepath.Join(h.PairRecordsSibling(slug), anchor, lymdirs.DotLymDirName, "scratch")
	if target, err := fslink.RawTarget(scratch); err != nil || filepath.Clean(target) != filepath.Clean(want) {
		t.Errorf("scratch link of %s = (%q, %v); want it to point at %s", slug, target, err, want)
	}
}

// requireMovedToSub fails the test unless slug's weft carries its content and its marker at sub in the HEAD commit.
// It also fails unless the tree is clean and the pair is wired at sub.
func requireMovedToSub(t *testing.T, h *hubforge.Hub, slug string) {
	t.Helper()

	weft := h.PairRecordsSibling(slug)
	if marker := gitkit.Git(t, weft, "show", "HEAD:"+lymcwd.AnchorFileName); marker != "sub" {
		t.Errorf("committed marker of %s = %q; want sub", slug, marker)
	}
	for _, tracked := range gitkit.LsFiles(t, weft) {
		if tracked != lymcwd.AnchorFileName && !strings.HasPrefix(tracked, "sub/") {
			t.Errorf("weft of %s tracks %s; want everything but the marker under sub/", slug, tracked)
		}
	}
	if _, err := os.Stat(filepath.Join(weft, "sub", lymdirs.LymDirName)); err != nil {
		t.Errorf("weft of %s has no sub/%s: %v", slug, lymdirs.LymDirName, err)
	}
	if status := gitkit.GitStatusPorcelain(t, weft); status != "" {
		t.Errorf("weft of %s status = %q; want a clean tree", slug, status)
	}
	requireWiredOnlyAt(t, h, slug, "sub", ".")
	requireNoMoveRecord(t, weft)
}

// requireAnchorRefusal begins the change of slug's anchor to target and fails the test unless it is refused.
// The refusal must carry every string in want, and leave slug's weft, its wiring at "." and its move record as they were.
// record reports that a move record stood before the attempt and must stay as it was.
func requireAnchorRefusal(t *testing.T, h *hubforge.Hub, slug, target string, want []string, record bool) {
	t.Helper()

	weft := h.PairRecordsSibling(slug)
	head, status := gitkit.RevParse(t, weft, "HEAD"), gitkit.GitStatusPorcelain(t, weft)
	recordBefore, foundBefore, _ := fabricengine.ReadMoveRecord(weft)

	c, err := beginAnchorChange(t, h, slug, target)

	if err == nil {
		c.Close()
		t.Fatalf("BeginAnchorChange() succeeded; want a refusal")
	}
	for _, want := range want {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("BeginAnchorChange() error = %q; want it to contain %q", err, want)
		}
	}
	if got := gitkit.RevParse(t, weft, "HEAD"); got != head {
		t.Errorf("weft HEAD = %s; want %s unchanged", got, head)
	}
	if got := gitkit.GitStatusPorcelain(t, weft); got != status {
		t.Errorf("weft status = %q; want %q unchanged", got, status)
	}
	if !wiredAt(t, h, slug, ".", lymdirs.LymDirName) {
		t.Errorf("the pair's %s junction is gone after the refusal", lymdirs.LymDirName)
	}
	recordAfter, foundAfter, _ := fabricengine.ReadMoveRecord(weft)
	if foundAfter != foundBefore || (record && recordAfter.A != recordBefore.A) || (!record && foundAfter) {
		t.Errorf("move record after the refusal = (%+v, %v); want it as before (%+v, %v)", recordAfter, foundAfter, recordBefore, foundBefore)
	}
}

func TestAnchorChange(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	const mover = anchorMover

	t.Run("A pair moves to sub with its content and wiring", func(t *testing.T) {
		t.Parallel()
		h := newMoverHub(t)
		hubforge.AddPair(t, h, "stayer")
		weft := h.PairRecordsSibling(mover)
		if err := os.WriteFile(filepath.Join(weft, lymdirs.DotLymDirName, "kept.txt"), []byte("kept\n"), 0o644); err != nil {
			t.Fatalf("write the untracked file in .lym: %v", err)
		}

		c, err := beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		if c.NoOp() || c.From() != "." || c.To() != "sub" {
			t.Errorf("change = (noop %v, from %q, to %q); want a move from . to sub", c.NoOp(), c.From(), c.To())
		}
		applied := completeAnchorChangeInto(t, c, fabricengine.NewMutations(h.Path))

		snapshot := fabricengine.AnchorApplySnapshotForTest(c)
		if want := []fabriccore.Phase{fabriccore.PhaseUnderLock}; !slices.Equal(snapshot.Phases, want) {
			t.Errorf("phases = %v; want %v", snapshot.Phases, want)
		}
		facts := snapshot.AnchorChange
		if facts.Slug != mover || facts.From != "." || facts.To != "sub" || facts.Target != "sub" || facts.RecordStanding ||
			facts.Marker != "." || !facts.MarkerFound || facts.UpstreamAdds || facts.OldLym || !facts.NewLym || !facts.Committed {
			t.Errorf("facts = %+v; want a fresh, committed move of mover from . to sub with .lym at sub", facts)
		}
		exclude := fabriclayout.Mutation{Kind: fabriclayout.KindFileWritten, Target: "warp-bare/.git/info/exclude"}
		want := []fabriclayout.Mutation{
			{Kind: fabriclayout.KindLinkRemoved, Target: "mover/_lym"},
			{Kind: fabriclayout.KindLinkRemoved, Target: "mover/.lym"},
			{Kind: fabriclayout.KindLinkRemoved, Target: "mover/.scratch"},
			{Kind: fabriclayout.KindPathRenamed, Target: "mover-weft/sub/_lym", Detail: "mover-weft/_lym"},
			{Kind: fabriclayout.KindPathRenamed, Target: "mover-weft/sub/.lym", Detail: "mover-weft/.lym"},
			{Kind: fabriclayout.KindFileWritten, Target: "mover-weft/.lym-anchor"},
			{Kind: fabriclayout.KindCommitCreated, Target: "mover-weft"},
			{Kind: fabriclayout.KindLinkCreated, Target: "mover/sub/_lym"},
			{Kind: fabriclayout.KindLinkCreated, Target: "mover/sub/.lym"},
			exclude, exclude, exclude,
			{Kind: fabriclayout.KindLinkCreated, Target: "mover/sub/.scratch"},
		}
		if !slices.Equal(applied, want) {
			t.Errorf("entries = %#v; want %#v", applied, want)
		}

		requireMovedToSub(t, h, mover)
		if subject := gitkit.Git(t, weft, "log", "-1", "--format=%s"); !strings.Contains(subject, "fabric anchor") {
			t.Errorf("weft HEAD subject = %q; want the anchor move commit", subject)
		}
		if got, err := os.ReadFile(filepath.Join(weft, "sub", lymdirs.DotLymDirName, "kept.txt")); err != nil || string(got) != "kept\n" {
			t.Errorf("sub/.lym/kept.txt = (%q, %v); want the file moved with .lym", got, err)
		}
		excludes := gitkit.ExcludeLines(t, h.PairCodeWorktree(mover))
		// The stayer and the prime still link the old anchor's .scratch, so its line stays beside the new anchor's.
		for _, want := range []string{"/" + lymdirs.LymDirName, "/" + lymdirs.DotLymDirName, "/sub/" + lymdirs.LymDirName, "/sub/.scratch", "/.scratch"} {
			if !slices.Contains(excludes, want) {
				t.Errorf("exclude lines = %v; want %q among them", excludes, want)
			}
		}
		requireWiredOnlyAt(t, h, "stayer", ".", "sub")
	})

	t.Run("A move drops the old anchor's scratch exclude line once no worktree still has an entry there", func(t *testing.T) {
		t.Parallel()
		h := newMoverHub(t)
		hubforge.ReanchorPair(t, h, h.Location.WorktreeName, "sub")
		// The re-anchored prime keeps its scratch link at the old anchor, and an entry there keeps the line.
		if err := fslink.Remove(filepath.Join(h.PrimeWorktree(), ".scratch")); err != nil {
			t.Fatalf("remove the prime's scratch link at the old anchor: %v", err)
		}

		c, err := beginAnchorChange(t, h, mover, "other")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		completeAnchorChange(t, c)

		excludes := gitkit.ExcludeLines(t, h.PairCodeWorktree(mover))
		if slices.Contains(excludes, "/.scratch") {
			t.Errorf("exclude lines = %v; want the old anchor's /.scratch dropped", excludes)
		}
		for _, want := range []string{"/other/.scratch", "/sub/.scratch"} {
			if !slices.Contains(excludes, want) {
				t.Errorf("exclude lines = %v; want %q among them", excludes, want)
			}
		}
	})

	t.Run("A target equal to the pair's own anchor is a no-op that takes no lock", func(t *testing.T) {
		t.Parallel()
		h := newAnchorHub(t)
		prime := h.Location.WorktreeName
		hubforge.ReanchorPair(t, h, prime, "sub")
		hubforge.AddPair(t, h, "child")

		c, err := beginAnchorChange(t, h, "child", "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		defer c.Close()

		if !c.NoOp() {
			t.Errorf("NoOp() = false; want a child forked after its parent's change to sit at sub already")
		}
		rec := fabricengine.NewMutations("")
		if landed, err := c.Apply(rec); landed || err != nil || rec.Len() != 0 {
			t.Errorf("Apply() = (landed %v, %v), %d mutations; want nothing done", landed, err, rec.Len())
		}
		if err := c.Finish(rec); err != nil {
			t.Errorf("Finish() error = %v; want nil", err)
		}
		requireNoMoveRecord(t, h.PairRecordsSibling("child"))
		again, err := beginAnchorChange(t, h, "child", "sub")
		if err != nil {
			t.Fatalf("a second BeginAnchorChange() error = %v; want it to find the move lock free", err)
		}
		again.Close()
	})

	t.Run("Each refusal names its next step and leaves the weft, the wiring and the record as they were", func(t *testing.T) {
		t.Run("Targets refused with no setup, on one shared hub", func(t *testing.T) {
			t.Parallel()
			// Each row only refuses, which changes nothing, so the rows share one hub;
			// they run in turn on it rather than in parallel.
			h := newMoverHub(t)
			for _, tt := range []struct {
				name   string
				target string
				want   []string
			}{
				{
					name:   "A target the anchor validator rejects",
					target: "../out",
					want:   []string{"must stay inside the worktree", "choose another directory of the warp checkout"},
				},
				{
					name:   "A target with a reserved segment",
					target: ".scratch",
					want:   []string{"reserves", "choose another directory of the warp checkout"},
				},
				{
					name:   "A directory neither the warp's HEAD nor its upstream tracks",
					target: "nowhere",
					want:   []string{"tracked neither", "commit the directory in the warp checkout first", "shared by every machine that checks it out"},
				},
			} {
				t.Run(tt.name, func(t *testing.T) {
					requireAnchorRefusal(t, h, mover, tt.target, tt.want, false)
				})
			}
		})

		tests := []struct {
			name   string
			target string
			setup  func(t *testing.T, h *hubforge.Hub, weft, warp string)
			want   []string
			// record reports that the setup stands a move record, which must stay as it was.
			record bool
		}{
			{
				name:   "An empty own marker",
				target: "sub",
				setup: func(t *testing.T, h *hubforge.Hub, weft, warp string) {
					writeFile(t, filepath.Join(weft, lymcwd.AnchorFileName), "\n")
				},
				want: []string{lymcwd.AnchorFileName, "is empty"},
			},
			{
				name:   "A directory only the warp's fetched upstream tracks",
				target: "upstream-only",
				setup: func(t *testing.T, h *hubforge.Hub, weft, warp string) {
					gitkit.CommitFile(t, warp, "upstream-only/.keep", "", "track upstream-only")
					gitkit.Git(t, warp, "push", "-q", "origin", "HEAD")
					gitkit.Git(t, warp, "reset", "-q", "--hard", "HEAD~1")
				},
				want: []string{"fetched upstream tracks it", "update the warp checkout by hand", "shared by every machine that checks it out"},
			},
			{
				name:   "A real wired name under the target",
				target: "sub",
				setup: func(t *testing.T, h *hubforge.Hub, weft, warp string) {
					writeFile(t, filepath.Join(warp, "sub", lymdirs.LymDirName, "real.txt"), "real\n")
				},
				want: []string{"real " + lymdirs.LymDirName, "move it out of sub in the warp checkout and commit that"},
			},
			{
				name:   "A move lock held by a live change",
				target: "sub",
				setup: func(t *testing.T, h *hubforge.Hub, weft, warp string) {
					pid := os.Getpid()
					startTime, _ := proc.StartTime(pid)
					writeMoveRecord(t, weft, fabriclayout.MoveRecord{A: ".", B: "sub", Kind: fabriclayout.MoveKindMove, PID: pid, StartTime: startTime})
					holdMoveLock(t, weft)
				},
				want:   []string{fmt.Sprintf("in progress in process %d", os.Getpid()), "lym fabric anchor"},
				record: true,
			},
			{
				name:   "A move lock held beside the record of a dead process",
				target: "sub",
				setup: func(t *testing.T, h *hubforge.Hub, weft, warp string) {
					writeMoveRecord(t, weft, fabriclayout.MoveRecord{A: ".", B: "sub", Kind: fabriclayout.MoveKindMove, PID: 4242})
					holdMoveLock(t, weft)
				},
				want:   []string{"is starting in another process", "lym fabric anchor"},
				record: true,
			},
			{
				name:   "A move lock held with no record",
				target: "sub",
				setup: func(t *testing.T, h *hubforge.Hub, weft, warp string) {
					holdMoveLock(t, weft)
				},
			},
			{
				name:   "A weft with no committed marker",
				target: "sub",
				setup: func(t *testing.T, h *hubforge.Hub, weft, warp string) {
					gitkit.Git(t, weft, "rm", "-q", lymcwd.AnchorFileName)
					gitkit.Git(t, weft, "commit", "-q", "-m", "drop the marker")
				},
				want: []string{"no committed " + lymcwd.AnchorFileName, "lym fabric reconcile"},
			},
			{
				name:   "An untracked path under the wired names",
				target: "sub",
				setup: func(t *testing.T, h *hubforge.Hub, weft, warp string) {
					writeFile(t, filepath.Join(weft, lymdirs.LymDirName, "stray.txt"), "stray\n")
				},
				want: []string{"stray.txt", "lym fabric commit"},
			},
			{
				name:   "An uncommitted change of the marker",
				target: "other",
				setup: func(t *testing.T, h *hubforge.Hub, weft, warp string) {
					writeFile(t, filepath.Join(weft, lymcwd.AnchorFileName), "sub\n")
				},
				want: []string{"uncommitted change of " + lymcwd.AnchorFileName, "restore " + lymcwd.AnchorFileName},
			},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h := newMoverHub(t)
				tt.setup(t, h, h.PairRecordsSibling(mover), h.PairCodeWorktree(mover))
				requireAnchorRefusal(t, h, mover, tt.target, tt.want, tt.record)
			})
		}
	})

	t.Run("Close after Begin removes a record it wrote and keeps one it found", func(t *testing.T) {
		t.Parallel()
		h := newMoverHub(t)
		weft := h.PairRecordsSibling(mover)

		c, err := beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		if _, found, _ := fabricengine.ReadMoveRecord(weft); !found {
			t.Errorf("no move record after BeginAnchorChange(); want one naming the change")
		}
		c.Close()
		requireNoMoveRecord(t, weft)

		writeMoveRecord(t, weft, fabriclayout.MoveRecord{A: ".", B: "sub", Kind: fabriclayout.MoveKindMove, PID: 4242})
		c, err = beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() over a standing record error = %v; want nil", err)
		}
		c.Close()
		record, found, err := fabricengine.ReadMoveRecord(weft)
		if err != nil || !found || record.A != "." || record.B != "sub" || record.PID != os.Getpid() {
			t.Errorf("ReadMoveRecord() = (%+v, %v, %v); want the standing record kept with this process's pid", record, found, err)
		}
	})

	t.Run("A failure before the move commit leaves the pair wired where it was", func(t *testing.T) {
		t.Parallel()
		h := newMoverHub(t)
		weft := h.PairRecordsSibling(mover)
		head := gitkit.RevParse(t, weft, "HEAD")
		hookErr := errors.New("injected failure before the commit")
		fabricengine.SetAnchorFailHookForTest(h.Topology, func(afterCommit bool) error {
			if afterCommit {
				return nil
			}
			return hookErr
		})

		c, err := beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		defer c.Close()
		landed, err := c.Apply(fabricengine.NewMutations(""))

		if landed || !errors.Is(err, hookErr) {
			t.Errorf("Apply() = (landed %v, %v); want landed false and the injected failure", landed, err)
		}
		if got := gitkit.RevParse(t, weft, "HEAD"); got != head {
			t.Errorf("weft HEAD = %s; want %s unchanged", got, head)
		}
		if status := gitkit.GitStatusPorcelain(t, weft); status != "" {
			t.Errorf("weft status = %q; want a clean tree", status)
		}
		requireWiredOnlyAt(t, h, mover, ".", "sub")
		requireNoMoveRecord(t, weft)
	})

	t.Run("A failure to take the weft write lock leaves the pair wired where it was", func(t *testing.T) {
		t.Parallel()
		h := newMoverHub(t)
		weft := h.PairRecordsSibling(mover)
		head := gitkit.RevParse(t, weft, "HEAD")
		lockErr := errors.New("injected failure taking the lock")
		fabricengine.SetAnchorWeftLockFailForTest(h.Topology, func() error { return lockErr })

		c, err := beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		defer c.Close()
		landed, err := c.Apply(fabricengine.NewMutations(""))

		if landed || !errors.Is(err, lockErr) {
			t.Errorf("Apply() = (landed %v, %v); want landed false and the injected failure", landed, err)
		}
		if got := gitkit.RevParse(t, weft, "HEAD"); got != head {
			t.Errorf("weft HEAD = %s; want %s unchanged", got, head)
		}
		if status := gitkit.GitStatusPorcelain(t, weft); status != "" {
			t.Errorf("weft status = %q; want a clean tree", status)
		}
		requireWiredOnlyAt(t, h, mover, ".", "sub")
		requireNoMoveRecord(t, weft)
	})

	t.Run("A failure after the move commit leaves the record, and a re-run of the same target finishes at sub", func(t *testing.T) {
		t.Parallel()
		h := newMoverHub(t)
		weft := h.PairRecordsSibling(mover)
		hookErr := errors.New("injected failure after the commit")
		failing := true
		fabricengine.SetAnchorFailHookForTest(h.Topology, func(afterCommit bool) error {
			if afterCommit && failing {
				return hookErr
			}
			return nil
		})

		c, err := beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		landed, err := c.Apply(fabricengine.NewMutations(""))
		c.Close()

		if !landed || !errors.Is(err, hookErr) || !strings.Contains(err.Error(), "lym fabric anchor "+mover+" --set sub") {
			t.Errorf("Apply() = (landed %v, %v); want landed true, the injected failure and the re-run named", landed, err)
		}
		if _, found, _ := fabricengine.ReadMoveRecord(weft); !found {
			t.Errorf("no move record after a failure past the commit; want it standing")
		}

		failing = false
		rerun, err := beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("the re-run's BeginAnchorChange() error = %v; want nil", err)
		}
		completeAnchorChange(t, rerun)
		requireMovedToSub(t, h, mover)
	})

	t.Run("A failing read of the commit after the move commit keeps the record and does not roll back", func(t *testing.T) {
		t.Parallel()
		h := newMoverHub(t)
		weft := h.PairRecordsSibling(mover)
		readErr := errors.New("injected failure reading the commit")
		fabricengine.SetWeftHeadSHAForTest(h.Topology, func(string) (string, error) { return "", readErr })

		c, err := beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		landed, err := c.Apply(fabricengine.NewMutations(""))
		c.Close()

		if !landed || !errors.Is(err, readErr) || !strings.Contains(err.Error(), "lym fabric anchor "+mover+" --set sub") {
			t.Errorf("Apply() = (landed %v, %v); want landed true, the read failure and the re-run named", landed, err)
		}
		if _, found, _ := fabricengine.ReadMoveRecord(weft); !found {
			t.Errorf("no move record after a failed read past the commit; want it standing")
		}
		if subject := gitkit.Git(t, weft, "log", "-1", "--format=%s"); !strings.Contains(subject, "fabric anchor") {
			t.Errorf("weft HEAD subject = %q; want the anchor move commit kept", subject)
		}
	})

	t.Run("A restore that fails keeps the record, and the re-run refuses over both .lym directories", func(t *testing.T) {
		t.Parallel()
		h := newMoverHub(t)
		weft := h.PairRecordsSibling(mover)
		fabricengine.SetAnchorFailHookForTest(h.Topology, func(afterCommit bool) error {
			if afterCommit {
				return nil
			}
			// The move already renamed .lym to sub/.lym, so a non-empty .lym makes the rename back fail.
			writeFile(t, filepath.Join(weft, lymdirs.DotLymDirName, "blocker.txt"), "blocker\n")
			return errors.New("injected failure before the commit")
		})

		c, err := beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		landed, err := c.Apply(fabricengine.NewMutations(""))
		c.Close()

		if landed || err == nil || !strings.Contains(err.Error(), "lym fabric anchor "+mover+" --set sub") {
			t.Errorf("Apply() = (landed %v, %v); want landed false and the re-run named", landed, err)
		}
		if _, found, _ := fabricengine.ReadMoveRecord(weft); !found {
			t.Errorf("no move record after a restore that failed; want it standing")
		}

		status := gitkit.GitStatusPorcelain(t, weft)
		_, err = beginAnchorChange(t, h, mover, "sub")
		if err == nil {
			t.Fatalf("the re-run's BeginAnchorChange() succeeded; want a refusal over both .lym directories")
		}
		for _, want := range []string{filepath.Join(weft, lymdirs.DotLymDirName), filepath.Join(weft, "sub", lymdirs.DotLymDirName), "by hand"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("the re-run's error = %q; want it to contain %q", err, want)
			}
		}
		if got := gitkit.GitStatusPorcelain(t, weft); got != status {
			t.Errorf("weft status = %q; want %q, the refusal touching nothing", got, status)
		}
	})

	t.Run("A re-run after a kill before the commit finishes at sub keeping the file in .lym", func(t *testing.T) {
		t.Parallel()
		h := newMoverHub(t)
		weft := h.PairRecordsSibling(mover)
		writeFile(t, filepath.Join(weft, lymdirs.DotLymDirName, "kept.txt"), "kept\n")
		killAt(h, false)

		c, err := beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		applyUntilKilled(t, c)
		fabricengine.SetAnchorFailHookForTest(h.Topology, nil)

		rerun, err := beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("the re-run's BeginAnchorChange() error = %v; want nil", err)
		}
		completeAnchorChange(t, rerun)
		requireMovedToSub(t, h, mover)
		if got, err := os.ReadFile(filepath.Join(weft, "sub", lymdirs.DotLymDirName, "kept.txt")); err != nil || string(got) != "kept\n" {
			t.Errorf("sub/.lym/kept.txt = (%q, %v); want the file kept", got, err)
		}
	})

	t.Run("A re-run after a kill between the commit and the wiring finishes at sub keeping the file in .lym", func(t *testing.T) {
		t.Parallel()
		h := newMoverHub(t)
		weft := h.PairRecordsSibling(mover)
		writeFile(t, filepath.Join(weft, lymdirs.DotLymDirName, "kept.txt"), "kept\n")
		killAt(h, true)

		c, err := beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		applyUntilKilled(t, c)
		if marker := gitkit.Git(t, weft, "show", "HEAD:"+lymcwd.AnchorFileName); marker != "sub" {
			t.Fatalf("committed marker after the kill = %q; want the commit to have landed", marker)
		}
		fabricengine.SetAnchorFailHookForTest(h.Topology, nil)

		rerun, err := beginAnchorChange(t, h, mover, "sub")
		if err != nil {
			t.Fatalf("the re-run's BeginAnchorChange() error = %v; want nil", err)
		}
		completeAnchorChange(t, rerun)
		requireMovedToSub(t, h, mover)
		if got, err := os.ReadFile(filepath.Join(weft, "sub", lymdirs.DotLymDirName, "kept.txt")); err != nil || string(got) != "kept\n" {
			t.Errorf("sub/.lym/kept.txt = (%q, %v); want the file kept", got, err)
		}
	})

	t.Run("The integration of a change a second clone made carries the local commits", func(t *testing.T) {
		t.Parallel()
		h, prime := newIntegrateHub(t)
		primeWeft := h.PrimeRecords()
		upstream := gitkit.RevParse(t, primeWeft, "@{upstream}")
		writeFile(t, filepath.Join(primeWeft, lymdirs.DotLymDirName, "kept.txt"), "kept\n")

		c, err := h.Topology.BeginAnchorChange(prime, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		applied := completeAnchorChangeInto(t, c, fabricengine.NewMutations(h.Path))

		exclude := fabriclayout.Mutation{Kind: fabriclayout.KindFileWritten, Target: "warp-bare/.git/info/exclude"}
		want := []fabriclayout.Mutation{
			{Kind: fabriclayout.KindLinkRemoved, Target: "warp-bare/_lym"},
			{Kind: fabriclayout.KindLinkRemoved, Target: "warp-bare/.lym"},
			exclude,
			{Kind: fabriclayout.KindLinkRemoved, Target: "warp-bare/.scratch"},
			exclude,
			{Kind: fabriclayout.KindRepoAdvanced, Target: "warp-bare-weft"},
			{Kind: fabriclayout.KindPathRenamed, Target: "warp-bare-weft/sub/.lym", Detail: "warp-bare-weft/.lym"},
			{Kind: fabriclayout.KindLinkCreated, Target: "warp-bare/sub/_lym"},
			{Kind: fabriclayout.KindLinkCreated, Target: "warp-bare/sub/.lym"},
			exclude, exclude, exclude,
			{Kind: fabriclayout.KindLinkCreated, Target: "warp-bare/sub/.scratch"},
		}
		if !slices.Equal(applied, want) {
			t.Errorf("entries = %#v; want %#v", applied, want)
		}

		if !gitkit.IsAncestor(t, primeWeft, upstream, "HEAD") {
			t.Errorf("the upstream tip %s is no ancestor of HEAD; want the local commits replayed on it", upstream)
		}
		if got := gitkit.Git(t, primeWeft, "show", "HEAD:sub/"+lymdirs.LymDirName+"/local.txt"); got != "local" {
			t.Errorf("sub/_lym/local.txt at HEAD = %q; want the local commit's file moved to sub", got)
		}
		if marker := gitkit.Git(t, primeWeft, "show", "HEAD:"+lymcwd.AnchorFileName); marker != "sub" {
			t.Errorf("committed marker = %q; want sub", marker)
		}
		if got, err := os.ReadFile(filepath.Join(primeWeft, "sub", lymdirs.DotLymDirName, "kept.txt")); err != nil || string(got) != "kept\n" {
			t.Errorf("sub/.lym/kept.txt = (%q, %v); want .lym moved with the integration", got, err)
		}
		requireWiredOnlyAt(t, h, prime.WorktreeName, "sub", ".")
		requireNoMoveRecord(t, primeWeft)
	})

	t.Run("A failure before an integration moves the branch leaves the pair wired where it was", func(t *testing.T) {
		t.Parallel()
		h, prime := newIntegrateHub(t)
		primeWeft := h.PrimeRecords()
		head := gitkit.RevParse(t, primeWeft, "HEAD")
		hookErr := errors.New("injected failure before the branch moves")
		fabricengine.SetAnchorFailHookForTest(h.Topology, func(afterCommit bool) error {
			if afterCommit {
				return nil
			}
			return hookErr
		})

		c, err := h.Topology.BeginAnchorChange(prime, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		defer c.Close()
		landed, err := c.Apply(fabricengine.NewMutations(""))

		if landed || !errors.Is(err, hookErr) {
			t.Errorf("Apply() = (landed %v, %v); want landed false and the injected failure", landed, err)
		}
		if got := gitkit.RevParse(t, primeWeft, "HEAD"); got != head {
			t.Errorf("weft HEAD = %s; want %s unchanged", got, head)
		}
		if status := gitkit.GitStatusPorcelain(t, primeWeft); status != "" {
			t.Errorf("weft status = %q; want a clean tree", status)
		}
		requireWiredOnlyAt(t, h, prime.WorktreeName, ".", "sub")
		requireNoMoveRecord(t, primeWeft)
	})

	t.Run("A re-run of an integration with no upstream to read undoes it and reports that cause first", func(t *testing.T) {
		t.Parallel()
		for _, tt := range []struct {
			name string
			// undoFails makes the restore step of the undo fail.
			undoFails bool
		}{
			{"The undo is clean", false},
			{"An undo step fails too", true},
		} {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				h, prime := newIntegrateHub(t)
				primeWeft := h.PrimeRecords()
				gitkit.Git(t, primeWeft, "branch", "-q", "--unset-upstream")
				writeMoveRecord(t, primeWeft, fabriclayout.MoveRecord{A: ".", B: "sub", Kind: fabriclayout.MoveKindIntegrate, PID: 4242})

				c, err := h.Topology.BeginAnchorChange(prime, "sub")
				if err != nil {
					t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
				}
				defer c.Close()
				if tt.undoFails {
					// A stray file gives the restore something to reset, and a held index lock makes that reset fail.
					writeFile(t, filepath.Join(primeWeft, lymdirs.LymDirName, "stray.txt"), "stray\n")
					writeFile(t, gitkit.Git(t, primeWeft, "rev-parse", "--path-format=absolute", "--git-path", "index.lock"), "")
				}
				landed, err := c.Apply(fabricengine.NewMutations(""))

				cause := "the weft of " + prime.WorktreeName + " has no fetched upstream to integrate"
				_, standing, recordErr := fabricengine.ReadMoveRecord(primeWeft)
				if recordErr != nil || standing != tt.undoFails {
					t.Errorf("move record standing = (%v, %v); want %v", standing, recordErr, tt.undoFails)
				}
				if landed || err == nil {
					t.Fatalf("Apply() = (landed %v, %v); want landed false and an error", landed, err)
				}
				if !tt.undoFails {
					if err.Error() != cause {
						t.Errorf("Apply() error = %q; want %q", err, cause)
					}
				} else if !strings.HasPrefix(err.Error(), cause+"; undoing the change failed: ") {
					t.Errorf("Apply() error = %q; want %q, then the failed undo step", err, cause)
				}
			})
		}
	})

	t.Run("A re-run after a killed integration on a checkout already at sub finishes", func(t *testing.T) {
		t.Parallel()
		h, prime := newIntegrateHub(t)
		primeWeft := h.PrimeRecords()
		writeFile(t, filepath.Join(primeWeft, lymdirs.DotLymDirName, "kept.txt"), "kept\n")
		killAt(h, true)

		c, err := h.Topology.BeginAnchorChange(prime, "sub")
		if err != nil {
			t.Fatalf("BeginAnchorChange() error = %v; want nil", err)
		}
		applyUntilKilled(t, c)
		if marker := gitkit.Git(t, primeWeft, "show", "HEAD:"+lymcwd.AnchorFileName); marker != "sub" {
			t.Fatalf("committed marker after the kill = %q; want the integration to have landed", marker)
		}
		fabricengine.SetAnchorFailHookForTest(h.Topology, nil)

		rerun, err := beginAnchorChange(t, h, prime.WorktreeName, "sub")
		if err != nil {
			t.Fatalf("the re-run's BeginAnchorChange() error = %v; want nil", err)
		}
		completeAnchorChange(t, rerun)

		requireWiredOnlyAt(t, h, prime.WorktreeName, "sub", ".")
		requireNoMoveRecord(t, primeWeft)
		if got, err := os.ReadFile(filepath.Join(primeWeft, "sub", lymdirs.DotLymDirName, "kept.txt")); err != nil || string(got) != "kept\n" {
			t.Errorf("sub/.lym/kept.txt = (%q, %v); want the file kept", got, err)
		}
	})
}

// newIntegrateHub builds a "." hub whose prime weft holds a local commit of _lym/local.txt.
// Its upstream is a second clone that moved the pair to sub, with the new tip fetched.
// It returns the hub and the prime's Location at its own anchor.
func newIntegrateHub(t *testing.T) (*hubforge.Hub, *lymcwd.Location) {
	t.Helper()

	h := newAnchorHub(t)
	second := hubforge.CloneSecond(t, h)
	hubforge.ReanchorPair(t, second, second.Location.WorktreeName, "sub")
	if _, err := fabricengine.CoalescePushBothAt(second.PrimeWorktree(), second.PrimeRecords(), fabricengine.SyncOptions{}); err != nil {
		t.Fatalf("push the re-anchored prime from the second clone: %v", err)
	}
	gitkit.CommitFile(t, h.PrimeRecords(), lymdirs.LymDirName+"/local.txt", "local\n", "local commit")
	gitkit.Git(t, h.PrimeRecords(), "fetch", "-q", "origin")
	branch := gitkit.CurrentBranch(t, h.PrimeRecords())
	gitkit.Git(t, h.PrimeRecords(), "branch", "-q", "--set-upstream-to=origin/"+branch, branch)
	prime, err := lymcwd.NamedWorktree(h.Path, h.Location.WorktreeName)
	if err != nil {
		t.Fatalf("NamedWorktree: %v", err)
	}
	return h, prime
}
