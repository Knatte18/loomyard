// broadguards_test.go drives the engine's guards against destroying the wrong thing.
// It covers the destruction gate's checks through the verbs that reach them.
// It also covers the refusal of a verb whose required seam is unset.

package fabricengine_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// guardOutcome is what one row of TestDestructionGate_RefusesOrActsPerCheck observed.
// target is the path that stands or is gone afterwards, and intact, when set, asserts what else a refusal left alone.
type guardOutcome struct {
	target string
	err    error
	intact func(t *testing.T)
}

func TestDestructionGate_RefusesOrActsPerCheck(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// wantCheck names the gate check that refuses;
		// empty means the row is not a gate refusal.
		wantCheck fabricengine.Check
		// wantErr is whether the verb returns an error;
		// a row with a wantCheck always does.
		wantErr    bool
		wantStands bool
		// withPair copies a hub that holds the pair hubforge.TemplatePairSlug;
		// the others copy a hub with no pair.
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
					_, err := f.ResetPairCode(rec, head, "other", nil, fabricengine.SyncOptions{})
					return err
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
			name:       "ResetOntoACommitAddingASecretIsRefusedBeforeOriginMoves",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				pair, branch := pairLocationAndBranch(t, h, slug)
				code := pair.WorktreePath()
				f, err := fabricengine.Open(pair)
				if err != nil {
					t.Fatalf("Open() error = %v", err)
				}
				before := refAt(t, code, "HEAD")
				head := commitFile(t, code, "pushed.txt", "pushed\n")
				mustGit(code, "push", "--quiet", "origin", branch)
				mustGit(code, "checkout", "--quiet", "-b", "side", before)
				secret := commitFile(t, code, "config/.env", "TOKEN=x\n")
				mustGit(code, "checkout", "--quiet", branch)
				rec := fabricengine.NewMutations("")
				err = tracedErr(t, "ResetPairCode", func() error {
					_, err := f.ResetPairCode(rec, secret, "main", nil, fabricengine.SyncOptions{})
					return err
				})
				return guardOutcome{target: code, err: err, intact: func(t *testing.T) {
					if !errors.Is(err, fabricengine.ErrSecretFile) {
						t.Errorf("ResetPairCode() error = %v; want ErrSecretFile", err)
					}
					if got := refAt(t, h.CodeBare, "refs/heads/"+branch); got != head {
						t.Errorf("origin's %s = %s after the refused reset; want %s", branch, got, head)
					}
					if got := refAt(t, code, "HEAD"); got != head {
						t.Errorf("HEAD = %s after the refused reset; want %s", got, head)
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
				filekit.Write(t, foreign, dirt)
				rec := fabricengine.NewMutations("")
				err = tracedErr(t, "ResetPairCode", func() error {
					_, err := f.ResetPairCode(rec, earlier, "main", nil, fabricengine.SyncOptions{})
					return err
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
				filekit.Write(t, landed, dirt)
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
			name:       "RemoveOverAnUntrackedFileGitStatusIsSetToHideIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				code := h.PairCodeWorktree(hubforge.TemplatePairSlug)
				mustGit(code, "config", "status.showUntrackedFiles", "no")
				writeUntracked(t, code, "stray.txt", "stray\n")
				return removeKeepingTheTip(t, h, code, refAt(t, code, "HEAD"))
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
			name:       "ForcedRemoveOfAPairWhoseBranchAnotherPairMergesIsRefusedNamingThatPair",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug, holder = hubforge.TemplatePairSlug, "holder"
				holderLoc, _ := addBroadPair(t, h, holder)
				_, branch := pairLocationAndBranch(t, h, slug)
				commitFile(t, h.PairCodeWorktree(slug), "clash.txt", "source side\n")
				commitFile(t, h.PairCodeWorktree(holder), "clash.txt", "holder side\n")
				f, err := fabricengine.Open(holderLoc)
				if err != nil {
					t.Fatalf("Open(%s) error = %v", holder, err)
				}
				if res, err := f.MergeIn(branch); err != nil || len(res.Conflicts) != 1 {
					t.Fatalf("MergeIn(%s) = %+v, %v; want one conflict that parks the merge", branch, res, err)
				}
				_, err = traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
					return h.Topology.Remove(h.Location, slug, true, false, "")
				})
				return guardOutcome{target: h.PairCodeWorktree(slug), err: err, intact: func(t *testing.T) {
					if err == nil || !strings.Contains(err.Error(), `in the pair "holder"`) {
						t.Errorf("Remove(%s, force) error = %v; want it to name the pair %q that holds the merge", slug, err, holder)
					}
				}}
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
			name:       "RemoveOverUnpushedSubmoduleCommitsIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				code := h.PairCodeWorktree(slug)
				submodule := addSubmodule(t, h, code)
				tip := commitFile(t, submodule, "work.txt", "unpushed work\n")
				// With the new commit recorded, no status of the worktree shows a change.
				mustGit(code, "commit", "--quiet", "-m", "take the submodule's new commit", "--", "sub")
				return removeKeepingTheTip(t, h, submodule, tip)
			},
		},
		{
			name:       "RemoveOverCommitsOnlyASubmodulesTagHoldsIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				submodule := addSubmodule(t, h, h.PairCodeWorktree(hubforge.TemplatePairSlug))
				mustGit(submodule, "checkout", "--quiet", "--detach")
				commitFile(t, submodule, "work.txt", "work on a tag alone\n")
				// A tag of a tag, the inner one dropped, so the commit is two tag objects away from the only ref.
				mustGit(submodule, "tag", "-a", "-m", "keep", "keep")
				mustGit(submodule, "tag", "-a", "-m", "keep again", "outer", "keep")
				mustGit(submodule, "tag", "-d", "keep")
				mustGit(submodule, "checkout", "--quiet", "-")
				return removeKeepingTheTip(t, h, submodule, refAt(t, submodule, "HEAD"))
			},
		},
		{
			name:       "RemoveOverAnUncommittedFileOfANestedSubmoduleIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				submodule := addSubmodule(t, h, h.PairCodeWorktree(hubforge.TemplatePairSlug))
				nested := addSubmodule(t, h, submodule)
				mustGit(submodule, "push", "--quiet", "origin", "HEAD")
				writeUntracked(t, nested, "stray.txt", "stray\n")
				return removeKeepingTheTip(t, h, nested, refAt(t, nested, "HEAD"))
			},
		},
		{
			name:       "RemoveOverASubmoduleRepositoryWithNoCheckoutIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				code := h.PairCodeWorktree(hubforge.TemplatePairSlug)
				commitFile(t, addSubmodule(t, h, code), "work.txt", "unpushed work\n")
				mustGit(code, "rm", "--quiet", "--force", "sub")
				mustGit(code, "commit", "--quiet", "-m", "drop the submodule")
				return removeKeepingTheTip(t, h, code, refAt(t, code, "HEAD"))
			},
		},
		{
			name:     "RemoveOverASubmoduleHoldingNoWorkGoesThrough",
			withPair: true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				addSubmodule(t, h, h.PairCodeWorktree(slug))
				_, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
					return h.Topology.Remove(h.Location, slug, false, false, "")
				})
				return guardOutcome{target: h.PairCodeWorktree(slug), err: err}
			},
		},
		{
			name:       "RemoveOverCommitsOnlyADetachedHeadHoldsIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				code := h.PairCodeWorktree(hubforge.TemplatePairSlug)
				mustGit(code, "checkout", "--quiet", "--detach")
				tip := commitFile(t, code, "work.txt", "work on no branch\n")
				return removeKeepingTheTip(t, h, code, tip)
			},
		},
		{
			name:       "RemoveOfALockedWorktreeIsRefusedBeforeAnyChange",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				code := h.PairCodeWorktree(hubforge.TemplatePairSlug)
				mustGit(code, "worktree", "lock", code)
				return removeKeepingTheTip(t, h, code, refAt(t, code, "HEAD"))
			},
		},
		{
			name:       "RemoveOverCommitsOnlyTheSiblingsDetachedHeadHoldsIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				sibling := h.PairRecordsSibling(hubforge.TemplatePairSlug)
				mustGit(sibling, "checkout", "--quiet", "--detach")
				got := removeKeepingTheTip(t, h, sibling, commitFile(t, sibling, "work.txt", "work on no branch\n"))
				if !errors.Is(got.err, fabricengine.ErrPairSiblingDirty) {
					t.Errorf("Remove() error = %v; want ErrPairSiblingDirty", got.err)
				}
				return got
			},
		},
		{
			name:       "RemoveOverASubmoduleRepositoryOfAGoneWorktreeIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				code := h.PairCodeWorktree(slug)
				commitFile(t, addSubmodule(t, h, code), "work.txt", "unpushed work\n")
				store := filepath.Join(h.PrimeWorktree(), ".git", "worktrees", slug, "modules", "sub")
				return removeWithoutItsDirectory(t, h, store)
			},
		},
		{
			name:       "RemoveOverADetachedHeadOfAGoneWorktreeIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				code := h.PairCodeWorktree(slug)
				mustGit(code, "checkout", "--quiet", "--detach")
				commitFile(t, code, "work.txt", "work on no branch\n")
				return removeWithoutItsDirectory(t, h, filepath.Join(h.PrimeWorktree(), ".git", "worktrees", slug))
			},
		},
		{
			name:       "RemoveOverADetachedHeadOfAGoneSiblingIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				sibling := h.PairRecordsSibling(slug)
				mustGit(sibling, "checkout", "--quiet", "--detach")
				commitFile(t, sibling, "work.txt", "work on no branch\n")
				if err := os.RemoveAll(sibling); err != nil {
					t.Fatalf("delete the sibling worktree: %v", err)
				}
				_, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
					return h.Topology.Remove(h.Location, slug, false, false, "")
				})
				registration := filepath.Join(h.PrimeRecords(), ".git", "worktrees", filepath.Base(sibling))
				return guardOutcome{target: registration, err: err, intact: func(t *testing.T) {
					if !errors.Is(err, fabricengine.ErrPairSiblingDirty) {
						t.Errorf("Remove() error = %v; want ErrPairSiblingDirty", err)
					}
					requireStands(t, h.PairCodeWorktree(slug), true)
				}}
			},
		},
		{
			name:       "RemoveOverAFileAtASubmodulePathWithNoCheckoutIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				code := h.PairCodeWorktree(hubforge.TemplatePairSlug)
				mustGit(code, "update-index", "--add", "--cacheinfo", "160000,"+refAt(t, code, "HEAD")+",vendor")
				mustGit(code, "commit", "--quiet", "-m", "record a submodule nobody checks out")
				writeUntracked(t, code, "vendor/stray.txt", "stray\n")
				return removeKeepingTheTip(t, h, code, refAt(t, code, "HEAD"))
			},
		},
		{
			name:       "RemoveOverARepositoryStoredInAnEmbeddedGitDirIsRefusedWithoutForce",
			wantErr:    true,
			wantStands: true,
			withPair:   true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				code := h.PairCodeWorktree(hubforge.TemplatePairSlug)
				mustGit(code, "clone", "--quiet", h.CodeBare, "sub")
				mustGit(code, "-c", "advice.addEmbeddedRepo=false", "add", "sub")
				mustGit(code, "commit", "--quiet", "-m", "add an embedded submodule")
				submodule := filepath.Join(code, "sub")
				commitFile(t, addSubmodule(t, h, submodule), "work.txt", "unpushed work\n")
				mustGit(submodule, "rm", "--quiet", "--force", "sub")
				mustGit(submodule, "commit", "--quiet", "-m", "drop the nested submodule")
				mustGit(submodule, "push", "--quiet", "origin", "HEAD:refs/heads/embedded")
				mustGit(code, "commit", "--quiet", "-m", "take the submodule's new commit", "--", "sub")
				return removeKeepingTheTip(t, h, submodule, refAt(t, submodule, "HEAD"))
			},
		},
		{
			name:     "RemoveOverAShallowSubmoduleHoldingNoWorkGoesThrough",
			withPair: true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				code := h.PairCodeWorktree(slug)
				addSubmodule(t, h, code)
				// git ignores a clone's depth for a plain path, so the submodule is cloned through a file URL.
				mustGit(code, "config", "-f", ".gitmodules", "submodule.sub.url", "file://"+filepath.ToSlash(h.CodeBare))
				mustGit(code, "commit", "--quiet", "-m", "clone the submodule by URL", "--", ".gitmodules")
				// The recorded commit falls behind origin's branch, so the shallow update fetches it by its hash.
				other := t.TempDir()
				mustGit(other, "clone", "--quiet", h.CodeBare, ".")
				commitFile(t, other, "moved.txt", "moved\n")
				mustGit(other, "push", "--quiet", "origin", "HEAD")
				mustGit(code, "submodule", "--quiet", "deinit", "--force", "sub")
				if err := os.RemoveAll(filepath.Join(h.PrimeWorktree(), ".git", "worktrees", slug, "modules")); err != nil {
					t.Fatalf("drop the submodule's repository: %v", err)
				}
				mustGit(code, "-c", "protocol.file.allow=always", "submodule", "--quiet", "update", "--init", "--depth=1")
				_, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
					return h.Topology.Remove(h.Location, slug, false, false, "")
				})
				return guardOutcome{target: code, err: err}
			},
		},
		{
			name:     "RemoveOverAnEmptyDirectoryOfSubmoduleRepositoriesGoesThrough",
			withPair: true,
			act: func(t *testing.T, h *hubforge.Hub) guardOutcome {
				const slug = hubforge.TemplatePairSlug
				if err := os.Mkdir(filepath.Join(h.PrimeWorktree(), ".git", "worktrees", slug, "modules"), 0o755); err != nil {
					t.Fatalf("make the empty modules directory: %v", err)
				}
				_, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
					return h.Topology.Remove(h.Location, slug, false, false, "")
				})
				return guardOutcome{target: h.PairCodeWorktree(slug), err: err}
			},
		},
		// Force answers dirtiness and nothing else.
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

