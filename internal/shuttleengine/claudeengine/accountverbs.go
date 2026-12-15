// accountverbs.go implements the operator verbs of shuttleengine.AccountKeeper for the Claude engine:
// setting the told worktree's account, showing the accounts, and recording a status line's usage reading and launch.

package claudeengine

import (
	"encoding/json"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// accountWindows are the usage windows lym reads of an account, in the order they are shown.
var accountWindows = []string{fiveHourWindow, sevenDayWindow}

// statusLineWindowLengths is the length of each usage window a status line or the account usage endpoint reports.
// A reset further ahead than its window's length cannot be genuine.
var statusLineWindowLengths = map[string]time.Duration{
	fiveHourWindow: 5 * time.Hour,
	sevenDayWindow: 7 * 24 * time.Hour,
}

// statusBarWindowLabels is the label the status bar shows each usage window under, in accountWindows order.
var statusBarWindowLabels = map[string]string{
	fiveHourWindow: "5h",
	sevenDayWindow: "7d",
}

// statusBarAccountPrefix starts the status bar's label of a numbered account; the account's letters and number follow it.
const statusBarAccountPrefix = "Account "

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
		_, err := c.settleRow(rowFresh, c.accountSetting, activeLaunch{}, 0)
		return err
	}
	_, err := c.settleRow(rowPin, func(string) (string, error) { return value, nil }, activeLaunch{}, 0)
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
// auto resolves to the account a fresh auto session would take now.
// The forecast on the machine-wide records judges it.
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
	candidates, letterOf := letters.hubCandidates(accounts)
	forecasts, pacing, err := c.judgeAccounts(candidates)
	if err != nil {
		return shuttleengine.AccountPick{}, err
	}
	now := c.now()
	chosen, _, ok := nextAutoPick(orderCandidates(forecasts, activeLaunch{}, pacing, now), now)
	if !ok {
		return shuttleengine.AccountPick{}, fmt.Errorf("claudeengine: %s resolves to no account, since no account the hub's letters map to holds a login on this machine; %s; way forward: log in to a registered account with %s, or register one with `"+accountRegisterAnyCommand+"`",
			beamsetting.AccountAuto, letters.hubLettersText(accounts), c.loginStep("<letter>"))
	}
	return shuttleengine.AccountPick{Letter: letterOf[chosen.account.number], Number: chosen.account.number}, nil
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
// The next names the account number each hub letter maps to on this machine, and the registered numbers.
// For each registered account the facts are its hub letters and number, such as `A, B [1]`, and its directory.
// Then come whether it admits a session of no known kind, or why not, and the time the current refusal ends:
// a usage limit's block's end, or the reset of the window that refuses;
// `none` when nothing refuses or no known reset ends it.
// An account no hub letter maps to says so in place of its admission, since no session of the hub runs on it.
// Under each account come its windows, each with its use, reset, reading age and forecast,
// or that the account's plan lacks it.
// Then come when its login runs out, and its active launches and open reservations per kind.
// A login that ran out names the step that logs the account in again, and one whose end is not known says so.
// With pacing on, an account the hub's orchs run on then names the reserve that keeps it for them.
// The last fact is the account a fresh session that lets the engine pick would take now, and why;
// in a task worktree that pick holds the orch reserve.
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
	forecasts, pacing, err := c.judgeAccounts(accounts)
	if err != nil {
		return "", err
	}
	now := c.now()
	orchs := file.orchAccounts()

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
	lines = append(lines, letters.hubLettersText(accounts))
	for _, forecast := range forecasts {
		shown := c.withLoginStanding(accountUsageOf(forecast, letters.lettersOf(forecast.account.number, hub), now), forecast.account.configDir)
		admits := "admits a session"
		refusal, until := forecast.refusalUntil(activeLaunch{}, pacing, now)
		if len(shown.Letters) == 0 {
			admits = "no letter of the hub maps to it, so no session of the hub runs on it"
		} else if refusal != "" {
			admits = "admits no session: " + refusal
		}
		blocked := "none"
		if !until.IsZero() {
			blocked = until.UTC().Format(time.RFC3339)
		}
		lines = append(lines, fmt.Sprintf("%s (%s): %s, blocked until %s", shown.Name, forecast.account.configDir, admits, blocked))
		for i, window := range shown.Windows {
			lines = append(lines, fmt.Sprintf("  %s: %s", accountWindows[i], windowFactText(window, now)))
		}
		lines = append(lines, "  login: "+loginStandingText(shown, now))
		lines = append(lines, "  active: "+kindCountsText(shown.Active))
		if len(forecast.reserved) > 0 {
			lines = append(lines, "  reserved: "+kindCountsText(kindCounts(forecast.reserved)))
		}
		if pacing.enabled && orchs[forecast.account.number] {
			basis := keyName(pacingOrchReserveKey)
			if forecast.orchWeekRated {
				basis = fmt.Sprintf("the room the orch sessions' measured %s points an hour need to its reset, never under %s%%, %s",
					strconv.FormatFloat(forecast.orchWeekRate, 'g', 2, 64), percentText(pacing.orchReserve), keyName(pacingOrchReserveKey))
			}
			lines = append(lines, fmt.Sprintf("  orch reserve: kept for the hub's orchs past %s%% of its seven-day window, %s; "+
				"a task session takes it past that only when no other account admits one", percentText(forecast.orchReserveLimit(pacing)), basis))
		}
	}
	if len(accounts) > 0 {
		candidates, _ := letters.hubCandidates(accounts)
		holdsLogin := func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) }
		order := holdOrchReserve(orderCandidates(forecastsOf(forecasts, candidates), activeLaunch{}, pacing, now), c.orchReserveAccounts(file), 0, pacing, holdsLogin)
		next, reason, ok := nextAutoPick(order, now)
		picked := "no account"
		if ok {
			picked = accountLabel(letters.lettersOf(next.account.number, hub), next.account.number)
		}
		lines = append(lines, fmt.Sprintf("a fresh %s session gets %s: %s", beamsetting.AccountAuto, picked, reason))
	}
	return strings.Join(lines, "\n"), nil
}

