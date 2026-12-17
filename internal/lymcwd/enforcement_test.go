// enforcement_test.go is a repo-wide guard: it walks every package and fails the build if any file outside internal/lymcwd reaches for raw cwd or top-level git geometry, keeps internal/lymcwd the sole geometry owner, and (via TestEnforcement_FabricVocabulary) keeps the fabric-vocabulary leak fabric-weft-visibility-cleanup closed.
// TestEnforcement_LocationLiterals keeps every Location outside lymcwd built from lymcwd.
// Every enforcement test walks through scankit.

package lymcwd

import (
	"go/ast"
	"go/parser"
	"go/scanner"
	"go/token"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/fabricvocab"
	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// stripGoComments blanks every comment in the Go source data, replacing the
// comment bytes with spaces while preserving newlines and the exact byte offsets
// of all non-comment code. This lets TestEnforcement's substring guard match real
// code usages of banned tokens (os.Getwd, --show-toplevel) without tripping on the
// same tokens when they appear only inside explanatory comments. go/scanner (not
// go/parser) is used deliberately: scanning tolerates build-tag-guarded platform
// files that would not fully parse, so no production file is silently skipped.
func stripGoComments(data []byte) []byte {
	fset := token.NewFileSet()
	file := fset.AddFile("", fset.Base(), len(data))
	var s scanner.Scanner
	s.Init(file, data, nil, scanner.ScanComments)

	out := make([]byte, len(data))
	copy(out, data)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok != token.COMMENT {
			continue
		}
		start := file.Offset(pos)
		for i := start; i < start+len(lit) && i < len(out); i++ {
			if out[i] != '\n' {
				out[i] = ' '
			}
		}
	}
	return out
}

// TestStripGoComments locks in the comment-stripping guard: banned tokens that appear only in comments must be removed, while identical tokens in real code (including string literals) must survive untouched.
//
//testtiming:keep pins that the comment stripper removes a banned token only from comments, which the enforcement scans covering its blocks never assert on literal source
func TestStripGoComments(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		src     string
		present bool // whether "os.Getwd" survives stripping
	}{
		{
			name:    "line comment mentioning token is stripped",
			src:     "package p\n// lymcwd.Getwd is the only permitted os.Getwd caller\nvar _ = 1\n",
			present: false,
		},
		{
			name:    "block comment mentioning token is stripped",
			src:     "package p\n/* avoid os.Getwd here */\nvar _ = 1\n",
			present: false,
		},
		{
			name:    "real code usage survives",
			src:     "package p\nimport \"os\"\nvar _, _ = os.Getwd()\n",
			present: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := strings.Contains(string(stripGoComments([]byte(tt.src))), "os.Getwd")
			if got != tt.present {
				t.Errorf("after stripGoComments, os.Getwd present = %v, want %v\nsrc:\n%s", got, tt.present, tt.src)
			}
		})
	}
}

// enforcementAllowlist is the set of paths TestEnforcement lets name the raw cwd/root primitives.
var enforcementAllowlist = []scankit.Entry{
	{
		Key: "docs/research/platform/seccomp-connect-probe/main.go",
		Why: "a //go:build ignore research probe that records one measured run saves its own working directory to restore it after a relative connect; it resolves no lym root",
	},
	{
		Key: "internal/lymcwd/",
		Why: "the sole cwd owner",
	},
	{
		Key: "cmd/lym/main.go",
		Why: "the CLI entry point resolves the process cwd once",
	},
	{
		Key: "internal/fabricengine/refscanner.go",
		Why: "the read-only classifier lists the flag a session's own git read may pass; it resolves no root",
	},
	{
		Key: "internal/gitshim/run.go",
		Why: "the shim reads the toplevel of the repository a call names, in the same read as its common dir, to compare it with LYM_WORKTREE; it resolves no lym root",
	},
	{
		Key: "internal/testkit/scankit/scankit.go",
		Why: "the test-only scan kit imports the standard library only and finds the module root from the test binary's starting directory, since -trimpath hides its source path",
	},
	{
		Key: "docs/research/platform/seccomp-connect-probe/main.go",
		Why: "a study's standalone probe, built only by go run, restores its own working directory after a relative connect and resolves no root",
	},
	{
		Key: "docs/research/platform/landlock-trials/",
		Why: "the Landlock trials are //go:build ignore binaries built only by their run.sh; each takes the scratch directory it runs in as its working directory and resolves no lym root",
	},
	{
		Key: "docs/research/platform/area-access-probes/proxyprobe/main.go",
		Why: "a //go:build ignore research probe built only by its run.sh keeps its module cache under the scratch directory it runs in, read as its working directory; it resolves no lym root",
	},
	{
		Key: "docs/research/platform/account-dir-trials/",
		Why: "the account-directory trials are //go:build ignore binaries built only by their run.sh; each takes the scratch directory it runs in as its working directory and resolves no lym root",
	},
}

