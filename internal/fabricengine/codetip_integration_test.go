// codetip_integration_test.go covers OriginCodeTip over pair fixtures whose records origin holds planted transitions.
// It also covers the answers OriginCodeTip and HeadContains keep while their refs do not move, and replace once one does.
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestOriginCodeTip reads the code tip the last transition on origin names, from the refs a fetch left.
func TestOriginCodeTip(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "tipread"
	tests := []struct {
		name string
		// plant makes origin's records branch hold transitions and returns the reading wanted, its time aside.
		plant func(t *testing.T, p *pairFixture) fabriclayout.CodeTipReading
		slug  string
	}{
		{
			"ATipOriginsCodeBranchHoldsIsNotMissing",
			func(t *testing.T, p *pairFixture) fabriclayout.CodeTipReading {
				held := bareBranchTip(t, p.hub.CodeBare, p.warpBranch)
				plantRunTransition(t, p, slug, held, "oslo")
				return fabriclayout.CodeTipReading{Tip: held}
			},
			slug,
		},
		{
			"ATipOriginsCodeBranchLacksIsMissing",
			func(t *testing.T, p *pairFixture) fabriclayout.CodeTipReading {
				lacked := gitkit.CommitFile(t, p.warpPath, "warp-file.txt", "warp\n", "unpushed code")
				plantRunTransition(t, p, slug, lacked, "oslo")
				return fabriclayout.CodeTipReading{Tip: lacked, Missing: true}
			},
			slug,
		},
		{
			"ALaterFabricCommitWithoutTheTransitionTrailerDoesNotMoveTheTip",
			func(t *testing.T, p *pairFixture) fabriclayout.CodeTipReading {
				lacked := gitkit.CommitFile(t, p.warpPath, "warp-file.txt", "warp\n", "unpushed code")
				plantRunTransition(t, p, slug, lacked, "oslo")
				held := bareBranchTip(t, p.hub.CodeBare, p.warpBranch)
				p.originCommit(p.weftBranch, "fabric-note.txt", "note\n", "fabric commit\n\n"+fabriclayout.WarpSHATrailerKey+": "+held)
				return fabriclayout.CodeTipReading{Tip: lacked, Missing: true}
			},
			slug,
		},
		{
			"ATipWithNoCodeBranchRefFromOriginIsMissing",
			func(t *testing.T, p *pairFixture) fabriclayout.CodeTipReading {
				held := bareBranchTip(t, p.hub.CodeBare, p.warpBranch)
				plantRunTransition(t, p, slug, held, "oslo")
				gitkit.Git(t, p.warpPath, "update-ref", "-d", "refs/remotes/origin/"+p.warpBranch)
				return fabriclayout.CodeTipReading{Tip: held, Missing: true}
			},
			slug,
		},
		{
			"ASlugWithNoRecordsBranchOnOriginReadsNotMissing",
			func(t *testing.T, p *pairFixture) fabriclayout.CodeTipReading {
				return fabriclayout.CodeTipReading{}
			},
			"ghost",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := newPairFixture(t, slug)
			want := tt.plant(t, p)
			gitkit.Git(t, p.weftPath, "fetch")

			got, err := fabricengine.OriginCodeTip(p.hub.Location, tt.slug)

			if err != nil {
				t.Fatalf("OriginCodeTip(%q) error = %v; want none", tt.slug, err)
			}
			wantAt := want.Tip != ""
			if got.At.IsZero() == wantAt {
				t.Errorf("OriginCodeTip(%q) time = %v; want a commit time exactly when a tip is named", tt.slug, got.At)
			}
			got.At = time.Time{}
			// The machine is the status codec's verdict, which this test takes as given.
			got.Machine = ""
			if got != want {
				t.Errorf("OriginCodeTip(%q) = %+v; want %+v", tt.slug, got, want)
			}
		})
	}
}

// TestOriginCodeTipAnswersUnmovedRefsWithoutReadingHistory reads one code tip twice.
// The commit object at the records branch's tip is deleted between the two reads.
// Only the reading kept from the first read can answer the second.
func TestOriginCodeTipAnswersUnmovedRefsWithoutReadingHistory(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "tipkept"
	p := newPairFixture(t, slug)
	held := bareBranchTip(t, p.hub.CodeBare, p.warpBranch)
	plantRunTransition(t, p, slug, held, "oslo")
	first, err := fabricengine.OriginCodeTip(p.hub.Location, slug)
	if err != nil || first.Tip != held || first.Missing {
		t.Fatalf("OriginCodeTip(%q) = (%+v, %v); want tip %s held by origin", slug, first, err, held)
	}

	gitkit.RemoveLooseObject(t, p.weftPath, gitkit.RevParse(t, p.weftPath, "refs/remotes/origin/"+p.weftBranch))

	second, err := fabricengine.OriginCodeTip(p.hub.Location, slug)
	if err != nil || second != first {
		t.Errorf("OriginCodeTip(%q) with the records tip's object gone = (%+v, %v); want (%+v, nil)", slug, second, err, first)
	}
}

