// subjectpath_test.go covers how a document subject hashes each artifact path and which plan files it hashes.

package loomcore_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestClassifySubjectPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const record = "/pair/_lym/discussion/decision-record.md"
	tests := []struct {
		name          string
		path          string
		exists, isDir bool
		want          loomcore.SubjectPathKind
	}{
		{"AnAbsentPathHashesAsAbsent", record, false, false, loomcore.SubjectPathAbsent},
		{"ADirectoryHashesAsAPlan", "/pair/_lym/plan", true, true, loomcore.SubjectPathPlan},
		{"TheDecisionRecordHashesThroughItsIdentityText", "/pair/_lym/discussion/./decision-record.md", true, false, loomcore.SubjectPathDecisionRecord},
		{"AnyOtherFileHashesWhole", "/pair/_lym/discussion/support-log.md", true, false, loomcore.SubjectPathFile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := loomcore.ClassifySubjectPath(tt.path, record, tt.exists, tt.isDir); got != tt.want {
				t.Errorf("ClassifySubjectPath(%q, exists %v, dir %v) = %v; want %v", tt.path, tt.exists, tt.isDir, got, tt.want)
			}
		})
	}
}

func TestPlanSubjectFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	names := []string{"02-second.md", "lens-review.md", "00-overview.md", "notes.txt", "01-first.md"}
	planFiles := []string{"00-overview.md", "01-first.md", "02-second.md"}
	isPlanFile := func(name string) bool { return slices.Contains(planFiles, name) }
	want := []string{"00-overview.md", "01-first.md", "02-second.md"}
	if got := loomcore.PlanSubjectFiles(names, isPlanFile); !slices.Equal(got, want) {
		t.Errorf("PlanSubjectFiles(%q) = %q; want %q", names, got, want)
	}
}
