// env.go points the test binary's environment, git's included, at its run directory.

package testmain

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// neutralGitConfig replaces the operator's git config.
// It supplies the identity and default branch a test would otherwise miss.
// It also turns background maintenance off and lets git use only the file transport.
const neutralGitConfig = "[user]\n" +
	"\tname = Test\n" +
	"\temail = test@test.com\n" +
	"[init]\n" +
	"\tdefaultBranch = main\n" +
	"[core]\n" +
	"\tfsmonitor = false\n" +
	"[maintenance]\n" +
	"\tauto = false\n" +
	"[gc]\n" +
	"\tauto = 0\n" +
	"\tautoDetach = false\n" +
	"[protocol]\n" +
	"\tallow = never\n" +
	"[protocol \"file\"]\n" +
	"\tallow = always\n"

// transportKeyPrefixes are the lower-cased config key prefixes dropped from an inherited `GIT_CONFIG_COUNT` list.
// A protocol entry widens a transport, and a url entry rewrites where a remote leads.
var transportKeyPrefixes = []string{"protocol.", "url."}

// setEnv points the temp, state and config directories of the process and its children at dir.
// It also makes dir the ceiling of repository discovery and makes their git hermetic.
func setEnv(dir string) error {
	names := []string{"TMPDIR", "GIT_CEILING_DIRECTORIES", "XDG_STATE_HOME", "XDG_CONFIG_HOME"}
	if runtime.GOOS == "windows" {
		names = append(names, "TMP", "TEMP", "LOCALAPPDATA")
	}
	for _, name := range names {
		if err := os.Setenv(name, dir); err != nil {
			return fmt.Errorf("set %s: %w", name, err)
		}
	}
	// It would win over `XDG_STATE_HOME`.
	if err := os.Unsetenv("LYM_STATE_HOME"); err != nil {
		return fmt.Errorf("unset LYM_STATE_HOME: %w", err)
	}
	return hermeticGitEnv(dir)
}

// hermeticGitEnv makes every git the process spawns ignore the operator's global and system config.
// Such a git also uses only the file transport and prompts for no credential.
// It writes the replacement config into dir.
func hermeticGitEnv(dir string) error {
	config := filepath.Join(dir, "gitconfig")
	if err := os.WriteFile(config, []byte(neutralGitConfig), 0o600); err != nil {
		return fmt.Errorf("write git config: %w", err)
	}
	// An inherited `GIT_ALLOW_PROTOCOL` overrides the config's transport keys,
	// and `GIT_CONFIG_PARAMETERS` is command-scope config that outranks them.
	if err := errors.Join(os.Unsetenv("GIT_ALLOW_PROTOCOL"), os.Unsetenv("GIT_CONFIG_PARAMETERS")); err != nil {
		return err
	}
	if err := dropTransportKeysFromConfigEnvList(); err != nil {
		return err
	}
	// The empty askpass variables stop git and ssh from running a helper that opens a dialog.
	return errors.Join(
		os.Setenv("GIT_CONFIG_GLOBAL", config),
		os.Setenv("GIT_CONFIG_NOSYSTEM", "1"),
		os.Setenv("GIT_TERMINAL_PROMPT", "0"),
		os.Setenv("GIT_ASKPASS", ""),
		os.Setenv("SSH_ASKPASS", ""),
	)
}

// dropTransportKeysFromConfigEnvList removes every protocol and url entry from the `GIT_CONFIG_COUNT` list.
// It renumbers the entries it keeps, since git reads the list as an unbroken run of indexes.
// An absent or non-numeric count is left as it is.
func dropTransportKeysFromConfigEnvList() error {
	count, err := strconv.Atoi(os.Getenv("GIT_CONFIG_COUNT"))
	if err != nil {
		return nil
	}

	var kept [][2]string
	for i := range count {
		keyName, valueName := fmt.Sprintf("GIT_CONFIG_KEY_%d", i), fmt.Sprintf("GIT_CONFIG_VALUE_%d", i)
		key, value := os.Getenv(keyName), os.Getenv(valueName)
		lowered := strings.ToLower(key)
		if !slices.ContainsFunc(transportKeyPrefixes, func(prefix string) bool { return strings.HasPrefix(lowered, prefix) }) {
			kept = append(kept, [2]string{key, value})
		}
		if err := errors.Join(os.Unsetenv(keyName), os.Unsetenv(valueName)); err != nil {
			return err
		}
	}

	for i, entry := range kept {
		if err := errors.Join(
			os.Setenv(fmt.Sprintf("GIT_CONFIG_KEY_%d", i), entry[0]),
			os.Setenv(fmt.Sprintf("GIT_CONFIG_VALUE_%d", i), entry[1]),
		); err != nil {
			return err
		}
	}
	return os.Setenv("GIT_CONFIG_COUNT", strconv.Itoa(len(kept)))
}
