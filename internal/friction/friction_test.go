// friction_test.go covers Directive's three roles and WarnIfMarkerAbsent.
// The tests spawn nothing.

package friction

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/contracts/stencils"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// newTestStencilsDir returns a stencils directory seeded with the real stencil files, leading banners included.
func newTestStencilsDir(t *testing.T) string {
	t.Helper()
	return stencilkit.Seed(t)
}

func TestDirective_PerRole(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	stencilsDir := newTestStencilsDir(t)
	emptyStencilsDir := t.TempDir()
	notePath := "/anchor/_lym/friction/some-note.md"

	tests := []struct {
		name    string
		role    Role
		want    []byte
		stencil string
	}{
		{"Implementer", RoleImplementer, stencils.FrictionDirectiveImplementer, implementerDirectiveStencil},
		{"ReviewFix", RoleReviewFix, stencils.FrictionDirectiveReviewFix, reviewFixDirectiveStencil},
		{"Interview", RoleInterview, stencils.FrictionDirectiveInterview, interviewDirectiveStencil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := Directive(notePath, stencilsDir, tt.role)
			if err != nil {
				t.Fatalf("Directive(%v) = _, %v; want nil error", tt.role, err)
			}
			if !strings.Contains(got, notePath) {
				t.Errorf("Directive(%v) = %q; want it to contain the note path %q verbatim", tt.role, got, notePath)
			}
			if strings.Contains(got, "<!--") {
				t.Errorf("Directive(%v) = %q; want no leftover banner content", tt.role, got)
			}

			got, err = Directive(notePath, emptyStencilsDir, tt.role)
			if err == nil {
				t.Fatalf("Directive(%v, empty stencilsDir) = %q, nil; want a non-nil error", tt.role, got)
			}
			if !strings.Contains(err.Error(), tt.stencil) {
				t.Errorf("Directive(%v, empty stencilsDir) error = %q; want it to name the missing stencil %q", tt.role, err.Error(), tt.stencil)
			}
		})
	}
}

func TestDirective_NoDirectiveAttemptsNoRead(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	missingStencilsDir := t.TempDir() + "/does-not-exist"

	tests := []struct {
		name     string
		notePath string
		role     Role
	}{
		{"EmptyNotePath", "", RoleImplementer},
		{"ZeroRole", "/anchor/note.md", Role(0)},
		{"OutOfRangeRole", "/anchor/note.md", Role(99)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := Directive(tt.notePath, missingStencilsDir, tt.role)
			if err != nil {
				t.Fatalf("Directive(%q, %v) = _, %v; want nil error", tt.notePath, tt.role, err)
			}
			if got != "" {
				t.Errorf("Directive(%q, %v) = %q; want \"\"", tt.notePath, tt.role, got)
			}
		})
	}
}

func TestWarnIfMarkerAbsent_DoesNotPanic(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, template := range []string{"no marker here", "has {{.friction_directive}} right here"} {
		for _, directive := range []string{"a directive", ""} {
			WarnIfMarkerAbsent([]byte(template), "some-stencil", directive)
		}
	}
}