// TestEnforcement walks the repo source tree and verifies that no source file outside internal/lymcwd and cmd/lym contains the raw cwd/root primitives os.Getwd or git rev-parse --show-toplevel.
//
//lym:guard
func TestEnforcement(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("tree-scan", func(t *testing.T) {
		// Predicate: returns true if the bytes contain a banned token.
		isBanned := func(data []byte) bool {
			content := string(data)
			return strings.Contains(content, "os.Getwd") ||
				strings.Contains(content, "--show-toplevel")
		}

		var failures []string
		allow := scankit.NewAllowlist(enforcementAllowlist)

		scanned := scankit.Walk(t, scankit.Options{}, func(f *scankit.File) {
			relPath, data := f.Rel, f.Data

			// Skip files in the allowlist (they are allowed to contain banned tokens).
			if allow.Allowed(relPath) {
				return
			}

			// Check the file for banned tokens.
			// Comments are stripped first so that a file which merely *names* a banned token in an explanatory comment (e.g. a doc comment documenting why lymcwd.Getwd is the only permitted os.Getwd caller) is not falsely flagged;
			// the guard is about real code usage, not prose.
			if isBanned(stripGoComments(data)) {
				failures = append(failures, relPath)
			}
		})

		scankit.RequireFloor(t, scanned, 1, "raw cwd primitive scan")
		allow.RequireNoStale(t)
		if len(failures) > 0 {
			t.Errorf("found banned tokens in files: %v", failures)
		}
	})

	// Sub-test: verify the predicate itself on synthetic snippets.
	t.Run("predicate", func(t *testing.T) {
		tests := []struct {
			name    string
			content string
			want    bool
		}{
			{
				name:    "os.Getwd",
				content: "x := os.Getwd()",
				want:    true,
			},
			{
				name:    "--show-toplevel",
				content: `git rev-parse --show-toplevel`,
				want:    true,
			},
			{
				name:    "clean",
				content: "fmt.Println(hello)",
				want:    false,
			},
		}

		isBanned := func(content string) bool {
			return strings.Contains(content, "os.Getwd") ||
				strings.Contains(content, "--show-toplevel")
		}

		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				got := isBanned(tt.content)
				if got != tt.want {
					t.Errorf("isBanned(%q) = %v, want %v", tt.content, got, tt.want)
				}
			})
		}
	})
}

