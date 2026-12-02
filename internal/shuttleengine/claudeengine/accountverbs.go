// accountverbs.go implements the operator verbs of shuttleengine.AccountKeeper for the Claude engine:
// setting the told worktree's account, showing the accounts, and recording a status line's usage reading and launch.

package claudeengine

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// accountWindows are the usage windows a status line reports, in the order they are shown.
var accountWindows = []string{"five_hour", "seven_day"}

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
// value is `auto` or a hub letter.
// The legacy `default` reads as auto, and a legacy number from 1 to 26 as its letter.
// It resolves the told task worktree's row as a launch would, under one hold of the account file's lock.
// A letter pins the worktree to it: its number must be registered and its directory must hold a login.
// auto clears the pin, and the row resolves the worktree's setting up the hub as a launch with no pin would.
// The row takes effect at the worktree's next launch, and a running strand keeps its account.
// It refuses the prime and a beam worktree, whose row follows beam.account in their beam.yaml at each launch.
// It also refuses an engine told no worktree, a value of no form, and a letter the hub's list lacks;
// a refusal writes nothing.
func (c *Claude) SetAccount(value string) error {
	if _, err := c.loadAccountConfig(); err != nil {
		return err
	}
	worktree := c.worktree
	if worktree.Name == "" || worktree.AccountDir == "" {
		return errNoWorktreeTold
	}
	if worktree.Kind != shuttleengine.WorktreeTask {
		return fmt.Errorf("claudeengine: worktree %q is the %s worktree, whose account follows %s in its beam.yaml at every launch, so set writes nothing for it; way forward: set %s with `lym config beam --set %s=<value>` in that worktree",
			worktree.Name, worktree.Kind, accountSettingKeyName, accountSettingKeyName, beamsetting.AccountKey)
	}
	if _, form := beamsetting.ReadAccount(value); form == beamsetting.AccountFormAuto {
		_, err := c.settleRow(rowFresh, c.accountSetting)
		return err
	}
	_, err := c.settleRow(rowPin, func(string) (string, error) { return value, nil })
	return err
}

// CheckAccountValue implements shuttleengine.AccountKeeper.
// It refuses a value in no form, a number above 26 and a letter written as a letter that the hub's list lacks.
// With requireRegistered set it also refuses a letter whose number the registry lacks, through this machine's map.
// That refusal names the registered numbers, the verb that registers the number and the map.
func (c *Claude) CheckAccountValue(value string, requireRegistered bool) error {
	if _, err := c.loadAccountConfig(); err != nil {
		return err
	}
	accounts, letters, err := c.accountContext()
	if err != nil {
		return err
	}
	choice, err := letters.readChoice(value)
	if err != nil {
		return fmt.Errorf("claudeengine: %w", err)
	}
	if choice.auto || !requireRegistered {
		return nil
	}
	if _, registered := findAccount(accounts, choice.number); registered {
		return nil
	}
	return fmt.Errorf("claudeengine: account %s maps to number %d, which this machine does not register; %s; way forward: name %s or a letter of a registered account, register %d with `"+accountRegisterCommand+"`, or %s",
		choice.letter, choice.number, letters.hubLettersText(accounts), beamsetting.AccountAuto, choice.number, choice.number, mapWayForward(choice.letter))
}

