// pattern_test.go exercises Directive's active check and its three directive variants.
// Every test here uses only os.Stat (via the package's statFile seam),
// os.MkdirAll/os.WriteFile inside a t.TempDir() (via newTestStencilsDir, seeding a hermetic stencils
// directory), and t.TempDir itself, and spawns nothing.

package pattern

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// writePatternFile creates root/PATTERN.md with the given content, failing the test on any error.
func writePatternFile(t *testing.T, root, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, "PATTERN.md"), []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(PATTERN.md) = %v", err)
	}
}

// newTestStencilsDir returns a seeded stencils directory.
// Seeding runs `stencilstore.Reconcile`, so the files carry the real leading banner, a raw fixture would make the banner-strip check in TestDirective_PerRole vacuous and let a missing strip pass green.
func newTestStencilsDir(t *testing.T) string {
	t.Helper()
	return stencilkit.Seed(t)
}

// TestDirective_PerRole covers every role against an active PATTERN.md whose overview is deliberately malformed.
// Format violations are the checker's job, not Directive's.
// Each role's directive is non-empty and carries the overview verbatim;
// the judge's and the fixer's point at PATTERN.md instead.
// It begins with its own "##" heading, so an inactive render leaves no orphan heading behind.
// It holds no leftover banner:
// stencilstore.Read does not strip a leading banner and the value never passes through stencil.Fill's banner strip, so Directive itself must strip it, and the seeded fixture's real banner makes that check bite.
// The directive points at the literal relative background directory and equals the embedded default with its banner stripped and its overview marker filled.
// That last check is a cheap tripwire against a stencil file drifting from the embedded default, not proof a relocation was faithful.
// The directives are pairwise distinct.
// Against a stencils directory that carries none of the pattern stencils, each role fails loud with a non-nil error naming its missing stencil.
// The role subtests run serially so the parent can compare their texts.
func TestDirective_PerRole(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	overview := "# PATTERN\n\n- PATTERN-one: a rule\nnot a bullet {{.x}} <!-- stray -->\n"
	root := t.TempDir()
	writePatternFile(t, root, overview)
	stencilsDir := newTestStencilsDir(t)
	emptyStencilsDir := t.TempDir()

	tests := []struct {
		name            string
		role            Role
		embeddedDefault []byte
		stencil         string
		// inlines is whether the directive carries the overview; one that does not points at PATTERN.md instead.
		inlines bool
	}{
		{"Implementer", RoleImplementer, stencils.PatternDirectiveImplementer, implementerDirectiveStencil, true},
		{"ReviewFix", RoleReviewFix, stencils.PatternDirectiveReviewFix, reviewFixDirectiveStencil, true},
		{"Orchestrator", RoleOrchestrator, stencils.PatternDirectiveOrchestrator, orchestratorDirectiveStencil, true},
		{"Designer", RoleDesigner, stencils.PatternDirectiveDesigner, designerDirectiveStencil, true},
		{"Judge", RoleJudge, stencils.PatternDirectiveJudge, judgeDirectiveStencil, false},
		{"Fixer", RoleFixer, stencils.PatternDirectiveFixer, fixerDirectiveStencil, false},
	}
	texts := make(map[string]string, len(tests))
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Directive(root, root, stencilsDir, tt.role, nil)
			if err != nil {
				t.Fatalf("Directive(active, %v) = _, %v; want nil error", tt.role, err)
			}
			texts[tt.name] = got
			if strings.Contains(got, overview) != tt.inlines {
				t.Errorf("Directive(%v) = %q; want it to carry the overview verbatim = %v", tt.role, got, tt.inlines)
			}
			if !tt.inlines && !strings.Contains(got, patternFileName) {
				t.Errorf("Directive(%v) = %q; want it to point at %s in place of the overview", tt.role, got, patternFileName)
			}
			if !strings.HasPrefix(got, "## ") {
				t.Errorf("Directive(%v) = %q; want it to begin with its own \"##\" heading, not a leading banner", tt.role, got)
			}
			if strings.Contains(strings.Replace(got, overview, "", 1), "<!--") {
				t.Errorf("Directive(%v) = %q; want no leftover \"<!--\" banner content", tt.role, got)
			}
			if !strings.Contains(got, patternDirName+"/") {
				t.Errorf("Directive(%v) = %q; want the literal background pointer %q", tt.role, got, patternDirName+"/")
			}
			filled, err := stencil.FillOptional([]byte(stencil.StripLeadingComment(string(tt.embeddedDefault))), map[string]string{"pattern_overview": overview}, []string{"pattern_changes"})
			if err != nil {
				t.Fatalf("Fill(embedded default, %v) = _, %v; want nil error", tt.role, err)
			}
			if want := string(filled); got != want {
				t.Errorf("Directive(%v) = %q; want %q (the embedded default, banner stripped, overview filled and changes empty)", tt.role, got, want)
			}

			withChanges, err := Directive(root, root, stencilsDir, tt.role, []string{declaredBullet})
			if err != nil {
				t.Fatalf("Directive(active, %v, declared) = _, %v; want nil error", tt.role, err)
			}
			overviewAt := strings.Index(withChanges, overview)
			if !tt.inlines {
				overviewAt = strings.Index(withChanges, patternFileName)
			}
			headingAt := strings.Index(withChanges, "### Declared PATTERN changes")
			bulletAt := strings.Index(withChanges, declaredBullet)
			if overviewAt < 0 || headingAt < overviewAt || bulletAt < headingAt {
				t.Errorf("Directive(%v, declared) = %q; want the overview or its pointer, then the fragment heading, then the declared bullet", tt.role, withChanges)
			}

			got, err = Directive(root, root, emptyStencilsDir, tt.role, nil)
			if err == nil {
				t.Fatalf("Directive(active, %v, empty stencilsDir) = %q, nil; want a non-nil error", tt.role, got)
			}
			if !strings.Contains(err.Error(), tt.stencil) {
				t.Errorf("Directive(active, %v, empty stencilsDir) error = %q; want it to name the missing stencil %q", tt.role, err.Error(), tt.stencil)
			}
		})
	}

	for i, a := range tests {
		for _, b := range tests[i+1:] {
			if texts[a.name] != "" && texts[a.name] == texts[b.name] {
				t.Errorf("%s and %s render identical directive text", a.name, b.name)
			}
		}
	}

	// renderChanges does not depend on the role, so its failures are pinned once.
	declared := []string{declaredBullet}
	missingFragmentDir := newTestStencilsDir(t)
	stencilkit.Remove(t, missingFragmentDir, changesFragmentStencil)
	if got, err := Directive(root, root, missingFragmentDir, RoleImplementer, declared); err == nil || !strings.Contains(err.Error(), changesFragmentStencil) {
		t.Errorf("Directive(declared, no fragment stencil) = %q, %v; want an error naming %q", got, err, changesFragmentStencil)
	}

	extraMarkerDir := newTestStencilsDir(t)
	extraMarker := "{{.pattern_change_list}}\n{{.extra_required}}\n"
	if err := os.WriteFile(stencilstore.Path(extraMarkerDir, changesFragmentStencil), []byte(extraMarker), 0o644); err != nil {
		t.Fatalf("WriteFile(fragment) = %v", err)
	}
	if got, err := Directive(root, root, extraMarkerDir, RoleImplementer, declared); err == nil || !strings.Contains(err.Error(), "fill changes fragment stencil") {
		t.Errorf("Directive(declared, fragment with an extra required marker) = %q, %v; want an error naming the fragment's fill", got, err)
	}
}

