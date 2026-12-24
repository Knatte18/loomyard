// hubfacts_integration_test.go is the contract of the hub facts stand-in the network module's tests take:
// the stand-in and lym's reader answer the same hubs alike.

package main

import (
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/testkit/netkit"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/yamlengine"
)

// hubSettings are the gate settings a contract hub gets besides its origin, farm switch and peers.
type hubSettings struct {
	// scoper is the hub's language row.
	scoper string
	// packages are the hub's gate.farm.packages.
	packages []string
}

func TestHubFacts_TheStandInAnswersAsTheReaderDoes(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// The dotnet row names libunwind8 and libicu-dev as its system packages, which the reader adds to the hub's own.
	settings := map[string][]hubSettings{
		"none": nil,
		"one":  {{scoper: "dotnet", packages: []string{"git", "libssl-dev"}}},
		"two":  {{scoper: "go", packages: []string{"git"}}, {scoper: "go", packages: []string{"jq"}}},
	}
	// One hub with the farm off is recorded in every row's records: the reader must leave it out of each.
	farmOff := hubforge.NewHub(t, ".")
	gitkit.Git(t, farmOff.PrimeWorktree(), "remote", "set-url", "origin", "https://example.invalid/farm-off.git")
	for name, want := range netkit.HubFactSets() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			stateDir := t.TempDir()
			records, err := hubregistry.Open(stateDir)
			if err != nil {
				t.Fatal(err)
			}
			setKey := func(h *hubforge.Hub, layer configengine.Layer, key, value string) {
				t.Helper()
				pairs := []yamlengine.KV{{Key: key, Value: value}}
				if _, err := configengine.Set(fabricengine.ConfigDirs(h.Location), gateslot.ConfigSpec(), layer, pairs); err != nil {
					t.Fatal(err)
				}
			}
			record := func(h *hubforge.Hub) {
				t.Helper()
				if err := records.Record(hubregistry.Entry{HubPath: h.Path, Shortname: hubforge.TestShortname, RecordedAt: time.Now()}); err != nil {
					t.Fatal(err)
				}
			}

			for i, hub := range want {
				h := hubforge.NewHub(t, ".")
				setKey(h, configengine.LayerDefault, "scoper", settings[name][i].scoper)
				setKey(h, configengine.LayerDefault, gateslot.FarmEnabledKey, "true")
				setKey(h, configengine.LayerMachine, gateslot.FarmPeersKey, "["+strings.Join(hub.Peers, ", ")+"]")
				if packages := settings[name][i].packages; len(packages) > 0 {
					setKey(h, configengine.LayerDefault, gateslot.FarmPackagesKey, "["+strings.Join(packages, ", ")+"]")
				}
				gitkit.Git(t, h.PrimeWorktree(), "remote", "set-url", "origin", hub.Origin)
				record(h)
			}
			record(farmOff)

			got, err := hubFactsReader{State: func() (string, error) { return stateDir, nil }}.Hubs()
			if err != nil {
				t.Fatal(err)
			}
			standIn, err := netkit.StandInHubFacts{Set: name}.Hubs()
			if err != nil {
				t.Fatal(err)
			}
			// The stand-in holds what a hub is named by to a peer, and no listener that takes farm connections or runs.
			ownEnd := cmpopts.IgnoreFields(peerservice.Hub{}, "Name", "Row", "Token", "Listener", "HoldRuns", "Calls")
			if diff := cmp.Diff(standIn, got, cmpopts.EquateEmpty(), ownEnd); diff != "" {
				t.Errorf("hubFactsReader.Hubs() differs from the stand-in's %q set (-stand-in +reader):\n%s", name, diff)
			}
		})
	}
}
