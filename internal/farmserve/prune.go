// prune.go removes at a server's start what it keeps of each peer the machine no longer approves.

package farmserve

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/peerengine"
)

// pruneRevokedPeers removes the directory of each peer the policy does not approve, from each place root and opts name.
// A policy that is missing or cannot be read says nothing about any peer, so it removes nothing.
// A removal that fails is warned about.
func pruneRevokedPeers(opts Options, root *ramRoot) {
	policy, err := writtenPolicy(opts.PolicyFile)
	if err != nil {
		logger.Warn("farmserve: no peer's directory is removed, since the policy is not read", "path", opts.PolicyFile, "err", err)
		return
	}
	parents := []string{pairingsDir(opts.InstallDir)}
	if root != nil {
		parents = append(parents, root.peersDir())
		if root.own != nil {
			parents = append(parents, root.storesDir())
		}
	}
	for _, parent := range parents {
		names, err := dirNames(parent)
		if err != nil {
			logger.Warn("farmserve: the peers' directories are not listed", "dir", parent, "err", err)
			continue
		}
		for _, name := range names {
			if _, approved := policy.Accepts(name); approved {
				continue
			}
			dir := filepath.Join(parent, name)
			if err := removeTree(dir); err != nil {
				logger.Warn("farmserve: the directory of a peer no longer approved stays", "dir", dir, "err", err)
				continue
			}
			logger.Info("farmserve: removed the directory of a peer no longer approved", "dir", dir)
		}
	}
}

// writtenPolicy returns the policy at path, and an error when there is none or it cannot be read.
func writtenPolicy(path string) (peerengine.Policy, error) {
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return peerengine.Policy{}, fmt.Errorf("farmserve: no policy is written yet: %w", err)
		}
		return peerengine.Policy{}, fmt.Errorf("farmserve: read the policy: %w", err)
	}
	return peerengine.ReadPolicy(path)
}
