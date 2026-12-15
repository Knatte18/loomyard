// tentaccount.go tells a start inside tenter the Claude account it runs on, and the variables Claude Code gets there.
// The start runs on the account's confined config directory, made ready before it, and names the account's real login.

package claudeengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// nonessentialTrafficEnv names the variable that turns off Claude Code's nonessential traffic, its telemetry among it.
const nonessentialTrafficEnv = "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"

// TentEnv implements shuttleengine.TentAccountReader.
// Every Claude Code lym starts inside tenter runs with its nonessential traffic off,
// so a policy that grants no telemetry host still lets it run, whatever that policy passes on.
func (c *Claude) TentEnv() map[string]string {
	return map[string]string{nonessentialTrafficEnv: "1"}
}

// LaunchedTentAccount implements shuttleengine.TentAccountReader.
// It reads the account the record in dir names, and resolves it as a start inside tenter on it would now.
// A record on an older build's `default` names the default account.
// found is false when dir holds no record, or a record that names no account.
// It refuses an account number this machine does not register, naming the verb that registers it.
func (c *Claude) LaunchedTentAccount(dir string) (shuttleengine.TentAccount, bool, error) {
	recorded, found, err := readLaunchedAccount(dir)
	if err != nil {
		return shuttleengine.TentAccount{}, false, fmt.Errorf("claudeengine: read the account the launch in %s ran on: %w", dir, err)
	}
	if !found {
		return shuttleengine.TentAccount{}, false, nil
	}
	if recorded.Account == beamsetting.AccountLegacyDefault {
		account, err := c.defaultTentAccount()
		return account, err == nil, err
	}
	number, numbered := parseAccountNumber(recorded.Account)
	if !numbered {
		return shuttleengine.TentAccount{}, false, nil
	}
	accounts, err := c.registeredAccounts()
	if err != nil {
		return shuttleengine.TentAccount{}, false, err
	}
	if _, registered := findAccount(accounts, number); !registered {
		return shuttleengine.TentAccount{}, false, fmt.Errorf("claudeengine: the launch in %s ran on account %d, which is not registered on this machine; %s; way forward: register it with `"+accountRegisterCommand+"`",
			dir, number, registeredNumbersText(accounts), number)
	}
	account, err := c.numberedTentAccount(number)
	return account, err == nil, err
}

// NextTentAccount implements shuttleengine.TentAccountReader.
// It answers the account the told worktree's next launch runs on, decided by that launch's rules.
// It writes no account file.
// It judges the stored usage readings and takes none, so asking sends no request.
// It refuses a config directory that is neither the default one nor a registered account's.
// The refusal names the verb that registers an account.
func (c *Claude) NextTentAccount() (shuttleengine.TentAccount, error) {
	dir, err := c.launchConfigDir(false)
	if err != nil {
		return shuttleengine.TentAccount{}, fmt.Errorf("claudeengine: resolve the account a launch of the worktree runs on: %w", err)
	}
	launched, err := c.accountOfConfigDir(dir)
	if err != nil {
		return shuttleengine.TentAccount{}, fmt.Errorf("claudeengine: resolve the account a launch of the worktree runs on: %w", err)
	}
	return c.tentAccountOf(launched)
}

// numberedTentAccount returns the account number as a start inside tenter runs on it.
func (c *Claude) numberedTentAccount(number int) (shuttleengine.TentAccount, error) {
	_, launched, err := c.accountLaunch(number)
	if err != nil {
		return shuttleengine.TentAccount{}, err
	}
	return c.tentAccountOf(launched)
}

// defaultTentAccount returns the default account, whose login lies in `~/.claude`, as a start inside tenter runs on it.
func (c *Claude) defaultTentAccount() (shuttleengine.TentAccount, error) {
	home, err := c.homeDir()
	if err != nil {
		return shuttleengine.TentAccount{}, fmt.Errorf("resolve the home directory for the Claude config directory: %w", err)
	}
	return c.tentAccountOf(launchedAccount{ConfigDir: filepath.Join(home, claudeConfigDirName), Account: beamsetting.AccountLegacyDefault})
}
