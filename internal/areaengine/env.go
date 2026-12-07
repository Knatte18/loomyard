// env.go builds the environments of an area's processes and of the attach client from allow lists.
// It also tells where an engine's config directory lives inside an area.

package areaengine

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// AreaDirEnv names the variable that carries the hub's area directory into the area.
// It only places a directory inside the agent's own grants; whether a process is inside comes from the inside test.
const AreaDirEnv = "LYM_AREA_DIR"

// SSHAgentSocketEnv names the variable that tells ssh its agent's socket.
// The area's environment sets it only to the socket the area's ruleset grants a connect on.
const SSHAgentSocketEnv = "SSH_AUTH_SOCK"

// The variables the area's environment keeps from the host, by exact name and by prefix.
const (
	pathEnv      = "PATH"
	homeEnv      = "HOME"
	userEnv      = "USER"
	logNameEnv   = "LOGNAME"
	shellEnv     = "SHELL"
	termEnv      = "TERM"
	colorTermEnv = "COLORTERM"
	langEnv      = "LANG"
	timeZoneEnv  = "TZ"
	localePrefix = "LC_"

	// logFileEnv names the file outside the area the logger writes to, which no area process takes.
	logFileEnv = "LYM_LOG_FILE"
)

// The variables the supervisor sets for the area.
const (
	tempDirEnv      = "TMPDIR"
	goTempDirEnv    = "GOTMPDIR"
	tmuxTempDirEnv  = "TMUX_TMPDIR"
	goBuildCacheEnv = "GOCACHE"
	goModCacheEnv   = "GOMODCACHE"
)

// The git configuration variables that set the area's credential helper.
const (
	gitConfigCountEnv = "GIT_CONFIG_COUNT"
	gitConfigKeyEnv   = "GIT_CONFIG_KEY_"
	gitConfigValueEnv = "GIT_CONFIG_VALUE_"
	// gitHelperCommandSuffix follows the lym binary in the credential helper's command.
	gitHelperCommandSuffix = " area git-credential"
)

// keptNames is every variable the area's environment keeps from the host by exact name.
var keptNames = []string{pathEnv, homeEnv, userEnv, logNameEnv, shellEnv, termEnv, colorTermEnv, langEnv, timeZoneEnv}

// clientNames is every variable the attach client's environment keeps from the host by exact name.
var clientNames = []string{termEnv, colorTermEnv, langEnv, timeZoneEnv}

// EnvRoots carries what the supervisor sets in the area's environment.
type EnvRoots struct {
	// RunDirectory is the lymtemp run directory the supervisor holds under the area root.
	RunDirectory string
	// AreaRoot is the area's temp root.
	AreaRoot string
	// GoBuildCache is the area's own Go build cache.
	GoBuildCache string
	// GoModCache is the area's own Go module cache.
	GoModCache string
	// HubAreaDirectory is the hub's area directory, which holds the area's engine config directories.
	HubAreaDirectory string
	// StateHome is the host's base of lym's per-user state directory, which lym inside reads its state under.
	StateHome string
	// GitHost is the host git takes its credential from the area's helper for.
	GitHost string
	// LymBinary is the path of the lym binary the credential helper runs.
	LymBinary string
	// SSHAgentSocket is the ssh agent's socket the area may connect to, empty for none.
	SSHAgentSocket string
	// Path is the area's PATH, which replaces the host's; empty keeps the host's.
	Path string
	// KeptNames are the LYM_ variables the area keeps from the host.
	KeptNames []string
	// ShellRC is the rc file an area shell starts from, empty for none.
	ShellRC string
}

