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
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// historyPawlRegistration is the template of a hub holding the beam pair dr-beam.
// No board entry beyond the hub's own exists.
var historyPawlRegistration = &hubforge.Registration{
	Key:  "loomcli-history-pawl-hub",
	Base: hubforge.Shape{Anchor: "."},
	Build: func(tb testing.TB, h *hubforge.Hub) {
		hubforge.AddPairWith(tb, h, "dr-beam", fabricengine.AddOptions{Beam: true})
	},
}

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

// TestHistoryFamily_RecordHistoryOverRealCommits drives the decision record's replace seam and history read.
// Both run over one chain of commits.
// The record's versions are committed in order, some with a replace trailer naming the record.
// A replace that names another path is no base however new it is.
// A replace at or before the snapshot head is none either.
// The history read then stops at the newest replace commit's bytes.
// An entry the replace dropped is no finding, while an entry added after it and then dropped by a sweep still is.
// The steps share the one chain in order, so they are not parallel.
func TestHistoryFamily_RecordHistoryOverRealCommits(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	_, location := beamHub(t)
	beam := location(testBeam)
	record := runRecordOf(beam, "")
	replace := func(rel, data string) fabriclayout.Trailer {
		return fabriclayout.Trailer{Key: recordReplacedTrailerKey, Value: recordReplacedValue(decisionByParent, rel, []byte(data))}
	}

	plain := commitRecordVersion(t, beam, record, historyWithE)
	older := commitRecordVersion(t, beam, record, historyX, replace(record.rel, historyX))
	newest := commitRecordVersion(t, beam, record, historyY, replace(record.rel, historyY))
	commitRecordVersion(t, beam, record, historyWithE, replace("other/record.md", historyWithE))
	tip := commitRecordVersion(t, beam, record, historyX)

	for _, tt := range []struct {
		name string
		// since is the snapshot's records head.
		since string
		// want is the record the seam reads, and empty means found false.
		want string
	}{
		{"TheNewestReplaceOfTheRecordWinsOverANewerReplaceOfAnotherPath", plain, historyY},
		{"AReplaceAfterAnEarlierReplaceIsRead", older, historyY},
		{"AnEmptySinceHeadAdmitsAnyReplace", "", historyY},
		{"AReplaceAtTheSinceHeadIsNotAfterIt", newest, ""},
		{"NoReplaceIsAfterTheTip", tip, ""},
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
		history := recordHistory(beam, record)

		// The replace's bytes differ from the chain's earlier replace of X, so its trailer names this commit alone.
		replaced := historyX + "\n"
		commitRecordVersion(t, beam, record, replaced, replace(record.rel, replaced))
		versions, err := history()
		if err != nil {
			t.Fatalf("history() error = %v; want nil", err)
		}
		if findings := discussionparser.CheckAddedDecisionsKept([]byte(historyX), versions); len(findings) != 0 {
			t.Errorf("findings after the replace = %v; want none for the entry it dropped", findings)
		}

		commitRecordVersion(t, beam, record, historyY)
		commitRecordVersion(t, beam, record, historyX)
		versions, err = history()
		if err != nil {
			t.Fatalf("history() error = %v; want nil", err)
		}
		findings := discussionparser.CheckAddedDecisionsKept([]byte(historyX), versions)
		if len(findings) != 1 || !strings.Contains(findings[0].Detail, "): Y`") {
			t.Errorf("findings after a sweep dropped Y = %v; want one naming Y", findings)
		}
	})
}

// TestHistoryFamily_PawlDrainOverABeam pins what the Beam-Await drain reads over one copy of the dr-beam hub.
// HoldsCommits reads whether the beam holds a commit its parent branch lacks.
// WorkRemains reads true while an open member entry or a pair forked from the beam stands.
// The checks change the one hub's board, pairs and beam branch in turn.
// The child pair is added in its step, since its standing is the effect that step reads.
// The steps share the hub in order, so they are not parallel.
func TestHistoryFamily_PawlDrainOverABeam(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := hubforge.CopyRegistered(t, historyPawlRegistration)
	beam, err := lymcwd.ResolveWorktree(h.PairCodeWorktree("dr-beam"))
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree(dr-beam) error = %v; want nil", err)
	}
	deps, err := pawlDeps(beam, "dr-beam")
	if err != nil {
		t.Fatalf("pawlDeps() error = %v; want nil", err)
	}
	boardPath := filepath.Join(h.BoardDir(), "board.json")
	beamEntry := `{"id":0,"slug":"dr-beam","title":"Beam","kind":"project","labels":["bug"],"beam":true}`
	memberEntry := `{"id":1,"slug":"dr-member","title":"Member","kind":"task","labels":["bug"],"project":"dr-beam","status":"draft"}`

	t.Run("HoldsCommitsReadsTheBeamAgainstItsParent", func(t *testing.T) {
		if held, err := deps.HoldsCommits(); err != nil || held {
			t.Errorf("HoldsCommits() before a commit = %v, %v; want false, nil", held, err)
		}
		gitkit.CommitFile(t, h.PairCodeWorktree("dr-beam"), "drain.txt", "work\n", "work on the beam")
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

		writeConfigFile(t, boardPath, `{"version":1,"entries":[`+beamEntry+`]}`)
		hubforge.AddPairWith(t, h, "dr-child", fabricengine.AddOptions{SkipPush: true, Parent: "dr-beam"})
		if remains, err := deps.WorkRemains(); err != nil || !remains {
			t.Errorf("WorkRemains() with a child pair = %v, %v; want true, nil", remains, err)
		}
	})
}