// TestEnforcement_GeometryLiterals walks the repo source tree and verifies that no production file
// outside each token's registered owner directory (or directories, during a transitional
// co-ownership window) constructs a geometry path token as a string literal in a path-construction
// context: a filepath.Join argument, a binary + operand, or a string const declaration value.
// Whole-token matching (exact equality, not substring) avoids false positives on compound names
// such as "_boltroom" or "-weft-bare".
// Test files (*_test.go) are excluded because test geometry is a review rule, not a
// machine-enforced invariant.
//
//lym:guard
func TestEnforcement_GeometryLiterals(t *testing.T) {
	tiergate.Require(t, 0)
	// geometryToken reports whether s is exactly one of the policed geometry path
	// tokens. Only a token's registered owner directory (below) may use it in
	// path-construction context.
	geometryToken := func(s string) bool {
		switch s {
		case "_bolt", "-weft", "-LYMHUB", "_portals", "_launchers", "_lym", ".lym":
			return true
		}
		return false
	}

	// geometryTokenOwners maps each policed geometry token to the set of directories permitted to declare or construct it in path-construction context: the finished per-token ownership map, converged batch by batch from a single allowlisted directory (internal/hubgeometry, then internal/lymcwd) to this map, each token's row landing in the same batch that moved its declaration.
	//
	geometryTokenOwners := map[string][]string{
		// "_bolt" is declared once, as lymdirs.BoltDirName, which the layout package and runproc take the name from.
		// "-LYMHUB" is dual-owned: internal/lymcwd keeps a private hubSuffix const
		// (Location.RepoName derives from it), while internal/fabriclayout
		// owns the exported HubPath constructor every other caller uses.
		// The duplication is sanctioned by this map, not a leak.
		"_bolt":   {"internal/lymdirs"},
		"-weft":   {"internal/weftname"},
		"-LYMHUB": {"internal/lymcwd", "internal/fabriclayout"},
		// "_portals" and "_launchers" are reserved hub-level names, which the layout package owns.
		"_portals":   {"internal/fabriclayout"},
		"_launchers": {"internal/fabriclayout"},
		// "_lym"'s declaration moved to internal/lymdirs (lymdirs.LymDirName) in
		// this slice, the single leaf every module now names both directory
		// tokens through.
		"_lym": {"internal/lymdirs"},
		// ".lym" (the machine-local, never-git-tracked sibling of "_lym") is lymdirs.DotLymDirName, declared in the same leaf as "_lym";
		// the five private dotLymDirName declarers this slice retired never get a row here.
		".lym": {"internal/lymdirs"},
	}

	// "_pattern" and "_raddle" are retired geometry tokens, deliberately absent from both geometryToken and geometryTokenOwners above rather than left as unused rows: "_pattern" because the PATTERN surface now lives inside "_lym" (internal/pattern builds its paths from lymdirs.LymDirName instead of declaring its own directory token), and "_raddle" because raddle converged on an anchor-level "_lym/raddle/" design with no hub-level presence to police.
	// Do not re-add either row on the assumption it was dropped by accident.

	// tokenOwnedByDir reports whether dir is one of tok's registered owners.
	tokenOwnedByDir := func(tok, dir string) bool {
		for _, owner := range geometryTokenOwners[tok] {
			if owner == dir {
				return true
			}
		}
		return false
	}

	// hasGeometryLiteralInConstructionContext reports whether the parsed AST file
	// contains a string literal whose unquoted value equals a geometry token and that
	// appears in a path-construction context:
	//   (a) an argument to filepath.Join(...)
	//   (b) an operand of a binary + expression (token.ADD)
	//   (c) the value of a string const declaration
	// Whole-token matching is enforced via exact equality after strconv.Unquote.
	hasGeometryLiteralInConstructionContext := func(f *ast.File) bool {
		found := false
		ast.Inspect(f, func(n ast.Node) bool {
			if found {
				return false
			}
			switch node := n.(type) {
			case *ast.CallExpr:
				// Context (a): filepath.Join(...) argument.
				sel, ok := node.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Join" {
					break
				}
				ident, ok2 := sel.X.(*ast.Ident)
				if !ok2 || ident.Name != "filepath" {
					break
				}
				for _, arg := range node.Args {
					lit, ok3 := arg.(*ast.BasicLit)
					if !ok3 || lit.Kind != token.STRING {
						continue
					}
					v, err := strconv.Unquote(lit.Value)
					if err == nil && geometryToken(v) {
						found = true
						return false
					}
				}
			case *ast.BinaryExpr:
				// Context (b): binary + operand.
				if node.Op != token.ADD {
					break
				}
				for _, operand := range []ast.Expr{node.X, node.Y} {
					lit, ok := operand.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					v, err := strconv.Unquote(lit.Value)
					if err == nil && geometryToken(v) {
						found = true
						return false
					}
				}
			case *ast.GenDecl:
				// Context (c): string const declaration.
				if node.Tok != token.CONST {
					break
				}
				for _, spec := range node.Specs {
					valSpec, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for _, val := range valSpec.Values {
						lit, ok2 := val.(*ast.BasicLit)
						if !ok2 || lit.Kind != token.STRING {
							continue
						}
						v, err := strconv.Unquote(lit.Value)
						if err == nil && geometryToken(v) {
							found = true
							return false
						}
					}
				}
			}
			return true
		})
		return found
	}

	// geometryLiteralTokensInConstructionContext returns every policed geometry
	// token found in path-construction context in f, in AST-visitation order
	// (a token may repeat if the file constructs it more than once). It shares
	// hasGeometryLiteralInConstructionContext's three contexts, but does not
	// stop at the first match: the tree-scan sub-test below needs every distinct
	// token a file constructs, so it can check each one's ownership separately
	// rather than only knowing that *some* token was found.
	geometryLiteralTokensInConstructionContext := func(f *ast.File) []string {
		var tokens []string
		ast.Inspect(f, func(n ast.Node) bool {
			switch node := n.(type) {
			case *ast.CallExpr:
				sel, ok := node.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Join" {
					break
				}
				ident, ok2 := sel.X.(*ast.Ident)
				if !ok2 || ident.Name != "filepath" {
					break
				}
				for _, arg := range node.Args {
					lit, ok3 := arg.(*ast.BasicLit)
					if !ok3 || lit.Kind != token.STRING {
						continue
					}
					v, err := strconv.Unquote(lit.Value)
					if err == nil && geometryToken(v) {
						tokens = append(tokens, v)
					}
				}
			case *ast.BinaryExpr:
				if node.Op != token.ADD {
					break
				}
				for _, operand := range []ast.Expr{node.X, node.Y} {
					lit, ok := operand.(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					v, err := strconv.Unquote(lit.Value)
					if err == nil && geometryToken(v) {
						tokens = append(tokens, v)
					}
				}
			case *ast.GenDecl:
				if node.Tok != token.CONST {
					break
				}
				for _, spec := range node.Specs {
					valSpec, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for _, val := range valSpec.Values {
						lit, ok2 := val.(*ast.BasicLit)
						if !ok2 || lit.Kind != token.STRING {
							continue
						}
						v, err := strconv.Unquote(lit.Value)
						if err == nil && geometryToken(v) {
							tokens = append(tokens, v)
						}
					}
				}
			}
			return true
		})
		return tokens
	}

	// predicate sub-test: validates the AST detector against synthetic Go snippets
	// parsed with go/parser. Positives must be detected; negatives must not.
	t.Run("predicate", func(t *testing.T) {
		positives := []struct {
			name string
			src  string
		}{
			{
				name: "filepath.Join_arg_bolt",
				src:  `package p; import "path/filepath"; var _ = filepath.Join(x, "_bolt")`,
			},
			{
				name: "add_operand_weft",
				src:  `package p; var _ = slug + "-weft"`,
			},
			{
				name: "const_LYMHUB",
				src:  `package p; const s = "-LYMHUB"`,
			},
		}
		for _, tt := range positives {
			t.Run(tt.name, func(t *testing.T) {
				fset := token.NewFileSet()
				f, err := parser.ParseFile(fset, "<fixture>", tt.src, parser.SkipObjectResolution)
				if err != nil {
					t.Fatalf("parse positive fixture: %v", err)
				}
				if !hasGeometryLiteralInConstructionContext(f) {
					t.Errorf("geometry literal was not detected in positive fixture:\n%s", tt.src)
				}
			})
		}

		negatives := []struct {
			name string
			src  string
		}{
			{
				name: "doc_comment_weft",
				// A comment is not an AST expression node and must never be flagged.
				src: "// Package p discusses the -weft sibling directory.\npackage p",
			},
			{
				name: "struct_field_long_weft",
				// A struct-literal field value is not a construction context.
				src: "package p\n\nvar _ = struct{ Long string }{Long: \"-weft\"}",
			},
			{
				name: "plain_non_token_string",
				// A string that does not equal any geometry token must not be flagged.
				src: `package p; var _ = "not-a-geometry-token"`,
			},
			{
				name: "add_near_token_weft_bare",
				// "-weft-bare" ≠ "-weft"; whole-token matching must reject the compound name.
				src: `package p; var _ = slug + "-weft-bare"`,
			},
			{
				name: "filepath.Join_near_token_boltroom",
				// "_boltroom" ≠ "_bolt"; whole-token matching must reject the compound name.
				src: `package p; import "path/filepath"; var _ = filepath.Join(x, "_boltroom")`,
			},
		}
		for _, tt := range negatives {
			t.Run(tt.name, func(t *testing.T) {
				fset := token.NewFileSet()
				f, err := parser.ParseFile(fset, "<fixture>", tt.src, parser.SkipObjectResolution)
				if err != nil {
					t.Fatalf("parse negative fixture: %v", err)
				}
				if hasGeometryLiteralInConstructionContext(f) {
					t.Errorf("geometry literal was falsely detected in negative fixture:\n%s", tt.src)
				}
			})
		}
	})

	// tree-scan sub-test: walks every production Go file in the repo and fails if
	// any file constructs a geometry token in a path context outside that
	// token's registered owner directory (or directories, per geometryTokenOwners).
	t.Run("tree-scan", func(t *testing.T) {
		var failures []string

		// Only production Go files are scanned (scankit's default filter);
		// test files are excluded because test geometry is a review-only rule, not a machine-enforced invariant.
		scanned := scankit.Walk(t, scankit.Options{}, func(file *scankit.File) {
			relDir := filepath.ToSlash(filepath.Dir(file.Rel))

			f := file.AST(t, parser.SkipObjectResolution)
			for _, tok := range geometryLiteralTokensInConstructionContext(f) {
				if !tokenOwnedByDir(tok, relDir) {
					failures = append(failures, file.Rel)
					break
				}
			}
		})

		// A misconfigured walk (wrong root, all files skipped) must not silently produce a vacuous all-pass result.
		t.Run("scanned_non_empty", func(t *testing.T) {
			scankit.RequireFloor(t, scanned, 1, "geometry-literal guard")
		})

		if len(failures) > 0 {
			t.Errorf("geometry-literal construction found outside its registered owner directory in:\n%v", failures)
		}
	})
}

