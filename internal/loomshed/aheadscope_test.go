// aheadscope_test.go covers the plan checks' reading of the snapshots of the dependencies a run plans ahead of.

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

// TestValidatePlan_AheadSkipDropsScope pins that the skip sets aside a scope an earlier check left on the same plan.
func TestValidatePlan_AheadSkipDropsScope(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	anchorPath, worktreeRoot := t.TempDir(), t.TempDir()
	snapshotDir := seedAheadRun(t, anchorPath, true, false)
	plankit.Write(t, loomengine.AheadSnapshotPlanDir(snapshotDir), oneGroupPlan("Create", aheadCreated))
	plan, err := planparser.ParsePlan(planparser.PlanDir(anchorPath))
	if err != nil {
		t.Fatalf("ParsePlan() = _, %v; want nil error", err)
	}
	index := planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil)

	for _, skip := range []bool{false, true} {
		findings, err := ValidatePlan(plan, anchorPath, worktreeRoot, index, PlanContext{SkipAheadSnapshots: skip})
		if err != nil {
			t.Fatalf("ValidatePlan(skip %v) = _, %v; want nil error", skip, err)
		}
		missing := slices.ContainsFunc(findings, func(f planindex.Finding) bool { return f.Check == "path-missing" && f.Ref == aheadCreated })
		if missing != skip {
			t.Errorf("ValidatePlan(skip %v) reports path-missing = %v; want %v (findings %+v)", skip, missing, skip, findings)
		}
	}
}

// TestValidatePlan_AheadMemberGlyph pins the plan gate's exemption for a Go member a snapshot plan creates,
// which the run's plan edits or renames.
// The snapshot plan names the member by its `plan:` handle, or by its glyph once the dependency has built it.
func TestValidatePlan_AheadMemberGlyph(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	onePlan := func(label, target string) plankit.Plan {
		return plankit.Plan{Language: "go", Framing: "Framing.", Cards: []plankit.Card{splitCard(1, "only", label, target)}}
	}
	const (
		handle = "plan:sub#Gadget` -> `func Gadget()"
		method = "plan:sub#Gadget.Spin` -> `func (g Gadget) Spin()"
	)
	for _, tt := range []struct {
		name     string
		merged   bool
		declared bool
		// created is the snapshot plan's Create bullet, handle when empty.
		created string
		// renameOld and renameNew make the run's plan rename the one to the other instead of editing the member.
		renameOld, renameNew string
		wantNotFound         bool
		// wantUnderivable is whether the Rename pair's new declaration cannot be derived or named.
		wantUnderivable bool
	}{
		{name: "an unmerged record admits the member the tree lacks"},
		{name: "a merged record checks the tree that lacks the member", merged: true, wantNotFound: true},
		{name: "a merged record passes the member the tree declares", merged: true, declared: true},
		{name: "an unmerged record admits a rename of the member the tree lacks", renameOld: "sub#Gadget", renameNew: "plan:sub#Gizmo"},
		{name: "an unmerged record admits a rename of a member the dependency has built", created: "sub#Gadget", renameOld: "sub#Gadget", renameNew: "plan:sub#Gizmo"},
		{name: "an unmerged record admits a rename of a method the tree lacks", created: method, renameOld: "sub#Gadget.Spin", renameNew: "plan:sub#Gadget.Whirl"},
		{name: "a merged record refuses a rename of the member the tree lacks", merged: true, renameOld: "sub#Gadget", renameNew: "plan:sub#Gizmo", wantNotFound: true, wantUnderivable: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchorPath := t.TempDir()
			source := "package sub\n\nfunc Foo() {}\n"
			if tt.declared {
				source += "\nfunc Gadget() {}\n"
			}
			worktreeRoot := plankit.Repo(t, map[string]string{"sub/a.go": source})
			snapshotDir := seedAheadRun(t, anchorPath, true, tt.merged)
			current := onePlan("Edit", "sub#Gadget")
			if tt.renameOld != "" {
				current = onePlan("Rename", "`"+tt.renameOld+"` -> `"+tt.renameNew+"`")
			}
			plankit.Write(t, planparser.PlanDir(anchorPath), current)
			created := tt.created
			if created == "" {
				created = handle
			}
			plankit.Write(t, loomengine.AheadSnapshotPlanDir(snapshotDir), onePlan("Create", created))

			findings, err := validateAheadPlan(t, anchorPath, worktreeRoot, PlanContext{})
			if err != nil {
				t.Fatalf("ValidatePlan() = _, %v; want nil error", err)
			}
			notFound := slices.ContainsFunc(findings, func(f planindex.Finding) bool { return f.Check == "glyph-not-found" })
			if notFound != tt.wantNotFound {
				t.Errorf("ValidatePlan() reports glyph-not-found = %v; want %v (findings %+v)", notFound, tt.wantNotFound, findings)
			}
			underivable := slices.ContainsFunc(findings, func(f planindex.Finding) bool {
				return f.Check == "rename-old-unresolved" || f.Check == "handle-name-failed"
			})
			if underivable != tt.wantUnderivable {
				t.Errorf("ValidatePlan() reports an underivable rename = %v; want %v (findings %+v)", underivable, tt.wantUnderivable, findings)
			}
			if tt.renameOld == "" {
				return
			}
			// The gate respells the new handle on disk as the glyph it derived, so a wrong derivation shows here.
			rewritten, err := planparser.ParsePlan(planparser.PlanDir(anchorPath))
			if err != nil {
				t.Fatalf("ParsePlan() = _, %v; want nil error", err)
			}
			if got := rewritten.Cards[0].Pairs[0].New; got != tt.renameNew {
				t.Errorf("ValidatePlan() left the pair's new side %q; want %q", got, tt.renameNew)
			}
		})
	}
}

