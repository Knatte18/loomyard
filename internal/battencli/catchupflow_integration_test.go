// catchupflow_integration_test.go drives the hub's catch-up and its push step over real hubs with local pairs.
// The flows cover the scope, the unreachable and corrupt origins, the owed pushes and the wired start of the pushers.

package battencli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/pairteardown"
	"github.com/Knatte18/loomyard/internal/pushledger"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// catchUpOver runs the catch-up of the hub over the pairs of slugs, through the production seams.
func catchUpOver(h *hubforge.Hub, slugs ...string) (dobbyengine.CatchUpReport, error) {
	return dobbyengine.CatchUp(HubCatchUp(context.Background(), h.Location, func() ([]string, error) { return slugs, nil }))
}

// recordsTip returns the tip of the records branch on the hub's records origin.
func recordsTip(t *testing.T, h *hubforge.Hub, branch string) string {
	t.Helper()
	return gitkit.RevParse(t, h.RecordsBare, "refs/heads/"+branch)
}

// emptyLooseObject replaces the loose object file of sha in the repository holding dir with an empty file.
// A hard crash can leave an object file like that.
func emptyLooseObject(t *testing.T, dir, sha string) {
	t.Helper()
	objects := gitkit.Git(t, dir, "rev-parse", "--path-format=absolute", "--git-path", "objects")
	path := filepath.Join(objects, sha[:2], sha[2:])
	if err := os.Remove(path); err != nil {
		t.Fatalf("Remove(%s) = %v; want nil", path, err)
	}
	if err := os.WriteFile(path, nil, 0o444); err != nil {
		t.Fatalf("WriteFile(%s) = %v; want nil", path, err)
	}
}

// catchUpPushFixture is a hub whose prime and alpha pusher locks the test holds.
type catchUpPushFixture struct {
	h    *hubforge.Hub
	pair *lymcwd.Location
	// branch is the pair's records branch.
	branch  string
	started []runpusher.Target
	// onStart runs at each start, before the real start.
	onStart func(target runpusher.Target)
}

// newCatchUpPushFixture holds the pusher locks of h's prime and of its pair "alpha" until the test ends.
func newCatchUpPushFixture(t *testing.T, h *hubforge.Hub) *catchUpPushFixture {
	t.Helper()
	pair := resolvePair(t, h, "alpha")
	for _, target := range []runpusher.Target{{Location: h.Location}, {Location: pair, Slug: "alpha", Pair: true}} {
		path := runpusher.LockPath(target)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s) = %v; want nil", filepath.Dir(path), err)
		}
		held, err := lock.AcquireWriteLock(path)
		if err != nil {
			t.Fatalf("AcquireWriteLock(%s) = %v; want nil", path, err)
		}
		t.Cleanup(func() { _ = held.Release() })
	}
	return &catchUpPushFixture{h: h, pair: pair, branch: fabriclayout.RecordsBranchName(pairBranch(t, h, "alpha"))}
}

// push runs the catch-up's push step for slug through the production seams.
// It uses a short lock wait, no backoff delay and a start that records its target.
func (f *catchUpPushFixture) push(slug string) error {
	return pushOwedForCatchUp(context.Background(), f.h.Location, slug, catchUpPushSeams{
		Pair: catchUpPair,
		Held: pushledger.HeldRecordsCommit,
		Push: pairteardown.PushRun,
		Start: func(target runpusher.Target) (bool, error) {
			f.started = append(f.started, target)
			if f.onStart != nil {
				f.onStart(target)
			}
			return runpusher.Start(target)
		},
		LockWait:     5 * time.Millisecond,
		BackoffSleep: func(time.Duration) {},
	})
}

// startedSlugs returns the slug of each target started, the prime's being empty.
func (f *catchUpPushFixture) startedSlugs() []string {
	slugs := []string{}
	for _, target := range f.started {
		slugs = append(slugs, target.Slug)
	}
	return slugs
}

