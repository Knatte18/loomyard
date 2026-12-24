// prune.go removes at a server's start what it keeps of each peer the machine's farm role no longer covers.
// It also removes the pairings an earlier build stored.

package farmserve

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
	"github.com/Knatte18/lymnet/peerengine"
)

// removeStoredPairings removes the pairings an earlier build stored in installDir, tokens included.
// A removal that fails is warned about.
func removeStoredPairings(installDir string) {
	dir := filepath.Join(installDir, netdirs.FarmPairingsDirName)
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		netlog.Warn("farmserve: the pairings an earlier build stored stay", "dir", dir, "err", err)
		return
	}
	netlog.Info("farmserve: removed the pairings an earlier build stored", "dir", dir)
}

// pruneRevokedPeers removes the directory of each peer the policy does not cover from each place in root, nil for none.
// A policy that is missing or cannot be read says nothing about any peer, so it removes nothing.
// A removal that fails is warned about.
func pruneRevokedPeers(opts Options, root *ramRoot) {
	policy, err := writtenPolicy(opts)
	if err != nil {
		netlog.Warn("farmserve: no peer's directory is removed, since the policy is not read", "path", opts.PolicyFile, "err", err)
		return
	}
	if root == nil {
		return
	}
	parents := []string{root.peersDir()}
	if root.own != nil {
		parents = append(parents, root.storesDir())
	}
	for _, parent := range parents {
		names, err := dirNames(parent)
		if err != nil {
			netlog.Warn("farmserve: the peers' directories are not listed", "dir", parent, "err", err)
			continue
		}
		for _, name := range names {
			if _, covered := policy.Accepts(name); covered {
				continue
			}
			dir := filepath.Join(parent, name)
			if err := removeTree(dir); err != nil {
				netlog.Warn("farmserve: the directory of a peer no longer covered stays", "dir", dir, "err", err)
				continue
			}
			netlog.Info("farmserve: removed the directory of a peer no longer covered", "dir", dir)
		}
	}
}

// writtenPolicy returns the policy of opts, and an error when there is none or it cannot be read.
func writtenPolicy(opts Options) (peerengine.Policy, error) {
	if _, err := os.Stat(opts.PolicyFile); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return peerengine.Policy{}, fmt.Errorf("farmserve: no policy is written yet: %w", err)
		}
		return peerengine.Policy{}, fmt.Errorf("farmserve: read the policy: %w", err)
	}
	return opts.policy()
}
