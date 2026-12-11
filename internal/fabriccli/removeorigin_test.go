// removeorigin_test.go covers the origin remote read that decides whether `lym fabric remove` reconciles against origin.

package fabriccli

import (
	"path/filepath"
	"testing"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestReconcileForRemove_FailsWhenTheRecordsRepositoryIsMissing builds a prime with an origin and no records repository.
// The failed read of the missing records repository's remote is no missing remote,
// so the removal stops instead of reading origin as unreachable.
func TestReconcileForRemove_FailsWhenTheRecordsRepositoryIsMissing(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := t.TempDir()
	prime := filepath.Join(hub, "prime")
	gitkit.Git(t, hub, "init", "--quiet", prime)
	gitkit.CommitFile(t, prime, "first.txt", "first\n", "first")
	gitkit.Git(t, prime, "remote", "add", "origin", filepath.Join(hub, "origin.git"))
	l := &lymcwd.Location{HubPath: hub, WorktreeName: "prime", AnchorRel: "."}

	report, err := reconcileForRemove(l, nil, "beam")
	if err == nil || report.Unreachable {
		t.Errorf("reconcileForRemove() = %+v, %v; want an error and no unreachable origin", report, err)
	}
}
