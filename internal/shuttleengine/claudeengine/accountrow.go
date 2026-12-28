// accountrow.go resolves and writes each worktree's row in the account file:
// its account setting and the account it runs under.

package claudeengine

import (
	"errors"
	"fmt"
	"runtime"
	"strconv"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// accountRow is one worktree's row of the account file.
// Its Letter and Account are the pick record: the hub letter and the account number the worktree took.
// A row that is not pinned is read only for display.
type accountRow struct {
	// Value is the account setting the row was resolved from: `auto`, a hub letter, or a legacy account number as written.
	Value string `json:"value"`
	// Letter is the hub letter the worktree runs under: Value, or for an `auto` row the letter of the account a pick took.
	Letter string `json:"letter,omitempty"`
	// Account is the account number the worktree runs under, in decimal.
	Account string `json:"account"`
	// Pinned marks a task worktree pinned to Value, which then wins over the worktree's setting up the hub.
	// Only `lym claude account set <letter>` in a task worktree writes it, and `set auto` there clears it.
	Pinned bool `json:"pinned,omitempty"`
	// Orch marks the row of the prime or a beam, whose account the worktree's orch runs on.
	Orch bool `json:"orch,omitempty"`
}

// orchAccounts returns the numbers of the accounts the file's usable rows of the prime and the beams run on.
func (f accountFile) orchAccounts() map[int]bool {
	accounts := map[int]bool{}
	for _, row := range f.Rows {
		if row.Orch && row.usable() {
			accounts[row.number()] = true
		}
	}
	return accounts
}

// orchReserveAccounts returns the accounts kept for the hub's orchs from the told worktree's sessions, by number.
// Those are the accounts the file's rows of the prime and the beams run on when the worktree is a task's.
// Any other worktree gets none, since an orch's own session is never held by the reserve.
func (c *Claude) orchReserveAccounts(file accountFile) map[int]bool {
	if c.worktree.Kind != shuttleengine.WorktreeTask {
		return nil
	}
	return file.orchAccounts()
}

// pinOf returns the account the worktree of kind holding row is pinned to, "" for none.
// Only a usable task row pins.
func (r accountRow) pinOf(kind shuttleengine.WorktreeKind) string {
	if !r.Pinned || kind != shuttleengine.WorktreeTask || !r.usable() {
		return ""
	}
	return r.Value
}

// usable reports whether the row pairs a value the setting takes with a lettered, numbered account that value runs under.
// A value that reads as a letter or a legacy number must read as the row's own letter.
// A row an older build wrote, which names `default` as its account or holds no letter, reads as no row.
func (r accountRow) usable() bool {
	_, numbered := parseAccountNumber(r.Account)
	_, lettered := beamsetting.AccountLetterPosition(r.Letter)
	if !numbered || !lettered {
		return false
	}
	letter, form := beamsetting.ReadAccount(r.Value)
	switch form {
	case beamsetting.AccountFormAuto:
		return r.Value == beamsetting.AccountAuto
	case beamsetting.AccountFormLetter, beamsetting.AccountFormLegacyNumber:
		return letter == r.Letter
	}
	return false
}

// number returns the account number the row runs under, 0 for a row that names none.
func (r accountRow) number() int {
	number, _ := parseAccountNumber(r.Account)
	return number
}

// usableNumber returns the account number a usable row runs under, 0 for a row that is not usable.
func (r accountRow) usableNumber() int {
	if !r.usable() {
		return 0
	}
	return r.number()
}

// accountSettingKeyName is the full name of the beam setting a worktree's account follows.
var accountSettingKeyName = configengine.KeyName(beamsetting.Module, beamsetting.AccountKey)

// taskAccountSettingKeyName is the full name of the beam setting that sets the account of the tasks below a place.
var taskAccountSettingKeyName = configengine.KeyName(beamsetting.Module, beamsetting.TaskAccountKey)

// rowMode says how settling treats a row the worktree already holds.
type rowMode int

const (
	// rowAtLaunch resolves the setting with a task worktree's pin.
	rowAtLaunch rowMode = iota
	// rowFresh resolves the setting over any row the worktree holds, its pin dropped.
	rowFresh
	// rowPin resolves the setting over any row the worktree holds and pins the worktree to it.
	rowPin
)

// settleRow resolves the told worktree's row and writes it to the account file, under one hold of the file's lock.
// setting returns the account setting to resolve given the worktree's pin, "" for none.
// session is the kind and model of the session the row is settled for, zero when none is known; an auto pick weighs it.
// reserved is the number of the account a reservation promised the session, 0 for none;
// an `auto` setting takes that account when it is usable.
// A row the worktree holds that is not usable counts as none.
// A row an auto pick decided writes the pick's record to the session ledger once the account file is written.
// The worktree is told and has an account directory.
func (c *Claude) settleRow(mode rowMode, setting func(pin string) (string, error), session activeLaunch, reserved int) (accountRow, error) {
	settled, err := c.writeSettledRow(mode, setting, session, reserved)
	if err == nil && settled.picked != nil {
		c.recordPick(*settled.picked)
	}
	return settled.row, err
}

// rowSettlement is what one settling of the told worktree's row wrote.
type rowSettlement struct {
	row accountRow
	// previous is the row the worktree held before, nil for none.
	previous *accountRow
	// picked is the record of the auto pick that decided row, nil when no pick did.
	picked *pickRecord
}

// writeSettledRow resolves and writes the told worktree's row.
// It leaves the record of an auto pick to the caller, who writes it when the pick launches a session.
// It also refreshes the stale usage readings of the hub's accounts.
// It tells the worktree when the row moved it to another account.
func (c *Claude) writeSettledRow(mode rowMode, setting func(pin string) (string, error), session activeLaunch, reserved int) (rowSettlement, error) {
	accounts, letters, err := c.accountContext()
	if err != nil {
		return rowSettlement{}, err
	}
	candidates, _ := letters.hubCandidates(accounts)
	c.refreshStaleReadings(candidates)
	worktree := c.worktree
	var settled rowSettlement
	err = updateAccountFile(worktree.AccountDir, func(file accountFile) (accountFile, error) {
		var err error
		settled.row, settled.picked, err = c.decideRow(file, accounts, letters, mode, setting, session, reserved)
		if err != nil {
			return accountFile{}, err
		}
		held, holds := file.Rows[worktree.Name]
		settled.previous = nil
		if holds {
			settled.previous = &held
		}
		if holds && held == settled.row {
			return file, nil
		}
		if file.Rows == nil {
			file.Rows = map[string]accountRow{}
		}
		file.Rows[worktree.Name] = settled.row
		return file, nil
	})
	if err == nil {
		c.tellAccountMoved(settled.previousRow(), settled.row)
	}
	return settled, err
}

// previousRow returns the row the worktree held before, the zero row for none.
func (s rowSettlement) previousRow() accountRow {
	if s.previous == nil {
		return accountRow{}
	}
	return *s.previous
}

// tellAccountMoved tells the worktree that its account changed when the rows before and after run on other numbers.
// A row that is not usable runs on none.
// The account file already holds after, and its lock is free.
func (c *Claude) tellAccountMoved(before, after accountRow) {
	if c.worktree.AccountMoved != nil && before.usableNumber() != after.usableNumber() {
		c.worktree.AccountMoved()
	}
}

// restoreRow puts the told worktree's row back as it was before settled wrote it.
// A row written again since is left as it is.
// It tells the worktree when that moved it to another account.
func (c *Claude) restoreRow(settled rowSettlement) error {
	name := c.worktree.Name
	restored := false
	err := updateAccountFile(c.worktree.AccountDir, func(file accountFile) (accountFile, error) {
		if current, holds := file.Rows[name]; !holds || current != settled.row {
			return file, nil
		}
		restored = true
		if settled.previous == nil {
			delete(file.Rows, name)
		} else {
			file.Rows[name] = *settled.previous
		}
		return file, nil
	})
	if err == nil && restored {
		c.tellAccountMoved(settled.row, settled.previousRow())
	}
	return err
}

// decideRow decides the row the told worktree holds once settled in mode, from the account file's content file.
// It writes nothing, and returns the record of the auto pick that decided the row, nil when no pick did.
// A row the worktree holds that is not usable counts as none.
// At launch a pinned task row passes its pin to setting, so the pin decides and a fixed letter follows the machine's map.
// The settled row stays pinned only then, or when mode is rowPin.
// The settled row of the prime or a beam is marked as an orch's.
// A task's auto pick keeps the accounts the file's orch rows run on for the orchs, past their reserve.
// reserved is the number of the account a reservation promised the session, 0 for none;
// an `auto` setting takes that account when it is usable.
func (c *Claude) decideRow(file accountFile, accounts []numberedAccount, letters letterMap, mode rowMode, setting func(pin string) (string, error), session activeLaunch, reserved int) (accountRow, *pickRecord, error) {
	pin := ""
	if mode == rowAtLaunch {
		pin = file.Rows[c.worktree.Name].pinOf(c.worktree.Kind)
	}
	value, err := setting(pin)
	if err != nil {
		return accountRow{}, nil, err
	}
	row, picked, err := c.resolveSetting(accounts, letters, value, session, reserved, c.orchReserveAccounts(file))
	if err != nil {
		return accountRow{}, nil, err
	}
	row.Pinned = pin != "" || mode == rowPin
	row.Orch = c.worktree.Kind == shuttleengine.WorktreePrime || c.worktree.Kind == shuttleengine.WorktreeBeam
	return row, picked, nil
}

// resolveSetting resolves the account setting value into a row.
// A letter, or a legacy number read as its letter, runs on the account number the machine maps it to.
// That number must be registered and hold a login.
// The row keeps value as written, so a legacy number is read again as one at the next launch.
// auto takes the reserved account when reserved names a usable one, and records no pick then.
// A usable account is one the hub's letters map to that holds a login and that no usage limit blocks.
// Otherwise auto picks among those accounts for session anew, and returns the pick's record.
// orchs holds the numbers of the accounts kept for the hub's orchs.
// The pick takes one of them past the orch reserve only when no other account admits the session.
func (c *Claude) resolveSetting(accounts []numberedAccount, letters letterMap, value string, session activeLaunch, reserved int, orchs map[int]bool) (accountRow, *pickRecord, error) {
	choice, err := letters.readChoice(value)
	if err != nil {
		return accountRow{}, nil, fmt.Errorf("claudeengine: the account setting of worktree %q: %w", c.worktree.Name, err)
	}
	if choice.auto {
		row, taken, err := c.reservedRow(accounts, letters, reserved)
		if err != nil || taken {
			return row, nil, err
		}
		return c.pickRow(accounts, letters, session, orchs)
	}
	account, registered := findAccount(accounts, choice.number)
	if !registered {
		return accountRow{}, nil, c.unregisteredRefusal(accounts, choice)
	}
	if err := c.checkLogin(account, choice.letter); err != nil {
		return accountRow{}, nil, err
	}
	return accountRow{Value: value, Letter: choice.letter, Account: account.id()}, nil, nil
}

// reservedRow returns the auto row of the reserved account, and whether it is usable.
// It is usable when the hub's letters map to the number, it holds a login and no usage limit blocks it.
// A reserved of 0 names no account.
func (c *Claude) reservedRow(accounts []numberedAccount, letters letterMap, reserved int) (accountRow, bool, error) {
	if reserved == 0 {
		return accountRow{}, false, nil
	}
	candidates, letterOf := letters.hubCandidates(accounts)
	account, candidate := findAccount(candidates, reserved)
	if !candidate || !loggedIn(runtime.GOOS, account) {
		return accountRow{}, false, nil
	}
	usage, err := c.accountUsage([]numberedAccount{account})
	if err != nil {
		return accountRow{}, false, err
	}
	if !hasHeadroom(usage[account.id()], c.now()) {
		return accountRow{}, false, nil
	}
	return accountRow{Value: beamsetting.AccountAuto, Letter: letterOf[reserved], Account: account.id()}, true, nil
}

// pickRow returns the auto row of the account a pick takes for session.
// When a usage limit blocks every candidate that holds a login, the pick takes the one whose block ends first.
// It also returns the record of the pick.
// The candidates are the registered accounts the hub's letters map to, and the row's letter is the first that maps there.
// An account of orchs past the orch reserve ranks after every other that admits the session.
func (c *Claude) pickRow(accounts []numberedAccount, letters letterMap, session activeLaunch, orchs map[int]bool) (accountRow, *pickRecord, error) {
	candidates, letterOf := letters.hubCandidates(accounts)
	forecasts, pacing, err := c.judgeStoredAccounts(candidates)
	if err != nil {
		return accountRow{}, nil, err
	}
	now := c.now()
	holdsLogin := func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) }
	order := holdOrchReserve(orderCandidates(forecasts, session, pacing, now), orchs, 0, pacing, holdsLogin)
	chosen, ok := pickAccount(pickRequest{
		candidates: order,
		loggedIn:   holdsLogin,
		fallback:   true,
		now:        now,
	})
	if !ok {
		return accountRow{}, nil, c.noLoginRefusal(accounts, letters)
	}
	record := newPickRecord(order, chosen.account.number, session, now)
	return accountRow{Value: beamsetting.AccountAuto, Letter: letterOf[chosen.account.number], Account: chosen.account.id()}, &record, nil
}

