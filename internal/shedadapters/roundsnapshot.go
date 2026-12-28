// roundsnapshot.go implements the per-round snapshot record, round-<n>-snapshot.json in the run directory.
// It holds the round's start, whether decisions were routed and why its fixer ran again.
// It also holds whether its fix finished and whether a failed gate retired it.
// The record is tracked with the run, and unknown keys survive every write.

package shedadapters

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/state"
)

// roundSnapshotLockSuffix is appended to the record's name to form its tracked-file lock.
const roundSnapshotLockSuffix = ".lock"

// roundSnapshot is the record of one round's start.
// TargetID is empty when the round had no target snapshot or its id could not be read.
// DecisionsRouted is a pointer so an absent flag is told apart from false.
// FixerRerun is nil until a fix exit records why its fixer ran again, and is cleared when its round is retired.
// RulingDigests holds one digest per ruling block the decision record held at the round's start.
// GateRetired is set when a finished fix whose gate failed retired the round.
// FixFinished is set when the round's fix ended, gate included, and left a round that may be judged.
// The next fix over the round clears both when it starts.
// PostFixTargetID is the target's id as the round's fix left it.
// It is cleared when a fix that never finished is taken up again.
type roundSnapshot struct {
	FixScope        string                `json:"fix_scope"`
	TargetPaths     []string              `json:"target_paths"`
	TargetID        string                `json:"target_id,omitempty"`
	PostFixTargetID string                `json:"post_fix_target_id,omitempty"`
	AddedDecisions  []addedDecisionDigest `json:"added_decisions,omitempty"`
	RulingDigests   []string              `json:"ruling_digests,omitempty"`
	DecisionsRouted *bool                 `json:"decisions_routed,omitempty"`
	FixerRerun      *fixerRerunRecord     `json:"fixer_rerun,omitempty"`
	GateRetired     bool                  `json:"gate_retired,omitempty"`
	FixFinished     bool                  `json:"fix_finished,omitempty"`
}

// fixerRerunRecord keeps the latest reason a round's fixer ran again, for the next fixer over the same accepted review.
// Report is the fixer report set aside, "" when no session left one.
// ReviewDigest is the digest of the accepted review the reason answered;
// a record under any other digest belongs to an earlier review and is never told.
type fixerRerunRecord struct {
	ReviewDigest string `json:"review_digest"`
	Reason       string `json:"reason"`
	Report       string `json:"report"`
}

// addedDecisionDigest names one `Added after Discussion` entry of the decision record by title and content hash.
type addedDecisionDigest struct {
	Title  string `json:"title"`
	Digest string `json:"digest"`
}

// readRoundSnapshot reads round n's record under runDir.
// It reports false for an absent record.
func readRoundSnapshot(runDir string, n int) (roundSnapshot, bool, error) {
	path := roundSnapshotPath(runDir, n)
	return state.ReadJSON[roundSnapshot](path, lock.TrackedFileLockPath(path, roundSnapshotLockSuffix))
}

// updateRoundSnapshot changes round n's record under runDir through mutate and writes it, locked.
// mutate receives the record as it stands and whether it existed; an absent record starts as the zero value.
// The write keeps every key of the file the record's type does not know.
func updateRoundSnapshot(runDir string, n int, mutate func(rec *roundSnapshot, found bool)) error {
	path := roundSnapshotPath(runDir, n)
	return state.UpdateJSON(path, lock.TrackedFileLockPath(path, roundSnapshotLockSuffix), func(cur roundSnapshot, found bool) (roundSnapshot, error) {
		mutate(&cur, found)
		return cur, nil
	})
}

// clearFixerRerun drops round n's rerun record under runDir, when its snapshot holds one.
// An absent snapshot stays absent, so the round's start is still recorded afresh.
func clearFixerRerun(runDir string, n int) error {
	rec, found, err := readRoundSnapshot(runDir, n)
	if err != nil || !found || rec.FixerRerun == nil {
		return err
	}
	return updateRoundSnapshot(runDir, n, func(rec *roundSnapshot, _ bool) { rec.FixerRerun = nil })
}

// addedDecisionDigests returns one digest per `Added after Discussion` entry of the decision record at recordPath.
// The digests come in record order.
// The digest is the hex SHA-256 of the entry's text, heading and body.
// An empty or absent record path gives an empty list.
func addedDecisionDigests(recordPath string) ([]addedDecisionDigest, error) {
	texts, err := discussionparser.AddedDecisionTexts(recordPath)
	if err != nil || len(texts) == 0 {
		return nil, err
	}
	record, err := os.ReadFile(recordPath)
	if err != nil {
		return nil, fmt.Errorf("shedadapters: read decision record %q: %w", recordPath, err)
	}
	decisions, err := discussionparser.ParseAddedDecisions(record)
	if err != nil {
		return nil, fmt.Errorf("shedadapters: parse the added decisions of %q: %w", recordPath, err)
	}
	if len(decisions) != len(texts) {
		return nil, fmt.Errorf("shedadapters: decision record %q holds %d added entries but %d headings", recordPath, len(texts), len(decisions))
	}
	digests := make([]addedDecisionDigest, len(texts))
	for i, text := range texts {
		sum := sha256.Sum256([]byte(text))
		digests[i] = addedDecisionDigest{Title: decisions[i].Title, Digest: hex.EncodeToString(sum[:])}
	}
	return digests, nil
}

// rulingDigest returns the hex SHA-256 of a ruling block's text, so a ruling rewritten with a new call gets a new digest.
func rulingDigest(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// rulingDigests returns one digest per ruling block of the decision record at recordPath, in record order.
// An empty or absent record path gives an empty list.
func rulingDigests(recordPath string) ([]string, error) {
	rulings, err := discussionparser.RecordedRulings(recordPath)
	if err != nil {
		return nil, fmt.Errorf("shedadapters: read the rulings of the decision record: %w", err)
	}
	digests := make([]string, len(rulings))
	for i, ruling := range rulings {
		digests[i] = rulingDigest(ruling)
	}
	return digests, nil
}
