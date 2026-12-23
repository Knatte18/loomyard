// specs_test.go pins the specs registry's names, defaults, RelPath placement, and stamp round-trip.
// The registry is not cross-checked against an on-disk tree walk:
// this directory also holds specs the registry does not list.

package specs

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestRegistry_NamesAndDefaults pins Registry().Names() to the exact ordered slice:
// the order is the one `lym stencil list` prints them in,
// and the names are what stencilstore.RelPath derives the deployed family directory from.
// It then verifies every registered name resolves to known, non-empty default bytes,
// and that an unregistered name resolves to nil, false.
func TestRegistry_NamesAndDefaults(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reg := Registry()

	want := []string{"loom-plan-spec", "loom-plan-checks-spec", "loom-plan-csharp-spec", "loom-parts-spec", "loom-final-summary-spec", "loom-run-calls-spec", "loom-discussion-spec", "landing-fixer-report-spec", "landing-fix-review-spec", "twill-lens-report-spec", "raddle-proposal-spec", "board-entry-types-spec", "board-policy-notes-spec", "board-policy-tasks-spec", "board-policy-benches-spec", "board-policy-operator-word-spec", "board-policy-session-spec", "board-intake-spec", "beam-triage-spec", "gate-timed-host-spec", "rewrite-coordinator-spec"}
	got := reg.Names()
	if len(got) != len(want) {
		t.Fatalf("Registry().Names() = %v; want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("Registry().Names()[%d] = %q; want %q", i, got[i], want[i])
		}
	}

	for _, name := range reg.Names() {
		def, known := reg.Default(name)
		if !known {
			t.Errorf("Registry().Default(%q) = _, false; want true", name)
			continue
		}
		if len(def) == 0 {
			t.Errorf("Registry().Default(%q) = <empty>, true; want non-empty bytes", name)
		}
	}

	if def, known := reg.Default("no-such-spec"); known || def != nil {
		t.Errorf("Registry().Default(%q) = %v, %v; want nil, false", "no-such-spec", def, known)
	}
}

// TestRegistry_RelPathPlacesBothUnderLoomFamily verifies stencilstore.RelPath's placement of every registered spec:
// each one lands under its owning product's family directory.
// It fails loudly if a future rename reintroduces a one-file family directory.
func TestRegistry_RelPathPlacesBothUnderLoomFamily(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name string
		want string
	}{
		{"loom-plan-spec", "loom/loom-plan-spec.md"},
		{"loom-plan-checks-spec", "loom/loom-plan-checks-spec.md"},
		{"loom-plan-csharp-spec", "loom/loom-plan-csharp-spec.md"},
		{"loom-final-summary-spec", "loom/loom-final-summary-spec.md"},
		{"loom-discussion-spec", "loom/loom-discussion-spec.md"},
		{"landing-fixer-report-spec", "landing/landing-fixer-report-spec.md"},
		{"landing-fix-review-spec", "landing/landing-fix-review-spec.md"},
		{"twill-lens-report-spec", "twill/twill-lens-report-spec.md"},
		{"board-entry-types-spec", "board/board-entry-types-spec.md"},
		{"board-policy-notes-spec", "board/board-policy-notes-spec.md"},
		{"board-policy-tasks-spec", "board/board-policy-tasks-spec.md"},
		{"board-policy-benches-spec", "board/board-policy-benches-spec.md"},
		{"board-policy-operator-word-spec", "board/board-policy-operator-word-spec.md"},
		{"board-policy-session-spec", "board/board-policy-session-spec.md"},
		{"board-intake-spec", "board/board-intake-spec.md"},
		{"beam-triage-spec", "beam/beam-triage-spec.md"},
		{"gate-timed-host-spec", "gate/gate-timed-host-spec.md"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := stencilstore.RelPath(tt.name)
			if got != tt.want {
				t.Errorf("stencilstore.RelPath(%q) = %q; want %q", tt.name, got, tt.want)
			}
		})
	}
}

// TestRegistry_DefaultsRoundTripTheStamp verifies that stamping a registered default leaves its body hash untouched.
// Registered defaults open with a "# Heading" rather than a leading HTML comment,
// so ApplyStamp prepends a one-line banner.
// The body hash must not change across that prepend,
// so the deployed copy is never reclassified as edited on the next pass.
func TestRegistry_DefaultsRoundTripTheStamp(t *testing.T) {
	tiergate.Require(t, 0)
	reg := Registry()

	for _, name := range reg.Names() {
		t.Run(name, func(t *testing.T) {
			c, known := reg.Default(name)
			if !known {
				t.Fatalf("Registry().Default(%q) = _, false; want true", name)
			}

			before := stencilstore.BodyHash(c)
			stamped := stencilstore.ApplyStamp(c, before)
			after := stencilstore.BodyHash(stamped)

			if after != before {
				t.Errorf("BodyHash(ApplyStamp(c, BodyHash(c))) = %q; want %q", after, before)
			}
		})
	}
}
