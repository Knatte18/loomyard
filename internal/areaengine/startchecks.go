// startchecks.go is the pure core of the checks an area's start passes:
// the geometry lym derives for a hub's area, the write grants it refuses because they would reach a host input,
// and the hubs it refuses because they hold a local plugin marketplace.

package areaengine

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// Geometry carries the paths lym derives for one hub's area, each told by the caller that gathered them.
// A path left empty names something that does not exist on this machine.
type Geometry struct {
	// HubRoot is the hub's root directory.
	HubRoot string
	// AreaRoot is the area's temp root.
	AreaRoot string
	// GoBuildCache is the area's own Go build cache, under the hub's area directory.
	GoBuildCache string
	// GoModCache is the area's own Go module cache, under the hub's area directory.
	GoModCache string
	// HostTempRoot is the host's lym temp root.
	HostTempRoot string
	// CreelRoot is the directory under the host lym temp root that holds one creel socket directory per hub.
	CreelRoot string
	// HubCreelDir is the hub's own creel socket directory under CreelRoot.
	HubCreelDir string
	// SupervisorSocket is the supervisor's socket file.
	SupervisorSocket string
	// HubDir is the per-user hub directory holding the machine record and the area registry.
	HubDir string
	// TokenDir is the area's token directory.
	TokenDir string
	// SlackDir is the area's Slack directory under its state directory.
	SlackDir string
	// StrandIdentityDir is the per-user directory of reed's strand identity records.
	// The hub's creel daemon, which runs inside the area, reads them to place a caller.
	StrandIdentityDir string
	// ClaudeAccountsDir is lym's machine-wide Claude account directory under the per-user lym state directory.
	// Every session launch reserves its account in it.
	ClaudeAccountsDir string
	// SSHAgentSocket is the ssh agent's socket, through which ssh signs for an origin without reading a private key.
	SSHAgentSocket string
	// Home is the user's home directory.
	Home string
	// Files lists the paths among the area file's rows that are single files on disk, never directories.
	Files []string
	// Grants are the area config's path grants, resolved to the paths that exist on this machine.
	Grants []PathGrant
	// HostInputs lists every host input a write grant must not reach.
	HostInputs []string
}

// CheckWrites refuses a write grant that lies on, under or above a host input, or on or above $HOME.
// The write grants are the file's write rows, the config's path grants that write on no terminal or sink device,
// and the derived ones: the hub root, the area root, the area's Go caches.
// The hub's own creel socket directory is an exception: it sits in the host's lym temp root by design.
// So is lym's machine-wide Claude account directory, which sits in lym's state.
// lym on the host reads its records as data and runs nothing from them.
// So is a config grant the geometry marks as a terminal or sink device.
// Such a device names no file a program outside the area reads.
// The error names the grant, the input it meets and the way forward.
func CheckWrites(geom Geometry, file File) error {
	grants := []string{geom.HubRoot, geom.AreaRoot, geom.GoBuildCache, geom.GoModCache}
	grants = append(grants, file.Write...)
	for _, grant := range geom.Grants {
		if grant.Writes() && !grant.Device {
			grants = append(grants, grant.Path)
		}
	}
	for _, grant := range grants {
		if grant == "" {
			continue
		}
		if geom.Home != "" && within(geom.Home, grant) {
			return fmt.Errorf("area: the write grant %s is on or above the home directory %s; way forward: drop the write row, or move the hub out of the home directory", grant, geom.Home)
		}
		for _, input := range geom.HostInputs {
			if within(grant, input) || within(input, grant) {
				return fmt.Errorf("area: the write grant %s meets the host input %s; way forward: drop the write row, or move the hub out of the input", grant, input)
			}
		}
	}
	return nil
}

// within reports whether path is dir or lies under dir, comparing whole path elements of cleaned paths.
func within(path, dir string) bool {
	relative, err := filepath.Rel(filepath.Clean(dir), filepath.Clean(path))
	if err != nil {
		return false
	}
	return relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator))
}

// knownMarketplace is one entry of Claude Code's known-marketplaces file.
type knownMarketplace struct {
	Source struct {
		Kind string `json:"source"`
		Path string `json:"path"`
	} `json:"source"`
	InstallLocation string `json:"installLocation"`
}

// directorySource is the source kind of a marketplace that is a local directory.
const directorySource = "directory"

// MarketplaceDirs decodes the bytes of Claude Code's known-marketplaces file.
// It answers the path of every marketplace whose source is a local directory.
// It also answers the install location of every marketplace.
// The answer is sorted and holds no duplicates.
func MarketplaceDirs(knownMarketplaces []byte) ([]string, error) {
	var marketplaces map[string]knownMarketplace
	if err := json.Unmarshal(knownMarketplaces, &marketplaces); err != nil {
		return nil, fmt.Errorf("area: decode the known marketplaces: %w", err)
	}
	var dirs []string
	for _, marketplace := range marketplaces {
		if marketplace.Source.Kind == directorySource && marketplace.Source.Path != "" {
			dirs = append(dirs, marketplace.Source.Path)
		}
		if marketplace.InstallLocation != "" {
			dirs = append(dirs, marketplace.InstallLocation)
		}
	}
	slices.Sort(dirs)
	return slices.Compact(dirs), nil
}

// CheckMarketplaces refuses a hub root at hubRoot that holds any of the marketplace paths dirs.
// The error names the path and the way forward: point the marketplace at a clone outside every area hub.
func CheckMarketplaces(hubRoot string, dirs []string) error {
	for _, dir := range dirs {
		if within(dir, hubRoot) {
			return fmt.Errorf("area: the marketplace path %s lies inside the hub %s; way forward: point the marketplace at a clone outside every area hub", dir, hubRoot)
		}
	}
	return nil
}