// ResolveAccount implements shuttleengine.AccountKeeper.
// A letter, or a legacy number from 1 to 26, resolves to its letter and the number this machine maps it to.
// It does so whether or not the machine registers that number.
// auto resolves to the account a new auto worktree would take now, judged on the machine-wide usage records.
// It refuses a value the account setting refuses, and auto with no logged-in account the hub's letters map to.
// It writes nothing but the registry's one-time seed and a usage record's one-time take of the hubs' reading.
func (c *Claude) ResolveAccount(value string) (shuttleengine.AccountPick, error) {
	accounts, letters, err := c.accountContext()
	if err != nil {
		return shuttleengine.AccountPick{}, err
	}
	choice, err := letters.readChoice(value)
	if err != nil {
		return shuttleengine.AccountPick{}, fmt.Errorf("claudeengine: %w", err)
	}
	if !choice.auto {
		return shuttleengine.AccountPick{Letter: choice.letter, Number: choice.number}, nil
	}
	usage, err := c.accountUsage(accounts)
	if err != nil {
		return shuttleengine.AccountPick{}, err
	}
	candidates, letterOf := letters.hubCandidates(accounts)
	account, _, ok := nextAutoPick(candidates, usage, c.now())
	if !ok {
		return shuttleengine.AccountPick{}, fmt.Errorf("claudeengine: %s resolves to no account, since no account the hub's letters map to holds a login on this machine; %s; way forward: log in to a registered account with `lym claude login <letter>`, or register one with `lym claude account register <n>`",
			beamsetting.AccountAuto, letters.hubLettersText(accounts))
	}
	return shuttleengine.AccountPick{Letter: letterOf[account.number], Number: account.number}, nil
}

// HubLetters implements shuttleengine.AccountKeeper.
// While the hub sets claude.account_letters it returns that list alphabetically, reads no registry and reports listed.
// Otherwise it returns every letter whose number, through this machine's map, the registry holds.
func (c *Claude) HubLetters() ([]string, bool, error) {
	letters, err := c.letterMap()
	if err != nil {
		return nil, false, err
	}
	if letters.listed != nil {
		return letters.hubLetters(nil), true, nil
	}
	accounts, err := c.registeredAccounts()
	if err != nil {
		return nil, false, err
	}
	return letters.hubLetters(accounts), false, nil
}

// ShowAccounts implements shuttleengine.AccountKeeper.
// It returns one line per fact, joined by newlines.
// It writes only the registry's one-time seed and any migration of a retired account list that loading the config runs.
// The first fact is the told worktree's row: its value and the letter and account number it runs under.
// The second is the worktree's account setting and the place that set it, or why it does not resolve.
// For each registered account the facts are its hub letters, its directory and whether a usage limit blocks it.
// Then comes the window whose headroom a reset would discard fastest, or that the account is passed over.
// Then comes the time a limit blocks the account until.
// Under each account come its stored windows, each with the used percentage and the reset time.
// The last fact is the account a new worktree that lets the engine pick would take now, and why.
func (c *Claude) ShowAccounts() (string, error) {
	if _, err := c.loadAccountConfig(); err != nil {
		return "", err
	}
	accounts, letters, err := c.accountContext()
	if err != nil {
		return "", err
	}
	hub := letters.hubLetters(accounts)
	var file accountFile
	if dir := c.worktree.AccountDir; dir != "" {
		if file, err = readAccountFile(dir); err != nil {
			return "", fmt.Errorf("claudeengine: read the Claude account file: %w", err)
		}
	}
	usage, err := c.accountUsage(accounts)
	if err != nil {
		return "", err
	}
	now := c.now()

	row, pin := "no row", ""
	if held, ok := file.Rows[c.worktree.Name]; ok && held.usable() {
		pin = held.pinOf(c.worktree.Kind)
		value := held.Value
		if pin != "" {
			value += " (pinned)"
		}
		row = fmt.Sprintf("row %s, running on account %s, number %s", value, held.Letter, held.Account)
	}
	worktree := "no worktree is told"
	if c.worktree.Name != "" {
		worktree = fmt.Sprintf("worktree %s (%s)", c.worktree.Name, c.worktree.Kind)
	}
	lines := []string{fmt.Sprintf("%s: %s", worktree, row)}
	if c.worktree.Account != nil {
		label := accountSettingKeyName
		if c.worktree.Kind == shuttleengine.WorktreeTask {
			label = "account"
		}
		if told, err := c.worktree.Account(pin); err != nil {
			lines = append(lines, fmt.Sprintf("%s does not resolve: %v", label, err))
		} else {
			lines = append(lines, fmt.Sprintf("%s %s, set in %s", label, told.Value, told.Place))
		}
	}
	if len(accounts) == 0 {
		lines = append(lines, registeredNumbersText(accounts))
	}
	for _, account := range accounts {
		record := usage[account.id()]
		headroom, expiry := "headroom", expiringQuota(record, now).text()
		if !hasHeadroom(record, now) {
			headroom, expiry = "no headroom", "passed over"
		}
		blocked := "none"
		if !record.BlockedUntil.IsZero() {
			blocked = record.BlockedUntil.UTC().Format(time.RFC3339)
		}
		mapped := "no hub letter"
		if accountLetters := letters.lettersOf(account.number, hub); len(accountLetters) > 0 {
			mapped = "letters " + strings.Join(accountLetters, ", ")
		}
		lines = append(lines, fmt.Sprintf("%s%s, %s (%s): %s, %s, blocked until %s",
			numberedAccountLabelPrefix, account.id(), mapped, account.configDir, headroom, expiry, blocked))
		for _, window := range accountWindows {
			reading, stored := record.Windows[window]
			if !stored {
				continue
			}
			lines = append(lines, fmt.Sprintf("  %s: %g%% used, resets %s", window, reading.UsedPercentage, time.Unix(reading.ResetsAt, 0).UTC().Format(time.RFC3339)))
		}
	}
	if len(accounts) > 0 {
		candidates, letterOf := letters.hubCandidates(accounts)
		next, reason, ok := nextAutoPick(candidates, usage, now)
		picked := "no account"
		if ok {
			picked = fmt.Sprintf("%s (%s%s)", letterOf[next.number], numberedAccountLabelPrefix, next.id())
		}
		lines = append(lines, fmt.Sprintf("a new %s worktree gets %s: %s", beamsetting.AccountAuto, picked, reason))
	}
	return strings.Join(lines, "\n"), nil
}

