// brokerdial.go builds the dial a tented verb hands the reed-access seam.
// The dial reaches the strand broker through creel's daemon.

package creelcli

import (
	"errors"
	"os"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/strandbroker"
)

// BrokerDial returns the dial that builds the strand broker's client for the hub of location.
func BrokerDial(location *lymcwd.Location) func() (shuttleengine.Broker, error) {
	return func() (shuttleengine.Broker, error) {
		client, err := BrokerClient(location)
		if err != nil {
			return nil, err
		}
		return client, nil
	}
}

// BrokerClient builds the strand broker's client for the hub of location, for its git and sandbox requests.
// The client sends no program claim, since the broker places the caller from its peer and identity record alone.
// It starts no daemon: a process in a tent may not, so an absent daemon is retried and then refused with the way forward.
// Its retry cap is the keep-warm cap of the caller's strand, named by the strand-name environment value.
func BrokerClient(location *lymcwd.Location) (*strandbroker.Client, error) {
	if location == nil || location.HubPath == "" {
		return nil, errors.New("creel: the strand broker needs a hub, and this location is not in one; way forward: call it from a worktree of a lym hub")
	}
	geometry, _, err := hubGeometry(location.HubPath)
	if err != nil {
		return nil, err
	}
	client := creelengine.NewClient(geometry, creelengine.Claim{}, nil, seam.clock)
	keepWarm := shuttleengines.KeepWarm(fabricengine.ConfigDirs(location), os.Getenv(agentname.StrandNameEnv))
	if keepWarm.Fallback != nil {
		logger.Warn("creel: the keep-warm cap did not resolve, so the broker call takes the default", "error", keepWarm.Fallback)
	}
	return strandbroker.NewClient(client, keepWarm.Cap), nil
}