// TestHubCatchUpFlow_PushesTheScopeAndHandsOwedPushesToThePusher walks the catch-up over one hub of three pairs.
// A scope of one slug pushes that pair's records alone.
// A detached, unregistered or unreachable pair fails nothing wrongly.
// A fetch that fails locally with every tip readable points at fsck.
// An owed push and a held records commit go to the pusher and never fail the catch-up, while a refusal does.
// A wired resume asks a pusher for the prime and for a standing pair only.
// It is serial: a push reads, and registering writes, the per-user machine file the whole process shares.
func TestHubCatchUpFlow_PushesTheScopeAndHandsOwedPushesToThePusher(t *testing.T) {
	tiergate.Require(t, 1)

	h := copyRegistered(t, &threePairHub)
	alphaTaskBranch := pairBranch(t, h, "alpha")
	alphaBranch := fabriclayout.RecordsBranchName(alphaTaskBranch)
	betaBranch := fabriclayout.RecordsBranchName(pairBranch(t, h, "beta"))
	alphaRecords := h.PairRecordsSibling("alpha")

	t.Run("A_scope_of_one_slug_pushes_that_pairs_records_commit_and_resets_nothing", func(t *testing.T) {
		gitkit.CommitFile(t, alphaRecords, "alpha.txt", "alpha\n", "alpha transition")
		gitkit.CommitFile(t, h.PairRecordsSibling("beta"), "beta.txt", "beta\n", "beta transition")
		alphaHead := gitkit.RevParse(t, alphaRecords, "HEAD")
		betaTipBefore := recordsTip(t, h, betaBranch)

		report, err := catchUpOver(h, "alpha")

		if err != nil {
			t.Fatalf("CatchUp() error = %v; want nil", err)
		}
		if len(report.Pushed) != 1 || report.Pushed[0] != "alpha" {
			t.Errorf("CatchUp() pushed = %q; want alpha alone", report.Pushed)
		}
		if got := recordsTip(t, h, alphaBranch); got != alphaHead {
			t.Errorf("origin's records tip of alpha = %s; want the local commit %s", got, alphaHead)
		}
		if got := gitkit.RevParse(t, alphaRecords, "HEAD"); got != alphaHead {
			t.Errorf("local records HEAD of alpha = %s; want %s unchanged", got, alphaHead)
		}
		if got := recordsTip(t, h, betaBranch); got != betaTipBefore {
			t.Errorf("origin's records tip of beta = %s; want %s, since the scope named alpha alone", got, betaTipBefore)
		}
	})

	t.Run("A_pair_whose_code_worktree_is_detached_by_hand_is_left_unpushed_and_fails_nothing", func(t *testing.T) {
		gitkit.CommitFile(t, alphaRecords, "alpha-detached.txt", "alpha\n", "alpha transition")
		betaHead := gitkit.CommitFile(t, h.PairRecordsSibling("beta"), "beta-detached.txt", "beta\n", "beta transition")
		alphaTipBefore := recordsTip(t, h, alphaBranch)
		gitkit.Git(t, h.PairCodeWorktree("alpha"), "checkout", "--detach", "HEAD")
		// Re-attached so the steps after this one see alpha on its branch.
		t.Cleanup(func() { gitkit.Git(t, h.PairCodeWorktree("alpha"), "checkout", alphaTaskBranch) })

		report, err := catchUpOver(h, "alpha", "beta")

		if err != nil {
			t.Fatalf("CatchUp() error = %v; want nil", err)
		}
		if !slices.Equal(report.Pushed, []string{"beta"}) || !slices.Equal(report.OwnedHere, []string{"alpha", "beta"}) {
			t.Errorf("CatchUp() pushed, owned here = %q, %q; want beta pushed and both owned here", report.Pushed, report.OwnedHere)
		}
		if got := recordsTip(t, h, alphaBranch); got != alphaTipBefore {
			t.Errorf("origin's records tip of alpha = %s; want %s, since its push waits for its branch", got, alphaTipBefore)
		}
		if got := recordsTip(t, h, betaBranch); got != betaHead {
			t.Errorf("origin's records tip of beta = %s; want the local commit %s", got, betaHead)
		}
	})

	// The ghost directory stays for the steps after this one: each reads it as a run with no pair here.
	t.Run("A_pair_directory_with_no_worktree_registration_reads_as_no_pair_here", func(t *testing.T) {
		stray := fabricengine.WorktreePath(h.Location, "ghost")
		if err := os.MkdirAll(stray, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stray, "left-over.txt"), []byte("left\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		report, err := catchUpOver(h, "ghost")

		if err != nil {
			t.Fatalf("CatchUp() error = %v; want nil", err)
		}
		if len(report.OwnedHere) != 1 || report.OwnedHere[0] != "ghost" {
			t.Errorf("CatchUp() owned here = %q; want ghost, read as a run with no pair here", report.OwnedHere)
		}
		if _, err := os.Stat(filepath.Join(stray, "left-over.txt")); err != nil {
			t.Errorf("the left-over directory = %v; want it untouched", err)
		}
	})

	t.Run("An_unreachable_origin_returns_ErrOriginUnreachable_and_pushes_nothing", func(t *testing.T) {
		gitkit.CommitFile(t, alphaRecords, "alpha-unreachable.txt", "alpha\n", "alpha transition")
		tipBefore := recordsTip(t, h, alphaBranch)
		url := gitkit.Git(t, alphaRecords, "remote", "get-url", "origin")
		gitkit.AllowHTTPTransport(t, alphaRecords)
		gitkit.Git(t, alphaRecords, "remote", "set-url", "origin", "http://127.0.0.1:1/x")
		t.Cleanup(func() { gitkit.Git(t, alphaRecords, "remote", "set-url", "origin", url) })

		report, err := catchUpOver(h, "alpha")

		if !errors.Is(err, dobbyengine.ErrOriginUnreachable) {
			t.Errorf("CatchUp() error = %v; want it to wrap ErrOriginUnreachable", err)
		}
		if len(report.Pushed) != 0 {
			t.Errorf("CatchUp() pushed = %q; want nothing", report.Pushed)
		}
		if got := recordsTip(t, h, alphaBranch); got != tipBefore {
			t.Errorf("origin's records tip = %s; want %s unchanged", got, tipBefore)
		}
	})

	t.Run("A_fetch_that_fails_locally_with_every_tip_readable_returns_ErrFetchFailedLocally_pointing_at_fsck", func(t *testing.T) {
		// The Bolt checkout shares the records store, so its pull would meet a corrupt records object before the run fetch.
		t.Setenv("BOARD_SKIP_GIT", "1")
		// A held lock on a tracking ref the fetch must write fails the fetch and leaves every object intact.
		code := h.PairCodeWorktree("alpha")
		ref := "refs/remotes/origin/" + alphaTaskBranch
		tip := gitkit.Git(t, code, "rev-parse", ref)
		gitkit.Git(t, code, "update-ref", "-d", ref)
		lockPath := gitkit.Git(t, code, "rev-parse", "--path-format=absolute", "--git-path", ref+".lock")
		if err := os.MkdirAll(filepath.Dir(lockPath), 0o755); err != nil {
			t.Fatalf("MkdirAll(%s) = %v; want nil", filepath.Dir(lockPath), err)
		}
		if err := os.WriteFile(lockPath, nil, 0o644); err != nil {
			t.Fatalf("WriteFile(%s) = %v; want nil", lockPath, err)
		}
		// The ref goes back after the lock, which would refuse the write.
		t.Cleanup(func() {
			_ = os.Remove(lockPath)
			gitkit.Git(t, code, "update-ref", ref, tip)
		})

		_, err := catchUpOver(h, "alpha")

		if errors.Is(err, dobbyengine.ErrOriginUnreachable) {
			t.Errorf("CatchUp() error = %v; want no ErrOriginUnreachable, since origin answers", err)
		}
		if !errors.Is(err, fabricengine.ErrFetchFailedLocally) {
			t.Fatalf("CatchUp() error = %v; want it to wrap ErrFetchFailedLocally", err)
		}
		if wantErrorHas := "fsck` to find the cause"; !strings.Contains(err.Error(), wantErrorHas) {
			t.Errorf("CatchUp() error = %v; want one holding %q", err, wantErrorHas)
		}
	})

	// The rows of the push step run in an order where none trips on another:
	// the diverged origin is last, since it leaves the prime's records diverged.
	t.Run("The_push_step_hands_owed_pushes_to_the_pusher_and_refuses_a_diverged_origin", func(t *testing.T) {
		f := newCatchUpPushFixture(t, h)

		t.Run("A_held_pair_push_lock_hands_the_pair_to_the_pusher", func(t *testing.T) {
			f.started = nil
			gitkit.CommitFile(t, alphaRecords, "alpha-held-lock.txt", "alpha\n", "alpha transition")
			release, err := fabricengine.HoldPairPushLock(f.pair)
			if err != nil {
				t.Fatalf("HoldPairPushLock() = %v; want nil", err)
			}
			defer release()

			if err := f.push("alpha"); err != nil {
				t.Fatalf("pushOwedForCatchUp() = %v; want nil", err)
			}
			if got := f.startedSlugs(); !slices.Equal(got, []string{"alpha"}) {
				t.Errorf("started = %q; want the pair alone", got)
			}
		})

		t.Run("A_run_with_no_pair_here_pushes_the_primes_records_alone", func(t *testing.T) {
			f.started = nil
			records := h.PrimeRecords()
			head := gitkit.CommitFile(t, records, "prime-no-pair.txt", "prime\n", "prime transition")
			pairTip := recordsTip(t, h, f.branch)
			gitkit.CommitFile(t, alphaRecords, "alpha-no-pair.txt", "alpha\n", "alpha transition")

			if err := f.push("ghost"); err != nil {
				t.Fatalf("pushOwedForCatchUp() = %v; want nil", err)
			}
			if got := recordsTip(t, h, gitkit.CurrentBranch(t, records)); got != head {
				t.Errorf("origin's records tip of the prime = %s; want %s", got, head)
			}
			if got := recordsTip(t, h, f.branch); got != pairTip {
				t.Errorf("origin's records tip of alpha = %s; want %s unchanged", got, pairTip)
			}
		})

		t.Run("A_held_run_hands_the_pair_to_the_pusher_short_of_the_held_commit", func(t *testing.T) {
			f.started = nil
			below := gitkit.CommitFile(t, alphaRecords, "below.txt", "below\n", "records below the hold")
			held := gitkit.CommitFile(t, alphaRecords, "held.txt", "held\n", "held records")
			err := pushledger.Update(h.Location.HubPath, pushledger.LandingKey, func(pushledger.Entry, bool) (pushledger.Entry, bool, error) {
				landing := pushledger.Landing{Run: "alpha", Tip: held, RecordsCommit: held, ParentBranch: "main", At: time.Unix(1, 0)}
				return pushledger.Entry{Landings: []pushledger.Landing{landing}}, true, nil
			})
			if err != nil {
				t.Fatalf("pushledger.Update() = %v; want nil", err)
			}
			// The landing would hold the commits of the rows after this one.
			t.Cleanup(func() {
				clear := func(pushledger.Entry, bool) (pushledger.Entry, bool, error) { return pushledger.Entry{}, false, nil }
				if err := pushledger.Update(h.Location.HubPath, pushledger.LandingKey, clear); err != nil {
					t.Errorf("clear the landing entry = %v; want nil", err)
				}
			})

			if err := f.push("alpha"); err != nil {
				t.Fatalf("pushOwedForCatchUp() = %v; want nil", err)
			}
			if got := f.startedSlugs(); !slices.Equal(got, []string{"alpha"}) {
				t.Errorf("started = %q; want the pair", got)
			}
			if got := recordsTip(t, h, f.branch); got != below {
				t.Errorf("origin's records tip of alpha = %s; want it short of the held commit at %s", got, below)
			}
		})

		t.Run("An_unreachable_prime_origin_hands_the_prime_to_the_pusher_and_still_pushes_the_pair", func(t *testing.T) {
			f.started = nil
			records := h.PrimeRecords()
			gitkit.CommitFile(t, records, "prime-unreachable.txt", "prime\n", "prime transition")
			head := gitkit.CommitFile(t, alphaRecords, "alpha-unreachable-prime.txt", "alpha\n", "alpha transition")
			url := gitkit.Git(t, records, "remote", "get-url", "origin")
			gitkit.AllowHTTPTransport(t, records)
			gitkit.Git(t, records, "remote", "set-url", "origin", "http://127.0.0.1:1/x")
			// A push that fails before the prime is handed over must not leave origin broken for the later steps.
			t.Cleanup(func() { gitkit.Git(t, records, "remote", "set-url", "origin", url) })
			// The pair's records worktree shares the prime's remote config, so origin returns once the prime is handed over.
			f.onStart = func(target runpusher.Target) {
				if !target.Pair {
					gitkit.Git(t, records, "remote", "set-url", "origin", url)
				}
			}
			t.Cleanup(func() { f.onStart = nil })

			if err := f.push("alpha"); err != nil {
				t.Fatalf("pushOwedForCatchUp() = %v; want nil", err)
			}
			if got := f.startedSlugs(); !slices.Equal(got, []string{""}) {
				t.Errorf("started = %q; want the prime alone", got)
			}
			if got := recordsTip(t, h, f.branch); got != head {
				t.Errorf("origin's records tip of alpha = %s; want %s", got, head)
			}
		})

		t.Run("A_diverged_origin_is_a_refusal_and_starts_nothing", func(t *testing.T) {
			f.started = nil
			records := h.PrimeRecords()
			branch := gitkit.CurrentBranch(t, records)
			gitkit.Git(t, records, "push", "-u", "origin", branch)
			other := filepath.Join(t.TempDir(), "other")
			gitkit.Git(t, t.TempDir(), "clone", "--branch", branch, h.RecordsBare, other)
			gitkit.CommitFile(t, other, "clash.txt", "origin\n", "origin's side")
			gitkit.Git(t, other, "push")
			gitkit.CommitFile(t, records, "clash.txt", "local\n", "this side")

			if err := f.push("alpha"); err == nil {
				t.Error("pushOwedForCatchUp() = nil; want the refusal")
			}
			if got := f.startedSlugs(); len(got) != 0 {
				t.Errorf("started = %q; want none", got)
			}
		})
	})

	t.Run("A_wired_resume_starts_the_primes_pusher_and_the_pushers_of_standing_pairs", func(t *testing.T) {
		prime := h.Location
		tests := []struct {
			name string
			slug string
			want []string
		}{
			{"PairStandsStartsThePrimesAndThePairs", "alpha", []string{prime.WorktreeName + "/", "alpha/alpha"}},
			{"PairAbsentStartsThePrimesAlone", "ghost", []string{prime.WorktreeName + "/"}},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				var started []string
				c := &battenCLI{pusherStart: func(target runpusher.Target) (bool, error) {
					started = append(started, target.Location.WorktreeName+"/"+target.Slug)
					return false, nil
				}}
				if err := c.wire(prime, tt.slug); err != nil {
					t.Fatalf("wire() = %v; want nil", err)
				}

				c.startPusher()

				if !slices.Equal(started, tt.want) {
					t.Errorf("pushers asked for = %q; want %q", started, tt.want)
				}
			})
		}
	})
}