// TestOriginCodeTipReadsAgainOnceARefMoves reads a code tip, moves one of the two refs it was read at and reads again.
func TestOriginCodeTipReadsAgainOnceARefMoves(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = "tipmoved"
	tests := []struct {
		name string
		// plant commits a transition on origin and returns the reading wanted.
		plant func(t *testing.T, p *pairFixture) fabriclayout.CodeTipReading
		// move moves one ref and returns the reading wanted after it.
		move func(t *testing.T, p *pairFixture, first fabriclayout.CodeTipReading) fabriclayout.CodeTipReading
	}{
		{
			"MovedRecordsTip",
			func(t *testing.T, p *pairFixture) fabriclayout.CodeTipReading {
				held := bareBranchTip(t, p.hub.CodeBare, p.warpBranch)
				plantRunTransition(t, p, slug, held, "oslo")
				return fabriclayout.CodeTipReading{Tip: held}
			},
			func(t *testing.T, p *pairFixture, _ fabriclayout.CodeTipReading) fabriclayout.CodeTipReading {
				next := gitkit.CommitFile(t, p.warpPath, "warp-file.txt", "warp\n", "unpushed code")
				plantRunTransition(t, p, slug, next, "bergen")
				return fabriclayout.CodeTipReading{Tip: next, Missing: true}
			},
		},
		{
			"MovedOriginCodeTip",
			func(t *testing.T, p *pairFixture) fabriclayout.CodeTipReading {
				lacked := gitkit.CommitFile(t, p.warpPath, "warp-file.txt", "warp\n", "unpushed code")
				plantRunTransition(t, p, slug, lacked, "oslo")
				return fabriclayout.CodeTipReading{Tip: lacked, Missing: true}
			},
			func(t *testing.T, p *pairFixture, first fabriclayout.CodeTipReading) fabriclayout.CodeTipReading {
				gitkit.Git(t, p.warpPath, "push", "origin", "HEAD:"+p.warpBranch)
				gitkit.Git(t, p.warpPath, "fetch")
				return fabriclayout.CodeTipReading{Tip: first.Tip}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			p := newPairFixture(t, slug)
			want := tt.plant(t, p)
			first, err := fabricengine.OriginCodeTip(p.hub.Location, slug)
			if err != nil || first.Tip != want.Tip || first.Missing != want.Missing {
				t.Fatalf("OriginCodeTip(%q) = (%+v, %v); want tip %s, missing %v", slug, first, err, want.Tip, want.Missing)
			}

			want = tt.move(t, p, want)

			second, err := fabricengine.OriginCodeTip(p.hub.Location, slug)
			if err != nil || second.Tip != want.Tip || second.Missing != want.Missing {
				t.Errorf("OriginCodeTip(%q) after the move = (%+v, %v); want tip %s, missing %v", slug, second, err, want.Tip, want.Missing)
			}
		})
	}
}

// TestHeadContainsWalksAgainForAnotherShaOrAMovedHead asks about HEAD's commit and a side branch's commit in turn.
// It then moves HEAD onto the side commit and asks about that commit again.
func TestHeadContainsWalksAgainForAnotherShaOrAMovedHead(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	p := newPairFixture(t, "headmoved")
	head := gitkit.RevParse(t, p.warpPath, "HEAD")
	gitkit.Git(t, p.warpPath, "checkout", "-b", "side")
	side := gitkit.CommitFile(t, p.warpPath, "warp-file.txt", "warp\n", "side code")
	gitkit.Git(t, p.warpPath, "checkout", p.warpBranch)
	ask := func(step, sha string, want bool) {
		t.Helper()
		if held, err := fabricengine.HeadContains(p.warpPath, sha); err != nil || held != want {
			t.Errorf("HeadContains(%s) %s = (%v, %v); want (%v, nil)", sha, step, held, err, want)
		}
	}

	ask("for HEAD's commit", head, true)
	ask("for another sha at the same HEAD", side, false)
	gitkit.Git(t, p.warpPath, "merge", "--ff-only", "side")
	ask("for the same sha after HEAD moved", side, true)
}

// TestHeadContainsAnswersAnUnmovedHeadWithoutWalkingHistory asks twice whether HEAD holds its own commit.
// That commit's object is deleted between the two asks.
// Only the answer kept from the first ask can say yes.
func TestHeadContainsAnswersAnUnmovedHeadWithoutWalkingHistory(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	p := newPairFixture(t, "headkept")
	head := gitkit.CommitFile(t, p.warpPath, "warp-file.txt", "warp\n", "unpushed code")
	if held, err := fabricengine.HeadContains(p.warpPath, head); err != nil || !held {
		t.Fatalf("HeadContains(%s) = (%v, %v); want (true, nil)", head, held, err)
	}

	gitkit.RemoveLooseObject(t, p.warpPath, head)

	if held, err := fabricengine.HeadContains(p.warpPath, head); err != nil || !held {
		t.Errorf("HeadContains(%s) with HEAD's object gone = (%v, %v); want (true, nil)", head, held, err)
	}
}