// addSubmodule commits a submodule at sub in the checkout at code, cloned from the hub's code origin.
// It returns the submodule's checkout, whose branch is pushed.
func addSubmodule(t *testing.T, h *hubforge.Hub, code string) string {
	t.Helper()
	mustGit(code, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", h.CodeBare, "sub")
	mustGit(code, "commit", "--quiet", "-m", "add a submodule")
	return filepath.Join(code, "sub")
}

// removeKeepingTheTip removes the pair hubforge.TemplatePairSlug without force.
// The outcome's intact fails unless the checkout at dir still holds tip and the pair's sibling and link stand.
func removeKeepingTheTip(t *testing.T, h *hubforge.Hub, dir, tip string) guardOutcome {
	t.Helper()
	const slug = hubforge.TemplatePairSlug
	_, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
		return h.Topology.Remove(h.Location, slug, false, false, "")
	})
	return guardOutcome{target: h.PairCodeWorktree(slug), err: err, intact: func(t *testing.T) {
		requireStands(t, h.PairRecordsSibling(slug), true)
		requireStands(t, fabricengine.CodeLymLink(h.Location, slug), true)
		if _, statErr := os.Stat(dir); statErr != nil {
			t.Fatalf("%s is gone after the refused removal: %v", dir, statErr)
		}
		if got := refAt(t, dir, "HEAD"); got != tip {
			t.Errorf("HEAD of %s = %s after the refused removal; want %s", dir, got, tip)
		}
	}}
}

