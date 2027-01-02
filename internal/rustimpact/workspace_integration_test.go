// workspace_integration_test.go drives DeriveDiff over real git repositories holding a Cargo workspace.
// It reads the workspace through a real cargo.

package rustimpact_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/rustimpact"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// cargoWorkspace returns the files of a workspace whose root package app depends on the member shapes.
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

//lym:watch internal/rustimpact/*.go internal/impactset/*.go internal/langtable/*
func TestDeriveDiff_ReadsTheWorkspaceFromCargo(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	if _, err := exec.LookPath("cargo"); err != nil {
		t.Skip("cargo is not on PATH")
	}
	manifest := func(name, rest string) string {
		return "[package]\nname = \"" + name + "\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n" + rest
	}
	tests := []struct {
		name string
		// files are the files of the base commit, those of cargoWorkspace when nil.
		files map[string]string
		edit  map[string]string
		// links maps each symbolic link of the base commit to its target.
		links map[string]string
		want  rustimpact.Scope
	}{
		{
			name: "ADependencyChanged_SelectsItAndItsDependentsOfEveryKind",
			edit: map[string]string{"crates/shapes/src/lib.rs": "pub fn side() -> u32 { 3 }\n"},
			want: rustimpact.Scope{Packages: []string{"app@0.1.0", "shapes@0.1.0", "tools@0.1.0"}},
		},
		{
			name: "TheRootLibraryChanged_SelectsTheRootPackageAlone",
			edit: map[string]string{"src/lib.rs": "pub fn area() -> u32 { 4 }\n"},
			want: rustimpact.Scope{Packages: []string{"app@0.1.0"}},
		},
		{
			name: "ARootFileOutsideEveryTarget_Whole",
			edit: map[string]string{"notes.txt": "more\n"},
			want: rustimpact.Scope{Whole: true, Fallback: "notes.txt lies in no workspace member"},
		},
		{name: "AnInertChange_Empty", edit: map[string]string{"README.md": "more\n"}},
		{
			name: "AMemberFeatureEdit_SelectsTheCrateWhoseFeatureItTurnsOn",
			files: map[string]string{
				"Cargo.toml":       "[workspace]\nmembers = [\"app\", \"other\", \"units\"]\nresolver = \"2\"\n",
				"app/Cargo.toml":   manifest("app", "[dependencies]\nunits = { path = \"../units\" }\n"),
				"app/src/lib.rs":   "",
				"other/Cargo.toml": manifest("other", ""),
				"other/src/lib.rs": "",
				"units/Cargo.toml": manifest("units", "[features]\nstrict = []\n"),
				"units/src/lib.rs": "#[cfg(feature = \"strict\")]\n#[test]\nfn strict_holds() { assert_eq!(1, 2); }\n",
			},
			edit: map[string]string{"app/Cargo.toml": manifest("app", "[dependencies]\nunits = { path = \"../units\", features = [\"strict\"] }\n")},
			want: rustimpact.Scope{Packages: []string{"app@0.1.0", "units@0.1.0"}},
		},
		{
			name: "ACrateReachedThroughExcludedCrates_IsSelectedWithoutThem",
			files: map[string]string{
				"Cargo.toml":              "[workspace]\nmembers = [\"app\", \"base\"]\nexclude = [\"vendor\"]\nresolver = \"2\"\n",
				"app/Cargo.toml":          manifest("app", "[dependencies]\nshim = { path = \"../vendor/shim\" }\n"),
				"app/src/lib.rs":          "#[test]\nfn reads_one() { assert_eq!(shim::n(), 1); }\n",
				"base/Cargo.toml":         manifest("base", ""),
				"base/src/lib.rs":         "pub fn n() -> u32 { 1 }\n",
				"vendor/shim/Cargo.toml":  manifest("shim", "[dependencies]\ninner = { path = \"../inner\" }\n"),
				"vendor/shim/src/lib.rs":  "pub fn n() -> u32 { inner::n() }\n",
				"vendor/inner/Cargo.toml": manifest("inner", "[dependencies]\nbase = { path = \"../../base\" }\n"),
				"vendor/inner/src/lib.rs": "pub fn n() -> u32 { base::n() }\n",
			},
			edit: map[string]string{"base/src/lib.rs": "pub fn n() -> u32 { 2 }\n"},
			want: rustimpact.Scope{Packages: []string{"app@0.1.0", "base@0.1.0"}},
		},
		{
			name: "ACrateReachedThroughALinkedPath_IsSelected",
			files: map[string]string{
				"Cargo.toml":             "[workspace]\nmembers = [\"app\", \"base\"]\nexclude = [\"link\", \"vendor\"]\nresolver = \"2\"\n",
				"app/Cargo.toml":         manifest("app", "[dependencies]\nshim = { path = \"../link/shim\" }\n"),
				"app/src/lib.rs":         "",
				"base/Cargo.toml":        manifest("base", ""),
				"base/src/lib.rs":        "pub fn n() -> u32 { 1 }\n",
				"vendor/shim/Cargo.toml": manifest("shim", "[dependencies]\nbase = { path = \"../../base\" }\n"),
				"vendor/shim/src/lib.rs": "pub fn n() -> u32 { base::n() }\n",
			},
			links: map[string]string{"link": "vendor"},
			edit:  map[string]string{"base/src/lib.rs": "pub fn n() -> u32 { 2 }\n"},
			want:  rustimpact.Scope{Packages: []string{"app@0.1.0", "base@0.1.0"}},
		},
		{
			name: "ARootTargetInsideAMember_LeavesThatMemberItsTestData",
			files: map[string]string{
				"Cargo.toml": manifest("app", "[[test]]\nname = \"e2e\"\npath = \"crates/a/tests/e2e.rs\"\n\n"+
					"[workspace]\nmembers = [\"crates/a\"]\n"),
				"src/lib.rs":              "",
				"crates/a/Cargo.toml":     manifest("a", ""),
				"crates/a/src/lib.rs":     "",
				"crates/a/tests/e2e.rs":   "#[test]\nfn e2e() {}\n",
				"crates/a/tests/own.rs":   "#[test]\nfn reads_one() { assert_eq!(include_str!(\"data.txt\"), \"1\\n\"); }\n",
				"crates/a/tests/data.txt": "1\n",
			},
			edit: map[string]string{"crates/a/tests/data.txt": "2\n"},
			want: rustimpact.Scope{Packages: []string{"a@0.1.0", "app@0.1.0"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			files := tt.files
			if files == nil {
				files = cargoWorkspace()
			}
			worktree := plankit.Repo(t, files)
			for link, target := range tt.links {
				if err := os.Symlink(target, filepath.Join(worktree, link)); err != nil {
					t.Fatalf("Symlink() error = %v; want nil", err)
				}
			}
			gitkit.Git(t, worktree, "init", "-q")
			gitkit.Git(t, worktree, "add", "-A")
			gitkit.Git(t, worktree, "commit", "-q", "-m", "base")
			base := gitkit.Git(t, worktree, "rev-parse", "HEAD")
			plankit.WriteTree(t, worktree, tt.edit)

			got, err := rustimpact.DeriveDiff(t.Context(), nil, worktree, ".", base, rustRow, testRules)
			if err != nil {
				t.Fatalf("DeriveDiff() error = %v; want nil", err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("DeriveDiff() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