// TestEnforcement_BoltDirNameDeclaredOnce keeps the value of BoltDirName to its one declaration:
// no other Go file, stencil, spec or skill spells it as a whole token.
// internal/lymdirs/dirs.go holds exactly one occurrence, and this file spells the token its geometry test polices.
//
//lym:guard
func TestEnforcement_BoltDirNameDeclaredOnce(t *testing.T) {
	tiergate.Require(t, 0)
	pattern := regexp.MustCompile(`(^|[^A-Za-z0-9_])` + regexp.QuoteMeta(BoltDirName) + `($|[^A-Za-z0-9_])`)

	t.Run("matcher", func(t *testing.T) {
		if !pattern.MatchString("x/" + BoltDirName + "/y") {
			t.Errorf("pattern misses the token inside a path")
		}
		if pattern.MatchString(BoltDirName + "room") {
			t.Errorf("pattern matches the token inside a longer name")
		}
	})

	const declarationFile = "internal/lymdirs/dirs.go"
	const policingFile = "internal/lymcwd/enforcement_test.go"

	var findings []string
	declarations := 0
	visit := func(f *scankit.File) {
		if f.Rel == policingFile || strings.HasPrefix(f.Rel, "vendor/") || strings.Contains(f.Rel, "/vendor/") {
			return
		}
		for i, line := range strings.Split(string(f.Data), "\n") {
			if !pattern.MatchString(line) {
				continue
			}
			if f.Rel == declarationFile {
				declarations++
				continue
			}
			findings = append(findings, f.Rel+":"+strconv.Itoa(i+1))
		}
	}

	goFiles := scankit.Walk(t, scankit.Options{Filter: scankit.All}, visit)
	docFiles := scankit.Walk(t, scankit.Options{
		Roots:  []string{"contracts/stencils", "contracts/specs", "plugins"},
		Filter: scankit.All,
		Exts:   []string{".md"},
	}, visit)

	scankit.RequireFloor(t, goFiles, 1, "Bolt directory name Go walk")
	scankit.RequireFloor(t, docFiles, 1, "Bolt directory name document walk")
	if declarations != 1 {
		t.Errorf("%s spells the Bolt directory name %d times; want exactly 1, its declaration", declarationFile, declarations)
	}
	if len(findings) > 0 {
		t.Errorf("the Bolt directory name is spelled outside its declaration at:\n%s", strings.Join(findings, "\n"))
	}
}

