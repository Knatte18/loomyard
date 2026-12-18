// broadrecords_test.go drives the read-only weft readings of a pair over a real hub.
// They are the records commits made since a revision and a records path as a commit stored it.

package fabricengine_test

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRecordsReadings_ListCommitsSinceARevisionAndReadAPathAtIt pins the weft readings since a revision.
// The commits come newest first, each with its subject and its weft-root-relative paths.
// A path absent at the revision reads as not found, with no error.
func TestRecordsReadings_ListCommitsSinceARevisionAndReadAPathAtIt(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	l, _ := pairLocationAndBranch(t, newBroadPairHub(t), hubforge.TemplatePairSlug)
	weft := fabricengine.RecordsWorktree(l)
	const beam, notes = "_lym/config/beam.yaml", "_lym/notes.md"
	since := commitFile(t, weft, beam, "level: 1\n")
	commitFile(t, weft, beam, "level: 2\n")
	commitFile(t, weft, notes, "notes\n")

	commits, err := fabricengine.RecordsCommitsSince(l, since)

	want := []fabricengine.RecordsCommit{
		{Subject: "commit " + notes, Paths: []string{notes}},
		{Subject: "commit " + beam, Paths: []string{beam}},
	}
	if err != nil || !reflect.DeepEqual(commits, want) {
		t.Errorf("RecordsCommitsSince(%s) = %+v, %v; want %+v", since, commits, err, want)
	}
	if data, found, err := fabricengine.RecordsFileAt(l, since, beam); err != nil || !found || string(data) != "level: 1\n" {
		t.Errorf("RecordsFileAt(%s, %s) = %q, %v, %v; want the content it held then", since, beam, data, found, err)
	}
	if data, found, err := fabricengine.RecordsFileAt(l, since, notes); err != nil || found || data != nil {
		t.Errorf("RecordsFileAt(%s, %s) = %q, %v, %v; want not found and no error", since, notes, data, found, err)
	}
}
