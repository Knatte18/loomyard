// archive_integration_test.go holds the helpers that read an archive tag in a repository and count mutation entries.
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

// countKind counts the entries of kind in rec's record.
func countKind(rec recordEntries, kind fabriclayout.Kind) int {
	n := 0
	for _, m := range rec.Entries() {
		if m.Kind == kind {
			n++
		}
	}
	return n
}