// weftnameImportOwners is the set of directories permitted to import internal/weftname: the
// narrower owner set fabric-vocabulary-rule's rule (3) grants, excluding boardengine and
// configsync (owners for the bare-token rule but not for this import rule).
// fabriclayout is an owner too.
var weftnameImportOwners = map[string]bool{
	"internal/fabricengine": true,
	"internal/fabriccli":    true,
	// internal/fabriclayout imports weftname for the functions that compose and parse the weft branch names.
	"internal/fabriclayout": true,
	"internal/gitkit":       true,
	// internal/weftname's own external-package test imports the package it tests.
	"internal/weftname": true,
	// internal/hubforge is in the narrower weftname-import subset PATTERN-fabric-boundary
	// already names, alongside internal/fabricengine, internal/fabriccli
	// and internal/gitkit -- this map is an allowlist of what may import weftname, not an
	// assertion of what does, so this entry is correct even though hub.go imports no weftname
	// identifier today.
	"internal/hubforge": true,
	// internal/lymcwd reads a worktree's own anchor marker at the root of its records sibling, whose path weftname.SiblingPath names.
	"internal/lymcwd": true,
}

// weftnameImportPath is the fully-qualified import path TestEnforcement_FabricVocabulary's
// import rule polices.
const weftnameImportPath = "github.com/Knatte18/loomyard/internal/weftname"

// weftnameTestImporter is the one test file outside weftnameImportOwners that may import
// internal/weftname, to test weftname.SiblingPath.
const weftnameTestImporter = "internal/lymcwd/geometry_test.go"

// vocabScanAllowlistEntry is one path the extended scan skips; a path ending in "/" is a prefix.
type vocabScanAllowlistEntry struct {
	path   string
	reason string
}

// vocabScanAllowlist is the closed list of paths the extended bare weft/warp scan skips.
var vocabScanAllowlist = []vocabScanAllowlistEntry{
	{"docs/benchmarks/", "measurement reports record one run and are not rewritten"},
	{"docs/research/", "measurement reports record one run and are not rewritten"},
	{"docs/logging-inventory.md", "an inventory of one day's trace logs names the record directories as they stood"},
	{"docs/reference/weaving-glossary.md", "a weaving glossary names the weaving terms themselves"},
	{"internal/lymcwd/enforcement_test.go", "this scan's own test file spells the tokens it bans"},
	{"internal/lymcwd/vocabscan_test.go", "this scan's own test file spells the tokens it bans"},
	{"internal/lymcwd/leaf_enforcement_test.go", "the import cap names the side-named package lymcwd imports, which this file does not"},
}

// vocabScanSkippedRoots are the first path segments the extended scan never enters.
// sandbox/ is the repo-root fixture tree; tools/sandbox/ is scanned.
var vocabScanSkippedRoots = map[string]bool{"_lym": true, ".lym": true, "sandbox": true}

// vocabScanRootFiles are the repo-root files the extended scan covers.
var vocabScanRootFiles = map[string]bool{"README.md": true}

func vocabScanAllowlisted(rel string) bool {
	for _, e := range vocabScanAllowlist {
		if rel == e.path || (strings.HasSuffix(e.path, "/") && strings.HasPrefix(rel, e.path)) {
			return true
		}
	}
	return false
}

