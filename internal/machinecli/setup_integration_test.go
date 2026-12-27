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

	// The hub lists every row of the table, and one tier names each row but the last.
	names := langtable.Shipped().Names()
	var languages, tiers []string
	for i, name := range names {
		languages = append(languages, name+": {build: {command: x, timeout_min: 1}}")
		if i < len(names)-1 {
			tiers = append(tiers, fmt.Sprintf("tier%d: {command: x, timeout_min: 5, counter: vstest, scoper: %s}", i, name))
		}
	}
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	pairs := []yamlengine.KV{
		{Key: gateslot.LanguagesKey, Value: "{" + strings.Join(languages, ", ") + "}"},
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
