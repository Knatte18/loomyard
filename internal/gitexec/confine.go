// confine.go builds the arguments a git child starts with: lym's own hooks, and -c overrides of the repository's config.
// The overrides cover the program-running keys the package doc lists.
// It holds the overrides themselves; repoconfig.go reads the config they are built from.

package gitexec

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// unconfinedSubcommand is the one subcommand started without the overrides.
// `git config` runs no hook and no program, and an override would mask the repository's value it reads.
const unconfinedSubcommand = "config"

// fixedOverrides are the config overrides every confined child gets besides the hooks directory.
// They turn the file system monitor off and keep git out of submodules.
// They also take a bare repository only when --git-dir names it.
var fixedOverrides = []string{
	"-c", "core.fsmonitor=false",
	"-c", "safe.bareRepository=explicit",
	"-c", "submodule.recurse=false",
	"-c", "diff.ignoreSubmodules=all",
}

// reflogsStopped is set while every git child is told to create no reflog.
var reflogsStopped atomic.Bool

// noReflogOverride stops git from creating a reflog; git still appends to one that exists.
var noReflogOverride = []string{"-c", "core.logAllRefUpdates=false"}

// StopReflogs makes every git child the process starts from now on create no reflog, until restore is called.
// git appends to a reflog through a link planted in its place, so a run over a tree another may write stops them.
// The switch is process-wide.
func StopReflogs() (restore func()) {
	previous := reflogsStopped.Swap(true)
	return func() { reflogsStopped.Store(previous) }
}

// noDiffProgramFlags are the flags, per subcommand, that turn off a diff's external diff program and textconv filter.
var noDiffProgramFlags = map[string][]string{
	"diff":  {"--no-ext-diff", "--no-textconv"},
	"log":   {"--no-ext-diff", "--no-textconv"},
	"show":  {"--no-ext-diff", "--no-textconv"},
	"blame": {"--no-textconv"},
}

// trustedScopes are the config scopes lym takes as the operator's own; every other scope is the repository's.
var trustedScopes = map[string]bool{"system": true, "global": true, "command": true}

// neutralMergeDriver merges the way git's built-in text driver does.
// It stands in for a merge driver the repository's config defines, which no -c can undefine.
const neutralMergeDriver = "git merge-file --marker-size=%L %A %O %B"

// neutralFilterValues are the values that leave a filter with no command, by its key's last part.
// A filter's required setting is left alone: a required filter with no command fails the call instead of passing content.
var neutralFilterValues = map[string]string{"clean": "", "smudge": "", "process": ""}

// gpgProgramKeys maps each key naming a signing program to the key git reads it as, and that key to its default program.
var (
	gpgProgramKeys = map[string]string{
		"gpg.program":         "gpg.openpgp.program",
		"gpg.openpgp.program": "gpg.openpgp.program",
		"gpg.x509.program":    "gpg.x509.program",
		"gpg.ssh.program":     "gpg.ssh.program",
	}
	gpgDefaultPrograms = map[string]string{
		"gpg.openpgp.program": "gpg",
		"gpg.x509.program":    "gpgsm",
		"gpg.ssh.program":     "ssh-keygen",
	}
)

// Environment variables that name the ssh program git runs.
// The first wins over core.sshCommand, which wins over the second.
const (
	sshCommandEnv = "GIT_SSH_COMMAND"
	sshProgramEnv = "GIT_SSH"
)

// sshCommandKey is the config key naming the ssh command git runs, as git lists it.
const sshCommandKey = "core.sshcommand"

// HooksDir returns lym's own hooks directory, which every git child lym starts takes as core.hooksPath.
// It sits under the per-user lym state directory, outside every worktree, and need not exist.
// It fails when the state directory cannot be resolved.
func HooksDir() (string, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("gitexec: resolve lym's git hooks directory: %w", err)
	}
	return filepath.Join(stateDir, lymdirs.GitHooksDirName), nil
}

// confinedArgs returns the arguments git is started with to run args in cwd.
// They set lym's hooks directory and turn the file system monitor off.
// They take a bare repository only when --git-dir names it and keep git out of submodules.
// They override the ssh command, signing programs, filters, merge drivers and credential helpers a repository sets.
// They also turn off the external diff and textconv of a diff subcommand.
// While reflogs are stopped, they tell git to create none.
// A `git config` call is returned unchanged.
// It fails when the hooks directory cannot be resolved or the config cannot be read.
func confinedArgs(args []string, cwd string) ([]string, error) {
	if subcommand(args) == unconfinedSubcommand {
		return args, nil
	}
	hooksDir, err := HooksDir()
	if err != nil {
		return nil, err
	}
	overrides, err := repoOverrides.overridesFor(cwd)
	if err != nil {
		return nil, err
	}
	var reflogs []string
	if reflogsStopped.Load() {
		reflogs = noReflogOverride
	}
	return slices.Concat([]string{"-c", "core.hooksPath=" + hooksDir}, fixedOverrides, reflogs, overrides, withNoDiffPrograms(args)), nil
}

// withNoDiffPrograms returns args with the flags that turn off a diff subcommand's external diff and textconv.
// The flags go right after the subcommand.
// Args of any other subcommand are returned unchanged.
func withNoDiffPrograms(args []string) []string {
	at := subcommandAt(args)
	if at < 0 {
		return args
	}
	flags, ok := noDiffProgramFlags[args[at]]
	if !ok {
		return args
	}
	return slices.Concat(args[:at+1], flags, args[at+1:])
}

