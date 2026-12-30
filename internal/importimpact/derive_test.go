// derive_test.go covers the shared derivation through a toy language's reader, over fixture trees on disk.

package importimpact_test

import (
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// toyRow is the row of the toy language: two source extensions, a tool path and a test-file suffix.
var toyRow = langtable.Row{
	Name:  "toy",
	Files: langtable.Files{SourceExtensions: []string{".x", ".y"}, ToolPaths: []string{"out"}},
	Plan:  langtable.Plan{TestFiles: langtable.TestFiles{NameSuffixes: []string{".test.x"}, DirSuffixes: []string{"specs"}}},
}

// toyReader reads the toy language: a line `use <path>` imports the file at path, relative to the importing file.
// A file named config.x forces a whole run, and one named setup.x selects every test file below it.
// The toy's tools write .tmp files and directories that hold a cache.marker file.
type toyReader struct{}

func (toyReader) Imports(file string, source []byte) []string {
	var specifiers []string
	for line := range strings.Lines(string(source)) {
		if used, ok := strings.CutPrefix(strings.TrimSpace(line), "use "); ok {
			specifiers = append(specifiers, path.Join(path.Dir(file), used))
		}
	}
	return specifiers
}

func (toyReader) Resolver(_ string, files []string) func(string) []string {
	return func(specifier string) []string {
		if slices.Contains(files, specifier) {
			return []string{specifier}
		}
		return nil
	}
}

func (toyReader) ForcesWhole(rel string) bool { return path.Base(rel) == "config.x" }

func (toyReader) SelectsBelow(file string) bool { return path.Base(file) == "setup.x" }

func (toyReader) TestSide(row langtable.Row, rel string) bool { return row.IsTestFile(rel) }

func (toyReader) DropsFile(rel string) bool { return path.Ext(rel) == ".tmp" }

func (toyReader) DropsDir(dir string) bool {
	_, err := os.Stat(filepath.Join(dir, "cache.marker"))
	return err == nil
}

// toyTree writes the toy project under the tier directory app and returns the worktree.
func toyTree(t *testing.T) string {
	t.Helper()
	worktree := t.TempDir()
	files := map[string]string{
		"app/lib/core.x":             "",
		"app/lib/shape.y":            "use core.x\n",
		"app/lib/config.x":           "",
		"app/lib/shape.test.x":       "use shape.y\n",
		"app/specs/setup.x":          "",
		"app/specs/helper.x":         "use ../lib/core.x\n",
		"app/specs/area.test.x":      "",
		"app/specs/deep/edge.test.x": "",
		"app/out/core.test.x":        "use ../lib/core.x\n",
		"app/gen/cache.marker":       "",
		"app/gen/core.test.x":        "use ../lib/core.x\n",
	}
	for rel, text := range files {
		file := filepath.Join(worktree, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return worktree
}

// isMarkdown reports whether rel names a Markdown file, which the tests treat as inert.
func isMarkdown(rel string) bool {
	return strings.HasSuffix(rel, ".md")
}

func TestDeriveChanges(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	worktree := toyTree(t)
	tests := []struct {
		name    string
		changed []string
		want    importimpact.Scope
	}{
		{
			name:    "ChangedFile_SelectsTransitiveImporters_NotThoseInToolOutput",
			changed: []string{"app/lib/core.x"},
			want: importimpact.Scope{
				Files:   []string{"lib/shape.test.x"},
				Changes: []importimpact.Change{{File: "app/lib/core.x", Tests: []string{"lib/shape.test.x"}}},
			},
		},
		{
			name:    "SeveralChanges_EachWithTheTestFilesItSelects",
			changed: []string{"app/specs/helper.x", "app/specs/setup.x", "app/lib/shape.y"},
			want: importimpact.Scope{
				Files: []string{"lib/shape.test.x", "specs/area.test.x", "specs/deep/edge.test.x"},
				Changes: []importimpact.Change{
					{File: "app/lib/shape.y", Tests: []string{"lib/shape.test.x"}},
					{File: "app/specs/helper.x"},
					{File: "app/specs/setup.x", Tests: []string{"specs/area.test.x", "specs/deep/edge.test.x"}},
				},
			},
		},
		{
			name:    "ChangeNoTestReaches_NoTestFile",
			changed: []string{"app/specs/helper.x"},
			want:    importimpact.Scope{NoTestFile: true, Changes: []importimpact.Change{{File: "app/specs/helper.x"}}},
		},
		{
			name:    "FileThatSelectsBelow_SelectsEveryTestFileBelowIt_ButNoFileATestDirectoryHolds",
			changed: []string{"app/specs/setup.x"},
			want: importimpact.Scope{
				Files:   []string{"specs/area.test.x", "specs/deep/edge.test.x"},
				Changes: []importimpact.Change{{File: "app/specs/setup.x", Tests: []string{"specs/area.test.x", "specs/deep/edge.test.x"}}},
			},
		},
		{
			name:    "ToolPathsAndReaderDrops_EmptyScope",
			changed: []string{"app/out/core.x", "app/gen/core.x", "app/lib/core.tmp", "docs/readme.md"},
			want:    importimpact.Scope{},
		},
		{
			name:    "ReaderForcesWhole_Whole",
			changed: []string{"app/lib/core.x", "app/lib/config.x"},
			want:    importimpact.Scope{Whole: true, Fallback: "app/lib/config.x forces a whole run"},
		},
		{
			name:    "NonSourcePath_WholeNamingEverySourceExtension",
			changed: []string{"app/build.cfg"},
			want:    importimpact.Scope{Whole: true, Fallback: "app/build.cfg is neither inert nor a .x or .y file"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			noneTracked := func() (map[string]bool, error) { return nil, nil }
			got := importimpact.DeriveChanges(worktree, "app", tt.changed, noneTracked, toyRow, toyReader{}, isMarkdown)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("DeriveChanges(%q) mismatch (-want +got):\n%s", tt.changed, diff)
			}
		})
	}
}
