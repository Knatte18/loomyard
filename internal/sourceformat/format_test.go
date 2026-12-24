// format_test.go covers Format over a temporary worktree.
// It covers the in-process Go formatter and the files rustfmt rewrites.
// It covers the notes a missing, undeclared or failed formatting program leaves.

package sourceformat_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/sourceformat"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

const (
	misformattedGo = "package p\nfunc  F( ) {}\n"
	formattedGo    = "package p\n\nfunc F() {}\n"
)

func TestFormat(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	ruffPath := ".venv/bin/ruff"
	if runtime.GOOS == "windows" {
		ruffPath = ".venv/Scripts/ruff.exe"
	}
	tests := []struct {
		name string
		// program is one the case runs from PATH; without it there, the case is skipped.
		program string
		// files are the worktree's files by slash path, with their content.
		files   map[string]string
		request []string
		// wantRewritten are the files Format reports rewritten.
		wantRewritten []string
		// wantNotePrefixes open the notes Format returns, one per note, in order.
		wantNotePrefixes []string
		// wantFiles are files and the content they hold after the call.
		wantFiles map[string]string
	}{
		{
			name:          "GoFiles_RewritesOnlyTheMisformattedOne",
			files:         map[string]string{"a.go": misformattedGo, "sub/b.go": formattedGo},
			request:       []string{"a.go", "sub/b.go"},
			wantRewritten: []string{"a.go"},
			wantFiles:     map[string]string{"a.go": formattedGo, "sub/b.go": formattedGo},
		},
		{
			name:      "FilesUnderTestdata_AreFixturesLeftAsTheyAre",
			files:     map[string]string{"sub/testdata/a.go": misformattedGo, "sub/testdata/a.rs": "fn  f( ) {}\n"},
			request:   []string{"sub/testdata/a.go", "sub/testdata/a.rs"},
			wantFiles: map[string]string{"sub/testdata/a.go": misformattedGo, "sub/testdata/a.rs": "fn  f( ) {}\n"},
		},
		{
			name:             "GoFileThatDoesNotParse_IsLeftWithANote",
			files:            map[string]string{"a.go": "package\n"},
			request:          []string{"a.go"},
			wantNotePrefixes: []string{"a.go does not parse, so it was left as it is"},
			wantFiles:        map[string]string{"a.go": "package\n"},
		},
		{
			name:             "PythonFile_WithNoRuffInTheVenv_IsSkippedWithANote",
			files:            map[string]string{"a.py": "x=1\n"},
			request:          []string{"a.py"},
			wantNotePrefixes: []string{"python: " + ruffPath + " is absent, so no python file was formatted"},
			wantFiles:        map[string]string{"a.py": "x=1\n"},
		},
		{
			name:      "TypeScriptFile_WhoseManifestDeclaresNoFormatter_IsLeftSilently",
			files:     map[string]string{"package.json": `{"devDependencies": {"vitest": "1.0.0"}}`, "a.ts": "let x=1\n"},
			request:   []string{"a.ts"},
			wantFiles: map[string]string{"a.ts": "let x=1\n"},
		},
		{
			name:    "TypeScriptFile_WhoseDeclaredPrettierIsAbsent_IsSkippedWithANote",
			files:   map[string]string{"package.json": `{"devDependencies": {"prettier": "3.0.0"}}`, "a.ts": "let x=1\n"},
			request: []string{"a.ts"},
			wantNotePrefixes: []string{
				"typescript: package.json declares prettier but node_modules/.bin/prettier is absent, so no typescript file was formatted",
			},
			wantFiles: map[string]string{"a.ts": "let x=1\n"},
		},
		{
			name:    "RustFiles_RewritesOnlyTheGivenOnes_UnderTheNearestConfig",
			program: "rustfmt",
			files: map[string]string{
				"lib.rs":           "mod algo;\nfn  f( ) {}\n",
				"algo.rs":          "fn  g( ) {}\n",
				"sub/rustfmt.toml": "hard_tabs = true\n",
				"sub/a.rs":         "fn h() {\nlet x = 1;\n}\n",
				"bad.rs":           "fn (\n",
			},
			request:          []string{"lib.rs", "sub/a.rs", "bad.rs"},
			wantRewritten:    []string{"lib.rs", "sub/a.rs"},
			wantNotePrefixes: []string{"rust: rustfmt failed on bad.rs, so it was left as it is"},
			wantFiles: map[string]string{
				"lib.rs":   "mod algo;\nfn f() {}\n",
				"algo.rs":  "fn  g( ) {}\n",
				"sub/a.rs": "fn h() {\n\tlet x = 1;\n}\n",
				"bad.rs":   "fn (\n",
			},
		},
		{
			name:      "FileNoRowHolds_AndAMissingFile_AreLeftAlone",
			files:     map[string]string{"notes.txt": "x  y\n"},
			request:   []string{"notes.txt", "gone.go"},
			wantFiles: map[string]string{"notes.txt": "x  y\n"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.program != "" {
				if _, err := exec.LookPath(tt.program); err != nil {
					t.Skip(tt.program + " is not on PATH")
				}
			}
			root := t.TempDir()
			for name, content := range tt.files {
				full := filepath.Join(root, filepath.FromSlash(name))
				if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
					t.Fatalf("MkdirAll: %v", err)
				}
				if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
					t.Fatalf("WriteFile(%s): %v", name, err)
				}
			}

			outcome := sourceformat.Format(context.Background(), sourceformat.Request{Root: root, Files: tt.request, Languages: langtable.Shipped()})

			if !slices.Equal(outcome.Rewritten, tt.wantRewritten) {
				t.Errorf("Format(%v).Rewritten = %v; want %v", tt.request, outcome.Rewritten, tt.wantRewritten)
			}
			if len(outcome.Notes) != len(tt.wantNotePrefixes) {
				t.Fatalf("Format(%v).Notes = %q; want %d notes opening %q", tt.request, outcome.Notes, len(tt.wantNotePrefixes), tt.wantNotePrefixes)
			}
			for i, prefix := range tt.wantNotePrefixes {
				// A parse note is matched whole: it must not go on to quote the parser.
				if !strings.HasPrefix(outcome.Notes[i], prefix) || (strings.Contains(prefix, "does not parse") && outcome.Notes[i] != prefix) {
					t.Errorf("Format(%v).Notes[%d] = %q; want it to open %q", tt.request, i, outcome.Notes[i], prefix)
				}
			}
			for name, want := range tt.wantFiles {
				got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
				if err != nil {
					t.Fatalf("ReadFile(%s): %v", name, err)
				}
				if string(got) != want {
					t.Errorf("%s after Format = %q; want %q", name, got, want)
				}
			}
		})
	}
}