// configEntry is one entry of `git config --list --show-scope --show-origin -z`:
// the scope and origin it came from, and its key as git lists it, section and variable lower-cased.
// An entry written with no value, which git reads as true, has hasValue unset.
type configEntry struct {
	scope, origin, key, value string
	hasValue                  bool
}

// parseConfigList reads the entries of `git config --list --show-scope --show-origin -z` output.
// Each entry is a scope, an origin, and a key with its value after a newline, each ended by a NUL;
// a key with no newline has no value.
func parseConfigList(out string) []configEntry {
	fields := strings.Split(out, "\x00")
	var entries []configEntry
	for i := 0; i+2 < len(fields); i += 3 {
		key, value, hasValue := strings.Cut(fields[i+2], "\n")
		entries = append(entries, configEntry{scope: fields[i], origin: fields[i+1], key: key, value: value, hasValue: hasValue})
	}
	return entries
}

// repositoryOverrides returns the -c arguments that override each program-running key a repository scope sets in entries.
// An overridden key takes its last value from a trusted scope, or else a value that runs no program of the repository's.
// A trusted value written with no value is passed on with none, so git still reads it as true.
// A credential helper a repository scope sets empties the helper list.
// The list then gets back the trusted scopes' helpers in order.
// getenv reads the environment git will see.
// It fails for a key holding "=", which no -c can name.
// It also fails when a repository scope sets a filter's process while the trusted scopes set only its clean or smudge:
// git runs no clean or smudge of a filter whose process is set, even to an empty value.
func repositoryOverrides(entries []configEntry, getenv func(string) string) ([]string, error) {
	type keyState struct {
		trusted                     configEntry
		neutral                     string
		hasTrusted, setByRepository bool
	}
	var order []string
	states := map[string]*keyState{}
	var trustedHelpers []configEntry
	repositoryHelper := false
	for _, entry := range entries {
		trusted := trustedScopes[entry.scope]
		if isCredentialHelper(entry.key) {
			if trusted {
				trustedHelpers = append(trustedHelpers, entry)
			} else {
				repositoryHelper = true
			}
			continue
		}
		key, neutral, ok := programKey(entry.key, getenv)
		if !ok {
			continue
		}
		state := states[key]
		if state == nil {
			state = &keyState{neutral: neutral}
			states[key] = state
			order = append(order, key)
		}
		if trusted {
			state.trusted, state.hasTrusted = entry, true
		} else {
			state.setByRepository = true
		}
	}
	trustedSets := func(key string) bool {
		state := states[key]
		return state != nil && state.hasTrusted
	}

	var overrides []string
	add := func(key, value string, hasValue bool) error {
		if strings.Contains(key, "=") {
			return fmt.Errorf("gitexec: the config key %q holds \"=\", so lym cannot override it with -c", key)
		}
		if !hasValue {
			overrides = append(overrides, "-c", key)
			return nil
		}
		overrides = append(overrides, "-c", key+"="+value)
		return nil
	}
	for _, key := range order {
		state := states[key]
		if !state.setByRepository {
			continue
		}
		filter, isProcess := strings.CutSuffix(key, ".process")
		if isProcess && strings.HasPrefix(key, "filter.") && !state.hasTrusted &&
			(trustedSets(filter+".clean") || trustedSets(filter+".smudge")) {
			return nil, fmt.Errorf("gitexec: the repository's config sets %s, which would turn off the operator's own clean and smudge "+
				"of the same filter; remove %s from the repository's config", key, key)
		}
		value, hasValue := state.neutral, true
		if state.hasTrusted {
			value, hasValue = state.trusted.value, state.trusted.hasValue
		}
		if err := add(key, value, hasValue); err != nil {
			return nil, err
		}
	}
	if repositoryHelper {
		if err := add("credential.helper", "", true); err != nil {
			return nil, err
		}
		for _, helper := range trustedHelpers {
			if err := add(helper.key, helper.value, helper.hasValue); err != nil {
				return nil, err
			}
		}
	}
	return overrides, nil
}

// isCredentialHelper reports whether key names a credential helper, for every URL or for one.
func isCredentialHelper(key string) bool {
	return strings.HasPrefix(key, "credential.") && strings.HasSuffix(key, ".helper")
}

// programKey reports whether key names a program git runs from config, other than a credential helper.
// It returns the key the override sets and the value that runs no program of the repository's.
// The ssh command is no such key while the environment's own ssh command wins over config.
func programKey(key string, getenv func(string) string) (overrideKey, neutral string, ok bool) {
	if key == sshCommandKey {
		if getenv(sshCommandEnv) != "" {
			return "", "", false
		}
		if program := getenv(sshProgramEnv); program != "" {
			return key, shellQuote(program), true
		}
		return key, "ssh", true
	}
	if readAs, ok := gpgProgramKeys[key]; ok {
		return readAs, gpgDefaultPrograms[readAs], true
	}
	section, rest, _ := strings.Cut(key, ".")
	at := strings.LastIndex(rest, ".")
	if at < 0 {
		return "", "", false
	}
	variable := rest[at+1:]
	switch section {
	case "filter":
		neutral, ok := neutralFilterValues[variable]
		return key, neutral, ok
	case "merge":
		return key, neutralMergeDriver, variable == "driver"
	}
	return "", "", false
}

// shellQuote quotes s as one word of a POSIX shell line.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
