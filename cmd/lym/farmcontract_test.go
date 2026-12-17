// farmcontract_test.go holds the network module's named fact sets and kind names to the language table.

package main

import (
	"fmt"
	"slices"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/testkit/netkit"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// kindNames returns the name of each kind, in order.
func kindNames[K any](kinds []K) []string {
	names := make([]string, len(kinds))
	for i, kind := range kinds {
		names[i] = fmt.Sprint(kind)
	}
	return names
}

// TestFarmLanguageFacts_MatchTheShippedTable is the contract of the named fact sets the network module's tests take.
//
//lym:guard
func TestFarmLanguageFacts_MatchTheShippedTable(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	built := gateslot.FarmFacts(langtable.Shipped())
	byPatternText := cmp.Transformer("patternText", fmt.Stringer.String)
	sets := netkit.FarmLanguageSets()
	for name, set := range sets {
		var want farmlang.Table
		for _, facts := range built {
			if _, named := set.Of(facts.Name); named {
				want = append(want, facts)
			}
		}
		if diff := cmp.Diff(want, set, byPatternText); diff != "" {
			t.Errorf("the %q set differs from the shipped table (-table +set):\n%s", name, diff)
		}
	}

	var shipped []string
	for _, facts := range sets["shipped"] {
		shipped = append(shipped, facts.Name)
	}
	if want := langtable.Shipped().FarmLanguages(); !slices.Equal(shipped, want) {
		t.Errorf("the shipped set names %q; want %q", shipped, want)
	}

	if got, want := kindNames(farmlang.ToolchainKinds()), kindNames(langtable.ToolchainKinds()); !slices.Equal(got, want) {
		t.Errorf("farmlang.ToolchainKinds() = %q; want %q", got, want)
	}
	if got, want := kindNames(farmlang.DependencyKinds()), kindNames(langtable.DependencyKinds()); !slices.Equal(got, want) {
		t.Errorf("farmlang.DependencyKinds() = %q; want %q", got, want)
	}
}
