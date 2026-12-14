// workspace_integration_test.go drives DeriveDiff over real git repositories holding a Cargo workspace.
// It reads the workspace through a real cargo.

package rustimpact_test

import (
	"os/exec"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/rustimpact"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// cargoWorkspace is a workspace whose root package app depends on the member shapes.
// Its member tools depends on shapes for its tests alone.
func cargoWorkspace() map[string]string {
	return map[string]string{
		"Cargo.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n" +
			"[dependencies]\nshapes = { path = \"crates/shapes\" }\n\n" +
			"[workspace]\nmembers = [\"crates/shapes\", \"crates/tools\"]\n",
		"src/lib.rs":               "pub fn area() -> u32 { shapes::side() }\n",
		"notes.txt":                "notes\n",
		"README.md":                "readme\n",
		"crates/shapes/Cargo.toml": "[package]\nname = \"shapes\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
		"crates/shapes/src/lib.rs": "pub fn side() -> u32 { 2 }\n",
		"crates/tools/Cargo.toml": "[package]\nname = \"tools\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n" +
			"[dev-dependencies]\nshapes = { path = \"../shapes\" }\n",
		"crates/tools/src/lib.rs": "pub fn tool() {}\n",
	}
}

// TestDeriveDiff_ReadsTheWorkspaceFromCargo pins the members, claims and dependencies read from cargo's own output.
// It skips when cargo is missing.
func TestDeriveDiff_ReadsTheWorkspaceFromCargo(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if _, err := exec.LookPath("cargo"); err != nil {
		t.Skip("cargo is not on PATH")
	}
	tests := []struct {
		name string
		edit map[string]string
		want rustimpact.Scope
	}{
		{
			"ADependencyChanged_SelectsItAndItsDependentsOfEveryKind", map[string]string{"crates/shapes/src/lib.rs": "pub fn side() -> u32 { 3 }\n"},
			rustimpact.Scope{Packages: []string{"app@0.1.0", "shapes@0.1.0", "tools@0.1.0"}},
		},
		{"TheRootLibraryChanged_SelectsTheRootPackageAlone", map[string]string{"src/lib.rs": "pub fn area() -> u32 { 4 }\n"}, rustimpact.Scope{Packages: []string{"app@0.1.0"}}},
		{"ARootFileOutsideEveryTarget_Whole", map[string]string{"notes.txt": "more\n"}, rustimpact.Scope{Whole: true, Fallback: "notes.txt lies in no workspace member"}},
		{"AnInertChange_Empty", map[string]string{"README.md": "more\n"}, rustimpact.Scope{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			worktree := plankit.Repo(t, cargoWorkspace())
			gitkit.Git(t, worktree, "init", "-q")
			gitkit.Git(t, worktree, "add", "-A")
			gitkit.Git(t, worktree, "commit", "-q", "-m", "base")
			base := gitkit.Git(t, worktree, "rev-parse", "HEAD")
			plankit.WriteTree(t, worktree, tt.edit)

			got, err := rustimpact.DeriveDiff(t.Context(), worktree, ".", base, rustRow, isMarkdown)
			if err != nil {
				t.Fatalf("DeriveDiff() error = %v; want nil", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("DeriveDiff() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