// noLoginRefusal refuses the told worktree's auto setting, since no account the hub's letters map to holds a login.
func (c *Claude) noLoginRefusal(accounts []numberedAccount, letters letterMap) error {
	return fmt.Errorf("claudeengine: worktree %q runs on %s, but no account the hub's letters map to holds a login on this machine; %s; way forward: log in to a registered account with %s, or register one with `"+accountRegisterAnyCommand+"`",
		c.worktree.Name, beamsetting.AccountAuto, letters.hubLettersText(accounts), c.loginStep("<letter>"))
}

// toldCandidates returns the accounts the told worktree's account setting resolves to, and each one's letter by number.
// The setting is read under the pin of the worktree's row.
// auto reports that the setting lets the engine pick; its candidates are the accounts the hub's letters map to.
// A letter resolves to its one account, which must be registered and hold a login.
// The worktree is told and has an account directory.
func (c *Claude) toldCandidates(accounts []numberedAccount, letters letterMap) (candidates []numberedAccount, letterOf map[int]string, auto bool, err error) {
	file, err := readAccountFile(c.worktree.AccountDir)
	if err != nil {
		return nil, nil, false, fmt.Errorf("claudeengine: read the Claude account file: %w", err)
	}
	value, err := c.accountSetting(file.Rows[c.worktree.Name].pinOf(c.worktree.Kind))
	if err != nil {
		return nil, nil, false, err
	}
	choice, err := letters.readChoice(value)
	if err != nil {
		return nil, nil, false, fmt.Errorf("claudeengine: the account setting of worktree %q: %w", c.worktree.Name, err)
	}
	if choice.auto {
		candidates, letterOf = letters.hubCandidates(accounts)
		return candidates, letterOf, true, nil
	}
	account, registered := findAccount(accounts, choice.number)
	if !registered {
		return nil, nil, false, c.unregisteredRefusal(accounts, choice)
	}
	if err := c.checkLogin(account, choice.letter); err != nil {
		return nil, nil, false, err
	}
	return []numberedAccount{account}, map[int]string{account.number: choice.letter}, false, nil
}

