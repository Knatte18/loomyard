// historyfamily_beamhub_test.go holds the git history reads family's tests over beam hubs.
// One reads the decision record's history over real fabric commits;
// the other reads the Beam-Await drain's commits and work.

package loomcli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	// historyWithE holds the added entry E, and historyX is the replaced record without it.
	// historyY is historyX with a later entry Y.
	historyWithE = "## Decisions\n\n### D1 — One\n\nOne.\n\n### Added after Discussion (parent, 2026-03-01): E\n\nDecision: e.\n"
	historyX     = "## Decisions\n\n### D1 — One\n\nOne, folding E.\n"
	historyY     = historyX + "\n### Added after Discussion (parent, 2026-03-05): Y\n\nDecision: y.\n"
)

// commitRecordVersion writes data as the discussion record of location and commits it with trailers.
// It returns the commit's SHA.
func commitRecordVersion(t *testing.T, location *lymcwd.Location, record runRecord, data string, trailers ...fabriclayout.Trailer) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(record.path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(record.path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
	sha, _, err := fabricengine.CommitAnchoredPathsWithTrailers(fabricengine.NewMutations(""), location, []string{record.rel}, "record version", trailers, fabricengine.EnvSyncOptions())
	if err != nil {
		t.Fatalf("commit the record: %v", err)
	}
	return sha
}

func TestHistoryFamily_RecordHistoryOverRealCommits(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	_, location := beamHub(t)
	beam := location(testBeam)
	record := runRecordOf(beam, "")
	replace := func(rel, data string) fabriclayout.Trailer {
		return fabriclayout.Trailer{Key: recordReplacedTrailerKey, Value: loomcore.RecordReplacedValue(decisionByParent, rel, []byte(data))}
	}

	plain := commitRecordVersion(t, beam, record, historyWithE)
	newest := commitRecordVersion(t, beam, record, historyY, replace(record.rel, historyY))
	commitRecordVersion(t, beam, record, historyWithE, replace("other/record.md", historyWithE))

	// The subtests share the one chain of commits in order, so they are not parallel.
	for _, tt := range []struct {
		name string
		// since is the snapshot's records head.
		since string
		// want is the record the seam reads, and empty means found false.
		want string
	}{
		{"TheNewestReplaceOfTheRecordWinsOverANewerReplaceOfAnotherPath", plain, historyY},
		{"AReplaceAtTheSinceHeadIsNotAfterIt", newest, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, found, err := replacedDecisionRecord(beam, record.path)(tt.since)

			if err != nil {
				t.Fatalf("replacedDecisionRecord() error = %v; want nil", err)
			}
			if found != (tt.want != "") || string(got) != tt.want {
				t.Errorf("replacedDecisionRecord() = %q, %v; want %q, found %v", got, found, tt.want, tt.want != "")
			}
		})
	}

	t.Run("TheHistoryReadCutsAtTheNewestReplace", func(t *testing.T) {
		deps, err := newDecisionDeps(beam, "", "")
		if err != nil {
			t.Fatalf("newDecisionDeps() error = %v; want nil", err)
		}

		// The replace's bytes differ from the chain's earlier replace of Y, so its trailer names this commit alone.
		replaced := historyX + "\n"
		commitRecordVersion(t, beam, record, replaced, replace(record.rel, replaced))
		versions, err := deps.history()
		if err != nil {
			t.Fatalf("history() error = %v; want nil", err)
		}
		if findings := discussionparser.CheckAddedDecisionsKept([]byte(historyX), versions); len(findings) != 0 {
			t.Errorf("findings after the replace = %v; want none for the entry it dropped", findings)
		}
	})
}

func TestHistoryFamily_PawlDrainOverABeam(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := copyHubTemplate(t, beamHubRegistration)
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree(testBeam))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(%s) error = %v; want nil", testBeam, err)
	}
	deps, err := pawlDeps(beam, testBeam)
	if err != nil {
		t.Fatalf("pawlDeps() error = %v; want nil", err)
	}
	boardPath := filepath.Join(h.BoardDir(), "board.json")
	beamEntry := `{"id":0,"slug":"` + testBeam + `","title":"Beam","kind":"project","labels":["bug"],"beam":true}`
	memberEntry := `{"id":1,"slug":"dr-member","title":"Member","kind":"task","labels":["bug"],"project":"` + testBeam + `","status":"draft"}`

	// The subtests change the one hub's board, pairs and beam branch in turn, so they are not parallel.
	t.Run("HoldsCommitsReadsTheBeamAgainstItsParent", func(t *testing.T) {
		if held, err := deps.HoldsCommits(); err != nil || held {
			t.Errorf("HoldsCommits() before a commit = %v, %v; want false, nil", held, err)
		}
		gitkit.CommitFile(t, h.PairCodeWorktree(testBeam), "drain.txt", "work\n", "work on the beam")
		if held, err := deps.HoldsCommits(); err != nil || !held {
			t.Errorf("HoldsCommits() after a commit = %v, %v; want true, nil", held, err)
		}
	})

	t.Run("WorkRemainsReadsTheBoardsMembersAndTheForkedPairs", func(t *testing.T) {
		writeConfigFile(t, boardPath, `{"version":1,"entries":[`+beamEntry+`]}`)
		if remains, err := deps.WorkRemains(); err != nil || remains {
			t.Errorf("WorkRemains() with no member and no child pair = %v, %v; want false, nil", remains, err)
		}

		writeConfigFile(t, boardPath, `{"version":1,"entries":[`+beamEntry+`,`+memberEntry+`]}`)
		if remains, err := deps.WorkRemains(); err != nil || !remains {
			t.Errorf("WorkRemains() with an open draft member = %v, %v; want true, nil", remains, err)
		}

		goalEntry := strings.TrimSuffix(beamEntry, "}") + `,"body":"## Goal\n\nWin.\n\n## Checks\n\n- M1 must\n  - run: make\n  - expect: exit code 0\n",` +
			`"budget":{"hours":1000000,"runs":9,"evaluations":9},"goal_approved":"2026-10-01T08:00:00Z"}`
		writeConfigFile(t, boardPath, `{"version":1,"entries":[`+goalEntry+`]}`)
		if remains, err := deps.WorkRemains(); err != nil || !remains {
			t.Errorf("WorkRemains() with an approved goal not reached = %v, %v; want true, nil", remains, err)
		}

		writeConfigFile(t, boardPath, `{"version":1,"entries":[`+beamEntry+`]}`)
		// The subtest adds the child pair itself, since the pair's standing is the effect it reads.
		hubforge.AddPairWith(t, h, "dr-child", fabricengine.AddOptions{SkipPush: true, Parent: testBeam})
		if remains, err := deps.WorkRemains(); err != nil || !remains {
			t.Errorf("WorkRemains() with a child pair = %v, %v; want true, nil", remains, err)
		}
	})
}