// removeWithoutItsDirectory removes the pair hubforge.TemplatePairSlug without force, its code worktree deleted first.
// The outcome's target is kept, and its intact fails unless the pair's sibling stands.
func removeWithoutItsDirectory(t *testing.T, h *hubforge.Hub, kept string) guardOutcome {
	t.Helper()
	const slug = hubforge.TemplatePairSlug
	if err := os.RemoveAll(h.PairCodeWorktree(slug)); err != nil {
		t.Fatalf("delete the code worktree: %v", err)
	}
	_, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
		return h.Topology.Remove(h.Location, slug, false, false, "")
	})
	return guardOutcome{target: kept, err: err, intact: func(t *testing.T) {
		requireStands(t, h.PairRecordsSibling(slug), true)
	}}
}

// Not parallel: it installs a hook every removal in the process runs.
func TestRemove_KeepsAWorktreeGitRefusesAfterThePreflight(t *testing.T) {
	tiergate.Require(t, 1)

	const slug = hubforge.TemplatePairSlug
	h := newBroadPairHub(t)
	code := h.PairCodeWorktree(slug)
	// Locked once the preflight has passed, so only git's own refusal is left to keep the worktree.
	fabricengine.SetRemoveAfterLockHookForTest(t, func() error {
		mustGit(code, "worktree", "lock", code)
		return nil
	})

	_, err := traced(t, "Remove", func() (fabriclayout.RemoveResult, error) {
		return h.Topology.Remove(h.Location, slug, false, false, "")
	})

	if err == nil || !strings.Contains(err.Error(), "links in it were already removed") {
		t.Errorf("Remove() error = %v; want git's refusal saying the links are gone", err)
	}
	requireStands(t, code, true)
}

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
