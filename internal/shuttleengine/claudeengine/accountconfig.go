// accountconfig.go declares the numbered Claude accounts and reads the retired keys of claude.yaml's machine layer:
// the warnings for them and the directories of the retired account list.

package claudeengine

import (
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
)

const (
	// retiredRegisteredAccountsKey is the retired claude.yaml key of the account numbers registered per hub.
	retiredRegisteredAccountsKey = "registered_accounts"
	// retiredAccountsKey is the retired claude.yaml key of the named account list.
	retiredAccountsKey = "accounts"
	// retiredAccountPinsKey is the retired claude.yaml key of the account pins.
	retiredAccountPinsKey = "account_pins"
)

// numberedConfigDirPrefix starts the name of a numbered account's config directory under the home directory.
// The account's number follows it.
const numberedConfigDirPrefix = ".claude-account"

// numberedAccount is a registered account resolved for use.
type numberedAccount struct {
	// number is the account's number; the account is the login in the home directory's `.claude-account<number>`.
	number int
	// configDir is the account's config directory.
	configDir string
}

// id returns the text the account file, the usage records and the status line name the account by: its number.
func (a numberedAccount) id() string {
	return strconv.Itoa(a.number)
}

// numberedConfigDir returns the config directory of the account number under home.
func numberedConfigDir(home string, number int) string {
	return filepath.Join(home, numberedConfigDirPrefix+strconv.Itoa(number))
}

// parseAccountNumber returns the account number text spells.
// It reports false unless text is a positive integer in plain decimal, with no sign and no leading zero.
func parseAccountNumber(text string) (int, bool) {
	number, err := strconv.Atoi(text)
	if err != nil || number < 1 || strconv.Itoa(number) != text {
		return 0, false
	}
	return number, true
}

// registeredNumbersText names the registered numbers a refusal offers in place of the one asked for.
func registeredNumbersText(accounts []numberedAccount) string {
	if len(accounts) == 0 {
		return "no account number is registered on this machine"
	}
	numbers := make([]string, 0, len(accounts))
	for _, account := range accounts {
		numbers = append(numbers, account.id())
	}
	return "the registered numbers are " + strings.Join(numbers, ", ")
}

// machineRetiredKeys is the part of the machine layer that holds the retired keys.
type machineRetiredKeys struct {
	RegisteredAccounts yaml.Node `yaml:"registered_accounts"`
	Accounts           yaml.Node `yaml:"accounts"`
	AccountPins        yaml.Node `yaml:"account_pins"`
	Pacing             struct {
		Target yaml.Node `yaml:"target"`
	} `yaml:"pacing"`
}

// heldAccountKeys returns the retired account keys the machine layer holds, in a fixed order.
func (k machineRetiredKeys) heldAccountKeys() []string {
	var held []string
	for _, key := range []struct {
		name string
		node yaml.Node
	}{{retiredRegisteredAccountsKey, k.RegisteredAccounts}, {retiredAccountsKey, k.Accounts}, {retiredAccountPinsKey, k.AccountPins}} {
		if key.node.Kind != 0 {
			held = append(held, key.name)
		}
	}
	return held
}

// readMachineRetiredKeys returns the retired keys of the machine layer under dirs, with the layer's path.
// A machine layer that is absent yields no keys and no path.
func readMachineRetiredKeys(dirs configengine.Dirs) (machineRetiredKeys, string, error) {
	docs, err := configengine.Layers(dirs, ConfigSpec())
	if err != nil {
		return machineRetiredKeys{}, "", err
	}
	for _, doc := range docs {
		if doc.Layer != configengine.LayerMachine {
			continue
		}
		var keys machineRetiredKeys
		if err := yaml.Unmarshal(doc.Bytes, &keys); err != nil {
			return machineRetiredKeys{}, "", configengine.MarkInvalid(fmt.Errorf("unmarshal claude config file %s: %w", doc.Path, err))
		}
		return keys, doc.Path, nil
	}
	return machineRetiredKeys{}, "", nil
}

// checkAccountLayers refuses a hub worktree's own file that sets the account letters.
// It warns of each retired key the machine layer under dirs still holds.
func checkAccountLayers(dirs configengine.Dirs) error {
	if err := refuseWorktreeAccountLetters(dirs); err != nil {
		return err
	}
	keys, path, err := readMachineRetiredKeys(dirs)
	if err != nil {
		return err
	}
	warnRetiredAccountKeys(path, keys.heldAccountKeys())
	if keys.Pacing.Target.Kind != 0 {
		warnRetiredPacingTarget(path)
	}
	return nil
}

