// archive_integration_test.go holds the shared archive tag read and the shared view of a mutation record.
//
// Package fabricengine_test; shares the single TestMain in testmain_test.go.

package fabricengine_test

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitexec"
)

// tagTargetAt returns the SHA the tag names in the repo at repoRoot, or "" when the tag is absent.
func tagTargetAt(t *testing.T, repoRoot, tag string) string {
	t.Helper()

	out, err := gitexec.Run([]string{"for-each-ref", "--format=%(objectname)", "refs/tags/" + tag}, repoRoot)
	if err != nil {
		t.Fatalf("for-each-ref tag %s in %s: %v", tag, repoRoot, err)
	}
	return strings.TrimSpace(out)
}

// recordEntries is what a recorder and a record value share.
type recordEntries interface {
	Entries() []fabriclayout.Mutation
}
