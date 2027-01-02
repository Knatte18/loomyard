// rustfmt_integration_test.go holds Format over Cargo crates to what a real `cargo fmt` leaves of the same files.

package sourceformat_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/sourceformat"
	"github.com/Knatte18/loomyard/internal/testkit/execkit"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//lym:watch internal/sourceformat/*.go internal/langtable/*
func TestFormat_LeavesRustFilesAsCargoFmtDoes(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	for _, program := range []string{"cargo", "rustfmt"} {
		if _, err := exec.LookPath(program); err != nil {
			t.Skip(program + " is not on PATH")
		}
	}
	const misformatted = "fn  f( ) {}\n"
	tests := []struct {
		name string
		// files are the worktree's files by slash path, with their content.
		files map[string]string
		// workspace is the directory `cargo fmt` runs in.
		workspace string
		request   []string
		// wantRewritten are the files of the request Format reports rewritten.
		wantRewritten []string
		// wantNotes are the notes Format returns; `cargo fmt` fails where there are any.
		wantNotes []string
	}{
		{
			name: "AWorkspaceInASubfolder_GivesItsMembersTheEditionTheyInherit",
			files: map[string]string{
				"backend/Cargo.toml":               "[workspace]\nmembers = [\"crates/a\"]\nresolver = \"2\"\n\n[workspace.package]\nedition = \"2024\"\n",
				"backend/crates/a/Cargo.toml":      "[package]\nname = \"a\"\nversion = \"0.1.0\"\nedition.workspace = true\n",
				"backend/crates/a/src/lib.rs":      "use std::{collections::HashMap, fmt};\npub async fn  run( ) {}\n",
				"backend/crates/a/src/bin/tool.rs": "use x::{a10, a9};\nfn  main( ) {}\n",
			},
			workspace:     "backend",
			request:       []string{"backend/crates/a/src/lib.rs", "backend/crates/a/src/bin/tool.rs"},
			wantRewritten: []string{"backend/crates/a/src/lib.rs", "backend/crates/a/src/bin/tool.rs"},
		},
		{
			name: "AModuleSkippedByItsDeclaration_AndFilesNoModuleDeclares_AreLeft",
			files: map[string]string{
				"Cargo.toml":      "[package]\nname = \"app\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
				"src/lib.rs":      "#[rustfmt::skip]\nmod table;\nmod plain;\ninclude!(\"fragment.rs\");\nfn  g( ) {}\n",
				"src/table.rs":    "pub const T: [u8; 4] = [1,0,\n                        0,1];\n",
				"src/plain.rs":    misformatted,
				"src/fragment.rs": misformatted,
				"src/orphan.rs":   misformatted,
			},
			workspace:     ".",
			request:       []string{"src/lib.rs", "src/table.rs", "src/plain.rs", "src/fragment.rs", "src/orphan.rs"},
			wantRewritten: []string{"src/lib.rs", "src/plain.rs"},
		},
		{
			name: "EachCrate_GetsItsOwnEditionAndTheConfigOfItsRootFile",
			files: map[string]string{
				"Cargo.toml":              "[package]\nname = \"app\"\nversion = \"0.1.0\"\n\n[workspace]\nmembers = [\"b\"]\n",
				"rustfmt.toml":            "edition = \"2021\"\n",
				"src/lib.rs":              "mod deep;\nuse x::{a10, a9, B, c};\n",
				"src/deep/mod.rs":         "fn h() {\nlet x = 1;\n}\n",
				"src/deep/rustfmt.toml":   "hard_tabs = true\n",
				"b/Cargo.toml":            "[package]\nname = \"b\"\nversion = \"0.1.0\"\nedition = \"2024\"\n",
				"b/rustfmt.toml":          "hard_tabs = true\n",
				"b/src/lib.rs":            "mod unasked;\nuse x::{a10, a9, B, c};\nasync fn h() {\nlet x = 1;\n}\n",
				"b/src/unasked.rs":        misformatted,
				"b/tests/it.rs":           misformatted,
				"b/tests/ui/a_fixture.rs": misformatted,
			},
			workspace:     ".",
			request:       []string{"src/lib.rs", "src/deep/mod.rs", "b/src/lib.rs", "b/tests/it.rs", "b/tests/ui/a_fixture.rs"},
			wantRewritten: []string{"src/lib.rs", "src/deep/mod.rs", "b/src/lib.rs", "b/tests/it.rs"},
		},
		{
			name: "ACrateThatDoesNotParse_IsLeftWithANote_AndTheOthersAreFormatted",
			files: map[string]string{
				"Cargo.toml":      "[workspace]\nmembers = [\"a\", \"b\"]\nresolver = \"2\"\n",
				"a/Cargo.toml":    "[package]\nname = \"a\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
				"a/src/lib.rs":    "mod broken;\nfn  f( ) {}\n",
				"a/src/broken.rs": "fn (\n",
				"b/Cargo.toml":    "[package]\nname = \"b\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
				"b/src/lib.rs":    misformatted,
			},
			workspace:     ".",
			request:       []string{"a/src/lib.rs", "a/src/broken.rs", "b/src/lib.rs"},
			wantRewritten: []string{"b/src/lib.rs"},
			wantNotes:     []string{"rust: rustfmt failed on the crate of a/src/lib.rs, so the files only that crate reads were left as they are"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			oracle, root := t.TempDir(), t.TempDir()
			filekit.WriteTree(t, oracle, tt.files)
			filekit.WriteTree(t, root, tt.files)
			cargoFmt := execkit.Command("cargo", "fmt", "--all")
			cargoFmt.Dir = filepath.Join(oracle, tt.workspace)
			if output, err := cargoFmt.CombinedOutput(); (err != nil) != (len(tt.wantNotes) > 0) {
				t.Fatalf("cargo fmt = error %v; want one only where a note is expected; output:\n%s", err, output)
			}

			outcome := sourceformat.Format(t.Context(), sourceformat.Request{Root: root, Files: tt.request, Languages: langtable.Shipped()})

			if !slices.Equal(outcome.Rewritten, tt.wantRewritten) {
				t.Errorf("Format(%v).Rewritten = %v; want %v", tt.request, outcome.Rewritten, tt.wantRewritten)
			}
			if !slices.Equal(outcome.Notes, tt.wantNotes) {
				t.Errorf("Format(%v).Notes = %q; want %q", tt.request, outcome.Notes, tt.wantNotes)
			}
			for name, before := range tt.files {
				got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
				if err != nil {
					t.Fatal(err)
				}
				want := before
				if slices.Contains(tt.request, name) {
					formatted, err := os.ReadFile(filepath.Join(oracle, filepath.FromSlash(name)))
					if err != nil {
						t.Fatal(err)
					}
					want = string(formatted)
				}
				if string(got) != want {
					t.Errorf("%s after Format = %q; want %q", name, got, want)
				}
			}
		})
	}
}
