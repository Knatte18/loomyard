// record.go holds SeedRecord, which writes a run's pull-request record for a reader's tests.

package prkit

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/pullrequest"
)

// RecordSeed is the part of a run's pull-request record that a reader of the record decides on.
type RecordSeed struct {
	// Number is the pull request's number.
	Number int
	// URL is the pull request's web address.
	URL string
	// ReviewEnded records that the review ended, so the pull request no longer waits for the operator's word.
	ReviewEnded bool
}

// SeedRecord writes seed as the pull-request record at path, under the lock at lockPath, through the record's own writer.
// It replaces a record already there, and fails t when the write fails.
func SeedRecord(t testing.TB, path, lockPath string, seed RecordSeed) {
	t.Helper()
	record := pullrequest.Record{Number: seed.Number, URL: seed.URL, ReviewEnded: seed.ReviewEnded}
	if err := pullrequest.WriteRecord(path, lockPath, record); err != nil {
		t.Fatal(err)
	}
}