// declaredBullet is a declared-change bullet line the tests pass to Directive.
const declaredBullet = "- `PATTERN-cwd-resolution` — changes: resolve the cwd in `internal/lymcwd` only."

// TestDirective_RendersNothing pins every case that renders no directive and reads no stencil, asserted by pointing stencilsDir at a path that does not exist:
// a stray directory without PATTERN.md, nothing at all, and an empty or whitespace-only file.
// Neither of those files carries an overview to inline.
// It also pins PATTERN.md as a directory, which is not a readable index.
// It pins a subdirectory of a directory that holds the overview: Directive reads nothing above the paths it is told.
// Last come an empty root, and an unknown or zero Role even when PATTERN is active.
// Each case passes the one directory its setup returns as both the anchor and the worktree root.
// An eager-read refactor that would break the engines' inactive-PATTERN fixtures fails here first, locally.
func TestDirective_RendersNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	missingStencilsDir := filepath.Join(t.TempDir(), "does-not-exist")

	tests := []struct {
		name string
		// setup prepares a fresh root and returns the root to pass to Directive.
		setup func(t *testing.T, root string) string
		role  Role
		// declared is the declared-changes list passed to Directive.
		declared []string
	}{
		{
			name: "DirPresentFileAbsent",
			setup: func(t *testing.T, root string) string {
				if err := os.MkdirAll(filepath.Join(root, "stray_dir"), 0o755); err != nil {
					t.Fatalf("MkdirAll = %v", err)
				}
				return root
			},
			role: RoleImplementer,
		},
		{
			name:  "NeitherPresent",
			setup: func(t *testing.T, root string) string { return root },
			role:  RoleImplementer,
		},
		{
			name: "EmptyFile",
			setup: func(t *testing.T, root string) string {
				writePatternFile(t, root, "")
				return root
			},
			role: RoleImplementer,
		},
		{
			name: "WhitespaceFile",
			setup: func(t *testing.T, root string) string {
				writePatternFile(t, root, " \n\t\r\n  \n")
				return root
			},
			role: RoleImplementer,
		},
		{
			name: "PatternFileAsDirectory",
			setup: func(t *testing.T, root string) string {
				if err := os.MkdirAll(filepath.Join(root, "PATTERN.md"), 0o755); err != nil {
					t.Fatalf("MkdirAll(PATTERN.md) = %v", err)
				}
				return root
			},
			role: RoleImplementer,
		},
		{
			name: "SubdirectoryOfRoot",
			setup: func(t *testing.T, root string) string {
				sub := filepath.Join(root, "sub", "dir")
				if err := os.MkdirAll(sub, 0o755); err != nil {
					t.Fatalf("MkdirAll(%q) = %v", sub, err)
				}
				writePatternFile(t, root, "content")
				return sub
			},
			role: RoleImplementer,
		},
		{
			name:  "EmptyRoot",
			setup: func(t *testing.T, root string) string { return "" },
			role:  RoleImplementer,
		},
		{
			name: "ZeroRole",
			setup: func(t *testing.T, root string) string {
				writePatternFile(t, root, "content")
				return root
			},
			role: Role(0),
		},
		{
			name: "OutOfRangeRole",
			setup: func(t *testing.T, root string) string {
				writePatternFile(t, root, "content")
				return root
			},
			role: Role(99),
		},
		{
			name: "InactivePatternWithDeclaredChange",
			setup: func(t *testing.T, root string) string {
				writePatternFile(t, root, " \n")
				return root
			},
			role:     RoleImplementer,
			declared: []string{declaredBullet},
		},
		{
			name: "UnknownRoleWithDeclaredChange",
			setup: func(t *testing.T, root string) string {
				writePatternFile(t, root, "content")
				return root
			},
			role:     Role(99),
			declared: []string{declaredBullet},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := tt.setup(t, t.TempDir())

			got, err := Directive(root, root, missingStencilsDir, tt.role, tt.declared)
			if err != nil {
				t.Fatalf("Directive(%s, %v) = _, %v; want nil error", tt.name, tt.role, err)
			}
			if got != "" {
				t.Errorf("Directive(%s, %v) = %q; want \"\"", tt.name, tt.role, got)
			}
		})
	}
}

