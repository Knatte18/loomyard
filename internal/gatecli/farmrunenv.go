// farmrunenv.go builds the environment a farm run's commands are sent.
// It rewrites each path under the worktree to where it lies on the farm.

package gatecli

import (
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gateslot"
)

// farmDroppedEnv names the variables that reach a user session bus, which no farm command gets:
// a command that sees one starts in a scope of that bus, which rewrites `$$` in its line.
var farmDroppedEnv = []string{"XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS"}

// staysOffFarm reports whether entry, a NAME=value entry of a command's environment, is one no farm command gets.
// That is a variable that reaches a user session bus, or one that names a provider account.
// An account directory under the worktree root travels with the tree, so its entry may go.
func staysOffFarm(entry, root string) bool {
	name, value, _ := strings.Cut(entry, "=")
	if slices.Contains(farmDroppedEnv, name) {
		return true
	}
	_, inside := pathOnFarm(root, "", value)
	return isAccountEntry(entry) && !inside
}

// pathOnFarm returns where the absolute path file under root lies under treeDir on the farm.
// It reports false for a path outside root.
func pathOnFarm(root, treeDir, file string) (string, bool) {
	if !filepath.IsAbs(file) {
		return "", false
	}
	relative, err := filepath.Rel(root, file)
	if err != nil || !filepath.IsLocal(relative) {
		return "", false
	}
	return path.Join(treeDir, filepath.ToSlash(relative)), true
}

// gateSetEnvNames returns the names of the variables the gate sets for a command itself.
// They are those of hubEnv, the hub env module's entries, of ownEnv, the command's own, and the .NET switches.
// They are also the `GOFLAGS` a tier's test cache rewrites, the run marker and the prebuilt binary's.
func gateSetEnvNames(hubEnv, ownEnv []string) []string {
	names := []string{"GOFLAGS", enclosingGateEnv, gateslot.PrebuiltLymEnv}
	for _, dotnetSwitch := range dotnetSwitches {
		names = append(names, dotnetSwitch.Name)
	}
	for _, entry := range slices.Concat(hubEnv, ownEnv) {
		name, _, _ := strings.Cut(entry, "=")
		names = append(names, name)
	}
	return names
}

// callEnvEntries returns the last entry of env for each of names that env holds, in the order of names.
func callEnvEntries(env, names []string) []string {
	var entries []string
	for _, name := range names {
		for i := len(env) - 1; i >= 0; i-- {
			if key, _, _ := strings.Cut(env[i], "="); key == name {
				entries = append(entries, env[i])
				break
			}
		}
	}
	return entries
}

// isLocaleEnv reports whether name is a variable that a program takes its locale or its time zone from.
func isLocaleEnv(name string) bool {
	return name == "LANG" || name == timeZoneEnv || strings.HasPrefix(name, "LC_")
}

// farmEnv returns env as a farm command gets it.
// It sends the last entry of each name in gateSet and of each locale or time zone variable, whatever session holds.
// Of the other entries it leaves out those session holds unchanged.
// It leaves out every entry no farm command gets.
// It rewrites every value that names a path under root to sit under treeDir.
func farmEnv(env, gateSet, session []string, root, treeDir string) []string {
	inherited := make(map[string]bool, len(session))
	for _, entry := range session {
		inherited[entry] = true
	}
	last := make(map[string]int, len(env))
	for i, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		last[name] = i
	}
	sent := make([]string, 0, len(env))
	for i, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		if staysOffFarm(entry, root) {
			continue
		}
		if slices.Contains(gateSet, name) || isLocaleEnv(name) {
			if last[name] != i {
				continue
			}
		} else if inherited[entry] {
			continue
		}
		if farmPath, inside := pathOnFarm(root, treeDir, value); inside {
			entry = name + "=" + farmPath
		}
		sent = append(sent, entry)
	}
	return sent
}
