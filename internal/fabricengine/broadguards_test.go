// broadguards_test.go drives the engine's guards against destroying the wrong thing.
// It covers the destruction gate's checks through the verbs that reach them.
// It also covers the refusal of a verb whose required seam is unset.

package fabricengine_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// guardOutcome is what one row of TestDestructionGate_RefusesOrActsPerCheck observed.
// target is the path that stands or is gone afterwards, and intact, when set, asserts what else a refusal left alone.
type guardOutcome struct {
	target string
	err    error
	intact func(t *testing.T)
}

// TestDestructionGate_RefusesOrActsPerCheck drives the verbs that destroy, one row per check of the destruction gate.
// An unwire naming a junction that resolves outside its worktree is refused at containment.
// A pair reset aimed at the hub's prime checkout is refused at ownership.
// A pair reset over tracked changes outside its own paths is refused at dirtiness and moves nothing.
// A parent reset over a tracked change on a path it rewrites is refused at dirtiness and moves nothing.
// A parent reset of a branch moved since it was judged is refused and moves nothing.
// A removal over an untracked file is refused unforced, and with force it takes the pair down:
// force answers dirtiness.
// A forced removal of a worktree the repository does not register as the pair's is still refused.
// Force answers nothing but dirtiness.
// Every refused row leaves its target standing.
func TestDestructionGate_RefusesOrActsPerCheck(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// wantCheck names the gate check that refuses; empty means the row is not a gate refusal.
		wantCheck fabricengine.Check
		// wantErr is whether the verb returns an error; a row with a wantCheck always does.
		wantErr    bool
		wantStands bool
		// withPair copies a hub that holds the pair hubforge.TemplatePairSlug; the others copy a hub with no pair.
		withPair bool
		act      func(t *testing.T, h *hubforge.Hub) guardOutcome
	}{
		{
			name:       "UnwireOfAJunctionResolvingOutsideItsWorktreeIsRefusedAtContainment",
			wantCheck:  fabricengine.CheckContainment,
			wantStands: true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const escapeName = "guard-escape-link"
				escapeLink := filepath.Join(h.Location.HubPath, escapeName)
				if err := fslink.CreateDirLink(escapeLink, t.TempDir()); err != nil {
					t.Fatalf("create the escape link %s: %v", escapeLink, err)
				}
				names := []string{escapeRelName(h.Anchor, escapeName)}
				_, err := traced(t, "UnwireJunctions", func() (fabricengine.UnwireResult, error) {
					return fabricengine.UnwireJunctions(h.Location, "guard-unwire", names)
				})
				return guardOutcome{target: escapeLink, err: err}
			},
		},
		{
			name:       "ResetOfThePrimeCheckoutIsRefusedAtOwnership",
			wantCheck:  fabricengine.CheckOwnership,
			wantStands: true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				prime := h.PrimeWorktree()
				f, err := fabricengine.Open(h.Location)
				if err != nil {
					t.Fatalf("Open() error = %v", err)
				}
				head := refAt(t, prime, "HEAD")
				rec := fabricengine.NewMutations("")
				err = tracedErr(t, "ResetPairCode", func() error {
					return f.ResetPairCode(rec, head, "other", nil, fabricengine.SyncOptions{})
				})
				return guardOutcome{target: prime, err: err, intact: func(t *testing.T) {
					if got := refAt(t, prime, "HEAD"); got != head {
						t.Errorf("prime HEAD = %s after the refused reset; want %s", got, head)
					}
					if rec.Len() != 0 {
						t.Errorf("the refused reset recorded %v; want nothing", rec.Entries())
					}
				}}
			},
		},
		{
			name:       "ResetOverTrackedChangesOutsideItsOwnPathsIsRefusedAtDirtiness",
			wantCheck:  fabricengine.CheckDirtiness,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				pair, _ := pairLocationAndBranch(t, h, slug)
				code := pair.WorktreePath()
				f, err := fabricengine.Open(pair)
				if err != nil {
					t.Fatalf("Open() error = %v", err)
				}
				earlier := commitFile(t, code, "foreign.txt", "committed\n")
				commitFile(t, code, "later.txt", "later\n")
				head := refAt(t, code, "HEAD")
				foreign := filepath.Join(code, "foreign.txt")
				const dirt = "uncommitted work\n"
				writeFile(t, foreign, dirt)
				rec := fabricengine.NewMutations("")
				err = tracedErr(t, "ResetPairCode", func() error {
					return f.ResetPairCode(rec, earlier, "main", nil, fabricengine.SyncOptions{})
				})
				return guardOutcome{target: code, err: err, intact: func(t *testing.T) {
					if got := refAt(t, code, "HEAD"); got != head {
						t.Errorf("HEAD = %s after the refused reset; want %s", got, head)
					}
					if got, readErr := os.ReadFile(foreign); readErr != nil || string(got) != dirt {
						t.Errorf("foreign.txt = %q, %v; want the uncommitted work kept", got, readErr)
					}
					if rec.Len() != 0 {
						t.Errorf("the refused reset recorded %v; want nothing", rec.Entries())
					}
				}}
			},
		},
		{
			name:       "ParentResetOverATrackedChangeOnARewrittenPathIsRefusedAtDirtiness",
			wantCheck:  fabricengine.CheckDirtiness,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				pair, branch := pairLocationAndBranch(t, h, slug)
				code := pair.WorktreePath()
				mustGit(code, "branch", "--set-upstream-to=origin/"+branch)
				head := commitFile(t, code, "landed.txt", "committed\n")
				landed := filepath.Join(code, "landed.txt")
				const dirt = "uncommitted work\n"
				writeFile(t, landed, dirt)
				err := tracedErr(t, "ResetParentToOrigin", func() error { return fabricengine.ResetParentToOrigin(pair, head) })
				return guardOutcome{target: code, err: err, intact: func(t *testing.T) {
					if got := refAt(t, code, "HEAD"); got != head {
						t.Errorf("HEAD = %s after the refused reset; want %s", got, head)
					}
					if got, readErr := os.ReadFile(landed); readErr != nil || string(got) != dirt {
						t.Errorf("landed.txt = %q, %v; want the uncommitted work kept", got, readErr)
					}
				}}
			},
		},
		{
			name:       "ParentResetOfABranchMovedSinceItWasJudgedIsRefused",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				pair, branch := pairLocationAndBranch(t, h, slug)
				code := pair.WorktreePath()
				mustGit(code, "branch", "--set-upstream-to=origin/"+branch)
				judged := commitFile(t, code, "judged.txt", "judged\n")
				head := commitFile(t, code, "since.txt", "committed since\n")
				err := tracedErr(t, "ResetParentToOrigin", func() error { return fabricengine.ResetParentToOrigin(pair, judged) })
				return guardOutcome{target: code, err: err, intact: func(t *testing.T) {
					if got := refAt(t, code, "HEAD"); got != head {
						t.Errorf("HEAD = %s after the refused reset; want %s", got, head)
					}
				}}
			},
		},
		{
			name:       "RemoveOverAnUntrackedFileIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				pair, _ := pairLocationAndBranch(t, h, slug)
				writeUntracked(t, pair.WorktreePath(), "stray.txt", "stray\n")
				_, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
					return h.Topology.Remove(h.Location, slug, false, false, "")
				})
				return guardOutcome{target: h.PairCodeWorktree(slug), err: err}
			},
		},
		{
			name:     "RemoveOverAnUntrackedFileGoesThroughWithForce",
			withPair: true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				pair, _ := pairLocationAndBranch(t, h, slug)
				writeUntracked(t, pair.WorktreePath(), "stray.txt", "stray\n")
				res, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
					return h.Topology.Remove(h.Location, slug, true, false, "")
				})
				return guardOutcome{target: h.PairCodeWorktree(slug), err: err, intact: func(t *testing.T) {
					requireStands(t, h.PairRecordsSibling(slug), false)
					requireMutations(t, "Remove", res.Mutations,
						fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeRemoved, Target: slug},
						fabriclayout.Mutation{Kind: fabriclayout.KindWorktreeRemoved, Target: slug + "-weft"},
					)
				}}
			},
		},
		{
			name:       "ForcedRemoveOfAWorktreeTheRepositoryDoesNotRegisterAsAPairIsStillRefused",
			wantErr:    true,
			wantStands: true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = "sidecar"
				foreign := filepath.Join(h.Location.HubPath, slug)
				mustGit(h.PrimeRecords(), "worktree", "add", "--detach", foreign)
				_, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
					return h.Topology.Remove(h.Location, slug, true, false, "")
				})
				return guardOutcome{target: foreign, err: err, intact: func(t *testing.T) {
					if err == nil || !strings.Contains(err.Error(), "not a linked worktree of this repo") {
						t.Errorf("Remove(%s, force) error = %v; want it to say the directory is not a linked worktree", slug, err)
					}
				}}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var h *hubforge.Hub
			if tt.withPair {
				h = newBroadPairHub(t)
			} else {
				h = newBroadHub(t)
			}

			got := tt.act(t, h)

			switch {
			case tt.wantCheck != "":
				refusal, ok := fabricengine.RefusalOf(got.err)
				if !ok || refusal.Check != tt.wantCheck {
					t.Errorf("error = %v; want a gate refusal at %s", got.err, tt.wantCheck)
				}
			case tt.wantErr:
				if got.err == nil {
					t.Errorf("error = nil; want the verb refused")
				}
			case got.err != nil:
				t.Errorf("error = %v; want the verb to go through", got.err)
			}
			requireStands(t, got.target, tt.wantStands)
			if got.intact != nil {
				got.intact(t)
			}
		})
	}
}