// TestHubCatchUpFlow_NamesTheBranchOrRefWhoseObjectIsEmpty asserts a local fetch failure is no unreachable origin.
// Each row corrupts one object of its own hub and the catch-up's error wraps ErrFetchFailedLocally naming the ref.
// An empty loose object poisons the store every worktree of the hub shares, so the rows cannot share a hub.
// It is serial: it sets the environment and registering writes the per-user machine file the whole process shares.
func TestHubCatchUpFlow_NamesTheBranchOrRefWhoseObjectIsEmpty(t *testing.T) {
	tiergate.Require(t, 1)

	tests := []struct {
		name string
		// skipGit holds the Bolt checkout's pull off, which would meet a corrupt records object before the run fetch.
		skipGit bool
		// corrupt breaks the pair's repository and returns what the catch-up's error must hold.
		corrupt func(t *testing.T, h *hubforge.Hub, branch string) (wantErrorHas string)
	}{
		{"A_task_branch_tip_whose_object_is_empty_names_the_branch", false,
			func(t *testing.T, h *hubforge.Hub, branch string) string {
				code := h.PairCodeWorktree("alpha")
				emptyLooseObject(t, code, gitkit.CommitFile(t, code, "alpha.txt", "alpha\n", "alpha code"))
				return "refs/heads/" + branch
			}},
		{"A_records_branch_tip_whose_object_is_empty_names_the_branch", true,
			func(t *testing.T, h *hubforge.Hub, branch string) string {
				records := h.PairRecordsSibling("alpha")
				emptyLooseObject(t, records, gitkit.CommitFile(t, records, "alpha.txt", "alpha\n", "alpha transition"))
				return "refs/heads/" + fabriclayout.RecordsBranchName(branch)
			}},
		{"A_tracking_ref_whose_object_is_empty_names_the_ref", true,
			func(t *testing.T, h *hubforge.Hub, _ string) string {
				records := h.PairRecordsSibling("alpha")
				tip := gitkit.CommitFile(t, records, "alpha.txt", "alpha\n", "alpha transition")
				gitkit.Git(t, records, "push", "origin", "HEAD")
				gitkit.Git(t, records, "reset", "--hard", "HEAD~1")
				ref := gitkit.Git(t, records, "for-each-ref", "--points-at", tip, "--format=%(refname)", "refs/remotes")
				emptyLooseObject(t, records, tip)
				return "the tip of " + ref
			}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.skipGit {
				t.Setenv("BOARD_SKIP_GIT", "1")
			}
			h := copyRegistered(t, &threePairHub)
			wantErrorHas := tt.corrupt(t, h, pairBranch(t, h, "alpha"))

			_, err := catchUpOver(h, "alpha")

			if errors.Is(err, dobbyengine.ErrOriginUnreachable) {
				t.Errorf("CatchUp() error = %v; want no ErrOriginUnreachable, since origin answers", err)
			}
			if !errors.Is(err, fabricengine.ErrFetchFailedLocally) {
				t.Fatalf("CatchUp() error = %v; want it to wrap ErrFetchFailedLocally", err)
			}
			if !strings.Contains(err.Error(), wantErrorHas) {
				t.Errorf("CatchUp() error = %v; want one holding %q", err, wantErrorHas)
			}
		})
	}
}

