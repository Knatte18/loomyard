// setup_integration_test.go covers what `lym machine setup` reads from a real hub's gate config.

package machinecli

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

func TestHubSetupNeeds_NamesEveryLanguageOfTheHub(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The hub's own row is the first of the table, and one tier names each other row.
	names := langtable.Shipped().Names()
	tiers := []string{"tier0: {command: x, timeout_min: 5, counter: vstest}"}
	for i, name := range names[1:] {
		tiers = append(tiers, fmt.Sprintf(
			"tier%d: {command: x, timeout_min: 5, counter: vstest, scoper: %s, build: {command: x, timeout_min: 1}}", i+1, name))
	}
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	pairs := []yamlengine.KV{
		{Key: "scoper", Value: names[0]},
		{Key: "build", Value: "{command: x, timeout_min: 1}"},
		{Key: "tiers", Value: "{" + strings.Join(tiers, ", ") + "}"},
	}
	if _, err := configengine.Set(fabricengine.ConfigDirs(h.Location), gateslot.ConfigSpec(), configengine.LayerDefault, pairs); err != nil {
		t.Fatalf("Set() = %v; want nil error", err)
	}

	needs, err := hubSetupNeeds(h.Path)
	if err != nil || !slices.Equal(needs.Languages, names) {
		t.Errorf("hubSetupNeeds(%q).Languages = %q, %v; want %q", h.Path, needs.Languages, err, names)
	}
}