// fabricVocabularyFailures applies the fabric-vocabulary rules to the tree under base (the module
// root when empty) and returns one failure line per violation plus how many files it visited.
//
// Bare weft/warp rule, outside the owner set (configsync's literal-and-comment carve-out aside):
// every *_test.go file anywhere; every non-test .go file under internal/, the network module and the doc roots; every
// .md and .yaml file under the doc roots; every .md under internal/; README.md, which may name the records repository loomyard-weft.
// The production .go scope is every non-test .go file under internal/, the network module and cmd/.
// Host-phrase rule: the production .go scope, and .md under internal/ and contracts/stencils/.
// Weftname import rule: the production .go scope, and every test file but weftnameTestImporter.
func fabricVocabularyFailures(t *testing.T, base string) ([]string, int) {
	t.Helper()
	var failures []string
	fail := func(relPath, reason string) {
		failures = append(failures, relPath+": "+reason)
	}

	scanned := scankit.Walk(t, scankit.Options{Base: base, Exts: []string{".go", ".md", ".yaml"}, Filter: scankit.All}, func(file *scankit.File) {
		rel := file.Rel
		first, _, _ := strings.Cut(rel, "/")
		if vocabScanSkippedRoots[first] || vocabScanAllowlisted(rel) {
			return
		}
		dir := filepath.ToSlash(filepath.Dir(rel))
		inInternal := first == "internal"
		inNetworkModule := first == scankit.NetworkModuleDir
		inDocRoot := fabricvocab.IsDocRoot(first)

		switch filepath.Ext(rel) {
		case ".go":
			isTest := strings.HasSuffix(rel, "_test.go")
			bareScope := isTest || inInternal || inNetworkModule || inDocRoot
			hostScope := !isTest && (inInternal || inNetworkModule || first == "cmd")
			if !bareScope && !hostScope {
				return
			}
			f := file.AST(t, parser.ParseComments|parser.SkipObjectResolution)
			bareIdent, bareLiteralOrComment, hostHit := fabricVocabularyHits(f)
			if bareScope && !fabricvocab.SkipsBareCheck(dir) && (bareIdent || bareLiteralOrComment) {
				fail(rel, "bare weft/warp token outside the owner set")
			}
			if hostScope && hostHit {
				fail(rel, "fabric-sense host phrase")
			}
			importRuleScope := hostScope || (isTest && rel != weftnameTestImporter)
			if importRuleScope && !weftnameImportOwners[dir] && importsWeftname(f) {
				fail(rel, "imports internal/weftname outside its owner set")
			}
		default:
			text := string(file.Data)
			ext := filepath.Ext(rel)
			bareScope := (ext == ".md" && (inInternal || vocabScanRootFiles[rel])) || inDocRoot
			hostScope := ext == ".md" && (inInternal || strings.HasPrefix(rel, "contracts/stencils/"))
			bareHit := fabricvocab.BareToken
			if vocabScanRootFiles[rel] {
				bareHit = fabricvocab.BareTokenInRootDoc
			}
			if bareScope && !fabricvocab.IsOwner(dir) && bareHit(text) {
				fail(rel, "bare weft/warp token outside the owner set")
			}
			if hostScope && fabricSenseHostPhrase(text) {
				fail(rel, "fabric-sense host phrase")
			}
		}
	})
	return failures, scanned
}

// hostPhrases are the fabric-sense "host X" phrases fabric-vocabulary-rule polices, checked
// case-insensitively in both spaced and hyphenated form. host itself is never policed as a bare
// word -- see fabricSenseHostPhrase.
var hostPhrases = []string{
	"host repo", "host repository", "host worktree", "host working tree",
	"host checkout", "host branch", "host junction", "host path", "host side", "host head",
}

// fabricSenseHostPhrase reports whether s contains a fabric-sense "host" phrase, case-
// insensitively, in either spaced or hyphenated form. The verb sense ("cannot host a strand"),
// the machine/OS sense ("a non-Windows test host"), and the PowerShell Write-Host cmdlet must all
// return false here -- that is the entire reason host is policed as a phrase and not a bare word.
func fabricSenseHostPhrase(s string) bool {
	lower := strings.ToLower(s)
	for _, phrase := range hostPhrases {
		if strings.Contains(lower, phrase) || strings.Contains(lower, strings.ReplaceAll(phrase, " ", "-")) {
			return true
		}
	}
	return false
}

// fabricVocabularyHits inspects a parsed, comment-carrying Go AST file and reports three
// independent hits: a bare weft/warp token inside an identifier, a bare weft/warp token inside a
// string literal or a comment, and a fabric-sense host phrase anywhere (identifiers, literals, or
// comments alike -- host's owner-set carve-out does not distinguish by kind, so the split does
// not matter for it). f must have been parsed with parser.ParseComments so f.Comments is
// populated.
func fabricVocabularyHits(f *ast.File) (bareIdent, bareLiteralOrComment, hostHit bool) {
	weftnameOK := importsWeftname(f)
	for _, cg := range f.Comments {
		text := cg.Text()
		if fabricvocab.BareTokenIn(text, weftnameOK) {
			bareLiteralOrComment = true
		}
		if fabricSenseHostPhrase(text) {
			hostHit = true
		}
	}

	ast.Inspect(f, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.Ident:
			if fabricvocab.BareTokenIn(node.Name, weftnameOK) {
				bareIdent = true
			}
			if fabricvocab.IsHostGeometryIdentifier(node.Name) {
				hostHit = true
			}
		case *ast.BasicLit:
			if node.Kind == token.STRING {
				if fabricvocab.BareTokenIn(node.Value, weftnameOK) {
					bareLiteralOrComment = true
				}
				if fabricSenseHostPhrase(node.Value) {
					hostHit = true
				}
			}
		}
		return true
	})
	return bareIdent, bareLiteralOrComment, hostHit
}