// TestDirective_FilesystemFailuresAreErrors pins that a stat error that is not os.IsNotExist, and a read failure on an existing file, are errors, not an inactive PATTERN.
// Both are simulated through the package-level statFile and readFile seams, because a real permission failure is not portable:
// it depends on the OS and on whether the test process runs elevated (as root in a container POSIX permission bits are not enforced), and Windows has no equivalent lever at all.
// The seams are process-global, so this test stays serial.
func TestDirective_FilesystemFailuresAreErrors(t *testing.T) {
	tiergate.Require(t, 0)
	permissionDenied := func(op, name string) error {
		return &os.PathError{Op: op, Path: name, Err: errors.New("permission denied")}
	}
	tests := []struct {
		name string
		swap func(t *testing.T)
	}{
		{
			name: "NonNotExistStatError",
			swap: func(t *testing.T) {
				original := statFile
				statFile = func(name string) (os.FileInfo, error) { return nil, permissionDenied("stat", name) }
				t.Cleanup(func() { statFile = original })
			},
		},
		{
			name: "UnreadablePatternFile",
			swap: func(t *testing.T) {
				original := readFile
				readFile = func(name string) ([]byte, error) { return nil, permissionDenied("read", name) }
				t.Cleanup(func() { readFile = original })
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			writePatternFile(t, root, "content")
			tt.swap(t)

			got, err := Directive(root, root, newTestStencilsDir(t), RoleImplementer, nil)
			if err == nil {
				t.Fatalf("Directive(%s) = %q, nil; want a non-nil error", tt.name, got)
			}
		})
	}
}

