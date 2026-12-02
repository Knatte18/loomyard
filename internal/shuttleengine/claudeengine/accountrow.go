// accountrow.go resolves each worktree's row in the account file: its account setting and the account it runs under.
// A launch, the creation pick and `lym claude account set` resolve and write the row;
// every other reader only reads it.

package claudeengine

import (
	"errors"
	"fmt"
	"runtime"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// accountRow is one worktree's row of the account file.
type accountRow struct {
	// Value is the account setting the row was resolved from: `default`, `auto` or an account number in decimal.
	Value string `json:"value"`
	// Account is the account the worktree runs under: `default` or an account number in decimal.
	// It is Value but for an `auto` row, whose Account is the number a pick took.
	Account string `json:"account"`
}

// usable reports whether the row pairs a value the setting takes with an account that value can run under.
func (r accountRow) usable() bool {
	_, numbered := parseAccountNumber(r.Account)
	switch r.Value {
	case beamsetting.AccountDefault:
		return r.Account == beamsetting.AccountDefault
	case beamsetting.AccountAuto:
		return numbered
	}
	return numbered && r.Account == r.Value
}

// isAccountValue reports whether value is one the account setting takes: `default`, `auto` or an account number.
func isAccountValue(value string) bool {
	_, numbered := parseAccountNumber(value)
	return numbered || value == beamsetting.AccountDefault || value == beamsetting.AccountAuto
}

// accountSettingKeyName is the full name of the beam setting a worktree's account follows.
var accountSettingKeyName = configengine.KeyName(beamsetting.Module, beamsetting.AccountKey)

// rowMode says how settleRow treats a row the worktree already holds.
type rowMode int

const (
	// rowAtLaunch keeps and checks a task worktree's row, and resolves the prime's or a beam's setting afresh.
	rowAtLaunch rowMode = iota
	// rowKeep keeps a usable row unchecked, and resolves the setting only for a worktree that holds none.
	rowKeep
	// rowFresh resolves the setting over any row the worktree holds.
	rowFresh
)

// settleRow resolves the told worktree's row and writes it to the account file, under one hold of the file's lock.
// setting returns the account setting to resolve, and is called only when the row is resolved from the setting.
// A row the worktree holds that is not usable counts as none.
// A refused resolution writes nothing and returns the refusal.
// The worktree is told and has an account directory.
func (c *Claude) settleRow(claude Config, mode rowMode, setting func() (string, error)) (accountRow, error) {
	home, err := c.homeDir()
	if err != nil {
		return accountRow{}, fmt.Errorf("claudeengine: resolve the home directory of the account directories: %w", err)
	}
	accounts := registeredAccounts(claude, home)
	worktree := c.worktree
	var settled accountRow
	err = updateAccountFile(worktree.AccountDir, func(file accountFile) (accountFile, error) {
		var err error
		settled, err = c.decideRow(file, accounts, mode, setting)
		if err != nil {
			return accountFile{}, err
		}
		if held, holds := file.Rows[worktree.Name]; holds && held == settled {
			return file, nil
		}
		if file.Rows == nil {
			file.Rows = map[string]accountRow{}
		}
		file.Rows[worktree.Name] = settled
		return file, nil
	})
	return settled, err
}

// decideRow decides the row the told worktree holds once settled in mode, from the account file's content file.
// It writes nothing.
// setting is called only when the row is resolved from the setting.
// A row the worktree holds that is not usable counts as none.
func (c *Claude) decideRow(file accountFile, accounts []numberedAccount, mode rowMode, setting func() (string, error)) (accountRow, error) {
	held, holds := file.Rows[c.worktree.Name]
	holds = holds && held.usable()
	switch {
	case holds && mode == rowKeep:
		return held, nil
	case holds && mode == rowAtLaunch && c.worktree.Kind == shuttleengine.WorktreeTask:
		return c.checkHeldRow(accounts, held)
	}
	if !holds || mode == rowFresh {
		held = accountRow{}
	}
	value, err := setting()
	if err != nil {
		return accountRow{}, err
	}
	return c.resolveSetting(accounts, value, held)
}

// checkHeldRow checks the account a task worktree's row names against the hub's registered accounts.
// A default row passes.
// An auto row whose number the hub no longer registers takes a new pick.
// A fixed row whose number the hub no longer registers is refused, naming the ways forward.
// A registered number whose directory holds no login is refused, naming the directory.
func (c *Claude) checkHeldRow(accounts []numberedAccount, row accountRow) (accountRow, error) {
	if row.Account == beamsetting.AccountDefault {
		return row, nil
	}
	number, _ := parseAccountNumber(row.Account)
	account, registered := findAccount(accounts, number)
	switch {
	case registered:
		return row, checkLogin(account)
	case row.Value == beamsetting.AccountAuto:
		return c.pickRow(accounts)
	}
	return accountRow{}, c.unregisteredRefusal(accounts, number)
}

// resolveSetting resolves the account setting value into a row.
// default runs on the machine's own login.
// A number runs on its registered account, whose directory must hold a login.
// auto keeps held's account while held says auto and the hub registers that account, and picks otherwise.
// A number the hub does not register is refused, naming the ways forward, and so is a value the setting does not take.
func (c *Claude) resolveSetting(accounts []numberedAccount, value string, held accountRow) (accountRow, error) {
	switch value {
	case beamsetting.AccountDefault:
		return accountRow{Value: value, Account: value}, nil
	case beamsetting.AccountAuto:
		if held.Value == beamsetting.AccountAuto {
			number, _ := parseAccountNumber(held.Account)
			if account, registered := findAccount(accounts, number); registered {
				return held, checkLogin(account)
			}
		}
		return c.pickRow(accounts)
	}
	number, numbered := parseAccountNumber(value)
	if !numbered {
		return accountRow{}, fmt.Errorf("claudeengine: account setting %q of worktree %q is none of %s, %s or an account number such as 2; way forward: give one of those forms",
			value, c.worktree.Name, beamsetting.AccountDefault, beamsetting.AccountAuto)
	}
	account, registered := findAccount(accounts, number)
	if !registered {
		return accountRow{}, c.unregisteredRefusal(accounts, number)
	}
	if err := checkLogin(account); err != nil {
		return accountRow{}, err
	}
	return accountRow{Value: value, Account: value}, nil
}

// pickRow returns the auto row of the registered account whose quota would go unused first, the pick's fallback on.
// With no registered account whose directory holds a login it refuses, naming the key that registers one.
func (c *Claude) pickRow(accounts []numberedAccount) (accountRow, error) {
	usage, err := readUsage(c.worktree.AccountDir, accounts)
	if err != nil {
		return accountRow{}, fmt.Errorf("claudeengine: %w", err)
	}
	account, ok := pickAccount(pickRequest{
		accounts: accounts,
		usage:    usage,
		loggedIn: func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) },
		fallback: true,
		now:      c.now(),
	})
	if !ok {
		return accountRow{}, fmt.Errorf("claudeengine: worktree %q runs on %s, but no account number %s registers holds a login; %s; way forward: log in to a registered account's directory, or %s",
			c.worktree.Name, beamsetting.AccountAuto, keyName(registeredAccountsKey), registeredNumbersText(accounts), accountMachineWayForward)
	}
	return accountRow{Value: beamsetting.AccountAuto, Account: account.id()}, nil
}