// retiredPacingTargetWarnings holds each machine file already warned of its retired pacing target,
// so a loader in a poll loop warns once per process.
var retiredPacingTargetWarnings sync.Map

// warnRetiredPacingTarget logs, once per path, that the machine file at path holds the retired pacing target.
// The key reads as absent, and the warning names the commands that remove it and set the five-hour target.
func warnRetiredPacingTarget(path string) {
	if _, warned := retiredPacingTargetWarnings.LoadOrStore(path, true); warned {
		return
	}
	logger.Warn("claudeengine: the machine file holds "+retiredPacingTargetText(), "file", path)
}

// retiredPacingTargetText says that the retired pacing target reads as absent.
// It names the commands that remove it and set the five-hour target.
func retiredPacingTargetText() string {
	return fmt.Sprintf("the retired key %s, which reads as absent; way forward: lym config claude --layer machine --unset %s, and set the five-hour target with lym config claude --layer machine --set %s=<value>",
		keyName(retiredPacingTargetKey), retiredPacingTargetKey, pacingFiveHourTargetKey)
}

// retiredKeyWarningsOf returns the warnings for the retired keys the machine file under dirs holds.
// The retired account keys share one warning, and the retired pacing target has its own.
// A file holding no retired key yields none.
func retiredKeyWarningsOf(dirs configengine.Dirs) ([]string, error) {
	keys, _, err := readMachineRetiredKeys(dirs)
	if err != nil {
		return nil, err
	}
	var warnings []string
	if held := keys.heldAccountKeys(); len(held) > 0 {
		warnings = append(warnings, "the machine file holds "+retiredAccountKeysText(held))
	}
	if keys.Pacing.Target.Kind != 0 {
		warnings = append(warnings, "the machine file holds "+retiredPacingTargetText())
	}
	return warnings, nil
}

// retiredAccountConfigDirs returns the config_dir of each entry of the retired `accounts` list in the machine file.
// A leading ~/ is expanded against home.
// A session launched before the list was retired may have recorded its transcripts under one of these directories.
// The list is gone once the operator unsets it, so a session found only through it is found only while the list remains.
func retiredAccountConfigDirs(dirs configengine.Dirs, home string) ([]string, error) {
	keys, _, err := readMachineRetiredKeys(dirs)
	if err != nil {
		return nil, err
	}
	if keys.Accounts.Kind != yaml.SequenceNode {
		return nil, nil
	}
	var configDirs []string
	for _, item := range keys.Accounts.Content {
		var account struct {
			ConfigDir string `yaml:"config_dir"`
		}
		if err := item.Decode(&account); err != nil {
			continue
		}
		dir := account.ConfigDir
		if rest, ok := strings.CutPrefix(dir, "~/"); ok {
			dir = filepath.Join(home, rest)
		}
		if dir != "" {
			configDirs = append(configDirs, dir)
		}
	}
	return configDirs, nil
}

// retiredAccountKeyWarnings holds each machine file and retired key set already warned of,
// so a loader in a poll loop warns once per process.
var retiredAccountKeyWarnings sync.Map

// warnRetiredAccountKeys logs, once per path and held, that the machine file at path holds the retired keys held.
// The keys read as absent, and the warning names the command that removes exactly those keys.
// An empty held logs nothing.
func warnRetiredAccountKeys(path string, held []string) {
	if len(held) == 0 {
		return
	}
	if _, warned := retiredAccountKeyWarnings.LoadOrStore(path+"\x00"+strings.Join(held, ","), true); warned {
		return
	}
	logger.Warn("claudeengine: the machine file holds "+retiredAccountKeysText(held), "file", path)
}

// retiredAccountKeysText says that the retired keys held read as absent, and names the command that removes exactly them.
func retiredAccountKeysText(held []string) string {
	names := make([]string, 0, len(held))
	command := "lym config claude --layer machine"
	for _, key := range held {
		names = append(names, keyName(key))
		command += " --unset " + key
	}
	return fmt.Sprintf("the retired keys %s, which read as absent; the accounts are registered with `lym claude account register <n>`; way forward: %s",
		strings.Join(names, ", "), command)
}
