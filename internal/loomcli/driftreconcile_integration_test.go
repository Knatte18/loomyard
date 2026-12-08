// driftreconcile_integration_test.go drives the drift seam that marks the hub config reconcile's records commits.
// It runs over a real hub pair's records checkout.

package loomcli

import (
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRecordsCommitsSince_MarksOnlyAReconcileCommitOfConfigFiles pins which records commits read as the reconcile's.
// A commit under the reconcile's subject that changes only config files does.
// One under that subject that changes another path does not, and neither does a config edit under another subject.
func TestRecordsCommitsSince_MarksOnlyAReconcileCommitOfConfigFiles(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, pairHubShape)
	location, err := lymcwd.ResolveWorktree(hub.PairCodeWorktree(hubforge.TemplatePairSlug))
	if err != nil {
		t.Fatalf("ResolveWorktree() error = %v; want nil", err)
	}
	records := fabricengine.RecordsWorktree(location)
	since := gitkit.RevParse(t, records, "HEAD")
	reconcileSubject := hubreconcile.WorktreeCommitSubjectPrefix + "rev"
	gitkit.CommitFile(t, records, "_lym/config/beam.yaml", "reconciled\n", reconcileSubject)
	gitkit.CommitFile(t, records, "_lym/decision-record.md", "hand edit\n", reconcileSubject)
	gitkit.CommitFile(t, records, "_lym/config/drift.yaml", "edited\n", "edit the drift config")

	commits, err := recordsCommitsSince(location)(since)

	want := []driftengine.RecordsCommit{
		{Paths: []string{"_lym/config/drift.yaml"}},
		{Paths: []string{"_lym/decision-record.md"}},
		{Paths: []string{"_lym/config/beam.yaml"}, ConfigReconcile: true},
	}
	if err != nil || !reflect.DeepEqual(commits, want) {
		t.Errorf("recordsCommitsSince(%s) = %+v, %v; want %+v", since, commits, err, want)
	}
}