// Env builds the environment of the area's processes from the host's environment host and the supervisor's roots.
// Of host it keeps only PATH, HOME, USER, LOGNAME, SHELL, TERM, COLORTERM, LANG, LC_* and TZ.
// It also keeps the LYM_ variables roots keeps.
// It drops LYM_LOG_FILE and the spawning process's trace and strand identity.
// It replaces PATH when roots names one.
// It sets the temp directories, the Go caches, the area directory and the git credential helper from roots.
// It sets LYM_STATE_HOME to the state base roots names,
// so a provider whose launch moves XDG_STATE_HOME moves no state of the lym calls its tools run.
// It names the area shell's rc file when roots names one.
// It sets SSH_AUTH_SOCK only to the agent socket roots names.
// So no bus variable or token the operator exports reaches a process of the area.
// Of the ssh agent, only the socket the area is granted reaches it.
func Env(host []string, roots EnvRoots) []string {
	var kept []string
	for _, entry := range host {
		name, _, _ := strings.Cut(entry, "=")
		if name == AreaDirEnv || name == standalonestate.StateHomeEnv || name == logFileEnv || !keepsInArea(name, roots.KeptNames) {
			continue
		}
		if name == pathEnv && roots.Path != "" {
			entry = pathEnv + "=" + roots.Path
		}
		kept = append(kept, entry)
	}
	env := reedengine.StripSpawnIdentity(kept)
	if roots.ShellRC != "" {
		env = append(env, reedengine.AreaShellRCEnv+"="+roots.ShellRC)
	}
	env = append(env,
		tempDirEnv+"="+roots.RunDirectory,
		goTempDirEnv+"="+roots.RunDirectory,
		tmuxTempDirEnv+"="+roots.AreaRoot,
		goBuildCacheEnv+"="+roots.GoBuildCache,
		goModCacheEnv+"="+roots.GoModCache,
		AreaDirEnv+"="+roots.HubAreaDirectory,
		standalonestate.StateHomeEnv+"="+roots.StateHome,
	)
	// The first value is empty, which resets the list of helpers the host's git configuration names.
	helperKey := "credential.https://" + roots.GitHost + ".helper"
	env = append(env,
		gitConfigCountEnv+"=2",
		gitConfigKeyEnv+"0="+helperKey,
		gitConfigValueEnv+"0=",
		gitConfigKeyEnv+"1="+helperKey,
		gitConfigValueEnv+"1=!"+roots.LymBinary+gitHelperCommandSuffix,
	)
	if roots.SSHAgentSocket != "" {
		env = append(env, SSHAgentSocketEnv+"="+roots.SSHAgentSocket)
	}
	return env
}

// ClientEnv builds the environment of the attach client from the host's environment host.
// It keeps only TERM, COLORTERM, LANG, LC_* and TZ, so no host secret reaches a session through the client.
func ClientEnv(host []string) []string {
	var env []string
	for _, entry := range host {
		name, _, _ := strings.Cut(entry, "=")
		if slices.Contains(clientNames, name) || strings.HasPrefix(name, localePrefix) {
			env = append(env, entry)
		}
	}
	return env
}

// keepsInArea reports whether the area's environment keeps the host variable name.
// lymNames are the LYM_ variables it keeps.
func keepsInArea(name string, lymNames []string) bool {
	return slices.Contains(keptNames, name) || strings.HasPrefix(name, localePrefix) || slices.Contains(lymNames, name)
}

// EngineConfigDir answers the directory of the engine called name inside an area, and whether this process is inside one.
// Inside, the directory is `<$LYM_AREA_DIR>/<name>`.
// It fails when the variable is unset or not an absolute clean path;
// way forward: start the session from a pane of the area.
// Outside an area it answers inside false and no directory.
func EngineConfigDir(name string) (dir string, inside bool, err error) {
	_, inside, err = HostProc().Self()
	if err != nil || !inside {
		return "", false, err
	}
	areaDir := os.Getenv(AreaDirEnv)
	if areaDir == "" || !filepath.IsAbs(areaDir) || filepath.Clean(areaDir) != areaDir {
		return "", true, fmt.Errorf("area: %s is %q, and must be an absolute clean path; way forward: start the session from a pane of the area", AreaDirEnv, areaDir)
	}
	return filepath.Join(areaDir, name), true, nil
}
