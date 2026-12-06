// replacedrecord.go decides which records commit holds the decision record as a replace wrote it.

package loomcore

// ReplaceCommit is a records commit carrying a replace trailer, as the choice of the replaced record reads it.
type ReplaceCommit struct {
	// SHA is the commit's object name.
	SHA string
	// NamesRecord reports whether the commit's replace trailer names the decision record.
	NamesRecord bool
	// AfterSince reports whether the commit was made after the snapshot's records head; true when no snapshot is told.
	AfterSince bool
}

// NewestReplacedRecordCommit returns the commit whose replace trailer wrote the decision record most recently.
// commits run newest first.
// It is the newest commit naming the record.
// It counts only when made after the snapshot, since every older replace is before the snapshot too.
// found is false when no commit names the record or the newest one that does is not after the snapshot.
func NewestReplacedRecordCommit(commits []ReplaceCommit) (sha string, found bool) {
	for _, commit := range commits {
		if !commit.NamesRecord {
			continue
		}
		if !commit.AfterSince {
			return "", false
		}
		return commit.SHA, true
	}
	return "", false
}
