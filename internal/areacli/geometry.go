// geometry.go gathers from this machine what the area's pure write checks are told about one hub.

package areacli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// The area's own Go caches under the hub's area directory.
const (
	goBuildCacheDirName = "go-build"
	goModCacheDirName   = "go-mod"
)

// pseudoTerminalDir holds the pseudo-terminals.
const pseudoTerminalDir = "/dev/pts"

// terminalAndSinkDevices are the device files outside pseudoTerminalDir that name a terminal or a sink.
var terminalAndSinkDevices = []string{"/dev/tty", "/dev/ptmx", "/dev/null"}

// userDirsRunByTheDesktopare the directories under the home directory whose content the user's session runs.
var userDirsRunByTheDesktop = []string{".config/autostart", ".config/systemd", ".local/bin"}

// Names of tmux's socket directory: the variable that places it, its default parent and the prefix before the user's id.
const (
	tmuxTempDirEnv    = "TMUX_TMPDIR"
	defaultTmuxParent = "/tmp"
	tmuxDirPrefix     = "tmux-"
)

// goTool is the Go command whose toolchain and caches the area is told about.
const goTool = "go"

// goInstall is the Go toolchain and the caches of this user, each empty on a machine with no Go on PATH.
type goInstall struct {
	Root       string `json:"GOROOT"`
	BuildCache string `json:"GOCACHE"`
	ModCache   string `json:"GOMODCACHE"`
}

// machine is what this machine holds that an area is told about, whichever hub it is for.
type machine struct {
	home string
	// installs are the engines' installations.
	installs []shuttleengine.HostInstall
	// marketplaces are the local directories and install locations the user's plugin marketplaces name.
	marketplaces []string
	toolchain    goInstall
	// lymDir is the directory of the lym binary the area executes, links resolved, and empty for none.
	lymDir string
	// sshAgentSocket is the ssh agent's socket SSH_AUTH_SOCK names, empty when it names no socket.
	sshAgentSocket string
}

// gatherMachine reads what this machine holds that an area is told about, the running lym binary included.
func gatherMachine() (machine, error) {
	binary, err := selfexec.LymBinary()
	if err != nil {
		return machine{}, fmt.Errorf("area: find the running lym binary: %w", err)
	}
	return gatherMachineFor(binary)
}

// gatherMachineFor reads what this machine holds that an area is told about, with lymBinary as the lym the area executes.
// An empty lymBinary names no lym.
func gatherMachineFor(lymBinary string) (machine, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return machine{}, fmt.Errorf("area: the home directory does not resolve: %w; way forward: set HOME", err)
	}
	m := machine{home: home, installs: shuttleengines.HostInstalls(home)}
	if m.marketplaces, err = marketplaceDirs(m.installs); err != nil {
		return machine{}, err
	}
	if m.toolchain, err = findGoInstall(); err != nil {
		return machine{}, err
	}
	if lymBinary != "" {
		resolved, err := filepath.EvalSymlinks(lymBinary)
		if err != nil {
			return machine{}, fmt.Errorf("area: resolve the lym binary %s: %w", lymBinary, err)
		}
		m.lymDir = filepath.Dir(resolved)
	}
	m.sshAgentSocket = agentSocket()
	return m, nil
}

// ifExists answers path when something exists there, and empty otherwise.
func ifExists(path string) string {
	if _, err := os.Stat(path); err != nil {
		return ""
	}
	return path
}

// agentSocket answers the ssh agent's socket SSH_AUTH_SOCK names, and empty when it names no absolute path of a socket.
func agentSocket() string {
	path := os.Getenv(areaengine.SSHAgentSocketEnv)
	if !filepath.IsAbs(path) {
		return ""
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Type() != fs.ModeSocket {
		return ""
	}
	return path
}

// marketplaceDirs answers the local directories and install locations of every marketplace list of installs.
// A list that does not exist names none.
func marketplaceDirs(installs []shuttleengine.HostInstall) ([]string, error) {
	var dirs []string
	for _, install := range installs {
		if install.MarketplaceList == "" {
			continue
		}
		data, err := os.ReadFile(install.MarketplaceList)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("area: read the known marketplaces %s: %w", install.MarketplaceList, err)
		}
		listed, err := areaengine.MarketplaceDirs(data)
		if err != nil {
			return nil, fmt.Errorf("%w; way forward: correct or remove %s", err, install.MarketplaceList)
		}
		dirs = append(dirs, listed...)
	}
	return dirs, nil
}

