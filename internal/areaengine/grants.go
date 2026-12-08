// grants.go is the pure core of the area's grant list: the kinds of grant, their check and the expansion of a path.
// It also holds what the shell, PATH and variable grants make of the area.

package areaengine

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/shell"
)

// The kinds of an area grant.
const (
	// GrantKindPath grants its access on its path.
	GrantKindPath = "path"
	// GrantKindShellRC starts an area shell from an rc file of the area's own, with its prompt and history file.
	GrantKindShellRC = "shell_rc"
	// GrantKindMachineID has `lym area start` write the machine id on the host before the area starts.
	GrantKindMachineID = "machine_id"
	// GrantKindPathFromExec builds the area's PATH from the host's directories that lie within an execute grant or hold one.
	GrantKindPathFromExec = "path_from_exec"
	// GrantKindEnvKeep keeps the variables it names from the host's environment.
	GrantKindEnvKeep = "env_keep"
)

// grantKinds is every kind a grant may have.
var grantKinds = []string{GrantKindPath, GrantKindShellRC, GrantKindMachineID, GrantKindPathFromExec, GrantKindEnvKeep}

// The access names a path grant takes.
const (
	// grantRead reads files and lists directories at the path.
	grantRead = "read"
	// grantWrite writes files at the path, and does not execute them or connect to sockets there.
	grantWrite = "write"
	// grantExec reads and executes files at the path.
	grantExec = "exec"
	// grantIoctl sends device requests to a device at the path.
	grantIoctl = "ioctl"
	// grantConnect connects to unix sockets at the path.
	grantConnect = "connect"
)

// grantAccessNames is every access name a path grant may hold, sorted.
var grantAccessNames = []string{grantConnect, grantExec, grantIoctl, grantRead, grantWrite}

// The placeholders that may open a path grant's path, each standing for a directory the start resolves.
const (
	// homePlaceholder is the user's home directory.
	homePlaceholder = "~"
	// AreaPlaceholder is the hub's area directory.
	AreaPlaceholder = "{area}"
	// LymConfigPlaceholder is the user's lym config directory.
	LymConfigPlaceholder = "{lym_config}"
	// CreelRootPlaceholder is the directory that holds every hub's creel socket directory on the machine.
	CreelRootPlaceholder = "{creel_root}"
)

// GrantPathPattern is the one pattern character a path grant's last element may hold, which matches files.
const GrantPathPattern = "*"

// keptVariablePrefix opens the name of every variable an env_keep grant may keep.
const keptVariablePrefix = "LYM_"

// shellDirName names the directory under the hub's area directory that holds the area shell's rc file.
const shellDirName = "shell"

// shellRCFileName names the area shell's rc file.
const shellRCFileName = "bashrc"

// Grant is one entry of the area's grant list.
// Only the fields of its kind are set.
// A path grant sets path and access, a shell rc sets prompt and history, and an env_keep grant sets names.
type Grant struct {
	// Kind is one of the GrantKind constants.
	Kind string `yaml:"kind"`
	// Path is the path a path grant covers.
	// It is absolute, or opens with `~` or a placeholder, and a `*` in its last element matches files.
	Path string `yaml:"path,omitempty"`
	// Access lists the access names a path grant grants.
	Access []string `yaml:"access,omitempty"`
	// Prompt is the PS1 of an area shell.
	Prompt string `yaml:"prompt,omitempty"`
	// History is the history file of an area shell, as a path grant's path is written.
	History string `yaml:"history,omitempty"`
	// Names lists the LYM_ variables an env_keep grant keeps.
	Names []string `yaml:"names,omitempty"`
}

// GrantPlaces carries the directories the placeholders of a grant's path stand for.
type GrantPlaces struct {
	// Home is the user's home directory.
	Home string
	// AreaDir is the hub's area directory.
	AreaDir string
	// LymConfig is the user's lym config directory.
	LymConfig string
	// CreelRoot is the directory that holds every hub's creel socket directory.
	CreelRoot string
}

// PathGrant is a path grant resolved on the machine: one existing path and the access names it takes.
type PathGrant struct {
	// Path is the absolute path the grant covers, every symbolic link resolved.
	Path string
	// Named is the absolute path as the grant names it, which may pass through a link.
	Named string
	// Access lists the access names the grant gives.
	Access []string
	// Dir reports whether Path is a directory.
	Dir bool
	// Device reports whether Path is a terminal or sink device, which a write grant may cover though it lies under /dev.
	Device bool
}

// Writes reports whether the grant lets a process write files at its path.
func (grant PathGrant) Writes() bool {
	return slices.Contains(grant.Access, grantWrite)
}

// Executes reports whether the grant lets a process execute files at its path.
func (grant PathGrant) Executes() bool {
	return slices.Contains(grant.Access, grantExec)
}

