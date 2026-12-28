// hubfacts.go implements the peer service's hub facts reader over this machine's hub records and gate config.

package main

import (
	"context"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
)

// hubFactsReader reads the hub facts the peer service names to a peer from this machine's live hubs.
type hubFactsReader struct {
	// State returns the per-user state directory holding the hub records; nil means the peer directories' state.
	State func() (string, error)
}

// Hubs implements peerservice.HubFacts.
// A hub whose prime, gate config or origin does not read is left out with a warning, so one broken hub hides no other.
func (r hubFactsReader) Hubs() ([]peerservice.Hub, error) {
	stateDir, err := r.stateDir()
	if err != nil {
		return nil, err
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		return nil, err
	}
	entries, err := records.Live()
	if err != nil {
		return nil, err
	}
	var hubs []peerservice.Hub
	for _, entry := range entries {
		prime, err := hubgeom.PrimeOfHub(entry.HubPath)
		if err != nil {
			logger.Warn("peer hub facts: a hub's prime does not read, so no peer is told of it", "hub", entry.HubPath, "err", err)
			continue
		}
		config, err := gateslot.LoadConfig(fabricengine.ConfigDirs(prime))
		if err != nil {
			logger.Warn("peer hub facts: a hub's gate config does not read, so no peer is told of it", "hub", entry.HubPath, "err", err)
			continue
		}
		if !config.Farm.Enabled {
			continue
		}
		origin, err := fabricengine.HubOriginURL(entry.HubPath)
		if err != nil {
			logger.Warn("peer hub facts: a hub's origin does not read, so no peer is told of it", "hub", entry.HubPath, "err", err)
			continue
		}
		listener := farmlisten.NewPaths(fabriclayout.HubScratchDir(entry.HubPath))
		languages := config.HubLanguages()
		hubs = append(hubs, peerservice.Hub{
			Origin:    peerengine.StripOriginCredentials(origin),
			Packages:  config.OfferPackages(),
			Name:      entry.Shortname,
			Row:       languages[0],
			OtherRows: languages[1:],
			Token:     gatecli.FarmToken(prime),
			Listener:  listener.Farms,
			HoldRuns: func(ctx context.Context) (func(), error) {
				return farmlisten.HoldRuns(ctx, listener, farmlisten.HoldAnswerBound)
			},
			Calls: func(peer string) (int, error) { return farmlisten.Calls(listener, peer) },
		})
	}
	slices.SortStableFunc(hubs, func(a, b peerservice.Hub) int {
		switch {
		case a.Origin < b.Origin:
			return -1
		case a.Origin > b.Origin:
			return 1
		}
		return 0
	})
	return hubs, nil
}

// stateDir returns the state directory the reader's hub records sit in.
func (r hubFactsReader) stateDir() (string, error) {
	if r.State != nil {
		return r.State()
	}
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return "", err
	}
	return dirs.State, nil
}