// TestHubCatchUpFlow_ReturnsTheLayoutErrorOfAStoreThatLostItsFetchRefspecs walks one one-repository hub.
// A pair's records store that lost its fetch refspecs returns the layout error and not ErrOriginUnreachable.
// A run with no pair here over a prime's records store that lost them wraps ErrRecordsLayout.
// It is serial: it sets the environment and registering writes the per-user machine file the whole process shares.
func TestHubCatchUpFlow_ReturnsTheLayoutErrorOfAStoreThatLostItsFetchRefspecs(t *testing.T) {
	tiergate.Require(t, 1)

	h := copyRegistered(t, &oneRepositoryHub)

	t.Run("A_records_store_that_lost_its_fetch_refspecs_returns_its_layout_error_not_ErrOriginUnreachable", func(t *testing.T) {
		// The records store's config is shared by the Bolt checkout, whose pull would fail first on the lost refspecs.
		t.Setenv("BOARD_SKIP_GIT", "1")
		// With no push the pair's records worktree is never read for its layout, so the answer is read after the refspecs went.
		hubforge.AddPairWith(t, h, "alpha", fabricengine.AddOptions{SkipPush: true})
		gitkit.Git(t, h.PairRecordsSibling("alpha"), "config", "--unset-all", "remote.origin.fetch")

		_, err := catchUpOver(h, "alpha")

		const wantErrorHas = "config --replace-all remote.origin.fetch"
		if err == nil || !strings.Contains(err.Error(), wantErrorHas) {
			t.Fatalf("CatchUp() error = %v; want one naming %q", err, wantErrorHas)
		}
		if errors.Is(err, dobbyengine.ErrOriginUnreachable) {
			t.Errorf("CatchUp() error = %v; want no ErrOriginUnreachable for a layout the fetch cannot read", err)
		}
	})

	t.Run("A_run_with_no_pair_here_over_a_records_store_that_lost_its_fetch_refspecs_returns_its_layout_error", func(t *testing.T) {
		// The stores of a one-repository hub share one config, so the refspecs may already be gone.
		_, _ = gitexec.Run([]string{"config", "--unset-all", "remote.origin.fetch"}, h.PrimeRecords())
		// Building the hub read the prime's layout, which the process caches by path,
		// so the hub is read from a path the process has not read.
		moved := h.Path + "-unread"
		if err := os.Rename(h.Path, moved); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Rename(moved, h.Path) })
		prime, err := lymcwd.ResolveWorktree(filepath.Join(moved, filepath.Base(h.PrimeWorktree())))
		if err != nil {
			t.Fatalf("ResolveWorktree() = %v; want nil", err)
		}

		err = fetchRunForCatchUp(context.Background(), prime, "ghost")

		if !errors.Is(err, fabricengine.ErrRecordsLayout) {
			t.Errorf("fetchRunForCatchUp() error = %v; want it to wrap ErrRecordsLayout", err)
		}
	})
}