// ExplainPicks implements shuttleengine.AccountKeeper.
// It returns the latest explainedPicks pick records of the machine's session ledger, newest first, joined by newlines.
// Each pick shows its time and the kind and model it was for.
// It then lists each account the pick weighed, in the order weighed.
// An account shows whether it was chosen and admitted, its total, and each factor's score, weight and inputs.
func (c *Claude) ExplainPicks() (string, error) {
	dir, err := c.machineDir()
	if err != nil {
		return "", err
	}
	ledger, err := readCacheRecord[sessionLedger](ledgerPath(dir))
	if err != nil {
		return "", fmt.Errorf("claudeengine: read the session ledger: %w", err)
	}
	if len(ledger.Picks) == 0 {
		return fmt.Sprintf("no account pick is recorded on this machine in the last %s", durfmt.FormatMinutes(ledgerPruneAge)), nil
	}
	var lines []string
	for i := len(ledger.Picks) - 1; i >= max(len(ledger.Picks)-explainedPicks, 0); i-- {
		lines = append(lines, ledger.Picks[i].lines()...)
	}
	return strings.Join(lines, "\n"), nil
}

// AccountOverview implements shuttleengine.AccountKeeper.
// It reads the registered accounts, their usage records, the session ledger and the sample logs,
// so a retired account list stays as it is.
// It shows every registered account, except while the hub sets claude.account_letters.
// It then shows only the accounts those letters map to on this machine, the only ones a session of the hub runs on.
// Each account is named by its hub letters and number, such as `A, B [1]`, and carries every usage window:
// a window with a reading carries its use, reset and reading time, whether the reading is older than the window,
// and the forecast at its horizon; a window the account's plan lacks is marked absent.
// An account also carries its active launches per kind and an active usage limit's block.
// It carries when its login runs out, the zero time when that is not known,
// and the step that logs it in again, named by its first hub letter or else its number.
// Next is the account a fresh `auto` session would take now among those the hub's letters map to, with the reason;
// with no account registered there is none.
// Waits are the fresh launches in the hub's task worktrees that wait for account room.
// Only a launch that asked in the last three minutes is among them.
// It warns when no account is registered.
// It also warns when the machine file still holds a retired account key or the retired pacing target.
// While the hub sets claude.account_letters, it also warns when those letters map to no registered account.
func (c *Claude) AccountOverview() (shuttleengine.AccountOverview, error) {
	if _, err := loadConfigOrRefuse(c.dirs); err != nil {
		return shuttleengine.AccountOverview{}, err
	}
	accounts, letters, err := c.accountContext()
	if err != nil {
		return shuttleengine.AccountOverview{}, err
	}
	forecasts, pacing, err := c.judgeAccounts(accounts)
	if err != nil {
		return shuttleengine.AccountOverview{}, err
	}
	now := c.now()
	hub := letters.hubLetters(accounts)
	var overview shuttleengine.AccountOverview
	for _, forecast := range forecasts {
		accountLetters := letters.lettersOf(forecast.account.number, hub)
		if letters.listed != nil && len(accountLetters) == 0 {
			continue
		}
		overview.Accounts = append(overview.Accounts, c.withLoginStanding(accountUsageOf(forecast, accountLetters, now), forecast.account.configDir))
	}
	if len(accounts) == 0 {
		overview.Warnings = append(overview.Warnings, fmt.Sprintf(
			"no account is registered on this machine, so a worktree on %s is refused; way forward: register one with `"+accountRegisterAnyCommand+"`",
			beamsetting.AccountAuto))
	} else {
		candidates, _ := letters.hubCandidates(accounts)
		next, reason, ok := nextAutoPick(orderCandidates(forecastsOf(forecasts, candidates), activeLaunch{}, pacing, now), now)
		if ok {
			overview.Next = accountLabel(letters.lettersOf(next.account.number, hub), next.account.number)
		}
		overview.NextReason = reason
		if letters.listed != nil && len(overview.Accounts) == 0 {
			overview.Warnings = append(overview.Warnings, fmt.Sprintf(
				"no registered account is the hub's: %s; way forward: register a mapped number with `"+accountRegisterAnyCommand+"`, or %s",
				letters.hubLettersText(accounts), mapWayForward(hub[0])))
		}
	}
	overview.Waits, err = c.launchWaits(now)
	if err != nil {
		return shuttleengine.AccountOverview{}, err
	}
	retired, err := retiredKeyWarningsOf(c.dirs)
	if err != nil {
		return shuttleengine.AccountOverview{}, fmt.Errorf("claudeengine: %w", err)
	}
	overview.Warnings = append(overview.Warnings, retired...)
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
// It then caches the status bar's line for the launch, standing statusLineCacheSpan from now,
// so the launch's status line command prints it without running lym until then.
// A cache that cannot be written is logged, and the line is still returned.
// A call naming no launch, from a session an older build launched, records the reading alone.
// It returns the status bar's line, `<account>: [5h: <n>%] [7d: <n>%]`.
// `<account>` names a number as the board does: the hub letters that map to it and the number, as `Account A [1]`.
// Outside every hub, and in a hub none of whose letters maps to the number, it is the number alone, as `Account [1]`.
// It is `default` for a session an older build launched with no account.
// It refuses any other account, and writes nothing.
// A payload with no readable window records no reading and returns the account alone.
func (c *Claude) RecordStatusLine(call shuttleengine.StatusLineCall) (string, error) {
	now := c.now()
	record, read := parseStatusLine(call.Input, now)
	if call.Account == beamsetting.AccountLegacyDefault {
		return statusBarLine(beamsetting.AccountLegacyDefault, record), nil
	}
	inHub := c.dirs.Board != "" || c.dirs.Anchor != ""
	var letters letterMap
	if inHub {
		claude, err := c.loadAccountConfig()
		if err != nil {
			return "", err
		}
		letters = newLetterMap(claude)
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
	var accountLetters []string
	if inHub {
		accountLetters = letters.lettersOf(number, letters.hubLetters(accounts))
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
	line := statusBarLine(statusBarAccountPrefix+accountLabel(accountLetters, number), record)
	if call.Launch != "" {
		entry := ledgerEntry{
			Account: call.Account, Hub: call.Hub, Kind: call.Kind, Model: call.Model,
			LastActivity: launchActivity(call.Activity, statusLineTranscript(call.Input)),
		}
		if err := recordLaunch(dir, call.Launch, entry, read, now); err != nil {
			return "", fmt.Errorf("claudeengine: record launch %s of account %s in the session ledger: %w", call.Launch, call.Account, err)
		}
		if err := writeStatusLineCache(dir, call.Launch, line, now.Add(statusLineCacheSpan)); err != nil {
			logger.Warn("claudeengine: the status line was not cached", "launch", call.Launch, "error", err)
		}
	}
	return line, nil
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
	for window := range statusLineWindowLengths {
		reading, ok := payload.RateLimits[window]
		if !ok || reading.UsedPercentage == nil || reading.ResetsAt == nil {
			continue
		}
		if kept, ok := readWindow(window, *reading.UsedPercentage, *reading.ResetsAt, now); ok {
			record.Windows[window] = kept
		}
	}
	return record, len(record.Windows) > 0
}

// readWindow returns the reading of window, used to percentage and resetting at the Unix time resetsAt, read at now.
// It reports false for a percentage outside 0 to 100.
// It also reports false for a reset further ahead of now than the window's length, which cannot be genuine.
func readWindow(window string, percentage float64, resetsAt int64, now time.Time) (usageWindow, bool) {
	if percentage < 0 || percentage > 100 || time.Unix(resetsAt, 0).After(now.Add(statusLineWindowLengths[window])) {
		return usageWindow{}, false
	}
	return usageWindow{UsedPercentage: percentage, ResetsAt: resetsAt, ReadAt: now.Unix()}, true
}
