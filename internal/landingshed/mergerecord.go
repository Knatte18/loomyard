// mergerecord.go — the merge record a parent merge writes.
//
// The record lives in the run's told scratch directory, so it stays under `.lym` and is never committed.
package landingshed

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/fsx"
)

const mergeRecordFile = "merge-record.yaml"

// MergeRecord is one merge of the parent into the task.
// A record written anew for a merge whose own record was lost holds only the parent branch and the two tips.
type MergeRecord struct {
	// ParentBranch is the branch merged in.
	ParentBranch string `yaml:"parent_branch"`
	// MergedTip is the parent tip the merge brought in.
	MergedTip string `yaml:"merged_tip"`
	// AlignedTip is the parent tip up to which the merge fixer has read what the parent brought in.
	// It is empty before the first alignment.
	AlignedTip string `yaml:"aligned_tip"`
	// TaskBase is the parent tip last merged into the task before this merge, the fork point before any merge-in.
	TaskBase string `yaml:"task_base"`
	// TaskHead is the task head before this merge.
	TaskHead string `yaml:"task_head"`
	// MergeCommit is the merge commit, empty for an up-to-date merge.
	MergeCommit string `yaml:"merge_commit"`
	// UpToDate reports that the task already held the parent's tip.
	UpToDate bool `yaml:"up_to_date"`
}

// MergeRecordPath is the merge record's path in scratchDir.
func MergeRecordPath(scratchDir string) string {
	return filepath.Join(scratchDir, mergeRecordFile)
}

// ErrMergeRecordUndecodable reports a merge record whose content does not decode as YAML.
var ErrMergeRecordUndecodable = errors.New("landingshed: the merge record does not decode")

// ReadMergeRecord reads the record at path.
// An absent file returns found == false with a nil error.
// A key the record does not know is ignored, so a record an older version wrote still reads.
// Only content that does not decode gives an error wrapping ErrMergeRecordUndecodable.
func ReadMergeRecord(path string) (MergeRecord, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return MergeRecord{}, false, nil
	}
	if err != nil {
		return MergeRecord{}, false, fmt.Errorf("landingshed: read merge record: %w", err)
	}
	var rec MergeRecord
	if err := yaml.Unmarshal(data, &rec); err != nil {
		return MergeRecord{}, false, fmt.Errorf("%w: %s: %w", ErrMergeRecordUndecodable, path, err)
	}
	return rec, true, nil
}

// WriteMergeRecord writes rec to path, creating the parent directory and replacing any earlier record atomically.
func WriteMergeRecord(path string, rec MergeRecord) error {
	data, err := yaml.Marshal(rec)
	if err != nil {
		return fmt.Errorf("landingshed: encode merge record: %w", err)
	}
	if err := fsx.AtomicWriteBytes(path, data); err != nil {
		return fmt.Errorf("landingshed: write merge record: %w", err)
	}
	return nil
}