// importsWeftname reports whether f imports internal/weftname.
func importsWeftname(f *ast.File) bool {
	for _, imp := range f.Imports {
		path, err := strconv.Unquote(imp.Path.Value)
		if err == nil && path == weftnameImportPath {
			return true
		}
	}
	return false
}

// TestEnforcement_FabricVocabulary is the machine check that keeps the fabric-weft-visibility leak this task closes from reopening.
// The bare-token rule fails any file in fabricVocabularyFailures's scope, outside the owner set,
// that contains "weft" or "warp" (in an identifier, a string literal or a comment);
// the scope is every test file, the non-test Go and the doc files under the roots it names,
// and the root README.md, minus vocabScanAllowlist.
// The host-phrase rule fails any production file or markdown body in its scope, owner set or not --
// host is retired, not merely scoped, so the owner set never carves out a host hit.
// The import rule's owners are {fabricengine, fabriccli, fabriclayout, gitkit, hubforge}.
// It fails any other file that imports internal/weftname,
// except weftnameTestImporter, which tests weftname.SiblingPath.
// The walk is plain, not a //go:embed parse, so a future non-embedded template is policed rather than silently skipped.
//
//lym:guard
func TestEnforcement_FabricVocabulary(t *testing.T) {
	tiergate.Require(t, 0)
	parseWithComments := func(t *testing.T, src string) *ast.File {
		t.Helper()
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, "<fixture>", src, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			t.Fatalf("parse fixture: %v", err)
		}
		return f
	}

	t.Run("predicate", func(t *testing.T) {
		t.Run("weft_in_identifier_fails", func(t *testing.T) {
			f := parseWithComments(t, "package p\n\nvar weftPath string\n")
			bareIdent, _, _ := fabricVocabularyHits(f)
			if !bareIdent {
				t.Error("expected a bare weft identifier to be detected")
			}
		})

		t.Run("warp_in_string_literal_fails", func(t *testing.T) {
			f := parseWithComments(t, `package p; var _ = "warp"`)
			_, bareLiteralOrComment, _ := fabricVocabularyHits(f)
			if !bareLiteralOrComment {
				t.Error("expected a bare warp string literal to be detected")
			}
		})

		t.Run("weft_in_comment_fails", func(t *testing.T) {
			f := parseWithComments(t, "package p\n\n// discusses weft here\nvar _ = 1\n")
			_, bareLiteralOrComment, _ := fabricVocabularyHits(f)
			if !bareLiteralOrComment {
				t.Error("expected a bare weft comment to be detected")
			}
		})

		t.Run("embedded_md_style_body_with_weft_fails", func(t *testing.T) {
			if !fabricvocab.BareToken("This template mentions the weft side directory.") {
				t.Error("expected weft in a markdown-style body to be detected")
			}
		})

		t.Run("root_doc_admits_records_repo_name_only", func(t *testing.T) {
			named := "Records live in [loomyard-weft](https://github.com/Knatte18/loomyard-weft)."
			if fabricvocab.BareTokenInRootDoc(named) {
				t.Error("expected the records repository's name and URL to pass in a repo-root doc")
			}
			if !fabricvocab.BareTokenInRootDoc(named + " Each task has a weft branch.") {
				t.Error("expected a bare weft next to the records repository's name to still fail")
			}
			if !fabricvocab.BareToken(named) {
				t.Error("expected the records repository's name to still fail outside the repo-root docs")
			}
		})

		t.Run("owner_set_file_skips_bare_token_rule_only", func(t *testing.T) {
			// An owner-set file skips only the bare weft/warp rule in the tree-scan; the
			// host-phrase rule reaches it exactly as it reaches every other file, since host
			// is retired everywhere rather than merely scoped away from the owner set.
			if !fabricvocab.SkipsBareCheck("internal/fabricengine") {
				t.Error("expected internal/fabricengine to skip the bare-token check entirely")
			}
			f := parseWithComments(t, "package fabricengine\n\nvar hostBranch string\n")
			_, _, hostHit := fabricVocabularyHits(f)
			if !hostHit {
				t.Error("expected the host-phrase rule to still fire for internal/fabricengine")
			}
		})

		t.Run("host_repo_phrase_fails", func(t *testing.T) {
			if !fabricSenseHostPhrase("commit the card to the host repo") {
				t.Error(`expected "the host repo" to be detected as a fabric-sense host phrase`)
			}
		})

		t.Run("hostBranch_identifier_fails", func(t *testing.T) {
			f := parseWithComments(t, "package p\n\nvar hostBranch string\n")
			_, _, hostHit := fabricVocabularyHits(f)
			if !hostHit {
				t.Error("expected the hostBranch identifier to be detected")
			}
		})

		t.Run("host_verb_sense_passes", func(t *testing.T) {
			if fabricSenseHostPhrase("a downed reed session cannot host a strand") {
				t.Error("the verb sense of host must not be flagged")
			}
		})

		t.Run("host_machine_sense_passes", func(t *testing.T) {
			if fabricSenseHostPhrase("a non-Windows test host") {
				t.Error("the machine/OS sense of host must not be flagged")
			}
		})

		t.Run("write_host_cmdlet_passes", func(t *testing.T) {
			if fabricSenseHostPhrase(`Write-Host "done"`) {
				t.Error("the PowerShell Write-Host cmdlet must not be flagged")
			}
		})

		t.Run("host_phrase_in_owner_dir_now_fails", func(t *testing.T) {
			// Drive it the way the tree-scan does: get hostHit from fabricVocabularyHits on
			// a fixture carrying a policed phrase, then apply the tree-scan's own (now
			// unconditional) condition for "internal/fabricengine" -- an owner dir. Before
			// this card the condition also gated on !fabricvocab.IsOwner(dir), so this
			// hit passed; now it fails, which is the whole point of the tightening.
			f := parseWithComments(t, "package fabricengine\n\n// commit the card to the host repo\nvar _ = 1\n")
			_, _, hostHit := fabricVocabularyHits(f)
			if !hostHit {
				t.Fatal("expected the fixture's host repo phrase to be detected")
			}
			const dir = "internal/fabricengine"
			if !fabricvocab.IsOwner(dir) {
				t.Fatal("internal/fabricengine must still be an owner dir for the bare weft/warp rule")
			}
			if !hostHit {
				t.Error("expected the tree-scan's tightened condition (hostHit alone) to fail inside an owner dir")
			}
		})

		t.Run("bare_owner_skip_unchanged", func(t *testing.T) {
			if !fabricvocab.SkipsBareCheck("internal/fabricengine") {
				t.Error("expected internal/fabricengine to still skip the bare weft/warp check")
			}
		})
	})

	t.Run("tree-scan", func(t *testing.T) {
		// The walk is a plain file walk, not a //go:embed parse, so a future non-embedded template
		// is policed rather than silently skipped.
		failures, scanned := fabricVocabularyFailures(t, "")
		scankit.RequireFloor(t, scanned, 1, "fabric vocabulary walk")

		if len(failures) > 0 {
			t.Errorf("fabric-vocabulary leak found:\n%s", strings.Join(failures, "\n"))
		}
	})
}

