// rustfmt_test.go covers how the rustfmt formatter kind groups files by the edition their crate manifests name.

package sourceformat

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestRustfmtEditionRuns(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	edition := func(edition string, files ...string) toolRun {
		return toolRun{args: []string{"--edition", edition}, files: files}
	}
	tests := []struct {
		name string
		// manifests are the text of each Cargo.toml, by its directory.
		manifests map[string]string
		files     []string
		want      []toolRun
	}{
		{
			name:      "APackageEdition_CoversTheFilesBelowIt",
			manifests: map[string]string{".": "[package]\nname = \"app\"\nedition = \"2021\"\n"},
			files:     []string{"build.rs", "src/a/b.rs"},
			want:      []toolRun{edition("2021", "build.rs", "src/a/b.rs")},
		},
		{
			name: "AVirtualWorkspace_TakesEachMembersOwnEdition",
			manifests: map[string]string{
				".": "[workspace]\nmembers = [\"a\", \"b\"]\n",
				"a": "[package]\nedition = \"2021\"\n",
				"b": "[package]\nedition = \"2018\"\n",
			},
			files: []string{"a/src/lib.rs", "b/src/lib.rs", "a/src/x.rs"},
			want:  []toolRun{edition("2021", "a/src/lib.rs", "a/src/x.rs"), edition("2018", "b/src/lib.rs")},
		},
		{
			name: "AMembersEdition_BeatsTheRootPackages",
			manifests: map[string]string{
				".": "[package]\nedition = \"2024\"\n\n[workspace]\nmembers = [\"a\"]\n",
				"a": "[package]\nedition = \"2021\"\n",
			},
			files: []string{"src/lib.rs", "a/src/lib.rs"},
			want:  []toolRun{edition("2024", "src/lib.rs"), edition("2021", "a/src/lib.rs")},
		},
		{
			name: "AnInheritedEdition_IsTheRootWorkspacePackages",
			manifests: map[string]string{
				".": "[workspace]\nmembers = [\"a\"]\n\n[workspace.package]\n  edition = '2024'\n",
				"a": "[package]\nedition.workspace = true\n",
			},
			files: []string{"a/src/lib.rs", "tools.rs"},
			want:  []toolRun{edition("2024", "a/src/lib.rs", "tools.rs")},
		},
		{
			name:      "AManifestWithNoEdition_AndAnInheritedOneNobodySets_NameNone",
			manifests: map[string]string{".": "[workspace]\n", "a": "[package]\nname = \"a\"\n", "b": "[package]\nedition = { workspace = true }\n"},
			files:     []string{"a/lib.rs", "b/lib.rs"},
			want:      []toolRun{{files: []string{"a/lib.rs", "b/lib.rs"}}},
		},
		{
			name:  "NoManifest",
			files: []string{"src/lib.rs"},
			want:  []toolRun{{files: []string{"src/lib.rs"}}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for dir, manifest := range tt.manifests {
				full := filepath.Join(root, dir)
				if err := os.MkdirAll(full, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(full, cargoManifestName), []byte(manifest), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if got := rustfmtEditionRuns(root, tt.files); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("rustfmtEditionRuns(%q) = %v; want %v", tt.files, got, tt.want)
			}
		})
	}
}
