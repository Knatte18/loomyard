// verbs_test.go covers the four queries' answer paths and the file rewrites of move and reencode.
// Each test works in a fixture repository under t.TempDir().
// Its golden tests check glyphs' JSON and --text output byte for byte against the facade's own rendering.
// The queries read files, the rewrites stay under that directory and nothing here spawns a process, so it is tier 0.

package quarrycli

import (
	"bytes"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/quarry/quarry"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writeFixtureRepo writes files, keyed by repository-relative path, under a fresh t.TempDir().
// It returns that directory's absolute path.
func writeFixtureRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		full := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) failed: %v", filepath.Dir(full), err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) failed: %v", full, err)
		}
	}
	return root
}

func TestCommand_EachVerb_Answers(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := writeFixtureRepo(t, map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n\ntype T struct{}\n"})
	sub := filepath.Join(root, "sub")
	linked := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(root, linked); err != nil {
		t.Fatalf("linking %q to %q failed: %v", linked, root, err)
	}

	tests := []struct {
		name      string
		args      []string
		wantExit0 bool
		// sameAs, when set, is a second call that must print the same answer.
		sameAs []string
	}{
		{"toc", []string{"toc", "sub"}, true, nil},
		{"glyphs", []string{"glyphs", "sub"}, true, nil},
		{"resolve", []string{"resolve", "sub#Foo"}, true, nil},
		{"expand a type glyph", []string{"expand", "sub#T"}, true, nil},
		// A directory is not a type, so expand answers not_found for it.
		{"expand a directory", []string{"expand", "sub"}, false, nil},
		{"toc of an absolute path", []string{"toc", sub}, true, []string{"toc", "sub"}},
		{"glyphs of an absolute path", []string{"glyphs", sub}, true, []string{"glyphs", "sub"}},
		{"glyphs of the absolute root", []string{"glyphs", root}, true, []string{"glyphs", "."}},
		{"glyphs of an absolute path through a link", []string{"glyphs", filepath.Join(linked, "sub")}, true, []string{"glyphs", "sub"}},
		{"resolve an absolute glyph", []string{"resolve", sub + "#Foo"}, true, []string{"resolve", "sub#Foo"}},
		{"expand an absolute glyph", []string{"expand", sub + "#T"}, true, []string{"expand", "sub#T"}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			exitCode := clihelp.ExecuteIn(Command(), root, &out, tt.args)

			if !tt.wantExit0 {
				if exitCode == 0 {
					t.Errorf("ExecuteIn(%v) = 0; want non-zero for a non-type target", tt.args)
				}
				return
			}

			if exitCode != 0 {
				t.Fatalf("ExecuteIn(%v) = %d; want 0; output: %s", tt.args, exitCode, out.String())
			}

			var payload map[string]any
			if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
				t.Fatalf("ExecuteIn(%v) output is not valid JSON: %v; got: %q", tt.args, err, out.String())
			}

			if tt.sameAs == nil {
				return
			}
			var want bytes.Buffer
			clihelp.ExecuteIn(Command(), root, &want, tt.sameAs)
			if out.String() != want.String() {
				t.Errorf("ExecuteIn(%v) output = %q; want that of %v: %q", tt.args, out.String(), tt.sameAs, want.String())
			}
		})
	}
}

// decodeDocuments decodes every JSON document in out, in order.
func decodeDocuments(t *testing.T, out string) []map[string]any {
	t.Helper()
	dec := json.NewDecoder(strings.NewReader(out))
	var docs []map[string]any
	for dec.More() {
		var doc map[string]any
		if err := dec.Decode(&doc); err != nil {
			t.Fatalf("output is not a stream of JSON documents: %v; got: %q", err, out)
		}
		docs = append(docs, doc)
	}
	return docs
}

