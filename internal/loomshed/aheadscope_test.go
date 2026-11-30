// aheadscope_test.go covers the plan gate's reading of the snapshots of the dependencies a run plans ahead of.

package loomshed

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/planglyph"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// aheadCreated is the file the dependency's snapshot plan creates and the run's plan edits.
const aheadCreated = "internal/dep/new.go"

// oneGroupPlan describes a one-card plan in the none language whose sole group, labelled label, targets target.
func oneGroupPlan(label, target string) plankit.Plan {
	return plankit.Plan{Language: "none", Framing: "Framing.", Cards: []plankit.Card{{
		Number: 1, Slug: "only", Summary: "the only card", Intent: "the only card.",
		Groups: []plankit.Group{{Label: label, Targets: []string{target}}},
	}}}
}

// seedAheadRun writes a plan whose card edits aheadCreated under anchorPath.
// It also creates the snapshot directory of the dependency "dep" there.
// With record set it also writes a plan-ahead record, marked merged when merged is set.
// It returns the snapshot directory.
func seedAheadRun(t *testing.T, anchorPath string, record, merged bool) string {
	t.Helper()
	plankit.Write(t, planparser.PlanDir(anchorPath), oneGroupPlan("Edit", aheadCreated))
	snapshotDir := loomengine.AheadSnapshotDir(loomengine.AheadSnapshotsAt(anchorPath), "dep")
	if err := os.MkdirAll(loomengine.AheadSnapshotPlanDir(snapshotDir), 0o755); err != nil {
		t.Fatalf("create the snapshot plan directory: %v", err)
	}
	if !record {
		return snapshotDir
	}
	err := UpdatePlanAhead(loomengine.PlanAheadRecordAt(anchorPath), loomengine.PlanAheadRecordLockAt(anchorPath), func(PlanAheadRecord, bool) (PlanAheadRecord, error) {
		return PlanAheadRecord{Verdict: AheadVerdictAhead, Dependencies: []PlanAheadDependency{{Slug: "dep"}}, Merged: merged}, nil
	})
	if err != nil {
		t.Fatalf("write the plan-ahead record: %v", err)
	}
	return snapshotDir
}

// validateAheadPlan parses the plan under anchorPath and checks it with ValidatePlan over pc.
func validateAheadPlan(t *testing.T, anchorPath, worktreeRoot string, pc PlanContext) ([]planindex.Finding, error) {
	t.Helper()
	plan, err := planparser.ParsePlan(planparser.PlanDir(anchorPath))
	if err != nil {
		t.Fatalf("ParsePlan() = _, %v; want nil error", err)
	}
	return ValidatePlan(plan, anchorPath, worktreeRoot, planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil), pc)
}

// TestValidatePlan_AheadSnapshots pins the plan gate's exemption for a file a dependency's snapshot plan creates.
// It holds while the plan-ahead record exists and is not marked merged, unless the plan context sets it aside;
// otherwise the card's ref is checked against the tree alone.
// AheadSnapshotDirs names the snapshot exactly while the exemption could hold.
func TestValidatePlan_AheadSnapshots(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name        string
		record      bool
		merged      bool
		inTree      bool
		skip        bool
		wantMissing bool
		wantDirs    bool
	}{
		{name: "an unmerged record admits the file the tree lacks", record: true, wantDirs: true},
		{name: "a merged record checks the tree that lacks the file", record: true, merged: true, wantMissing: true},
		{name: "a merged record passes the file the tree has", record: true, merged: true, inTree: true},
		{name: "the context sets the exemption aside", record: true, skip: true, wantMissing: true, wantDirs: true},
		{name: "no record checks the tree", wantMissing: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchorPath, worktreeRoot := t.TempDir(), t.TempDir()
			snapshotDir := seedAheadRun(t, anchorPath, tt.record, tt.merged)
			plankit.Write(t, loomengine.AheadSnapshotPlanDir(snapshotDir), oneGroupPlan("Create", aheadCreated))
			if tt.inTree {
				plankit.WriteTree(t, worktreeRoot, map[string]string{aheadCreated: "package dep\n"})
			}

			findings, err := validateAheadPlan(t, anchorPath, worktreeRoot, PlanContext{SkipAheadSnapshots: tt.skip})
			if err != nil {
				t.Fatalf("ValidatePlan() = _, %v; want nil error", err)
			}
			missing := slices.ContainsFunc(findings, func(f planindex.Finding) bool { return f.Check == "path-missing" && f.Ref == aheadCreated })
			if missing != tt.wantMissing {
				t.Errorf("ValidatePlan() reports path-missing for %s = %v; want %v (findings %+v)", aheadCreated, missing, tt.wantMissing, findings)
			}

			dirs, err := AheadSnapshotDirs(anchorPath)
			if err != nil {
				t.Fatalf("AheadSnapshotDirs() = _, %v; want nil error", err)
			}
			var want []string
			if tt.wantDirs {
				want = []string{snapshotDir}
			}
			if !slices.Equal(dirs, want) {
				t.Errorf("AheadSnapshotDirs() = %v; want %v", dirs, want)
			}
		})
	}
}

// TestValidatePlan_AheadSnapshotRead pins how the plan gate reads a snapshot's plan:
// a snapshot holding no plan file adds nothing, and one that does not parse fails the check with the way forward.
func TestValidatePlan_AheadSnapshotRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a snapshot with no plan file admits nothing", func(t *testing.T) {
		t.Parallel()
		anchorPath := t.TempDir()
		seedAheadRun(t, anchorPath, true, false)

		findings, err := validateAheadPlan(t, anchorPath, t.TempDir(), PlanContext{})
		if err != nil {
			t.Fatalf("ValidatePlan() = _, %v; want nil error", err)
		}
		if !slices.ContainsFunc(findings, func(f planindex.Finding) bool { return f.Check == "path-missing" && f.Ref == aheadCreated }) {
			t.Errorf("ValidatePlan() findings = %+v; want path-missing for %s", findings, aheadCreated)
		}
	})

	t.Run("a snapshot plan that does not parse names the way forward", func(t *testing.T) {
		t.Parallel()
		anchorPath := t.TempDir()
		snapshotDir := seedAheadRun(t, anchorPath, true, false)
		overview := filepath.Join(loomengine.AheadSnapshotPlanDir(snapshotDir), "00-overview.md")
		if err := os.WriteFile(overview, []byte("---\nformat: [not, valid\n---\n"), 0o644); err != nil {
			t.Fatalf("write the snapshot overview: %v", err)
		}

		_, err := validateAheadPlan(t, anchorPath, t.TempDir(), PlanContext{})
		if err == nil || !strings.Contains(err.Error(), `lym loom goto --to Ahead-Check`) {
			t.Errorf("ValidatePlan() error = %v; want one naming the goto to Ahead-Check", err)
		}
	})
}