// findGoInstall asks the go on PATH for its toolchain and caches, and answers none when PATH holds no go.
// The toolchain's links are resolved.
func findGoInstall() (goInstall, error) {
	goPath, err := exec.LookPath(goTool)
	if err != nil {
		return goInstall{}, nil
	}
	cmd := exec.Command(goPath, "env", "-json", "GOROOT", "GOCACHE", "GOMODCACHE")
	// The root of the file system holds no module, whose go line could pick another toolchain.
	cmd.Dir = string(filepath.Separator)
	logger.Debug("area: ask go for its toolchain", "argv", cmd.Args)
	output, err := cmd.Output()
	logger.Debug("area: go answered", "err", err)
	if err != nil {
		return goInstall{}, fmt.Errorf("area: ask %s for its toolchain: %w; way forward: repair the go on PATH, or take it off PATH", goPath, err)
	}
	var install goInstall
	if err := json.Unmarshal(output, &install); err != nil {
		return goInstall{}, fmt.Errorf("area: decode the answer of %s env: %w", goPath, err)
	}
	if install.Root, err = filepath.EvalSymlinks(install.Root); err != nil {
		return goInstall{}, fmt.Errorf("area: resolve the Go toolchain: %w", err)
	}
	return install, nil
}

// hostTmuxDir answers the directory tmux places this user's sockets in outside an area.
func hostTmuxDir() string {
	parent := os.Getenv(tmuxTempDirEnv)
	if parent == "" {
		parent = defaultTmuxParent
	}
	return filepath.Join(parent, fmt.Sprintf("%s%d", tmuxDirPrefix, os.Getuid()))
}

// hostGeometry gathers the geometry of the area of the hub at hubPath, a canonical path.
// It takes the area file file and the hub's grant list grants.
// A path grant whose path does not exist is left out, and an ssh agent socket that SSH_AUTH_SOCK does not name is empty.
// It creates the lym temp root and the machine-wide Claude account directory when absent, and nothing in the hub.
func hostGeometry(hubPath string, file areaengine.File, grants map[string]areaengine.Grant) (areaengine.Geometry, error) {
	m, err := gatherMachine()
	if err != nil {
		return areaengine.Geometry{}, err
	}
	return hostGeometryOf(hubPath, file, grants, m)
}