func TestCommand_Resolve_PerGlyphAnswers(t *testing.T) {
	tiergate.Require(t, 0)
	root := writeFixtureRepo(t, map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"})

	t.Run("not_found", func(t *testing.T) {
		args := []string{"resolve", "sub#Foo", "sub#Missing"}
		var out bytes.Buffer
		if exitCode := clihelp.ExecuteIn(Command(), root, &out, args); exitCode != 1 {
			t.Fatalf("ExecuteIn(%v) = %d; want 1; output: %s", args, exitCode, out.String())
		}

		docs := decodeDocuments(t, out.String())
		if len(docs) != 2 {
			t.Fatalf("ExecuteIn(%v) printed %d documents; want 2; got: %q", args, len(docs), out.String())
		}
		if docs[1]["status"] != "not_found" {
			t.Errorf("second document status = %v; want not_found", docs[1]["status"])
		}
		for i, doc := range docs {
			if _, has := doc["ok"]; has {
				t.Errorf("document %d carries an ok key; got: %v", i, doc)
			}
		}

		repo, err := quarry.Open(root)
		if err != nil {
			t.Fatalf("quarry.Open(%q) failed: %v", root, err)
		}
		results, err := repo.Resolve(args[1:])
		if err != nil {
			t.Fatalf("repo.Resolve failed: %v", err)
		}
		var want []byte
		for _, r := range results {
			data, err := quarry.RenderResolveJSON(r)
			if err != nil {
				t.Fatalf("quarry.RenderResolveJSON failed: %v", err)
			}
			want = append(want, data...)
		}
		if !bytes.Equal(out.Bytes(), want) {
			t.Errorf("output = %q; want byte-identical to facade rendering %q", out.String(), string(want))
		}
	})

	t.Run("grammar_rejection", func(t *testing.T) {
		args := []string{"resolve", "sub#Foo", "sub##Foo"}
		var out bytes.Buffer
		if exitCode := clihelp.ExecuteIn(Command(), root, &out, args); exitCode != 1 {
			t.Fatalf("ExecuteIn(%v) = %d; want 1; output: %s", args, exitCode, out.String())
		}

		docs := decodeDocuments(t, out.String())
		if len(docs) != 2 {
			t.Fatalf("ExecuteIn(%v) printed %d documents; want 2; got: %q", args, len(docs), out.String())
		}
		for _, key := range []string{"error", "reason"} {
			if _, has := docs[1][key]; !has {
				t.Errorf("second document missing %q key; got: %v", key, docs[1])
			}
		}
		if _, has := docs[1]["status"]; has {
			t.Errorf("second document carries a status key; got: %v", docs[1])
		}
		for i, doc := range docs {
			if _, has := doc["ok"]; has {
				t.Errorf("document %d carries an ok key; got: %v", i, doc)
			}
		}
	})

	t.Run("all_found", func(t *testing.T) {
		args := []string{"resolve", "sub#Foo", "sub#Foo"}
		var out bytes.Buffer
		if exitCode := clihelp.ExecuteIn(Command(), root, &out, args); exitCode != 0 {
			t.Fatalf("ExecuteIn(%v) = %d; want 0; output: %s", args, exitCode, out.String())
		}

		docs := decodeDocuments(t, out.String())
		if len(docs) != 2 {
			t.Fatalf("ExecuteIn(%v) printed %d documents; want 2; got: %q", args, len(docs), out.String())
		}
		for i, doc := range docs {
			if doc["status"] != "found" {
				t.Errorf("document %d status = %v; want found", i, doc["status"])
			}
		}
	})
}

func TestCommand_Glyphs_GoldenAgainstFacade(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The glyphs verb exists to guarantee that the facade's rendering is copied verbatim.
	root := writeFixtureRepo(t, map[string]string{
		"sub/a.go": "package sub\n\nfunc Foo() {}\n\nfunc Bar() {}\n",
	})

	tests := []struct {
		name   string
		args   []string
		render func(t *testing.T, answer quarry.GlyphsAnswer) string
	}{
		{"json", []string{"glyphs", "sub"}, func(t *testing.T, answer quarry.GlyphsAnswer) string {
			data, err := quarry.RenderGlyphsJSON(answer)
			if err != nil {
				t.Fatalf("quarry.RenderGlyphsJSON(...) failed: %v", err)
			}
			return string(data)
		}},
		{"text", []string{"glyphs", "--text", "sub"}, func(t *testing.T, answer quarry.GlyphsAnswer) string {
			return quarry.RenderGlyphsText(answer)
		}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			exitCode := clihelp.ExecuteIn(Command(), root, &out, tt.args)
			if exitCode != 0 {
				t.Fatalf("ExecuteIn(%v) = %d; want 0; output: %s", tt.args, exitCode, out.String())
			}

			repo, err := quarry.Open(root)
			if err != nil {
				t.Fatalf("quarry.Open(%q) failed: %v", root, err)
			}
			answer, err := repo.Glyphs("sub")
			if err != nil {
				t.Fatalf("repo.Glyphs(%q) failed: %v", "sub", err)
			}
			want := tt.render(t, answer)

			if out.String() != want {
				t.Errorf("ExecuteIn(%v) output = %q; want byte-identical to facade rendering %q", tt.args, out.String(), want)
			}
		})
	}
}