// checkLogin refuses an account whose directory holds no login, naming the directory.
func checkLogin(account numberedAccount) error {
	if loggedIn(runtime.GOOS, account) {
		return nil
	}
	return fmt.Errorf("claudeengine: account %d has no login in %s; way forward: log in to that directory with Claude Code, or move the worktree to another account",
		account.number, account.configDir)
}

// unregisteredRefusal refuses the account number for the told worktree, since the hub does not register it.
// A task worktree moves off it with `lym claude account set`, and the prime or a beam through its beam.yaml.
// Either may register the number instead.
func (c *Claude) unregisteredRefusal(accounts []numberedAccount, number int) error {
	move := fmt.Sprintf("move the worktree off it with `lym claude account set <%s|%s|number>` run in the worktree",
		beamsetting.AccountDefault, beamsetting.AccountAuto)
	if c.worktree.Kind != shuttleengine.WorktreeTask {
		move = fmt.Sprintf("set %s in the worktree's beam.yaml to another value with `lym config beam --set %s=<value>`",
			accountSettingKeyName, beamsetting.AccountKey)
	}
	return fmt.Errorf("claudeengine: account %d of worktree %q is no number %s registers for this hub on this machine; %s; way forward: %s, or register %d with `lym config claude --layer machine`",
		number, c.worktree.Name, keyName(registeredAccountsKey), registeredNumbersText(accounts), move, number)
}

// accountSetting returns the told worktree's account setting, `default` for a worktree told none.
func (c *Claude) accountSetting() (string, error) {
	if c.worktree.Account == nil {
		return beamsetting.AccountDefault, nil
	}
	told, err := c.worktree.Account()
	if err != nil {
		return "", fmt.Errorf("claudeengine: resolve the account setting of worktree %q: %w", c.worktree.Name, err)
	}
	return told.Value, nil
}

// rowAccount returns the account the told worktree's row names, without writing.
// A worktree told none, or one with no usable row, reads as `default`.
func (c *Claude) rowAccount() (string, error) {
	if c.worktree.Name == "" || c.worktree.AccountDir == "" {
		return beamsetting.AccountDefault, nil
	}
	file, err := readAccountFile(c.worktree.AccountDir)
	if err != nil {
		return "", fmt.Errorf("claudeengine: read the Claude account file: %w", err)
	}
	if row, held := file.Rows[c.worktree.Name]; held && row.usable() {
		return row.Account, nil
	}
	return beamsetting.AccountDefault, nil
}

// errNoWorktreeTold is the refusal of a verb that writes a worktree's row when the engine is told no worktree.
var errNoWorktreeTold = errors.New("claudeengine: no worktree is told, so no account is set for it; way forward: run the verb from a worktree of a hub")
