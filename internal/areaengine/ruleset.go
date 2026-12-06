// ruleset.go is the pure core of an area's Landlock ruleset: the paths it grants with which rights,
// and the area files and hubs the start refuses because a write grant would reach a host input.

package areaengine

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
)

// The Landlock ABI 9 filesystem rights, with the kernel header's bit for each.
const (
	accessExecute    uint64 = 1 << 0
	accessWriteFile  uint64 = 1 << 1
	accessReadFile   uint64 = 1 << 2
	accessReadDir    uint64 = 1 << 3
	accessRemoveFile uint64 = 1 << 5
	accessMakeSocket uint64 = 1 << 9
	accessIoctlDev   uint64 = 1 << 15

	// AccessResolveUnix is LANDLOCK_ACCESS_FS_RESOLVE_UNIX, the right to connect to a unix socket file.
	// golang.org/x/sys defines no constant for it, so it carries the kernel header's value.
	AccessResolveUnix uint64 = 1 << 16

	// HandledAccess is every filesystem right Landlock ABI 9 defines, AccessResolveUnix included.
	// The ruleset handles no right of a later ABI, so an area behaves the same on every kernel from ABI 9.
	HandledAccess uint64 = 1<<17 - 1

	// accessDirectoryOnly is every right that Landlock refuses on a rule whose path is not a directory.
	accessDirectoryOnly uint64 = (1<<14 - 1) &^ (accessExecute | accessWriteFile | accessReadFile)

	accessRead      = accessReadFile | accessReadDir
	accessReadExec  = accessRead | accessExecute
	accessReadWrite = accessRead | accessWriteFile | accessIoctlDev
)

// The sources of a Rule: lym's geometry, or a row of the area file.
const (
	// SourceDerived marks a rule lym derives from its own geometry.
	SourceDerived = "derived"
	// SourceFile marks a rule that a row of the area file adds.
	SourceFile = "file"
)

// Rule is one Landlock path rule of an area's ruleset.
type Rule struct {
	// Path is the absolute path the rule covers.
	Path string
	// Access is the mask of Landlock ABI 9 filesystem rights the rule grants.
	Access uint64
	// Source is SourceDerived or SourceFile.
	Source string
	// Dir reports whether Path is a directory, and not a single file.
	Dir bool
}

// Geometry carries the paths lym derives for one hub's area, each told by the caller that gathered them.
// A path left empty names something that does not exist on this machine, and gets no rule.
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
	// GitConfigFile is `~/.gitconfig`, a single file.
	GitConfigFile string
	// GitConfigDir is `~/.config/git`.
	GitConfigDir string
	// MachineRecord is `~/.config/lym/machine.json`, a single file.
	MachineRecord string
	// ClaudeAccountsDir is lym's machine-wide Claude account directory under the per-user lym state directory.
	// Every session launch reserves its account in it.
	ClaudeAccountsDir string
	// KnownHostsFile is `~/.ssh/known_hosts`, a single file, which ssh reads to verify an origin's host key.
	KnownHostsFile string
	// SSHAgentSocket is the ssh agent's socket, through which ssh signs for an origin without reading a private key.
	SSHAgentSocket string
	// Home is the user's home directory.
	Home string
	// Files lists the paths among the area file's rows that are single files on disk, never directories.
	Files []string
	// HostInputs lists every host input a write grant must not reach.
	HostInputs []string
}

// systemReadDirs are the directories every area may read.
var systemReadDirs = []string{"/proc", "/sys", "/dev", "/run"}

// Ruleset answers the Landlock path rules of the area of geom and file, in a fixed order.
// Only four kinds of rule carry AccessResolveUnix:
// the supervisor's socket, the creel root, the ssh agent's socket and each connect row.
// Nothing grants write on /tmp, $HOME, ~/.config or the host's Go caches.
func Ruleset(geom Geometry, file File) []Rule {
	builder := rulesBuilder{files: geom.Files}
	for _, dir := range systemReadDirs {
		builder.add(dir, accessRead, SourceDerived, true)
	}
	builder.add(geom.HubDir, accessRead, SourceDerived, true)
	builder.add(geom.TokenDir, accessRead, SourceDerived, true)
	builder.add(geom.SlackDir, accessRead, SourceDerived, true)
	builder.add(geom.GitConfigFile, accessReadFile, SourceDerived, false)
	builder.add(geom.GitConfigDir, accessRead, SourceDerived, true)
	builder.add(geom.MachineRecord, accessReadFile, SourceDerived, false)
	builder.add(geom.KnownHostsFile, accessReadFile, SourceDerived, false)
	for _, path := range file.Read {
		builder.addFileRow(path, accessRead)
	}
	for _, path := range file.Exec {
		builder.addFileRow(path, accessReadExec)
	}

	writable := HandledAccess &^ AccessResolveUnix
	builder.add(geom.HubRoot, writable, SourceDerived, true)
	builder.add(geom.AreaRoot, writable, SourceDerived, true)
	builder.add(geom.GoBuildCache, writable, SourceDerived, true)
	builder.add(geom.GoModCache, writable, SourceDerived, true)
	builder.add(geom.ClaudeAccountsDir, writable, SourceDerived, true)
	for _, path := range file.Write {
		builder.addFileRow(path, writable)
	}
	builder.add(geom.HubCreelDir, accessMakeSocket|accessRemoveFile, SourceDerived, true)
	builder.add("/dev/null", accessReadWrite, SourceDerived, false)
	builder.add("/dev/pts", accessReadWrite, SourceDerived, true)
	builder.add("/dev/ptmx", accessWriteFile|accessIoctlDev, SourceDerived, false)

	builder.add(geom.SupervisorSocket, AccessResolveUnix, SourceDerived, false)
	builder.add(geom.CreelRoot, AccessResolveUnix, SourceDerived, true)
	builder.add(geom.SSHAgentSocket, AccessResolveUnix, SourceDerived, false)
	for _, path := range file.Connect {
		builder.addFileRow(path, AccessResolveUnix)
	}
	return builder.rules
}

// rulesBuilder collects the rules of a ruleset.
type rulesBuilder struct {
	files []string
	rules []Rule
}

// add appends a rule for path, and none for an empty path.
// A rule on a single file loses the rights Landlock refuses on a path that is not a directory.
func (b *rulesBuilder) add(path string, access uint64, source string, dir bool) {
	if path == "" {
		return
	}
	if !dir {
		access &^= accessDirectoryOnly
	}
	b.rules = append(b.rules, Rule{Path: path, Access: access, Source: source, Dir: dir})
}

// addFileRow appends a rule for a row of the area file, a directory unless the geometry lists it as a file.
func (b *rulesBuilder) addFileRow(path string, access uint64) {
	b.add(path, access, SourceFile, !slices.Contains(b.files, path))
}

// CheckWrites refuses a write grant that lies on, under or above a host input, or on or above $HOME.
// The write grants are the file's write rows and the derived ones: the hub root, the area root, the area's Go caches.
// The hub's own creel socket directory is an exception: it sits in the host's lym temp root by design.
// So is lym's machine-wide Claude account directory, which sits in lym's state.
// lym on the host reads its records as data and runs nothing from them.
// So are the grants on /dev/null, /dev/pts and /dev/ptmx, which are no write grant of the file or the geometry.
// The error names the grant, the input it meets and the way forward.
func CheckWrites(geom Geometry, file File) error {
	grants := []string{geom.HubRoot, geom.AreaRoot, geom.GoBuildCache, geom.GoModCache}
	grants = append(grants, file.Write...)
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