// TestRequiredSeams_RefuseAVerbBeforeItActs drives the verbs that need a process-wide seam while that seam is unset.
// A run-record read and a transition return each refuse naming the status codec.
// Neither moves origin's tracking ref or the records branch.
// A pull and an add refuse naming the run-record paths before they move a head or make a branch, worktree or lock.
// A refused verb records no mutation.
// Not parallel: it unsets seams every verb in the process reads.
func TestRequiredSeams_RefuseAVerbBeforeItActs(t *testing.T) {
	tiergate.Require(t, 1)

	const slug = hubforge.TemplatePairSlug
	h := newBroadPairHub(t)
	l := h.Location
	pair, branch := pairLocationAndBranch(t, h, slug)
	code, weft := pair.WorktreePath(), h.PairRecordsSibling(slug)
	weftBranch := fabriclayout.RecordsBranchName(branch)

	// Origin's records branch moves, so a verb that fetched would move the tracking ref.
	clone := t.TempDir()
	mustGit(clone, "clone", "--quiet", h.RecordsBare, ".")
	mustGit(clone, "checkout", "--quiet", weftBranch)
	commitFile(t, clone, "moved.txt", "moved\n")
	mustGit(clone, "push", "--quiet", "origin", weftBranch)
	refs := func() string {
		return refAt(t, weft, "refs/remotes/origin/"+weftBranch) + " " + refAt(t, weft, "refs/heads/"+weftBranch)
	}
	before := refs()
	restoreCodec := fabricengine.SetStatusCodec(nil)
	t.Cleanup(restoreCodec)

	tests := []struct {
		name string
		call func() error
	}{
		{"UpstreamRunUnfinished", func() error {
			_, err := traced(t, "UpstreamRunUnfinished", func() (bool, error) {
				return fabricengine.UpstreamRunUnfinished(pair, nil)
			})
			return err
		}},
		{"ReturnToPreviousTransition", func() error {
			return tracedErr(t, "ReturnToPreviousTransition", func() error {
				_, err := fabricengine.ReturnToPreviousTransition(pair, slug)
				return err
			})
		}},
	}
	for _, tt := range tests {
		err := tt.call()
		if err == nil || !strings.Contains(err.Error(), string(fabriccore.SeamStatusCodec)) {
			t.Errorf("%s error = %v; want a refusal naming %s", tt.name, err, fabriccore.SeamStatusCodec)
		}
		if got := refs(); got != before {
			t.Errorf("%s left the tracking ref and the branch at %q; want %q", tt.name, got, before)
		}
	}

	// A pull needs the run-record paths, and refuses before either side moves.
	f, err := fabricengine.Open(pair)
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	heads := func() string { return refAt(t, code, "HEAD") + " " + refAt(t, weft, "HEAD") }
	headsBefore := heads()
	restorePaths := fabricengine.SetRunRecordPaths(nil)
	t.Cleanup(restorePaths)
	pulled, err := traced(t, "Pull", func() (fabriclayout.PullResult, error) { return f.Pull(fabricengine.SyncOptions{}) })
	if err == nil || !strings.Contains(err.Error(), string(fabriccore.SeamRunRecordPaths)) {
		t.Errorf("Pull error = %v; want a refusal naming %s", err, fabriccore.SeamRunRecordPaths)
	}
	if got := heads(); got != headsBefore || pulled.Mutations.Len() != 0 {
		t.Errorf("Pull left the heads at %q with mutations %v; want %q and none", got, pulled.Mutations.Entries(), headsBefore)
	}

	// An add needs the paths too, and refuses before it creates even its lock file.
	const unmade = "unmade"
	added, err := traced(t, "Add", func() (fabriclayout.AddResult, error) {
		return h.Topology.Add(l, unmade, fabricengine.AddOptions{})
	})
	if err == nil || !strings.Contains(err.Error(), string(fabriccore.SeamRunRecordPaths)) {
		t.Errorf("Add error = %v; want a refusal naming %s", err, fabriccore.SeamRunRecordPaths)
	}
	if added.Mutations.Len() != 0 || refAt(t, l.WorktreePath(), "refs/heads/"+unmade) != "" {
		t.Errorf("a refused Add recorded %v or made its branch; want neither", added.Mutations.Entries())
	}
	requireStands(t, fabricengine.WorktreePath(l, unmade), false)
	requireStands(t, fabriclayout.TeardownLockPath(l.HubPath, unmade), false)
}
