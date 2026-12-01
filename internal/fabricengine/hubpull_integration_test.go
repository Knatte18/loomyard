// hubpull_integration_test.go drives PullHub against a hubforge hub whose origin a second clone moves.
// Its case covers every side moved, and each pair pulled inside its lock.
// Shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The slugs of the pairs the hub pull tests add: a beam, a task pair that is not a beam, and a second beam.
const (
	hubPullBeam       = "b"
	hubPullTaskPair   = "t"
	hubPullSecondBeam = "b2"
)

// recordingPairLock returns a lock seam that records the worktree of every pair it locks, and the list it records into.
// For a worktree that pulled names, the seam fails t unless the named file is absent when the lock is taken.
// The seam also fails t unless the file is present when the lock is released.
// This pins the pair's pull inside its lock.
func recordingPairLock(t *testing.T, pulled map[string]string) (fabricengine.PairLock, *[]string) {
	t.Helper()
	var locked []string
	return func(pair *lymcwd.Location) (func(), error) {
		locked = append(locked, pair.WorktreeName)
		path, checked := pulled[pair.WorktreeName]
		if checked {
			if _, err := os.Stat(path); err == nil {
				t.Errorf("%s holds %s before its lock is taken; want the pull inside the lock", pair.WorktreeName, path)
			}
		}
		return func() {
			if !checked {
				return
			}
			if _, err := os.Stat(path); err != nil {
				t.Errorf("%s lacks %s when its lock is released; want the pull inside the lock", pair.WorktreeName, path)
			}
		}, nil
	}, &locked
}

// moveOrigin commits one file on the checked-out branch of dir and pushes it to the same-named branch of origin.
func moveOrigin(t *testing.T, dir, rel string) {
	t.Helper()
	gitkit.CommitFile(t, dir, rel, "moved on origin", "move "+rel)
	gitkit.MustRun(t, dir, "git", "push", "origin", "HEAD")
}

// moveBeamOnOrigin commits one file on the code branch of the beam slug through a fresh clone of codeBare and pushes it.
func moveBeamOnOrigin(t *testing.T, codeBare, slug string) {
	t.Helper()
	clone := filepath.Join(t.TempDir(), "beam-clone")
	gitkit.MustRun(t, filepath.Dir(clone), "git", "clone", "--branch", slug, codeBare, clone)
	gitkit.Git(t, clone, "config", "user.email", "test@test.com")
	gitkit.Git(t, clone, "config", "user.name", "Test")
	moveOrigin(t, clone, "beam-moved.txt")
}

// sideOutcomes returns each side as "kind worktree outcome", in pull order.
func sideOutcomes(sides []fabriclayout.HubPullSide) []string {
	var out []string
	for _, side := range sides {
		out = append(out, string(side.Kind)+" "+side.Worktree+" "+string(side.Outcome))
	}
	return out
}

func TestPullHub_MovesEverySideOriginMoved(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	hubforge.AddPairWith(t, h, hubPullBeam, fabricengine.AddOptions{Beam: true})
	hubforge.AddPair(t, h, hubPullTaskPair)
	hubforge.AddPairWith(t, h, hubPullSecondBeam, fabricengine.AddOptions{Beam: true})
	second := hubforge.CloneSecond(t, h)
	moveOrigin(t, second.BoardDir(), "board-moved.txt")
	moveOrigin(t, second.PrimeWorktree(), "prime-code-moved.txt")
	moveBeamOnOrigin(t, h.CodeBare, hubPullBeam)
	moveBeamOnOrigin(t, h.CodeBare, hubPullSecondBeam)

	prime := h.Location.WorktreeName
	lockPair, locked := recordingPairLock(t, map[string]string{
		prime:             filepath.Join(h.PrimeWorktree(), "prime-code-moved.txt"),
		hubPullBeam:       filepath.Join(h.PairCodeWorktree(hubPullBeam), "beam-moved.txt"),
		hubPullSecondBeam: filepath.Join(h.PairCodeWorktree(hubPullSecondBeam), "beam-moved.txt"),
	})
	snapshot, res, err := fabricengine.PullHubSnapshotForTest(h.Location, fabricengine.SyncOptions{}, lockPair)
	if err != nil {
		t.Fatalf("PullHub() error = %v", err)
	}
	var beams, pulls []string
	for _, beam := range snapshot.HubPull.Beams {
		beams = append(beams, beam.Name)
	}
	for _, outcome := range snapshot.Outcomes {
		pulls = append(pulls, string(outcome.Action.Kind)+" "+filepath.Base(outcome.Action.Path))
	}
	board := filepath.Base(h.BoardDir())
	if want := []string{hubPullBeam, hubPullSecondBeam}; !slices.Equal(beams, want) {
		t.Errorf("beams read = %v; want %v", beams, want)
	}
	wantPulls := []string{"board_pull " + board, "pair_pull " + prime, "pair_pull " + hubPullBeam, "pair_pull " + hubPullSecondBeam}
	if !slices.Equal(pulls, wantPulls) {
		t.Errorf("pulls run = %v; want %v", pulls, wantPulls)
	}
	head := func(dir string) string { return gitkit.RevParse(t, dir, "HEAD") }
	primeHead := head(h.PrimeWorktree())
	beamHead := head(h.PairCodeWorktree(hubPullBeam))
	secondHead := head(h.PairCodeWorktree(hubPullSecondBeam))
	wantMutations := []fabriclayout.Mutation{
		{Kind: fabriclayout.KindRepoAdvanced, Target: fabriclayout.BoltDirName, Detail: head(h.BoardDir())},
		{Kind: fabriclayout.KindWorktreeReset, Target: prime, Detail: primeHead},
		{Kind: fabriclayout.KindRepoAdvanced, Target: prime, Detail: primeHead},
		{Kind: fabriclayout.KindWorktreeReset, Target: hubPullBeam, Detail: beamHead},
		{Kind: fabriclayout.KindRepoAdvanced, Target: hubPullBeam, Detail: beamHead},
		{Kind: fabriclayout.KindWorktreeReset, Target: hubPullSecondBeam, Detail: secondHead},
		{Kind: fabriclayout.KindRepoAdvanced, Target: hubPullSecondBeam, Detail: secondHead},
	}
	if got := res.Mutations.Entries(); !slices.Equal(got, wantMutations) {
		t.Errorf("PullHub() mutations = %+v; want %+v", got, wantMutations)
	}
	want := []string{"board " + board + " moved", "prime " + prime + " moved", "beam " + hubPullBeam + " moved", "beam " + hubPullSecondBeam + " moved"}
	if got := sideOutcomes(res.Sides); !slices.Equal(got, want) {
		t.Errorf("PullHub() sides = %v; want %v", got, want)
	}
	if res.Stopped() {
		t.Errorf("PullHub() Stopped() = true; want false")
	}
	if want := []string{prime, hubPullBeam, hubPullSecondBeam}; !slices.Equal(*locked, want) {
		t.Errorf("locked pairs = %v; want %v", *locked, want)
	}
	for _, path := range []string{
		filepath.Join(h.BoardDir(), "board-moved.txt"),
		filepath.Join(h.PrimeWorktree(), "prime-code-moved.txt"),
		filepath.Join(h.PairCodeWorktree(hubPullBeam), "beam-moved.txt"),
		filepath.Join(h.PairCodeWorktree(hubPullSecondBeam), "beam-moved.txt"),
	} {
		if _, err := os.Stat(path); err != nil {
			t.Errorf("Stat(%s) error = %v; want the pulled file", path, err)
		}
	}
}
