// holds.go checks whether what a machine has installed is a given release.

package lymrelease

import (
	"context"
	"errors"
	"io/fs"
	"time"
)

// Machine holds the facts of a machine that signs or receives releases.
type Machine struct {
	Dirs Dirs
	// Lym and Lymfarm are the paths of the installed binaries.
	Lym     string
	Lymfarm string
	// Home is the home directory that holds Claude Code's files.
	Home string
	// Production says the receiving lym is production-stamped, and only such a machine installs releases.
	Production bool
	// ProbeBound bounds one probe of a new lym.
	ProbeBound time.Duration
	// Probe runs the lym at the path it is given and returns the commit that binary names.
	// An install needs it.
	Probe func(ctx context.Context, lym string) (string, error)
}

// Holds reports whether machine has the release of manifest installed.
// The manifest must already be verified.
// Both installed binaries must hash to the manifest's values.
// The plugin must match its tree hash when Claude Code's record names it, and counts as matching when it does not.
// A missing binary or plugin directory is a mismatch, not an error.
func Holds(machine Machine, manifest Manifest) (bool, error) {
	binaries := []struct{ path, sha256 string }{
		{machine.Lym, manifest.LymSHA256},
		{machine.Lymfarm, manifest.LymfarmSHA256},
	}
	for _, binary := range binaries {
		matches, err := fileHashesTo(binary.path, binary.sha256)
		if err != nil || !matches {
			return false, err
		}
	}
	installed, err := PluginInstalled(machine.Home, manifest.Plugin)
	if err != nil || !installed {
		return err == nil, err
	}
	return treeHashesTo(PluginCacheDir(machine.Home, manifest.Plugin), manifest.PluginTreeHash)
}

// fileHashesTo reports whether the file at path has the SHA-256 want, which a missing file has not.
func fileHashesTo(path, want string) (bool, error) {
	sum, err := FileSHA256(path)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil && sum == want, err
}

// treeHashesTo reports whether the plugin's cache directory dir has the tree hash want, which a missing one has not.
// The entries Claude Code itself writes there do not count.
func treeHashesTo(dir, want string) (bool, error) {
	// The markers are never read, since one that goes away mid-listing would read as a missing directory.
	files, err := diskTreeWithout(dir, inUseDir, orphanedMarker)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return err == nil && TreeHash(files) == want, err
}