// TestValidatePart_AheadSnapshots pins that the part check shares the plan gate's exemption.
func TestValidatePart_AheadSnapshots(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name        string
		merged      bool
		skip        bool
		wantMissing bool
	}{
		{name: "an unmerged record admits the file the tree lacks"},
		{name: "a merged record checks the tree", merged: true, wantMissing: true},
		{name: "the context sets the exemption aside", skip: true, wantMissing: true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchorPath := t.TempDir()
			snapshotDir := seedAheadRun(t, anchorPath, true, tt.merged)
			plankit.Write(t, loomengine.AheadSnapshotPlanDir(snapshotDir), oneGroupPlan("Create", aheadCreated))
			writeSplit(t, anchorPath, splitPartsFile())
			writeSplitPart(t, anchorPath, "wiring", splitCard(1, "wire", "Edit", aheadCreated))
			index := planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil)

			findings, err := ValidatePart(anchorPath, splitWorktree(t), "wiring", index, PlanContext{SkipAheadSnapshots: tt.skip})
			if err != nil {
				t.Fatalf("ValidatePart() = _, %v; want nil error", err)
			}
			// A go plan reads the file as its self glyph, so both checks of the tree are asserted.
			for _, check := range []string{"path-missing", "glyph-not-found"} {
				has := slices.ContainsFunc(findings, func(f planindex.Finding) bool { return f.Check == check })
				if has != tt.wantMissing {
					t.Errorf("ValidatePart() reports %s = %v; want %v (findings %+v)", check, has, tt.wantMissing, findings)
				}
			}
		})
	}
}

// TestValidatePlan_AheadSnapshotRead pins how the plan gate reads the record and the snapshots.
// A snapshot holding no plan file or no plan directory adds nothing.
// A record or snapshot that cannot be read fails the check with the way forward.
func TestValidatePlan_AheadSnapshotRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// replaceWithFile puts a regular file holding data where path stands.
	replaceWithFile := func(t *testing.T, path, data string) {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatalf("remove %s: %v", path, err)
		}
		if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
			t.Fatalf("write %s: %v", path, err)
		}
	}
	const goTo = `lym loom goto --to Ahead-Check`
	for _, tt := range []struct {
		name    string
		corrupt func(t *testing.T, anchorPath, snapshotDir string)
		// wantErr are the texts the error carries; none means the check passes and admits nothing.
		wantErr []string
	}{
		{name: "a snapshot with no plan file admits nothing", corrupt: func(*testing.T, string, string) {}},
		{
			name: "a snapshot with no plan directory admits nothing",
			corrupt: func(t *testing.T, _, snapshotDir string) {
				if err := os.Remove(loomengine.AheadSnapshotPlanDir(snapshotDir)); err != nil {
					t.Fatalf("remove the snapshot plan directory: %v", err)
				}
			},
		},
		{
			name: "a snapshot plan that does not parse",
			corrupt: func(t *testing.T, _, snapshotDir string) {
				overview := filepath.Join(loomengine.AheadSnapshotPlanDir(snapshotDir), "00-overview.md")
				replaceWithFile(t, overview, "---\nformat: [not, valid\n---\n")
			},
			wantErr: []string{"does not parse", "way forward: ", goTo},
		},
		{
			name: "a record that does not decode",
			corrupt: func(t *testing.T, anchorPath, _ string) {
				replaceWithFile(t, loomengine.PlanAheadRecordAt(anchorPath), "{")
			},
			wantErr: []string{"read the plan-ahead record", "way forward: restore it with `git -C ", " checkout HEAD -- plan-ahead.json`", " log -- plan-ahead.json`", " checkout <commit> -- plan-ahead.json`", goTo},
		},
		{
			name: "a snapshots directory that cannot be listed",
			corrupt: func(t *testing.T, anchorPath, _ string) {
				replaceWithFile(t, loomengine.AheadSnapshotsAt(anchorPath), "")
			},
			wantErr: []string{"list the snapshots in ", "way forward: ", goTo},
		},
		{
			name: "a snapshot plan directory that cannot be listed",
			corrupt: func(t *testing.T, _, snapshotDir string) {
				replaceWithFile(t, loomengine.AheadSnapshotPlanDir(snapshotDir), "")
			},
			wantErr: []string{"list the snapshot plan in ", "way forward: ", goTo},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			anchorPath := t.TempDir()
			snapshotDir := seedAheadRun(t, anchorPath, true, false)
			tt.corrupt(t, anchorPath, snapshotDir)

			findings, err := validateAheadPlan(t, anchorPath, t.TempDir(), PlanContext{})
			if len(tt.wantErr) == 0 {
				if err != nil {
					t.Fatalf("ValidatePlan() = _, %v; want nil error", err)
				}
				if !slices.ContainsFunc(findings, func(f planindex.Finding) bool { return f.Check == "path-missing" && f.Ref == aheadCreated }) {
					t.Errorf("ValidatePlan() findings = %+v; want path-missing for %s", findings, aheadCreated)
				}
				return
			}
			if err == nil {
				t.Fatalf("ValidatePlan() error = nil; want one carrying %q", tt.wantErr)
			}
			for _, want := range tt.wantErr {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("ValidatePlan() error = %v; want it to carry %q", err, want)
				}
			}
		})
	}
}