func TestCommand_GlyphsText_EmptyAnswer(t *testing.T) {
	tiergate.Require(t, 0)
	// The directory holds no symbols and no incomplete files.
	root := writeFixtureRepo(t, map[string]string{"docs/notes.txt": "just prose\n"})

	var out bytes.Buffer
	exitCode := clihelp.ExecuteIn(Command(), root, &out, []string{"glyphs", "--text", "docs"})
	if exitCode != 0 {
		t.Fatalf("ExecuteIn(glyphs --text docs) = %d; want 0; output: %s", exitCode, out.String())
	}
	if out.Len() != 0 {
		t.Errorf("ExecuteIn(glyphs --text docs) wrote %q; want zero bytes", out.String())
	}
}

func TestCommand_GlyphsText_TestFileFilter(t *testing.T) {
	tiergate.Require(t, 0)
	root := writeFixtureRepo(t, map[string]string{
		"sub/a.go":      "package sub\n\nfunc Prod() {}\n",
		"sub/a_test.go": "package sub\n\nfunc Check() {}\n",
	})

	var out bytes.Buffer
	exitCode := clihelp.ExecuteIn(Command(), root, &out, []string{"glyphs", "--text", "sub"})
	if exitCode != 0 {
		t.Fatalf("ExecuteIn(glyphs --text sub) = %d; want 0; output: %s", exitCode, out.String())
	}

	// Each symbol is one line carrying its own file path.
	// A line's id is its last field, so the lines are selected by id, never by substring.
	lineByID := map[string][]string{}
	var kept []string
	for _, line := range strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n") {
		fields := strings.Fields(line)
		if len(fields) > 0 {
			id := fields[len(fields)-1]
			lineByID[id] = append(lineByID[id], line)
		}
		if !strings.Contains(line, "_test.go") {
			kept = append(kept, line)
		}
	}

	checkLines, prodLines := lineByID["sub#Check"], lineByID["sub#Prod"]
	if len(checkLines) != 1 || len(prodLines) != 1 {
		t.Fatalf("got %d sub#Check and %d sub#Prod lines; want exactly one each; output: %q", len(checkLines), len(prodLines), out.String())
	}
	if !strings.Contains(checkLines[0], "_test.go") {
		t.Errorf("line for the test-file function lacks _test.go: %q", checkLines[0])
	}
	if strings.Contains(prodLines[0], "_test.go") {
		t.Errorf("line for the non-test function contains _test.go: %q", prodLines[0])
	}
	if len(kept) != 1 || kept[0] != prodLines[0] {
		t.Errorf("lines left after dropping _test.go = %q; want exactly the sub#Prod line %q", kept, prodLines[0])
	}
}

// hubFiles returns the files that make the fixture a hub, with a checkout called name holding a legacy file.
// The hub also holds the worktree w and the records of its Bolt checkout.
func hubFiles(name string) map[string]string {
	return map[string]string{
		"w/.keep":                          "",
		lymcwd.BoltDirName + "/_lym/.keep": "",
		name + "/.git/HEAD":                "ref: refs/heads/main\n",
		name + "/.git/objects/.keep":       "",
		name + "/.git/refs/.keep":          "",
		name + "/notes.md":                 "caf\xe9",
	}
}