// loginStep returns the step that logs in to account, a hub letter or a number, as a way forward names it.
func (c *Claude) loginStep(account string) string {
	return fmt.Sprintf("`lym claude login %s`", account)
}

// checkLogin refuses an account whose directory holds no login, naming the directory.
// letter is the hub letter the account was reached by, empty for an account named by its number;
// a refusal of a letter also names the map that moves the letter to another account.
func (c *Claude) checkLogin(account numberedAccount, letter string) error {
	if loggedIn(runtime.GOOS, account) {
		return nil
	}
	if letter != "" {
		return fmt.Errorf("claudeengine: account %s, number %d on this machine, has no login in %s; way forward: log in with %s, or %s",
			letter, account.number, account.configDir, c.loginStep(letter), mapWayForward(letter))
	}
	return fmt.Errorf("claudeengine: account %d has no login in %s; way forward: log in with %s, or move to another account",
		account.number, account.configDir, c.loginStep(strconv.Itoa(account.number)))
}

// unregisteredRefusal refuses the letter of choice for the told worktree, since the machine does not register its number.
// A task worktree moves off it by pinning another letter with `lym claude account set <letter>`.
// It may also change the account the hub gives the task.
// The prime or a beam moves off it through its beam.yaml.
// Either may register the number, or map the letter to another number, instead.
func (c *Claude) unregisteredRefusal(accounts []numberedAccount, choice accountChoice) error {
	move := fmt.Sprintf("pin the worktree to another letter with `lym claude account set <letter>` run in the worktree's anchored directory, "+
		"or change the account the hub gives the task: its entry's account with `lym board upsert`, or %s in the beam.yaml of the prime or the beam above it; "+
		"`lym claude account set %s` only leaves a pinned letter",
		taskAccountSettingKeyName, beamsetting.AccountAuto)
	if c.worktree.Kind != shuttleengine.WorktreeTask {
		move = fmt.Sprintf("set %s in the worktree's beam.yaml to another value with `lym config beam --set %s=<value>`",
			accountSettingKeyName, beamsetting.AccountKey)
	}
	return fmt.Errorf("claudeengine: account %s of worktree %q maps to number %d, which this machine does not register; %s; way forward: register %d with `"+accountRegisterCommand+"` and log in with %s, %s, or %s",
		choice.letter, c.worktree.Name, choice.number, registeredNumbersText(accounts), choice.number, choice.number, c.loginStep(choice.letter), mapWayForward(choice.letter), move)
}