// TestReadOverview pins where the overview is read: at the anchor first, then at the worktree root.
func TestReadOverview(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// anchorRel is the anchor's path below the worktree root, "." for the root itself.
		anchorRel string
		// overviews maps a directory below the worktree root, "." for the root itself, to the overview written there.
		overviews map[string]string
		// want is the overview read; empty means none is read.
		want string
	}{
		{"AnchorOverviewWinsOverTheRootOverview", "sub", map[string]string{"sub": "anchor", ".": "root"}, "anchor"},
		{"RootOverviewIsReadWhenTheAnchorHoldsNone", "sub", map[string]string{".": "root"}, "root"},
		{"AnchorOverviewIsReadWhenTheRootHoldsNone", "sub", map[string]string{"sub": "anchor"}, "anchor"},
		{"AnchorAtTheRootReadsTheRootOverview", ".", map[string]string{".": "root"}, "root"},
		{"OverviewBetweenTheRootAndTheAnchorIsNotRead", "sub/dir", map[string]string{"sub": "between"}, ""},
		{"NeitherHoldsAnOverview", "sub", nil, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			anchor := filepath.Join(root, filepath.FromSlash(tt.anchorRel))
			if err := os.MkdirAll(anchor, 0o755); err != nil {
				t.Fatalf("MkdirAll(%q) = %v", anchor, err)
			}
			for dir, overview := range tt.overviews {
				writePatternFile(t, filepath.Join(root, filepath.FromSlash(dir)), overview)
			}

			got, err := ReadOverview(anchor, root)
			if err != nil {
				t.Fatalf("ReadOverview(%q, %q) = _, %v; want nil error", anchor, root, err)
			}
			if string(got) != tt.want || (tt.want == "" && got != nil) {
				t.Errorf("ReadOverview(%q, %q) = %q; want %q", anchor, root, got, tt.want)
			}
		})
	}
}

// TestDirective_EmptyRoot pins the empty-root guard: several Deps structs are assembled field-by-field by CLI callers that could leave the root unset, and an unguarded resolution here would take down all five agent paths for a slip unrelated to PATTERN.
// The return-value assertion alone would be insufficient: an inactive PATTERN returns the same ("", nil) pair, so only the absence of the stat distinguishes the guard from a cwd-dependent lookalike.
// The stat seam is process-global, so this test stays serial.
func TestDirective_EmptyRoot(t *testing.T) {
	tiergate.Require(t, 0)
	statAttempted := false
	original := statFile
	statFile = func(name string) (os.FileInfo, error) {
		statAttempted = true
		return nil, os.ErrNotExist
	}
	t.Cleanup(func() { statFile = original })

	got, err := Directive("", "", newTestStencilsDir(t), RoleImplementer, []string{declaredBullet})
	if err != nil {
		t.Fatalf("Directive(\"\", RoleImplementer) = _, %v; want nil error", err)
	}
	if got != "" {
		t.Errorf("Directive(\"\", RoleImplementer) = %q; want \"\"", got)
	}
	if statAttempted {
		t.Error("Directive(\"\", RoleImplementer) attempted a stat; want no read attempted at all")
	}
}
