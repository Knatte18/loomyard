// prune.go removes what a server keeps of each peer the machine's farm role no longer covers.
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

// pruneRevokedPeers removes what each of roots holds of every peer the policy does not cover.
// No run of such a peer may be under way in roots.
// A policy that is missing or cannot be read says nothing about any peer, so it removes nothing.
// A removal that fails is warned about.
func pruneRevokedPeers(opts Options, roots farmRoots) {
	policy, err := writtenPolicy(opts)
	if err != nil {
		netlog.Warn("farmserve: no peer's directory is removed, since the policy is not read", "path", opts.PolicyFile, "err", err)
		return
	}
	for _, root := range roots.all() {
		if err := root.removeSetAside(); err != nil {
			netlog.Warn("farmserve: what a dropped peer left stays", "dir", root.dir, "err", err)
		}
		names, err := root.peerNames()
		if err != nil {
			netlog.Warn("farmserve: the peers' directories are not listed", "dir", root.dir, "err", err)
			continue
		}
		for _, name := range names {
			if _, covered := policy.Accepts(name); covered {
				continue
			}
			if err := root.removePeer(name); err != nil {
				netlog.Warn("farmserve: the directory of a peer no longer covered stays", "dir", root.dir, "peer", name, "err", err)
				continue
			}
			netlog.Info("farmserve: removed the directory of a peer no longer covered", "dir", root.dir, "peer", name)
		}
	}
}

// pruneIdentities removes the identity of each peer that the policy does not cover and no root holds a file of,
// so another peer may take it.
// roots are those of an own-user server, with a RAM root.
// It removes none while the server has no disk root, whose directory may still hold such files.
func pruneIdentities(opts Options, roots farmRoots) {
	policy, err := writtenPolicy(opts)
	if err != nil || roots.disk == nil {
		return
	}
	held := map[string]bool{}
	for _, root := range roots.all() {
		names, err := root.peerNames()
		if err != nil {
			netlog.Warn("farmserve: no peer's identity is removed, since a root is not listed", "dir", root.dir, "err", err)
			return
		}
		for _, name := range names {
			held[name] = true
		}
	}
	own := roots.ram.own
	names, err := dirNames(own.dir())
	if err != nil {
		netlog.Warn("farmserve: the peers' identities are not listed", "dir", own.dir(), "err", err)
		return
	}
	for _, name := range names {
		if _, covered := policy.Accepts(name); covered || held[name] {
			continue
		}
		if err := removeTree(filepath.Join(own.dir(), name)); err != nil {
			netlog.Warn("farmserve: the identity of a peer no longer covered stays", "peer", name, "err", err)
		}
	}
}

// writtenPolicy returns the policy written for opts.
func writtenPolicy(opts Options) (peerengine.Policy, error) {
	if _, err := os.Stat(opts.PolicyFile); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return peerengine.Policy{}, fmt.Errorf("farmserve: no policy is written yet: %w", err)
		}
		return peerengine.Policy{}, fmt.Errorf("farmserve: read the policy: %w", err)
	}
	return opts.policy()
}