// AccountOverview implements shuttleengine.AccountKeeper.
// It reads the registered accounts and their usage records, so a retired account list stays as it is.
// Each account is named `account<n>` and carries both usage windows, a window with no stored reading marked unread.
// Next is the account a new `auto` worktree would take now among those the hub's letters map to, with the reason;
// with no account registered there is none.
// It warns when no account is registered and when the machine file still holds a retired account key.
func (c *Claude) AccountOverview() (shuttleengine.AccountOverview, error) {
	if _, err := loadConfigOrRefuse(c.dirs); err != nil {
		return shuttleengine.AccountOverview{}, err
	}
	accounts, letters, err := c.accountContext()
	if err != nil {
		return shuttleengine.AccountOverview{}, err
	}
	usage, err := c.accountUsage(accounts)
	if err != nil {
		return shuttleengine.AccountOverview{}, err
	}
	var overview shuttleengine.AccountOverview
	for _, account := range accounts {
		record := usage[account.id()]
		shown := shuttleengine.AccountUsage{Name: numberedAccountLabelPrefix + account.id()}
		for _, window := range accountWindows {
			reading, read := record.Windows[window]
			shownWindow := shuttleengine.UsageWindow{Label: statusBarWindowLabels[window], Read: read}
			if read {
				shownWindow.UsedPercentage = reading.UsedPercentage
				shownWindow.ResetsAt = time.Unix(reading.ResetsAt, 0).UTC()
				if reading.ReadAt != 0 {
					shownWindow.ReadAt = time.Unix(reading.ReadAt, 0).UTC()
				}
			}
			shown.Windows = append(shown.Windows, shownWindow)
		}
		overview.Accounts = append(overview.Accounts, shown)
	}
	if len(accounts) == 0 {
		overview.Warnings = append(overview.Warnings, fmt.Sprintf(
			"no account is registered on this machine, so a worktree on %s is refused; way forward: register one with `lym claude account register <n>`",
			beamsetting.AccountAuto))
	} else {
		candidates, _ := letters.hubCandidates(accounts)
		next, reason, ok := nextAutoPick(candidates, usage, c.now())
		if ok {
			overview.Next = numberedAccountLabelPrefix + next.id()
		}
		overview.NextReason = reason
	}
	held, err := heldRetiredAccountKeys(c.dirs)
	if err != nil {
		return shuttleengine.AccountOverview{}, fmt.Errorf("claudeengine: %w", err)
	}
	if len(held) > 0 {
		overview.Warnings = append(overview.Warnings, "the machine file holds "+retiredAccountKeysText(held))
	}
	return overview, nil
}