// checkGrant refuses a grant of an unknown kind.
// It refuses a path grant with no access or an unknown access name.
// It refuses a path grant or shell rc whose path is neither absolute nor opens with `~` or a placeholder.
// It refuses an env_keep grant with no name, or a name that does not start with LYM_.
func checkGrant(grant Grant) error {
	switch grant.Kind {
	case GrantKindPath:
		if len(grant.Access) == 0 {
			return fmt.Errorf("names no access; must hold some of %s", grantAccessNames)
		}
		for _, access := range grant.Access {
			if !slices.Contains(grantAccessNames, access) {
				return fmt.Errorf("names the access %q; must be one of %s", access, grantAccessNames)
			}
		}
		return checkGrantPath(grant.Path)
	case GrantKindShellRC:
		return checkGrantPath(grant.History)
	case GrantKindEnvKeep:
		if len(grant.Names) == 0 {
			return errors.New("names no variable")
		}
		for _, name := range grant.Names {
			if !strings.HasPrefix(name, keptVariablePrefix) {
				return fmt.Errorf("names the variable %q, which does not start with %s", name, keptVariablePrefix)
			}
		}
		return nil
	case GrantKindMachineID, GrantKindPathFromExec:
		return nil
	}
	return fmt.Errorf("has the kind %q; must be one of %s", grant.Kind, grantKinds)
}

// checkGrantPath refuses a path that is empty, or neither absolute nor opening with `~` or a placeholder.
func checkGrantPath(path string) error {
	_, err := ExpandGrantPath(path, GrantPlaces{Home: "/h", AreaDir: "/a", LymConfig: "/c", CreelRoot: "/r"})
	return err
}

// ExpandGrantPath answers path with its opening `~` or placeholder replaced by the directory places names for it.
// It fails for a path that is empty, or that is neither absolute nor opens with one of them as a whole path element.
func ExpandGrantPath(path string, places GrantPlaces) (string, error) {
	opening, rest, _ := strings.Cut(path, "/")
	roots := map[string]string{
		homePlaceholder:      places.Home,
		AreaPlaceholder:      places.AreaDir,
		LymConfigPlaceholder: places.LymConfig,
		CreelRootPlaceholder: places.CreelRoot,
	}
	expanded := path
	if root, known := roots[opening]; known {
		expanded = filepath.Join(root, rest)
	}
	if !filepath.IsAbs(expanded) {
		return "", fmt.Errorf("holds the path %q, which is neither absolute nor opens with ~, %s, %s or %s",
			path, AreaPlaceholder, LymConfigPlaceholder, CreelRootPlaceholder)
	}
	return filepath.Clean(expanded), nil
}

// GrantsOf answers the grants of grants whose kind is kind, in the order of their names.
func GrantsOf(grants map[string]Grant, kind string) []Grant {
	var found []Grant
	for _, name := range slices.Sorted(maps.Keys(grants)) {
		if grants[name].Kind == kind {
			found = append(found, grants[name])
		}
	}
	return found
}

// AreaWriteDirs answers the expanded path of each write grant of grants that lies in areaDir, the hub's area directory.
// It answers them in the order of the grants' names.
// It leaves out a path whose last element holds a pattern, since that names files.
// The area's start creates each, so the grant's path exists from the first start on.
func AreaWriteDirs(grants map[string]Grant, areaDir string) []string {
	var dirs []string
	for _, grant := range GrantsOf(grants, GrantKindPath) {
		if !slices.Contains(grant.Access, grantWrite) {
			continue
		}
		path, err := ExpandGrantPath(grant.Path, GrantPlaces{AreaDir: areaDir})
		if err != nil || !within(path, areaDir) || strings.Contains(filepath.Base(path), GrantPathPattern) {
			continue
		}
		dirs = append(dirs, path)
	}
	return dirs
}

// KeptNames answers every variable the env_keep grants of grants name, sorted and once each.
func KeptNames(grants map[string]Grant) []string {
	var names []string
	for _, grant := range GrantsOf(grants, GrantKindEnvKeep) {
		names = append(names, grant.Names...)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// ShellRCFile answers the path of the area shell's rc file of the hub at hubPath, under the hub's area directory.
func ShellRCFile(hubPath string) string {
	return filepath.Join(HubAreaDir(hubPath), shellDirName, shellRCFileName)
}

// ShellRC answers the content of the area shell's rc file.
// It sets the prompt prompt and the history file history, and the PATH path when path is not empty.
// It reads none of the host's startup files.
func ShellRC(prompt, history, path string) string {
	posix := shell.Posix()
	rc := "# The rc file of a shell inside this hub's closed area; the area's start writes it again.\n" +
		"PS1=" + posix.Quote(prompt) + "\n" +
		"HISTFILE=" + posix.Quote(history) + "\n"
	if path != "" {
		rc += "PATH=" + posix.Quote(path) + "\nexport PATH\n"
	}
	return rc
}

// AreaPath answers the area's PATH from hostPath, the host's PATH:
// each of its directories that lies within an execute row of execRows, or holds one, in hostPath's order and once each.
// A lookup in a directory that only holds a row may find a program the area cannot run beside the one it may.
// With no directory left it answers os.DevNull, where a lookup finds nothing;
// an empty PATH would have a shell search its working directory.
func AreaPath(hostPath string, execRows []string) string {
	var dirs []string
	for _, dir := range filepath.SplitList(hostPath) {
		if !filepath.IsAbs(dir) || slices.Contains(dirs, filepath.Clean(dir)) {
			continue
		}
		dir = filepath.Clean(dir)
		if slices.ContainsFunc(execRows, func(row string) bool { return within(dir, row) || within(row, dir) }) {
			dirs = append(dirs, dir)
		}
	}
	if len(dirs) == 0 {
		return os.DevNull
	}
	return strings.Join(dirs, string(filepath.ListSeparator))
}
