// accountverbs.go implements the operator verbs of shuttleengine.AccountKeeper for the Claude engine:
// setting the told worktree's account, showing the accounts, and recording a status line's usage reading.

package claudeengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
)

// statusLineWindowLengths is the length of each usage window a status line reports.
// A reset further ahead than its window's length cannot be genuine.
var statusLineWindowLengths = map[string]time.Duration{
	"five_hour": 5 * time.Hour,
	"seven_day": 7 * 24 * time.Hour,
}

// statusBarWindowLabels is the label the status bar shows each usage window under, in accountWindows order.
var statusBarWindowLabels = map[string]string{
	"five_hour": "5h",
	"seven_day": "7d",
}

// numberedAccountLabelPrefix starts the status bar's label of a numbered account; the account's number follows it.
const numberedAccountLabelPrefix = "account"

// SetAccount implements shuttleengine.AccountKeeper.
// name is a registered account number in decimal.
// It writes the told worktree's entry in the account file under one hold of its lock.
// The entry takes effect at the worktree's next launch the engine builds, and a running strand keeps its account.
// It refuses a number the hub does not register, naming the registered ones and how to register one.
// An engine told no worktree refuses.
func (c *Claude) SetAccount(name string) error {
	claude, err := loadConfigOrRefuse(c.dirs)
	if err != nil {
		return err
	}
	worktree := c.worktree
	if worktree.Name == "" || worktree.AccountDir == "" {
		return errors.New("claudeengine: no worktree is told, so no account is set for it; way forward: run the verb from a worktree of a hub")
	}
	home, err := c.homeDir()
	if err != nil {
		return fmt.Errorf("claudeengine: resolve the home directory of the account directories: %w", err)
	}
	accounts := registeredAccounts(claude, home)
	number, numbered := parseAccountNumber(name)
	index := -1
	for i, account := range accounts {
		if numbered && account.number == number {
			index = i
		}
	}
	if index < 0 {
		return fmt.Errorf("claudeengine: %q is no account number %s registers; %s; way forward: name a registered number, or register the number with `lym config claude --layer machine`",
			name, keyName(registeredAccountsKey), registeredNumbersText(accounts))
	}
	written := c.now()
	return updateAccountFile(worktree.AccountDir, func(file accountFile) (accountFile, error) {
		return withEntry(file, worktree.Name, accounts[index], written), nil
	})
}

// CheckAccountNumber implements shuttleengine.AccountKeeper.
// It refuses a number claude.registered_accounts does not register for the hub on this machine.
// The refusal names the registered numbers, default, auto, and the set that registers the number.
func (c *Claude) CheckAccountNumber(number int) error {
	claude, err := loadConfigOrRefuse(c.dirs)
	if err != nil {
		return err
	}
	if _, registered := claude.RegisteredAccounts[strconv.Itoa(number)]; registered {
		return nil
	}
	return fmt.Errorf("claudeengine: account %d is no number %s registers for this hub on this machine; %s; way forward: name a registered number, %s or %s, or register %d with `lym config claude --layer machine --set '%s.%d={}'`",
		number, keyName(registeredAccountsKey), registeredNumbersText(registeredAccounts(claude, "")), beamsetting.AccountDefault, beamsetting.AccountAuto, number, registeredAccountsKey, number)
}

// ShowAccounts implements shuttleengine.AccountKeeper.
// It returns one line per fact, joined by newlines.
// The first fact is the told worktree's resolved account.
// For each registered account the facts are its directory, whether it has headroom and its quota use.
// A further fact is when a limit blocks the account until.
// Under each account come its stored windows, each with the used percentage, the account's threshold and the reset time.
func (c *Claude) ShowAccounts() (string, error) {
	claude, err := loadConfigOrRefuse(c.dirs)
	if err != nil {
		return "", err
	}
	home, err := c.homeDir()
	if err != nil {
		return "", fmt.Errorf("claudeengine: resolve the home directory of the account directories: %w", err)
	}
	accounts := registeredAccounts(claude, home)
	var file accountFile
	usage := map[string]usageRecord{}
	if dir := c.worktree.AccountDir; dir != "" {
		if file, err = readAccountFile(dir); err != nil {
			return "", fmt.Errorf("claudeengine: read the Claude account file: %w", err)
		}
		if usage, err = readUsage(dir, accounts); err != nil {
			return "", fmt.Errorf("claudeengine: %w", err)
		}
	}
	now := c.now()

	resolved := "none"
	if account, ok := resolveAccount(accounts, c.worktree, file); ok {
		resolved = numberedAccountLabelPrefix + account.id()
	}
	worktree := "no worktree is told"
	if c.worktree.Name != "" {
		worktree = fmt.Sprintf("worktree %s (%s)", c.worktree.Name, c.worktree.Kind)
	}
	lines := []string{fmt.Sprintf("%s: resolved account %s", worktree, resolved)}
	if len(accounts) == 0 {
		lines = append(lines, registeredNumbersText(accounts))
	}
	for _, account := range accounts {
		record := usage[account.id()]
		headroom := "headroom"
		if !hasHeadroom(account, record, now) {
			headroom = "no headroom"
		}
		blocked := "none"
		if !record.BlockedUntil.IsZero() {
			blocked = record.BlockedUntil.UTC().Format(time.RFC3339)
		}
		lines = append(lines, fmt.Sprintf("%s%s (%s): %s, %g%% used, blocked until %s",
			numberedAccountLabelPrefix, account.id(), account.configDir, headroom, quotaUse(record, now), blocked))
		for _, window := range accountWindows {
			reading, stored := record.Windows[window]
			if !stored {
				continue
			}
			threshold := "no threshold"
			if listed, ok := account.windows[window]; ok {
				threshold = fmt.Sprintf("threshold %d%%", listed)
			}
			lines = append(lines, fmt.Sprintf("  %s: %g%% used, %s, resets %s", window, reading.UsedPercentage, threshold, time.Unix(reading.ResetsAt, 0).UTC().Format(time.RFC3339)))
		}
	}
	return strings.Join(lines, "\n"), nil
}

