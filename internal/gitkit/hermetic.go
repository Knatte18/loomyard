// hermetic.go implements Layer B of the two-layer hermetic git mechanism: a process-wide override.
// Every git spawned by a test process ignores the operator's global and system git config.
// It also lets git use only the file transport and stops git prompting for credentials.

package gitkit

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// hermeticGitEnvOnce guards HermeticGitEnv so repeated calls are no-ops.
// The neutral config file is created and the environment mutated exactly once per test binary run.
var hermeticGitEnvOnce sync.Once

// HermeticGitEnv makes every git process spawned by this test binary ignore the operator's global and system git config.
// It replaces that config with a neutral one.
// It also lets git use only the file transport and refuses every credential prompt git or an askpass helper makes,
// so a git that reaches for a network origin fails at once instead of connecting or hanging on a dialog.
// Call it as the first line of TestMain, before m.Run().
// The neutral config file lives in the process run directory of internal/lymtemp.
// testmain.Main removes that directory after the run.
//
// The bare function name HermeticGitEnv is the presence token that cmd/lym's hermetic guard scans test files for;
// do not rename it without updating the guard.
func HermeticGitEnv() {
	hermeticGitEnvOnce.Do(func() {
		// Neutral config content: fsmonitor/maintenance/gc keys mirror Layer A.
		// Raw `git init` and `git clone` calls inside tests are quiet too.
		// Identity and init.defaultBranch replace what removing the operator's global config would otherwise silently take away.
		const neutralConfig = "[user]\n" +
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

		// Errors here are unrecoverable setup failures: panic rather than thread an error return through every TestMain.
		f, err := lymtemp.CreateTemp("gitkit-gitconfig-*")
		if err != nil {
			panic(err)
		}
		defer f.Close()

		if _, err := f.WriteString(neutralConfig); err != nil {
			panic(err)
		}

		// GIT_CONFIG_GLOBAL redirects git's "global" config layer to this file instead of the operator's ~/.gitconfig.
		// GIT_CONFIG_NOSYSTEM disables the system-wide layer entirely;
		// Git for Windows ships autocrlf and similar machine-specific settings there.
		// Both env vars are inherited by every child process this test binary spawns, directly or transitively.
		if err := os.Setenv("GIT_CONFIG_GLOBAL", f.Name()); err != nil {
			panic(err)
		}
		if err := os.Setenv("GIT_CONFIG_NOSYSTEM", "1"); err != nil {
			panic(err)
		}

		// A test runs unattended, so git must reach no network origin and ask nobody for credentials.
		// The neutral config's protocol keys let git use the file transport alone, refusing every other before it connects.
		// A test widens them for its own git only.
		// It sets protocol.<name>.allow in one repository's config, or passes it through `git -c` on one command.
		// GIT_ALLOW_PROTOCOL is unset, since a value inherited from the operator overrides every protocol.<name>.allow key.
		// An inherited GIT_CONFIG_PARAMETERS or GIT_CONFIG_COUNT list is command-scope config and outranks those keys.
		// So the former is unset, and the latter loses its protocol and url entries and keeps the rest.
		// A url entry can rewrite a remote onto a loopback proxy that injects a credential, so it goes too.
		// GIT_TERMINAL_PROMPT=0 stops git prompting on the terminal.
		// An empty GIT_ASKPASS stops git running any askpass helper, the one SSH_ASKPASS names included;
		// an empty SSH_ASKPASS stops an ssh that an ext transport starts from opening a desktop dialog.
		if err := errors.Join(os.Unsetenv("GIT_ALLOW_PROTOCOL"), os.Unsetenv("GIT_CONFIG_PARAMETERS")); err != nil {
			panic(err)
		}
		if err := dropTransportKeysFromConfigEnvList(); err != nil {
			panic(err)
		}
		promptlessTransportEnv := [][2]string{
			{"GIT_TERMINAL_PROMPT", "0"},
			{"GIT_ASKPASS", ""},
			{"SSH_ASKPASS", ""},
		}
		for _, variable := range promptlessTransportEnv {
			if err := os.Setenv(variable[0], variable[1]); err != nil {
				panic(err)
			}
		}
	})
}

// transportKeyPrefixes are the lower-cased config key prefixes dropped from an inherited GIT_CONFIG_COUNT list.
// A protocol.* entry widens a transport, and a url.* entry rewrites where a remote leads.
var transportKeyPrefixes = []string{"protocol.", "url."}

// dropTransportKeysFromConfigEnvList removes every protocol.* and url.* entry from the process's GIT_CONFIG_COUNT list.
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
