// parentdirective_test.go covers the renderings of Directive, Ask and HandBack and their missing-stencil errors.
// Every test here reads a seeded temporary stencils directory and spawns nothing.

package parentdirective

import (
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/stencilstore"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// banLine is a phrase unique to the operator-ban stencil.
const banLine = "never the way forward"

// TestDirective_ParentNameRendersParentAndBan covers the non-interactive parent variant: the parent name and the operator-ban line are both present.
func TestDirective_ParentNameRendersParentAndBan(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := stencilkit.Seed(t)

	got, err := Directive(dir, "ab:cd:webster", false)
	if err != nil {
		t.Fatalf("Directive = _, %v; want nil error", err)
	}
	if !strings.Contains(got, "ab:cd:webster") {
		t.Errorf("Directive = %q; want it to name the parent", got)
	}
	if !strings.Contains(got, banLine) {
		t.Errorf("Directive = %q; want the operator-ban line", got)
	}
	if strings.Contains(got, "<!--") || strings.Contains(got, "{{") {
		t.Errorf("Directive = %q; want no banner or unfilled marker", got)
	}
}

// TestDirective_InteractiveOmitsOnlyBan covers the interactive variant: the text equals the non-interactive one minus the ban line.
func TestDirective_InteractiveOmitsOnlyBan(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := stencilkit.Seed(t)

	plain, err := Directive(dir, "ab:cd:webster", false)
	if err != nil {
		t.Fatalf("Directive(non-interactive) = _, %v; want nil error", err)
	}
	interactive, err := Directive(dir, "ab:cd:webster", true)
	if err != nil {
		t.Fatalf("Directive(interactive) = _, %v; want nil error", err)
	}
	if strings.Contains(interactive, banLine) {
		t.Errorf("Directive(interactive) = %q; want no operator-ban line", interactive)
	}
	if !strings.Contains(interactive, "ab:cd:webster") {
		t.Errorf("Directive(interactive) = %q; want it to name the parent", interactive)
	}
	if len(interactive) >= len(plain) {
		t.Errorf("Directive(interactive) is %d bytes, non-interactive %d; want the ban line omitted only", len(interactive), len(plain))
	}
}

// TestAsk_LeavesOutOnlyTheRunParentBlock covers Ask's parent variant.
// It names the parent and the operator ban and leaves out Directive's run-parent block.
// It also covers Ask's no-parent variant for an empty name.
func TestAsk_LeavesOutOnlyTheRunParentBlock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := stencilkit.Seed(t)
	const runParentLine = "When you are the parent of a run yourself"

	full, err := Directive(dir, "ab:cd:darn", false)
	if err != nil {
		t.Fatalf("Directive = _, %v; want nil error", err)
	}
	asked, err := Ask(dir, "ab:cd:darn")
	if err != nil {
		t.Fatalf("Ask = _, %v; want nil error", err)
	}
	if !strings.Contains(full, runParentLine) {
		t.Errorf("Directive = %q; want the run-parent block", full)
	}
	if strings.Contains(asked, runParentLine) || strings.Contains(asked, "{{") {
		t.Errorf("Ask = %q; want no run-parent block and no unfilled marker", asked)
	}
	if !strings.Contains(asked, "`ab:cd:darn`") || !strings.Contains(asked, banLine) {
		t.Errorf("Ask = %q; want the parent named and the operator-ban line", asked)
	}
	none, err := Ask(dir, "")
	if err != nil || !strings.Contains(none, "No parent is recorded for this run.") {
		t.Errorf("Ask(no parent) = %q, %v; want the no-parent variant", none, err)
	}
}

// TestDirective_EmptyNameRendersNoParentVariant covers the no-parent variant: no parent sentence, and the same text whether or not the role is interactive.
func TestDirective_EmptyNameRendersNoParentVariant(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := stencilkit.Seed(t)

	got, err := Directive(dir, "", false)
	if err != nil {
		t.Fatalf("Directive = _, %v; want nil error", err)
	}
	if !strings.Contains(got, "No parent is recorded") {
		t.Errorf("Directive = %q; want the no-parent variant", got)
	}
	again, err := Directive(dir, "", true)
	if err != nil || again != got {
		t.Errorf("Directive(interactive) = %q, %v; want the same text %q", again, err, got)
	}
}

// TestHandBack covers the hand-back variant naming the parent and the no-parent variant for an empty name.
func TestHandBack(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := stencilkit.Seed(t)

	got, err := HandBack(dir, "ab:beam-b:orch")
	if err != nil {
		t.Fatalf("HandBack = _, %v; want nil error", err)
	}
	if !strings.Contains(got, "`ab:beam-b:orch`") || strings.Contains(got, "{{") {
		t.Errorf("HandBack = %q; want the parent name filled in and no marker left", got)
	}
	none, err := HandBack(dir, "")
	if err != nil {
		t.Fatalf("HandBack(no parent) = _, %v; want nil error", err)
	}
	if !strings.Contains(none, "No parent is recorded for this run.") {
		t.Errorf("HandBack(no parent) = %q; want the no-parent variant", none)
	}
}

// TestDirective_MissingStencilNamesIt covers a missing stencil: each variant's error names the stencil it could not read.
func TestDirective_MissingStencilNamesIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	directive := func(parentName string, interactive bool) func(string) (string, error) {
		return func(dir string) (string, error) { return Directive(dir, parentName, interactive) }
	}
	tests := []struct {
		name    string
		render  func(stencilsDir string) (string, error)
		missing string
	}{
		{"None", directive("", false), noneStencil},
		{"Parent", directive("ab:cd:webster", true), parentStencil},
		{"OperatorBan", directive("ab:cd:webster", false), operatorBanStencil},
		{"RunParent", directive("ab:cd:webster", true), runParentStencil},
		{"HandBack", func(dir string) (string, error) { return HandBack(dir, "ab:orch") }, handBackStencil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := stencilkit.Seed(t)
			if err := os.Remove(stencilstore.Path(dir, tt.missing)); err != nil {
				t.Fatalf("os.Remove = %v; want nil error", err)
			}

			got, err := tt.render(dir)
			if err == nil {
				t.Fatalf("render = %q, nil; want an error", got)
			}
			if !strings.Contains(err.Error(), tt.missing) {
				t.Errorf("render error = %v; want it to name %q", err, tt.missing)
			}
		})
	}
}