// accountSetting returns the told worktree's account setting given its pin, "" for none.
// A pin decides over any setting, and a worktree told no setting and no pin reads as `auto`.
func (c *Claude) accountSetting(pin string) (string, error) {
	if c.worktree.Account == nil {
		if pin != "" {
			return pin, nil
		}
		return beamsetting.AccountAuto, nil
	}
	told, err := c.worktree.Account(pin)
	if err != nil {
		return "", fmt.Errorf("claudeengine: resolve the account setting of worktree %q: %w", c.worktree.Name, err)
	}
	return told.Value, nil
}

// rowAccount returns the account number the told worktree's row names, in decimal, without writing.
// A worktree told none, or one with no usable row, reads as no account, the empty text.
func (c *Claude) rowAccount() (string, error) {
	if c.worktree.Name == "" || c.worktree.AccountDir == "" {
		return "", nil
	}
	file, err := readAccountFile(c.worktree.AccountDir)
	if err != nil {
		return "", fmt.Errorf("claudeengine: read the Claude account file: %w", err)
	}
	if row, held := file.Rows[c.worktree.Name]; held && row.usable() {
		return row.Account, nil
	}
	return "", nil
}

// errNoWorktreeTold is the refusal of a verb that writes a worktree's row when the engine is told no worktree.
var errNoWorktreeTold = errors.New("claudeengine: no worktree is told, so no account is set for it; way forward: run the verb from a worktree of a hub")