func TestCommand_MoveAndReencode_RewriteFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const twoFuncs = "package sub\n\n// Foo does.\nfunc Foo() {}\n\nfunc Bar() {}\n"
	const oneFunc = "package sub\n\nfunc Baz() {}\n"
	const grouped = "package sub\n\nconst (\n\tA = 1\n\tB = 2\n)\n\nvar x, y = 1, 2\n\ntype R interface {\n\tRead()\n}\n"
	// The records sibling of the worktree w, as a path from the fixture's root.
	sibling := fabricengine.RecordsWorktreePath(&lymcwd.Location{}, "w")

	tests := []struct {
		name string
		// source replaces sub/a.go's content when set.
		source string
		// files are further files of the fixture, keyed by path from its root.
		files map[string]string
		// link, when set, is a symbolic link made in the fixture and the file beside it that it names.
		link [2]string
		// hard makes link a hard link to the named file instead.
		hard bool
		// scratch makes .scratch a link to a directory outside the fixture.
		scratch bool
		// scratchFiles are files under the .scratch link, keyed by path from the link.
		scratchFiles map[string]string
		// dir is the directory the command runs in, from the fixture's root.
		dir  string
		args []string
		// absolute is how many arguments after the verb are made absolute under the fixture's root.
		absolute  int
		wantFiles map[string]string
		wantExit  int
		// wantAbsent is a path the move must not create.
		wantAbsent string
	}{
		{
			name: "GlyphToNewFile",
			args: []string{"move", "sub#Foo", "sub/foo.go"},
			wantFiles: map[string]string{
				"sub/a.go":   "package sub\n\nfunc Bar() {}\n",
				"sub/c.go":   oneFunc,
				"sub/foo.go": "// Foo does.\nfunc Foo() {}\n",
			},
		},
		{
			name:     "AbsoluteGlyphToAbsoluteNewFileUnderScratchLink",
			scratch:  true,
			args:     []string{"move", "sub#Foo", ".scratch/dropped.go"},
			absolute: 2,
			wantFiles: map[string]string{
				"sub/a.go":            "package sub\n\nfunc Bar() {}\n",
				".scratch/dropped.go": "// Foo does.\nfunc Foo() {}\n",
			},
		},
		{
			name:     "AbsoluteSpanBeforeAbsoluteLine",
			args:     []string{"move", "sub/a.go:6-6", "sub/c.go:3"},
			absolute: 2,
			wantFiles: map[string]string{
				"sub/a.go": "package sub\n\n// Foo does.\nfunc Foo() {}\n",
				"sub/c.go": "package sub\n\nfunc Bar() {}\n\nfunc Baz() {}\n",
			},
		},
		{
			name: "SpanBeforeLine",
			args: []string{"move", "sub/a.go:6-6", "sub/c.go:3"},
			wantFiles: map[string]string{
				"sub/a.go": "package sub\n\n// Foo does.\nfunc Foo() {}\n",
				"sub/c.go": "package sub\n\nfunc Bar() {}\n\nfunc Baz() {}\n",
			},
		},
		{
			name: "SpanWithinFile",
			args: []string{"move", "sub/a.go:3-4", "sub/a.go"},
			wantFiles: map[string]string{
				"sub/a.go": "package sub\n\nfunc Bar() {}\n\n// Foo does.\nfunc Foo() {}\n",
				"sub/c.go": oneFunc,
			},
		},
		{
			name:      "MissingGlyphRefused",
			args:      []string{"move", "sub#Missing", "sub/c.go"},
			wantFiles: map[string]string{"sub/a.go": twoFuncs, "sub/c.go": oneFunc},
			wantExit:  1,
		},
		{
			name:      "DestinationOutsideRepositoryRefused",
			args:      []string{"move", "sub/a.go:3-4", "../escape.go"},
			wantFiles: map[string]string{"sub/a.go": twoFuncs, "sub/c.go": oneFunc},
			wantExit:  1,
		},
		{
			name:    "SpanToNewFileUnderScratchLink",
			scratch: true,
			args:    []string{"move", "sub/a.go:3-4", ".scratch/dropped.go"},
			wantFiles: map[string]string{
				"sub/a.go":            "package sub\n\nfunc Bar() {}\n",
				".scratch/dropped.go": "// Foo does.\nfunc Foo() {}\n",
			},
		},
		{
			name:         "SpanFromScratchLink",
			scratch:      true,
			scratchFiles: map[string]string{"held.go": twoFuncs},
			args:         []string{"move", ".scratch/held.go:3-4", "sub/c.go"},
			wantFiles: map[string]string{
				".scratch/held.go": "package sub\n\nfunc Bar() {}\n",
				"sub/c.go":         "package sub\n\nfunc Baz() {}\n\n// Foo does.\nfunc Foo() {}\n",
			},
		},
		{
			name:         "SpanWithinFileUnderScratchLink",
			scratch:      true,
			scratchFiles: map[string]string{"held.go": twoFuncs},
			args:         []string{"move", ".scratch/held.go:3-4", ".scratch/held.go"},
			wantFiles: map[string]string{
				".scratch/held.go": "package sub\n\nfunc Bar() {}\n\n// Foo does.\nfunc Foo() {}\n",
			},
		},
		{
			name:         "GlyphBelowScratchLink",
			files:        map[string]string{".gitignore": ".scratch/\n"},
			scratch:      true,
			scratchFiles: map[string]string{"trial/held.go": twoFuncs},
			args:         []string{"move", ".scratch/trial#Foo", "sub/c.go"},
			wantFiles: map[string]string{
				".scratch/trial/held.go": "package sub\n\nfunc Bar() {}\n",
				"sub/c.go":               "package sub\n\nfunc Baz() {}\n\n// Foo does.\nfunc Foo() {}\n",
			},
		},
		{
			name:         "GlyphDirectlyInScratchLinkRefused",
			scratch:      true,
			scratchFiles: map[string]string{"held.go": twoFuncs},
			args:         []string{"move", ".scratch#Foo", "sub/c.go"},
			wantFiles:    map[string]string{".scratch/held.go": twoFuncs, "sub/c.go": oneFunc},
			wantExit:     1,
		},
		{
			name: "SpanToLinkOfItsOwnFile",
			link: [2]string{"sub/link.go", "a.go"},
			args: []string{"move", "sub/a.go:3-4", "sub/link.go"},
			wantFiles: map[string]string{
				"sub/a.go": "package sub\n\nfunc Bar() {}\n\n// Foo does.\nfunc Foo() {}\n",
			},
		},
		{
			name: "SpanToLinkOfAnotherFile",
			link: [2]string{"sub/link.go", "c.go"},
			args: []string{"move", "sub/a.go:3-4", "sub/link.go"},
			wantFiles: map[string]string{
				"sub/a.go": "package sub\n\nfunc Bar() {}\n",
				"sub/c.go": "package sub\n\nfunc Baz() {}\n\n// Foo does.\nfunc Foo() {}\n",
			},
		},
		{
			name: "SpanToHardLinkOfItsOwnFile",
			link: [2]string{"sub/link.go", "a.go"},
			hard: true,
			args: []string{"move", "sub/a.go:3-4", "sub/link.go"},
			wantFiles: map[string]string{
				"sub/a.go":    "package sub\n\nfunc Bar() {}\n\n// Foo does.\nfunc Foo() {}\n",
				"sub/link.go": "package sub\n\nfunc Bar() {}\n\n// Foo does.\nfunc Foo() {}\n",
			},
		},
		{
			name:       "LinkToMissingFileRefused",
			link:       [2]string{"sub/link.go", "new.go"},
			args:       []string{"move", "sub/a.go:3-4", "sub/link.go"},
			wantFiles:  map[string]string{"sub/a.go": twoFuncs, "sub/c.go": oneFunc},
			wantExit:   1,
			wantAbsent: "sub/new.go",
		},
		{
			name:      "SelfGlyphRefused",
			args:      []string{"move", "sub#", "sub/c.go"},
			wantFiles: map[string]string{"sub/a.go": twoFuncs, "sub/c.go": oneFunc},
			wantExit:  1,
		},
		{
			name:      "GroupedMemberRefused",
			source:    grouped,
			args:      []string{"move", "sub#B", "sub/c.go"},
			wantFiles: map[string]string{"sub/a.go": grouped, "sub/c.go": oneFunc},
			wantExit:  1,
		},
		{
			name:      "OneNameOfMultiNameSpecRefused",
			source:    grouped,
			args:      []string{"move", "sub#y", "sub/c.go"},
			wantFiles: map[string]string{"sub/a.go": grouped, "sub/c.go": oneFunc},
			wantExit:  1,
		},
		{
			name:   "GlyphWithMembers",
			source: grouped,
			args:   []string{"move", "sub#R", "sub/r.go"},
			wantFiles: map[string]string{
				"sub/r.go": "type R interface {\n\tRead()\n}\n",
			},
		},
		{
			name:       "RefusedSpanCreatesNoDirectory",
			args:       []string{"move", "sub/a.go:9-12", "new/dir/x.go"},
			wantFiles:  map[string]string{"sub/a.go": twoFuncs, "sub/c.go": oneFunc},
			wantExit:   1,
			wantAbsent: "new",
		},
		{
			name:       "DestinationSpanRefused",
			args:       []string{"move", "sub/a.go:3-4", "sub/c.go:3-5"},
			wantFiles:  map[string]string{"sub/a.go": twoFuncs, "sub/c.go": oneFunc},
			wantExit:   1,
			wantAbsent: "sub/c.go:3-5",
		},
		{
			name:      "DestinationLineZeroRefused",
			args:      []string{"move", "sub/a.go:3-4", "sub/c.go:0"},
			wantFiles: map[string]string{"sub/a.go": twoFuncs, "sub/c.go": oneFunc},
			wantExit:  1,
		},
		{
			name:      "ReencodeKeepsMixedLineEndings",
			source:    "// caf\xe9\r\n// na\xefve\n\n// end",
			args:      []string{"reencode", "sub/a.go", "--from", "ISO-8859-1"},
			wantFiles: map[string]string{"sub/a.go": "// café\r\n// naïve\n\n// end", "sub/c.go": oneFunc},
		},
		{
			name:      "ReencodeOfAbsolutePath",
			source:    "// caf\xe9\n",
			args:      []string{"reencode", "sub/a.go", "--from", "iso-8859-1"},
			absolute:  1,
			wantFiles: map[string]string{"sub/a.go": "// café\n"},
		},
		{
			name:      "ReencodeKeepsByteOrderMark",
			source:    "\xff\xfea\x00\xe9\x00\r\x00\n\x00",
			args:      []string{"reencode", "sub/a.go", "--from", "utf-16le"},
			wantFiles: map[string]string{"sub/a.go": "\ufeffaé\r\n"},
		},
		{
			name:      "ReencodeUndefinedByteRefused",
			source:    "caf\xe9 \x81",
			args:      []string{"reencode", "sub/a.go", "--from", "windows-1252"},
			wantFiles: map[string]string{"sub/a.go": "caf\xe9 \x81"},
			wantExit:  1,
		},
		{
			name:      "ReencodeCutMultibyteCharacterRefused",
			source:    "\x82\xa0\x82",
			args:      []string{"reencode", "sub/a.go", "--from", "shift_jis"},
			wantFiles: map[string]string{"sub/a.go": "\x82\xa0\x82"},
			wantExit:  1,
		},
		{
			name:      "ReencodeThatDoesNotEncodeBackRefused",
			source:    "\x1b(Babc",
			args:      []string{"reencode", "sub/a.go", "--from", "iso-2022-jp"},
			wantFiles: map[string]string{"sub/a.go": "\x1b(Babc"},
			wantExit:  1,
		},
		{
			name:      "ReencodeFromUTF16OfNoByteOrderRefused",
			source:    "\xfe\xff\x00a",
			args:      []string{"reencode", "sub/a.go", "--from", "utf-16"},
			wantFiles: map[string]string{"sub/a.go": "\xfe\xff\x00a"},
			wantExit:  1,
		},
		{
			name:      "ReencodeOfASCIIFromUTF16Refused",
			source:    "a\n",
			args:      []string{"reencode", "sub/a.go", "--from", "utf-16le"},
			wantFiles: map[string]string{"sub/a.go": "a\n"},
			wantExit:  1,
		},
		{
			name:      "ReencodeOfUTF16WithASCIIBytesAlone",
			source:    "i\x00t\x00\x19\x20s\x00\n\x00",
			args:      []string{"reencode", "sub/a.go", "--from", "utf-16le"},
			wantFiles: map[string]string{"sub/a.go": "it’s\n"},
		},
		{
			name:      "ReencodeOfCyrillicUTF16WithASCIIBytesAlone",
			source:    "?\x04@\x048\x042\x045\x04B\x04 \x00<\x048\x04@\x04\n\x00",
			args:      []string{"reencode", "sub/a.go", "--from", "utf-16le"},
			wantFiles: map[string]string{"sub/a.go": "привет мир\n"},
		},
		{
			name:      "ReencodeOfASCIIWithNULFromUTF16Refused",
			source:    "abc\x00",
			args:      []string{"reencode", "sub/a.go", "--from", "utf-16le"},
			wantFiles: map[string]string{"sub/a.go": "abc\x00"},
			wantExit:  1,
		},
		{
			name:      "ReencodeOfASCIIWithNULFromEBCDICRefused",
			source:    "lorem\x00",
			args:      []string{"reencode", "sub/a.go", "--from", "IBM037"},
			wantFiles: map[string]string{"sub/a.go": "lorem\x00"},
			wantExit:  1,
		},
		{
			name:      "ReencodeOfUTF8Refused",
			source:    "// café\n",
			args:      []string{"reencode", "sub/a.go", "--from", "windows-1252"},
			wantFiles: map[string]string{"sub/a.go": "// café\n"},
			wantExit:  1,
		},
		{
			name:      "ReencodeOutsideRepositoryRefused",
			files:     map[string]string{"../outside.md": "caf\xe9"},
			args:      []string{"reencode", "../outside.md", "--from", "iso-8859-1"},
			wantFiles: map[string]string{"../outside.md": "caf\xe9"},
			wantExit:  1,
		},
		{
			name:      "ReencodeThroughLinkToManagedFileRefused",
			files:     map[string]string{"_lym/notes.md": "caf\xe9"},
			link:      [2]string{"sub/link.md", "../_lym/notes.md"},
			args:      []string{"reencode", "sub/link.md", "--from", "iso-8859-1"},
			wantFiles: map[string]string{"_lym/notes.md": "caf\xe9"},
			wantExit:  1,
		},
		{
			name:      "ReencodeOfRenderedInstructionsRefused",
			files:     map[string]string{"CLAUDE.local.md": "caf\xe9"},
			args:      []string{"reencode", "CLAUDE.local.md", "--from", "iso-8859-1"},
			wantFiles: map[string]string{"CLAUDE.local.md": "caf\xe9"},
			wantExit:  1,
		},
		{
			name:      "ReencodeInRecordsSiblingRefused",
			files:     hubFiles(sibling),
			dir:       sibling,
			args:      []string{"reencode", "notes.md", "--from", "iso-8859-1"},
			wantFiles: map[string]string{sibling + "/notes.md": "caf\xe9"},
			wantExit:  1,
		},
		{
			name:      "ReencodeInBoltCheckoutRefused",
			files:     hubFiles(lymcwd.BoltDirName),
			dir:       lymcwd.BoltDirName,
			args:      []string{"reencode", "notes.md", "--from", "iso-8859-1"},
			wantFiles: map[string]string{lymcwd.BoltDirName + "/notes.md": "caf\xe9"},
			wantExit:  1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			source := tt.source
			if source == "" {
				source = twoFuncs
			}
			files := map[string]string{"sub/a.go": source, "sub/c.go": oneFunc}
			maps.Copy(files, tt.files)
			root := writeFixtureRepo(t, files)
			if tt.scratch {
				target := t.TempDir()
				for rel, content := range tt.scratchFiles {
					path := filepath.Join(target, rel)
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatalf("MkdirAll for %q failed: %v", rel, err)
					}
					if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
						t.Fatalf("WriteFile(%q) failed: %v", rel, err)
					}
				}
				if err := os.Symlink(target, filepath.Join(root, ".scratch")); err != nil {
					t.Fatalf("linking .scratch failed: %v", err)
				}
			}
			if tt.link[0] != "" {
				link := filepath.Join(root, tt.link[0])
				var err error
				if tt.hard {
					err = os.Link(filepath.Join(filepath.Dir(link), tt.link[1]), link)
				} else {
					err = os.Symlink(tt.link[1], link)
				}
				if err != nil {
					t.Fatalf("linking %q to %q failed: %v", tt.link[0], tt.link[1], err)
				}
			}

			for i := 1; i <= tt.absolute; i++ {
				tt.args[i] = filepath.Join(root, tt.args[i])
			}

			var out bytes.Buffer
			if exitCode := clihelp.ExecuteIn(Command(), filepath.Join(root, tt.dir), &out, tt.args); exitCode != tt.wantExit {
				t.Fatalf("ExecuteIn(%v) = %d; want %d; output: %s", tt.args, exitCode, tt.wantExit, out.String())
			}
			var payload map[string]any
			if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
				t.Fatalf("ExecuteIn(%v) output is not a JSON document: %v; got: %q", tt.args, err, out.String())
			}
			if wantOK := tt.wantExit == 0; payload["ok"] != wantOK {
				t.Errorf("ExecuteIn(%v) ok = %v; want %v; output: %s", tt.args, payload["ok"], wantOK, out.String())
			}

			for rel, want := range tt.wantFiles {
				got, err := os.ReadFile(filepath.Join(root, rel))
				if err != nil {
					t.Errorf("ReadFile(%q) failed: %v", rel, err)
					continue
				}
				if string(got) != want {
					t.Errorf("after ExecuteIn(%v), %s = %q; want %q", tt.args, rel, got, want)
				}
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(root), "escape.go")); err == nil {
				t.Errorf("ExecuteIn(%v) wrote a file outside the repository", tt.args)
			}
			if tt.wantAbsent != "" {
				if _, err := os.Stat(filepath.Join(root, tt.wantAbsent)); err == nil {
					t.Errorf("ExecuteIn(%v) created %s", tt.args, tt.wantAbsent)
				}
			}
			if tt.link[0] != "" && !tt.hard {
				info, err := os.Lstat(filepath.Join(root, tt.link[0]))
				if err != nil || info.Mode()&os.ModeSymlink == 0 {
					t.Errorf("after ExecuteIn(%v), %s is no symbolic link; Lstat error: %v", tt.args, tt.link[0], err)
				}
			}
		})
	}
}

func TestCommand_TextFlagRefusals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	root := writeFixtureRepo(t, map[string]string{"sub/a.go": "package sub\n"})

	tests := []struct {
		name         string
		args         []string
		wantEnvelope bool
	}{
		// A failing glyphs query under --text still emits the JSON error envelope.
		{"glyphs on a missing directory", []string{"glyphs", "--text", "missing"}, true},
		// --text is glyphs-only, so the other verbs reject it.
		{"toc rejects the flag", []string{"toc", "--text", "sub"}, false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			exitCode := clihelp.ExecuteIn(Command(), root, &out, tt.args)
			if exitCode == 0 {
				t.Fatalf("ExecuteIn(%v) = 0; want non-zero; output: %s", tt.args, out.String())
			}
			if !tt.wantEnvelope {
				return
			}

			var payload map[string]any
			if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
				t.Fatalf("output is not a JSON document: %v; got: %q", err, out.String())
			}
			if payload["ok"] != false {
				t.Errorf("ok = %v; want false", payload["ok"])
			}
			if _, has := payload["error"]; !has {
				t.Errorf("payload lacks an error key; got: %v", payload)
			}
		})
	}
}
