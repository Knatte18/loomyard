// prfacts_test.go covers ReadPullRequestFacts over records the pull-request record's own writer writes.

package landingshed

import (
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReadPullRequestFacts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const url = "https://github.com/o/r/pull/7"
	tests := []struct {
		name      string
		record    *pullrequest.Record
		wantFound bool
		want      PullRequestFacts
	}{
		{"NoRecord", nil, false, PullRequestFacts{}},
		{"OpenReviewAwaitsTheWord", &pullrequest.Record{Number: 7, URL: url}, true, PullRequestFacts{Number: 7, URL: url, AwaitsWord: true}},
		{"ContinueAskedAwaitsNone", &pullrequest.Record{Number: 7, URL: url, Continue: true}, true, PullRequestFacts{Number: 7, URL: url}},
		{"EndedReviewAwaitsNone", &pullrequest.Record{Number: 7, URL: url, ReviewEnded: true}, true, PullRequestFacts{Number: 7, URL: url}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path, lockPath := filepath.Join(dir, "pull-request.json"), filepath.Join(dir, "pull-request.json.lock")
			if tt.record != nil {
				if err := pullrequest.WriteRecord(path, lockPath, *tt.record); err != nil {
					t.Fatal(err)
				}
			}
			got, found, err := ReadPullRequestFacts(path, lockPath)
			if err != nil || found != tt.wantFound || got != tt.want {
				t.Errorf("ReadPullRequestFacts() = %+v, %v, %v; want %+v, %v, nil", got, found, err, tt.want, tt.wantFound)
			}
		})
	}
}
