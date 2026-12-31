// landpull_integration_test.go drives the Land row's prime pull over a real hub whose prime branch holds a landing.

package battencli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/battenshed"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestLandDeps_PullOfAPrimeHoldingALanding(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	tests := []struct {
		name string
		// landed pushes the tip.
		landed bool
		// originMoved puts a second clone's commit on origin, so the prime is diverged.
		originMoved bool
		unreachable bool
		// merging leaves a merge record standing in the prime, as another run's landing does during its merge.
		merging bool
		// wantRefusal holds parts of the refusal the pull answers with; empty with no wantClass means it passes.
		wantRefusal []string
		// wantAtPrime holds parts of the refusal that the prime's path ends.
		wantAtPrime []string
		wantClass   shedengine.TransientClass
	}{
		{name: "UnpushedTipReadsLevel"},
		{name: "LandedTipPulls", landed: true},
		{
			name: "OriginMovedPastAnUnpushedTipIsDiverged", originMoved: true,
			wantRefusal: []string{"remote diverged and local", "way forward: "},
			wantAtPrime: []string{"run `git merge origin/main` in ", "then run `lym fabric git-push --dir "},
		},
		{name: "UnreachableWithTheTipUnpushed", unreachable: true, wantClass: shedengine.TransientGitTransport},
		{name: "UnreachableAfterItLanded", landed: true, unreachable: true, wantClass: shedengine.TransientGitTransport},
		{name: "MergeStandingInThePrime", merging: true, wantRefusal: []string{"a merge is in progress"}},
	}
	h := copyRegistered(t, &bareHub)
	prime := h.PrimeWorktree()
	branch := gitkit.CurrentBranch(t, prime)
	base := gitkit.RevParse(t, prime, "HEAD")
	originURL := gitkit.Git(t, prime, "remote", "get-url", "origin")
	resolvedPrime, err := filepath.EvalSymlinks(prime)
	if err != nil {
		t.Fatalf("EvalSymlinks(%s): %v", prime, err)
	}
	// The rows run in order over one hub, and each puts back what it changed.
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Cleanup(func() {
				gitkit.Git(t, prime, "remote", "set-url", "origin", originURL)
				gitkit.Git(t, h.CodeBare, "update-ref", "refs/heads/"+branch, base)
				gitkit.Git(t, prime, "update-ref", "refs/remotes/origin/"+branch, base)
				gitkit.Git(t, prime, "reset", "-q", "--hard", base)
			})
			// Each row's tip is its own commit.
			// The pull's rebase would drop a tip an earlier row had pushed, since the tracking ref's reflog still holds it.
			tip := gitkit.CommitFile(t, prime, "landed.txt", tt.name+"\n", "landing")
			if tt.landed {
				gitkit.Git(t, prime, "push")
			}
			if tt.originMoved {
				clone := filepath.Join(t.TempDir(), "clone")
				gitkit.MustRun(t, filepath.Dir(clone), "git", "clone", "-q", "-b", branch, h.CodeBare, clone)
				gitkit.Git(t, clone, "config", "user.email", "test@test.com")
				gitkit.Git(t, clone, "config", "user.name", "Test")
				gitkit.CommitFile(t, clone, "origin.txt", "origin\n", "another clone's commit")
				gitkit.Git(t, clone, "push", "-q")
			}
			if tt.unreachable {
				gitkit.AllowHTTPTransport(t, prime)
				gitkit.Git(t, prime, "remote", "set-url", "origin", "http://127.0.0.1:1/x")
			}

			if tt.merging {
				record := gitkit.Git(t, h.PrimeRecords(), "rev-parse", "--path-format=absolute", "--git-path", "fabric-merge.json")
				if err := os.WriteFile(record, []byte(`{"verb":"merge-in","source":"other"}`), 0o644); err != nil {
					t.Fatalf("write the merge record: %v", err)
				}
				t.Cleanup(func() {
					if err := os.Remove(record); err != nil {
						t.Errorf("remove the merge record: %v", err)
					}
				})
			}

			_, err := landDeps(h.Location, "a-run", nil, context.Background).Pull(context.Background())

			if got := errors.Is(err, battenshed.ErrPrimeMerging); got != tt.merging {
				t.Errorf("errors.Is(Pull() error %v, ErrPrimeMerging) = %v; want %v", err, got, tt.merging)
			}

			wantRefusal := slices.Clone(tt.wantRefusal)
			for _, part := range tt.wantAtPrime {
				wantRefusal = append(wantRefusal, part+resolvedPrime)
			}
			for _, want := range wantRefusal {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("Pull() error = %v; want one containing %q", err, want)
				}
			}
			if len(tt.wantRefusal) == 0 && tt.wantClass == "" && err != nil {
				t.Errorf("Pull() error = %v; want nil", err)
			}
			if got := shedengine.TransientOf(err); got != tt.wantClass {
				t.Errorf("TransientOf(Pull() error %v) = %q; want %q", err, got, tt.wantClass)
			}
			if got := gitkit.RevParse(t, prime, "HEAD"); got != tip {
				t.Errorf("prime HEAD = %s; want the landing tip %s", got, tip)
			}
		})
	}
}
