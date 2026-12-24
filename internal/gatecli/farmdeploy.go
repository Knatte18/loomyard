// farmdeploy.go builds the listener's deploys, which install this machine's release on a farm-user peer over SSH.

package gatecli

import (
	"context"
	"os/exec"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/lymnet/farmcore"
	"github.com/Knatte18/lymnet/farmlisten"
	"github.com/Knatte18/lymnet/peerengine"
)

// farmDeploys returns a deploy for each peer of live whose farm machine this machine logs in to as the farm user.
// A peer that takes no such login, and so has no destination, takes releases over its link alone.
// A peer whose deploy cannot be built is left out with a warning, and takes releases over its link.
func farmDeploys(location *lymcwd.Location, live []farmcore.PeerEntry) []farmlisten.Deploy {
	var deploys []farmlisten.Deploy
	for _, entry := range live {
		if entry.Destination == "" {
			continue
		}
		deploy, err := peerDeploy(location, entry)
		if err != nil {
			logger.Warn("gate farm listen: the peer takes releases over its link alone, since no deploy reaches it", "peer", entry.Name, "err", err)
			continue
		}
		deploys = append(deploys, deploy)
	}
	return deploys
}

// peerDeploy returns the deploy that installs this machine's release on the farm machine of entry over SSH.
// The install logs in with this machine's key for the peer and asks the farm user's login to install the release.
// That login runs no lym there.
// The start starts the farm's server there, as `lym gate farm start` does.
// A swap back to the kept release, with what led to it, is posted to the orch of the hub's prime.
func peerDeploy(location *lymcwd.Location, entry farmcore.PeerEntry) (farmlisten.Deploy, error) {
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return farmlisten.Deploy{}, err
	}
	keyPath, err := peerKeyPath(entry.Name)
	if err != nil {
		return farmlisten.Deploy{}, err
	}
	return farmlisten.Deploy{
		Peer: entry.Name,
		Install: func(ctx context.Context) *exec.Cmd {
			return peerengine.SSHCommand(ctx, keyPath, entry.Destination, nil, peerengine.ReleaseInstallWord)
		},
		Start: func(ctx context.Context) error {
			_, err := startFarmServer(ctx, entry)
			return err
		},
		Dir: dirs.DeployDir(entry.Name),
		Report: func(line string) {
			if _, err := orchcli.NotifyPrime(location, farmListenerProgram, line); err != nil {
				logger.Warn("gate farm listen: the orch is not told of a failed deploy check", "line", line, "err", err)
			}
		},
	}, nil
}
