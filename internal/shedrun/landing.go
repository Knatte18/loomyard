// landing.go declares the landing record and the index row a run keeps in its kept directory.
// It holds each record's writer, the landing record's reader and the index row's sole parser.

package shedrun

import (
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/state"
)

// Names of the files in the kept directory that hold the landing record and the index row.
const (
	landingRecordFileName = "landing.json"
	indexRowFileName      = "index-row.json"
)

// LandingRecord is a run's landing record, written as landing.json in the kept directory.
// KeptTip is the task branch's tip kept before the parent branch is merged in.
// FirstTip is the first such tip, from before any merge-in, and is absent from a record that kept none.
// LandingCommit is the commit that landed the run on the parent branch, and is absent until the run has landed.
// NoLanding holds why a settled record names no landing commit.
type LandingRecord struct {
	KeptTip       string `json:"kept_tip"`
	FirstTip      string `json:"first_tip,omitempty"`
	LandingCommit string `json:"landing_commit,omitempty"`
	NoLanding     string `json:"no_landing,omitempty"`
}

// IndexRow is a landed run's index row, written as index-row.json in the kept directory.
// LandingTime is the RFC 3339 committer time of the landing commit.
// NoLanding is the reason the row has no landing commit and no landing time.
// KeptRecords holds the _lym-relative path of each kept record the run holds.
type IndexRow struct {
	Slug           string   `json:"slug"`
	Handle         string   `json:"handle"`
	Title          string   `json:"title"`
	Recipe         string   `json:"recipe"`
	ParentBranch   string   `json:"parent_branch"`
	LandingCommit  string   `json:"landing_commit,omitempty"`
	LandingTime    string   `json:"landing_time,omitempty"`
	NoLanding      string   `json:"no_landing,omitempty"`
	PullRequestURL string   `json:"pull_request_url,omitempty"`
	DriftVerdict   string   `json:"drift_verdict,omitempty"`
	KeptRecords    []string `json:"kept_records"`
}

// LandingRecordRel returns the slash-separated, worktree-anchor-relative path of the landing record.
// This is the form a git tree read takes.
func LandingRecordRel() string {
	return path.Join(filepath.ToSlash(KeptDirRel()), landingRecordFileName)
}

// IndexRowRel returns the slash-separated, worktree-anchor-relative path of the index row.
// This is the form a git tree read takes.
func IndexRowRel() string {
	return path.Join(filepath.ToSlash(KeptDirRel()), indexRowFileName)
}

// WriteLandingRecord writes rec as landing.json in keptDir, replacing the file.
// It keeps any key of the file that LandingRecord does not declare.
func WriteLandingRecord(keptDir string, rec LandingRecord) error {
	return writeKeptRecord(filepath.Join(keptDir, landingRecordFileName), rec)
}

// WriteIndexRow writes row as index-row.json in keptDir, replacing the file.
// It keeps any key of the file that IndexRow does not declare.
func WriteIndexRow(keptDir string, row IndexRow) error {
	return writeKeptRecord(filepath.Join(keptDir, indexRowFileName), row)
}

// ReadLandingRecord reads landing.json in keptDir and reports whether it was found.
// A record that does not decode is an error.
func ReadLandingRecord(keptDir string) (LandingRecord, bool, error) {
	file := filepath.Join(keptDir, landingRecordFileName)
	rec, found, err := state.ReadJSON[LandingRecord](file, lock.TrackedFileLockPath(file, usageLockSuffix))
	if err != nil {
		return LandingRecord{}, false, fmt.Errorf("shedrun: read landing record %s: %w", file, err)
	}
	return rec, found, nil
}

// ParseIndexRow decodes an index row from its bytes, the form a git tree read hands over.
// A key the row does not declare is accepted.
func ParseIndexRow(data []byte) (IndexRow, error) {
	var row IndexRow
	if err := json.Unmarshal(data, &row); err != nil {
		return IndexRow{}, fmt.Errorf("shedrun: index row does not decode: %w", err)
	}
	return row, nil
}

// writeKeptRecord writes rec to file atomically through internal/state under the lock of a tracked file.
func writeKeptRecord[T any](file string, rec T) error {
	if err := state.WriteJSON(file, lock.TrackedFileLockPath(file, usageLockSuffix), rec); err != nil {
		return fmt.Errorf("shedrun: write kept record %s: %w", file, err)
	}
	return nil
}