// hostGeometryOf gathers the geometry of the area of the hub at hubPath, a canonical path, on the machine m.
// It creates the lym temp root and the machine-wide Claude account directory when absent, and nothing in the hub.
func hostGeometryOf(hubPath string, file areaengine.File, grants map[string]areaengine.Grant, m machine) (areaengine.Geometry, error) {
	p, err := placesOf(hubPath)
	if err != nil {
		return areaengine.Geometry{}, err
	}
	tempRoot, err := lymtemp.ProcessRoot()
	if err != nil {
		return areaengine.Geometry{}, fmt.Errorf("area: open the lym temp root: %w; way forward: remove the directory it names, or give it to the user with mode 0700", err)
	}
	records, err := hubregistry.Open(p.userStateDir)
	if err != nil {
		return areaengine.Geometry{}, err
	}
	hubs, err := records.Live()
	if err != nil {
		return areaengine.Geometry{}, err
	}
	// A session's account reservation writes the directory from the first launch, so it exists before any area starts.
	claudeAccountsDir := filepath.Join(p.userStateDir, lymdirs.ClaudeRegistryDirName)
	if err := os.MkdirAll(claudeAccountsDir, 0o700); err != nil {
		return areaengine.Geometry{}, fmt.Errorf("area: create the Claude account directory: %w; way forward: remove what stands at %s, or give it to the user", err, claudeAccountsDir)
	}
	areaDir := areaengine.HubAreaDir(hubPath)
	geom := areaengine.Geometry{
		HubRoot:           hubPath,
		AreaRoot:          lymtemp.AreaRootPath(os.TempDir(), os.Getuid(), hubPath),
		GoBuildCache:      filepath.Join(areaDir, goBuildCacheDirName),
		GoModCache:        filepath.Join(areaDir, goModCacheDirName),
		HostTempRoot:      tempRoot.Path(),
		CreelRoot:         filepath.Join(tempRoot.Path(), lymdirs.CreelSocketRootName),
		HubCreelDir:       filepath.Dir(hubgeom.CreelSocketPath(tempRoot.Path(), file.Shortname, hubPath)),
		SupervisorSocket:  areaengine.SupervisorSocket(p.stateDir),
		HubDir:            hubregistry.HubDir(p.userStateDir),
		TokenDir:          p.tokenDir(),
		SlackDir:          filepath.Join(p.stateDir, lymdirs.SlackDirName),
		StrandIdentityDir: filepath.Join(p.userStateDir, lymdirs.ReedIdentityDirName),
		ClaudeAccountsDir: claudeAccountsDir,
		SSHAgentSocket:    m.sshAgentSocket,
		Home:              m.home,
	}
	geom.Files = singleFiles(file)
	if geom.Grants, err = resolvePathGrants(grants, grantPlaces(hubPath, p, geom)); err != nil {
		return areaengine.Geometry{}, err
	}
	if geom.HostInputs, err = hostInputs(geom, file, p, m, hubs); err != nil {
		return areaengine.Geometry{}, err
	}
	return geom, nil
}

// grantPlaces answers the directories the placeholders of a grant's path stand for.
// They are those of the area of geom, which is the area of the hub at hubPath with the places p.
func grantPlaces(hubPath string, p places, geom areaengine.Geometry) areaengine.GrantPlaces {
	return areaengine.GrantPlaces{
		Home:      geom.Home,
		AreaDir:   areaengine.HubAreaDir(hubPath),
		LymConfig: p.configDir,
		CreelRoot: geom.CreelRoot,
	}
}

// resolvePathGrants resolves the path grants of grants on this machine, with places for their placeholders.
// A path whose last element holds a `*` stands for every path it matches.
// A path that does not exist gets no grant, so a default naming a file this machine lacks grants nothing.
// A grant carries the path with every symbolic link resolved, so the write check judges a link's target.
func resolvePathGrants(grants map[string]areaengine.Grant, places areaengine.GrantPlaces) ([]areaengine.PathGrant, error) {
	var resolved []areaengine.PathGrant
	for _, grant := range areaengine.GrantsOf(grants, areaengine.GrantKindPath) {
		path, err := areaengine.ExpandGrantPath(grant.Path, places)
		if err != nil {
			return nil, fmt.Errorf("area: the grant on %s %w", grant.Path, err)
		}
		matches := []string{path}
		if strings.Contains(filepath.Base(path), areaengine.GrantPathPattern) {
			if matches, err = filepath.Glob(path); err != nil {
				return nil, fmt.Errorf("area: the grant on %s holds no valid pattern: %w", grant.Path, err)
			}
		}
		for _, match := range matches {
			target, err := filepath.EvalSymlinks(match)
			if err != nil {
				continue
			}
			info, err := os.Stat(target)
			if err != nil {
				continue
			}
			resolved = append(resolved, areaengine.PathGrant{
				Path:   target,
				Named:  match,
				Access: slices.Clone(grant.Access),
				Dir:    info.IsDir(),
				Device: isTerminalOrSink(target, info.Mode()),
			})
		}
	}
	return resolved, nil
}

// isTerminalOrSink reports whether path, of the file mode mode, is a character device that names a terminal or a sink.
func isTerminalOrSink(path string, mode fs.FileMode) bool {
	if mode&fs.ModeCharDevice == 0 {
		return false
	}
	return slices.Contains(terminalAndSinkDevices, path) || filepath.Dir(path) == pseudoTerminalDir
}