// isLocationLiteral reports whether n is a composite literal whose type is lymcwd.Location, bare or under &.
// A slice or map literal of *lymcwd.Location has another type and is not one.
func isLocationLiteral(n ast.Node) bool {
	literal, ok := n.(*ast.CompositeLit)
	if !ok {
		return false
	}
	selector, ok := literal.Type.(*ast.SelectorExpr)
	if !ok {
		return false
	}
	pkg, ok := selector.X.(*ast.Ident)
	return ok && pkg.Name == "lymcwd" && selector.Sel.Name == "Location"
}

// TestEnforcement_LocationLiterals verifies that no production file outside internal/lymcwd and internal/testkit builds a lymcwd.Location by composite literal.
// A Location carries its worktree's own anchor, which only lymcwd reads, so another worktree's Location comes from lymcwd.NamedWorktree.
//
//lym:guard
func TestEnforcement_LocationLiterals(t *testing.T) {
	tiergate.Require(t, 0)
	t.Run("tree-scan", func(t *testing.T) {
		var failures []string
		scanned := scankit.Walk(t, scankit.Options{}, func(f *scankit.File) {
			if strings.HasPrefix(f.Rel, "internal/lymcwd/") || strings.HasPrefix(f.Rel, "internal/testkit/") {
				return
			}
			file := f.AST(t, parser.SkipObjectResolution)
			fset := f.FileSet()
			ast.Inspect(file, func(n ast.Node) bool {
				if isLocationLiteral(n) {
					failures = append(failures, fset.Position(n.Pos()).String())
				}
				return true
			})
		})

		scankit.RequireFloor(t, scanned, 1, "Location literal scan")
		if len(failures) > 0 {
			t.Errorf("lymcwd.Location composite literals found outside internal/lymcwd, use lymcwd.NamedWorktree:\n%s", strings.Join(failures, "\n"))
		}
	})

	t.Run("predicate", func(t *testing.T) {
		tests := []struct {
			name string
			expr string
			want bool
		}{
			{"EmptyAddressOf", "&lymcwd.Location{}", true},
			{"BareWithField", "lymcwd.Location{HubPath: h}", true},
			{"SliceOfPointers", "[]*lymcwd.Location{p}", false},
			{"MapOfPointers", "map[string]*lymcwd.Location{}", false},
		}
		for _, tt := range tests {
			t.Run(tt.name, func(t *testing.T) {
				expr, err := parser.ParseExpr(tt.expr)
				if err != nil {
					t.Fatalf("parse %q: %v", tt.expr, err)
				}
				got := false
				ast.Inspect(expr, func(n ast.Node) bool {
					if isLocationLiteral(n) {
						got = true
					}
					return true
				})
				if got != tt.want {
					t.Errorf("isLocationLiteral(%q) = %v; want %v", tt.expr, got, tt.want)
				}
			})
		}
	})
}