// RecordStatusLine implements shuttleengine.AccountKeeper.
// call.Account is a registered account number in decimal, or the `default` a session an older build launched names.
// A call on `default` records nothing, since a usage record on `default` reads as none.
// Otherwise the payload's usage windows merge into the number's machine-wide usage record.
// That holds whichever hub the session runs in, or none, and the record's blocked-until time is kept.
// A call naming its launch then stamps the launch in the session ledger.
// The entry holds the launch's account, hub, kind, model and last activity.
// It also samples the account's windows and active launches when the payload holds a reading.
// The last activity is the modification time of call.Activity, the launch's activity stamp.
// Without a stamp it is the newest write of the payload's transcript_path or of the session's subagents' transcripts.
// A call naming no launch, from a session an older build launched, records the reading alone.
// It returns the status bar's line, `<account>: [5h: <n>%] [7d: <n>%]`.
// `<account>` is `account<n>` for a number and `default` for a session an older build launched with no account.
// It refuses any other account, and writes nothing.
// A payload with no readable window records no reading and returns the account alone.
func (c *Claude) RecordStatusLine(call shuttleengine.StatusLineCall) (string, error) {
	now := c.now()
	record, read := parseStatusLine(call.Input, now)
	if call.Account == beamsetting.AccountLegacyDefault {
		return statusBarLine(beamsetting.AccountLegacyDefault, record), nil
	}
	if c.dirs.Board != "" || c.dirs.Anchor != "" {
		if _, err := c.loadAccountConfig(); err != nil {
			return "", err
		}
	}
	accounts, err := c.registeredAccounts()
	if err != nil {
		return "", err
	}
	number, numbered := parseAccountNumber(call.Account)
	if _, registered := findAccount(accounts, number); !numbered || !registered {
		return "", fmt.Errorf("claudeengine: %q is neither %s nor a number registered on this machine, so nothing is recorded; %s; way forward: run the status line with %s or a registered number",
			call.Account, beamsetting.AccountLegacyDefault, registeredNumbersText(accounts), beamsetting.AccountLegacyDefault)
	}
	dir, err := c.machineDir()
	if err != nil {
		return "", err
	}
	if read {
		if err := writeUsage(dir, call.Account, record); err != nil {
			return "", fmt.Errorf("claudeengine: record the usage of account %s: %w", call.Account, err)
		}
	}
	if call.Launch != "" {
		entry := ledgerEntry{
			Account: call.Account, Hub: call.Hub, Kind: call.Kind, Model: call.Model,
			LastActivity: launchActivity(call.Activity, statusLineTranscript(call.Input)),
		}
		if err := recordLaunch(dir, call.Launch, entry, read, now); err != nil {
			return "", fmt.Errorf("claudeengine: record launch %s of account %s in the session ledger: %w", call.Launch, call.Account, err)
		}
	}
	return statusBarLine(fmt.Sprintf("%s%d", numberedAccountLabelPrefix, number), record), nil
}

// statusLineTranscript returns the transcript_path of a status line payload, empty when it names none or does not decode.
func statusLineTranscript(input []byte) string {
	var payload struct {
		TranscriptPath string `json:"transcript_path"`
	}
	if json.Unmarshal(input, &payload) != nil {
		return ""
	}
	return payload.TranscriptPath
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
// Each window it keeps is stamped as read at now.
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
		record.Windows[window] = usageWindow{UsedPercentage: *reading.UsedPercentage, ResetsAt: *reading.ResetsAt, ReadAt: now.Unix()}
	}
	return record, len(record.Windows) > 0
}