// areaPathOf answers the area's PATH from hostPath, the host's PATH, when grants hold a path_from_exec grant.
// It keeps the directories of hostPath that lie within, or hold, an execute row of file or an execute grant of geom.
// With no such grant it answers empty, which keeps the host's PATH.
func areaPathOf(grants map[string]areaengine.Grant, file areaengine.File, geom areaengine.Geometry, hostPath string) string {
	if len(areaengine.GrantsOf(grants, areaengine.GrantKindPathFromExec)) == 0 {
		return ""
	}
	execRows := slices.Clone(file.Exec)
	for _, grant := range geom.Grants {
		if grant.Executes() {
			// The host's PATH may spell the directory either way.
			execRows = append(execRows, grant.Path, grant.Named)
		}
	}
	return areaengine.AreaPath(hostPath, execRows)
}

// shellRCOf answers the area shell's rc file of the hub at hubPath when grants hold a shell_rc grant.
// It answers empty otherwise.
func shellRCOf(grants map[string]areaengine.Grant, hubPath string) string {
	if len(areaengine.GrantsOf(grants, areaengine.GrantKindShellRC)) == 0 {
		return ""
	}
	return areaengine.ShellRCFile(hubPath)
}

// singleFiles answers the paths among the rows of file that exist and are no directory.
func singleFiles(file areaengine.File) []string {
	var files []string
	for _, path := range slices.Concat(file.Read, file.Write, file.Exec, file.Connect) {
		if info, err := os.Stat(path); err == nil && !info.IsDir() {
			files = append(files, path)
		}
	}
	return files
}

// hostInputs lists every input of the programs outside the area that a write grant of geom and file must not reach.
// They are what the area only reads or executes outside the hub, the config's path grants that write nothing included.
// They are the directories on PATH and the home directory's dot entries.
// They are the other recorded hubs and their area roots, lym's own state, and the user's setup, tools and caches.
func hostInputs(geom areaengine.Geometry, file areaengine.File, p places, m machine, hubs []hubregistry.Entry) ([]string, error) {
	inputs := []string{
		"/proc", "/sys", "/dev", "/run",
		geom.HubDir, geom.TokenDir, geom.SlackDir, geom.StrandIdentityDir, p.areaFile(), p.grantsFile(), p.stateDir, geom.HostTempRoot, hostTmuxDir(),
		m.lymDir, m.toolchain.Root, m.toolchain.BuildCache, m.toolchain.ModCache,
	}
	for _, grant := range geom.Grants {
		if !grant.Writes() {
			// A write on the link's own place would change what the name leads to.
			inputs = append(inputs, grant.Path, grant.Named)
		}
	}
	for _, dir := range userDirsRunByTheDesktop {
		inputs = append(inputs, filepath.Join(m.home, filepath.FromSlash(dir)))
	}
	for _, install := range m.installs {
		inputs = append(inputs, install.ConfigHome)
		inputs = append(inputs, install.Programs...)
	}
	inputs = append(inputs, m.marketplaces...)
	for _, row := range slices.Concat(file.Read, file.Exec) {
		if !isWithin(row, geom.HubRoot) {
			inputs = append(inputs, row)
		}
	}
	inputs = append(inputs, filepath.SplitList(os.Getenv("PATH"))...)
	entries, err := os.ReadDir(m.home)
	if err != nil {
		return nil, fmt.Errorf("area: list the home directory %s: %w", m.home, err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			inputs = append(inputs, filepath.Join(m.home, entry.Name()))
		}
	}
	for _, hub := range hubs {
		if hub.HubPath != geom.HubRoot {
			inputs = append(inputs, hub.HubPath, lymtemp.AreaRootPath(os.TempDir(), os.Getuid(), hub.HubPath))
		}
	}
	// A relative or empty entry names no fixed directory.
	return slices.DeleteFunc(inputs, func(input string) bool { return !filepath.IsAbs(input) }), nil
}
