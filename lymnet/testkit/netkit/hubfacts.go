// hubfacts.go holds the named sets of hub facts and the stand-in that answers with one of them.

package netkit

import (
	"fmt"

	"github.com/Knatte18/lymnet/peerservice"
)

// HubFactSets returns every named set of hub facts, keyed by its name.
// Each set lists its hubs in origin order.
func HubFactSets() map[string][]peerservice.Hub {
	return map[string][]peerservice.Hub{
		"none": nil,
		"one": {
			{
				Origin:   "https://example.invalid/one.git",
				Peers:    []string{"alpha", "beta"},
				Packages: []string{"git", "libssl-dev", "libunwind8", "libicu-dev"},
			},
		},
		"two": {
			{
				Origin:   "https://example.invalid/first.git",
				Peers:    []string{"alpha"},
				Packages: []string{"git"},
			},
			{
				Origin:   "https://example.invalid/second.git",
				Peers:    []string{"beta"},
				Packages: []string{"jq"},
			},
		},
	}
}

// StandInHubFacts is a peerservice.HubFacts that answers with the named set of HubFactSets and no other.
type StandInHubFacts struct {
	// Set is the name of the set to answer with.
	Set string
}

// Hubs returns the hubs of the set named by Set, and an error when no set has that name.
func (s StandInHubFacts) Hubs() ([]peerservice.Hub, error) {
	hubs, ok := HubFactSets()[s.Set]
	if !ok {
		return nil, fmt.Errorf("no hub fact set is named %q", s.Set)
	}
	return hubs, nil
}
