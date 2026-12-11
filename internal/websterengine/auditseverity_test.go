// auditseverity_test.go exercises ClassifyViolation over a real scratch repo.
// It also checks that the finding Keys CheckParent assigns are stable.

package websterengine

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// readsOnlyCat is a stand-in read-only classifier that accepts a command starting with `cat `.
func readsOnlyCat(cmd string) bool { return strings.HasPrefix(cmd, "cat ") }

func TestClassifyViolation(t *testing.T) {
	tiergate.Require(t, 1)
	root := gitwrapNewScratchRepo(t)
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("ignored.log\n_lym/\n.lym/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitkit.CommitFile(t, root, "tracked.txt", "x", "add tracked")
	gitkit.Git(t, root, "add", ".gitignore")
	gitkit.Git(t, root, "commit", "-m", "ignore")
	// The .lym files exist, since git reports no ignored status for a path that is absent.
	for _, path := range []string{filepath.Join(root, ".lym", "reed", "reed.json"), filepath.Join(root, ".lym", "shed", "run.lock")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	geom := Geometry{
		AnchorRoot:   root,
		WorktreeRoot: root,
		PaneCwd:      root,
		WebsterDir:   filepath.Join(root, "_lym", "webster"),
		ReportsDir:   filepath.Join(root, "_lym", "webster", "reports"),
		PlanDir:      filepath.Join(root, "_lym", "plan"),
		ScratchDir:   filepath.Join(root, ".lym", "scratch"),
	}
	outside := t.TempDir()

	// A second fixture whose _lym is a link to a temp directory outside the repository.
	linkRoot := gitwrapNewScratchRepo(t)
	lymTarget := t.TempDir()
	if err := os.MkdirAll(filepath.Join(lymTarget, "webster"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := fslink.CreateDirLink(filepath.Join(linkRoot, "_lym"), lymTarget); err != nil {
		t.Fatal(err)
	}
	linkGeom := Geometry{
		AnchorRoot:   linkRoot,
		WorktreeRoot: linkRoot,
		PaneCwd:      linkRoot,
		WebsterDir:   filepath.Join(linkRoot, "_lym", "webster"),
		ReportsDir:   filepath.Join(linkRoot, "_lym", "webster", "reports"),
		PlanDir:      filepath.Join(linkRoot, "_lym", "plan"),
		ScratchDir:   filepath.Join(linkRoot, ".lym", "scratch"),
	}

	// A second worktree of root, with a _lym link pointing to a temp directory.
	second := filepath.Join(t.TempDir(), "second")
	gitkit.Git(t, root, "worktree", "add", second)
	secondLym := t.TempDir()
	if err := fslink.CreateDirLink(filepath.Join(second, "_lym"), secondLym); err != nil {
		t.Fatal(err)
	}

	// A third worktree of root, nested inside root's own checkout, with its own geometry.
	nested := filepath.Join(root, "wts", "nested")
	gitkit.Git(t, root, "worktree", "add", nested)
	nestedGeom := Geometry{
		AnchorRoot:   nested,
		WorktreeRoot: nested,
		PaneCwd:      nested,
		WebsterDir:   filepath.Join(nested, "_lym", "webster"),
		ReportsDir:   filepath.Join(nested, "_lym", "webster", "reports"),
		PlanDir:      filepath.Join(nested, "_lym", "plan"),
		ScratchDir:   filepath.Join(nested, ".lym", "scratch"),
	}
	if err := os.WriteFile(filepath.Join(nested, "ignored.log"), []byte("i"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(root, "untracked.txt"), []byte("u"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ignored.log"), []byte("i"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		v    AuditViolation
		geom Geometry
		want AuditSeverity
	}{
		{"fork-contract-write", AuditViolation{Class: ClassForkContractWrite, Path: "x"}, geom, AuditSeverityCorrectness},
		{"fork-plan-write", AuditViolation{Class: ClassForkPlanWrite, Path: "x"}, geom, AuditSeverityCorrectness},
		{"fork-state-write", AuditViolation{Class: ClassForkStateWrite, Path: "x"}, geom, AuditSeverityCorrectness},
		{"fabric-reference", AuditViolation{Class: ClassFabricReference}, geom, AuditSeverityCorrectness},
		{"fabric-reference the classifier accepts", AuditViolation{Class: ClassFabricReference, Command: "cat <dir>/webster/state.json"}, geom, AuditSeverityPolicy},
		{"fabric-reference the classifier rejects", AuditViolation{Class: ClassFabricReference, Command: "lym fabric add x"}, geom, AuditSeverityCorrectness},
		{"named-spawn", AuditViolation{Class: ClassNamedSpawn}, geom, AuditSeverityPolicy},
		{"nested-agent", AuditViolation{Class: ClassNestedAgent}, geom, AuditSeverityPolicy},
		{"tracked file", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(root, "tracked.txt")}, geom, AuditSeverityCorrectness},
		{"untracked non-ignored", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(root, "untracked.txt")}, geom, AuditSeverityCorrectness},
		{"relative untracked", AuditViolation{Class: ClassParentWrite, Path: "untracked.txt"}, geom, AuditSeverityCorrectness},
		{"ignored outside _lym", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(root, "ignored.log")}, geom, AuditSeverityPolicy},
		{"state.json", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(root, "_lym", "webster", "state.json")}, geom, AuditSeverityCorrectness},
		{"report", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(root, "_lym", "webster", "reports", "01-a.yaml")}, geom, AuditSeverityCorrectness},
		{"plan file", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(root, "_lym", "plan", "00-overview.md")}, geom, AuditSeverityCorrectness},
		{"outside worktree", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(outside, "f.txt")}, geom, AuditSeverityPolicy},
		{"pause flag", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(geom.ScratchDir, "pause")}, geom, AuditSeverityCorrectness},
		{"lock file", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(geom.ScratchDir, "mutate.lock")}, geom, AuditSeverityCorrectness},
		{"module scratch file", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(root, ".lym", "reed", "reed.json")}, geom, AuditSeverityCorrectness},
		{"other module lock", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(root, ".lym", "shed", "run.lock")}, geom, AuditSeverityCorrectness},
		{"ignored build artifact outside state dirs", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(root, "ignored.log")}, geom, AuditSeverityPolicy},
		{"other worktree tracked file", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(second, "tracked.txt")}, geom, AuditSeverityCorrectness},
		{"other worktree _lym link", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(secondLym, "x.md")}, geom, AuditSeverityCorrectness},
		{"nested worktree tracked file", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(nested, "tracked.txt")}, geom, AuditSeverityCorrectness},
		{"inside nested worktree, ignored", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(nested, "ignored.log")}, nestedGeom, AuditSeverityPolicy},
		{"inside nested worktree, tracked", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(nested, "tracked.txt")}, nestedGeom, AuditSeverityCorrectness},
		{"through link target", AuditViolation{Class: ClassParentWrite, Path: filepath.Join(lymTarget, "webster", "state.json")}, linkGeom, AuditSeverityCorrectness},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ClassifyViolation(tt.v, tt.geom, readsOnlyCat)
			if err != nil {
				t.Fatalf("ClassifyViolation: %v", err)
			}
			if got != tt.want {
				t.Errorf("ClassifyViolation = %q; want %q", got, tt.want)
			}
		})
	}

	t.Run("a nil classifier accepts nothing", func(t *testing.T) {
		got, err := ClassifyViolation(AuditViolation{Class: ClassFabricReference, Command: "cat x"}, geom, nil)
		if err != nil || got != AuditSeverityCorrectness {
			t.Errorf("ClassifyViolation with a nil classifier = %q, %v; want correctness", got, err)
		}
	})
}

func TestCheckParent_KeysDistinctAndStable(t *testing.T) {
	tiergate.Require(t, 1)
	audit := shuttleengine.ForkAudit{
		NamedSpawns:  2,
		ParentWrites: []string{"/w/a.go", "/w/b.go"},
	}
	first := CheckParent(audit, "/w/o.yaml", "/w/s.md", nil, "/w", NeverMatches{})
	audit.NamedSpawns = 3
	audit.ParentWrites = append(audit.ParentWrites, "/w/c.go")
	grown := CheckParent(audit, "/w/o.yaml", "/w/s.md", nil, "/w", NeverMatches{})

	seen := map[string]bool{}
	for _, v := range first {
		if v.Key == "" || seen[v.Key] {
			t.Fatalf("key %q empty or repeated in %v", v.Key, first)
		}
		seen[v.Key] = true
	}
	if len(first) != 4 || len(grown) != 6 {
		t.Fatalf("violations = %d then %d; want 4 then 6", len(first), len(grown))
	}
	grownKeys := map[string]bool{}
	for _, v := range grown {
		grownKeys[v.Key] = true
	}
	for k := range seen {
		if !grownKeys[k] {
			t.Errorf("key %q did not survive the audit growing", k)
		}
	}
}