// RecordStatusLine implements shuttleengine.AccountKeeper.
// name is `default` or a registered account number in decimal.
// It merges the usage windows of the status line payload input into that account's usage record.
// The record's blocked-until time is kept.
// It returns the status bar's line, `<account>: [5h: <n>%] [7d: <n>%]`.
// `<account>` is `account<n>` for a number and `default` for the default login.
// It refuses any other name, and writes nothing.
// A payload with no readable window writes nothing and returns the account alone.
func (c *Claude) RecordStatusLine(name string, input []byte) (string, error) {
	claude, err := loadConfigOrRefuse(c.dirs)
	if err != nil {
		return "", err
	}
	label := beamsetting.AccountDefault
	if name != beamsetting.AccountDefault {
		number, numbered := parseAccountNumber(name)
		_, registered := claude.RegisteredAccounts[name]
		if !numbered || !registered {
			accounts := registeredAccounts(claude, "")
			return "", fmt.Errorf("claudeengine: %q is neither %s nor a number %s registers, so nothing is recorded; %s; way forward: run the status line with %s or a registered number",
				name, beamsetting.AccountDefault, keyName(registeredAccountsKey), registeredNumbersText(accounts), beamsetting.AccountDefault)
		}
		label = fmt.Sprintf("%s%d", numberedAccountLabelPrefix, number)
	}
	dir := c.worktree.AccountDir
	if dir == "" {
		return "", errors.New("claudeengine: no worktree is told, so no usage is recorded; way forward: run the verb from a worktree of a hub")
	}
	record, ok := parseStatusLine(input, c.now())
	if ok {
		if err := writeUsage(dir, name, record); err != nil {
			return "", fmt.Errorf("claudeengine: record the usage of account %s: %w", name, err)
		}
	}
	return statusBarLine(label, record), nil
}

// statusBarLine returns the status bar's line for the account label and its reading:
// the label, then one `[<window>: <n>%]` bracket per window the reading holds, five-hour first.
// A reading with no window shows the label alone.
func statusBarLine(label string, reading usageRecord) string {
	var brackets []string
	for _, window := range accountWindows {
		if held, ok := reading.Windows[window]; ok {
			brackets = append(brackets, fmt.Sprintf("[%s: %g%%]", statusBarWindowLabels[window], held.UsedPercentage))
		}
	}
	if len(brackets) == 0 {
		return label
	}
	return label + ": " + strings.Join(brackets, " ")
}

// parseStatusLine reads the usage windows of a status line payload.
// It takes `rate_limits.five_hour` and `rate_limits.seven_day`, each with its `used_percentage` and `resets_at`.
// It drops a window that lacks either value.
// It drops a window whose percentage lies outside 0 to 100.
// It drops a window whose reset lies further ahead of now than the window's length.
// It reports false when no window is left, and for a payload that does not decode.
func parseStatusLine(input []byte, now time.Time) (usageRecord, bool) {
	var payload struct {
		RateLimits map[string]struct {
			UsedPercentage *float64 `json:"used_percentage"`
			ResetsAt       *int64   `json:"resets_at"`
		} `json:"rate_limits"`
	}
	if err := json.Unmarshal(input, &payload); err != nil {
		return usageRecord{}, false
	}
	record := usageRecord{Windows: map[string]usageWindow{}}
	for window, length := range statusLineWindowLengths {
		reading, ok := payload.RateLimits[window]
		if !ok || reading.UsedPercentage == nil || reading.ResetsAt == nil {
			continue
		}
		if *reading.UsedPercentage < 0 || *reading.UsedPercentage > 100 {
			continue
		}
		if time.Unix(*reading.ResetsAt, 0).After(now.Add(length)) {
			continue
		}
		record.Windows[window] = usageWindow{UsedPercentage: *reading.UsedPercentage, ResetsAt: *reading.ResetsAt}
	}
	return record, len(record.Windows) > 0
}
