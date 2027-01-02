// farmenv.go names the variables of the calling shell that a farm run goes without and its tier's files mention.

package gatecli

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/envconfig"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// machineEnv names the variables that describe a machine, a login, a desktop or a terminal,
// and those a farm sets for a language.
// A farm run has its own value of those a command needs.
var machineEnv = []string{
	"PATH", "HOME", "SHELL", "USER", "LOGNAME", "HOSTNAME", "PWD", "OLDPWD", "SHLVL", "_",
	"TMPDIR", "GOTMPDIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME",
	"TERM", "COLORTERM", "TMUX", "TMUX_PANE",
	"DISPLAY", "WAYLAND_DISPLAY", "XAUTHORITY", "SSH_AUTH_SOCK", "SSH_ASKPASS",
	"XDG_CURRENT_DESKTOP", "XDG_SESSION_TYPE", "KDE_SESSION_VERSION",
	"GOCACHE", "GOMODCACHE", "GOPROXY",
	"DOTNET_ROOT", "DOTNET_DbgEnableMiniDump", "DOTNET_DbgMiniDumpType", "DOTNET_DbgMiniDumpName",
	"DOTNET_EnableCrashReport", "DOTNET_EnableCrashReportOnly", "NUGET_PACKAGES", "RestorePackagesPath",
	"UV_FIND_LINKS", "CARGO_HOME", "npm_config_cache",
}

// leftOutNames returns the sorted names of the variables env holds and sent, a farm run's environment, lacks.
// It leaves out those of machineEnv, lym's own and those an agent session sets for itself.
// It also leaves out those settings names and those no farm command gets from the worktree at root.
func leftOutNames(env, sent []string, root string, settings []string) []string {
	has := map[string]bool{}
	for _, entry := range slices.Concat(sent, settings) {
		name, _, _ := strings.Cut(entry, "=")
		has[name] = true
	}
	env, _ = shuttleengines.EnvScrub().Apply(env)
	var names []string
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if has[name] || slices.Contains(machineEnv, name) || strings.HasPrefix(name, envconfig.ReservedPrefix) || staysOffFarm(entry, root) {
			continue
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// farmRunSettings returns the environment entries that the languages of cfg's farm runs set over a run.
func farmRunSettings(cfg gateslot.Config) []string {
	var settings []string
	for _, language := range cfg.FarmLanguages() {
		if farm, ok := cfg.Languages.FarmOf(string(language)); ok {
			settings = append(settings, farm.RunSettings...)
		}
	}
	return settings
}

// mentionedNames returns those of names that stand as a whole word in commands or in a file of the worktree at root.
// The files are the code and the build configuration of row's language.
// A file that cannot be read counts as one that mentions none, which is logged.
func mentionedNames(names, commands []string, root string, row langtable.Row) []string {
	if len(names) == 0 {
		return nil
	}
	mentioned := make(map[string]bool, len(names))
	for _, name := range names {
		mentioned[name] = false
	}
	for _, command := range commands {
		markWords([]byte(command), mentioned)
	}
	err := importimpact.WalkFiles(root, ".", row, importimpact.TrackedIn(root), func(string) bool { return false }, func(file string) error {
		rel, err := filepath.Rel(root, file)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		if !row.IsCodeFile(rel) && !row.IsBuildConfig(rel) && !slices.Contains(row.Files.ComponentExtensions, path.Ext(rel)) {
			return nil
		}
		text, err := os.ReadFile(file)
		if err != nil {
			logger.Warn("gate test: could not read a file for the variables it mentions", "file", file, "cause", err)
			return nil
		}
		markWords(text, mentioned)
		return nil
	})
	if err != nil {
		logger.Warn("gate test: could not read every file for the variables it mentions", "dir", root, "cause", err)
	}
	return slices.DeleteFunc(slices.Clone(names), func(name string) bool { return !mentioned[name] })
}

// markWords sets each key of words that text holds as a whole word to true.
// A word is a run of ASCII letters, digits and underscores.
func markWords(text []byte, words map[string]bool) {
	start := -1
	for i := 0; i <= len(text); i++ {
		if i < len(text) && isWordByte(text[i]) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			if marked, listed := words[string(text[start:i])]; listed && !marked {
				words[string(text[start:i])] = true
			}
			start = -1
		}
	}
}

// isWordByte reports whether b may stand in the name of an environment variable.
func isWordByte(b byte) bool {
	return b == '_' || '0' <= b && b <= '9' || 'A' <= b && b <= 'Z' || 'a' <= b && b <= 'z'
}

// unsentEnvLine returns the line saying that tier runs on the farm machine machine without the exported variables names.
// It names no value, since one may be a secret.
// It returns "" when names is empty.
func unsentEnvLine(tier, machine string, names []string) string {
	if len(names) == 0 {
		return ""
	}
	return fmt.Sprintf("gate test: %s runs on the farm machine %s without %s: this shell exports each and the tier's files mention it, but a farm run is not sent the shell's variables"+
		"; way forward: when a test reads one, set it in %s, or run the tier here with --%s %s",
		tier, machine, strings.Join(names, ", "), tierKeyName(tier, tierEnvLeaf), hostFlag, beamsetting.GateHostLocal)
}
