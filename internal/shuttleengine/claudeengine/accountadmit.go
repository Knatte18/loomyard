// accountadmit.go implements the forecast's exports of shuttleengine.AccountKeeper for the Claude engine:
// the admission of one more session to an account, the order an auto pick takes the accounts in,
// and each account's forecast as a view outside the engine shows it.

package claudeengine

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/durfmt"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// AdmitAccount implements shuttleengine.AccountKeeper.
// It judges the registered account number at now on the machine-wide usage record, sample log and session ledger.
// It uses the pacing settings of the hub the engine is told, or the template's for an engine told none.
// It refuses a number the machine does not register, naming the verb that registers it.
func (c *Claude) AdmitAccount(number int, kind, model string) (shuttleengine.AccountAdmission, error) {
	accounts, err := c.registeredAccounts()
	if err != nil {
		return shuttleengine.AccountAdmission{}, err
	}
	account, registered := findAccount(accounts, number)
	if !registered {
		return shuttleengine.AccountAdmission{}, fmt.Errorf("claudeengine: account %d is not registered on this machine, so it admits nothing; %s; way forward: register it with `"+accountRegisterCommand+"`, or judge a registered number",
			number, registeredNumbersText(accounts), number)
	}
	forecasts, pacing, err := c.judgeAccounts([]numberedAccount{account})
	if err != nil {
		return shuttleengine.AccountAdmission{}, err
	}
	refusal := forecasts[0].refusal(activeLaunch{Kind: kind, Model: model}, pacing, c.now())
	return shuttleengine.AccountAdmission{Number: number, Admitted: refusal == "", Reason: refusal}, nil
}

// AccountOrder implements shuttleengine.AccountKeeper.
// The accounts are the registered ones the hub's letters map to, each with the first of those letters.
// They come in the order an auto pick weighs them at now, which writes nothing.
// In a task worktree the order holds the orch reserve, as the pick does.
func (c *Claude) AccountOrder(kind, model string) ([]shuttleengine.AccountCandidate, error) {
	accounts, letters, err := c.accountContext()
	if err != nil {
		return nil, err
	}
	candidates, letterOf := letters.hubCandidates(accounts)
	forecasts, pacing, err := c.judgeAccounts(candidates)
	if err != nil {
		return nil, err
	}
	now := c.now()
	order := orderCandidates(forecasts, activeLaunch{Kind: kind, Model: model}, pacing, now)
	if c.worktree.AccountDir != "" {
		file, err := readAccountFile(c.worktree.AccountDir)
		if err != nil {
			return nil, fmt.Errorf("claudeengine: read the Claude account file: %w", err)
		}
		order = holdOrchReserve(order, c.orchReserveAccounts(file), 0, pacing, func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) })
	}
	ordered := make([]shuttleengine.AccountCandidate, 0, len(order))
	for _, candidate := range order {
		shown := shuttleengine.AccountCandidate{
			Number: candidate.account.number, Letter: letterOf[candidate.account.number], LoggedIn: loggedIn(runtime.GOOS, candidate.account),
			Admitted: candidate.refusal == "", Reason: candidate.refusal, Total: candidate.total,
		}
		if candidate.blocked(now) {
			shown.BlockedUntil = candidate.blockedUntil.UTC()
		}
		ordered = append(ordered, shown)
	}
	return ordered, nil
}

// forecastsOf returns the forecasts of forecasts whose account candidates holds, in their order.
func forecastsOf(forecasts []accountForecast, candidates []numberedAccount) []accountForecast {
	var kept []accountForecast
	for _, forecast := range forecasts {
		if _, held := findAccount(candidates, forecast.account.number); held {
			kept = append(kept, forecast)
		}
	}
	return kept
}

// accountLabel names an account by the hub letters that map to it and its number, such as `A, B [1]`.
// With no letter it names the number alone, as `[1]`.
func accountLabel(letters []string, number int) string {
	label := "[" + strconv.Itoa(number) + "]"
	if len(letters) == 0 {
		return label
	}
	return strings.Join(letters, ", ") + " " + label
}

// accountUsageOf shows forecast at now as a view outside the engine names it, its letters being letters.
// A window with a reading carries its use, reset and reading time.
// It is stale once the reading is older than the window.
// Every window the account's plan does not lack carries its forecast at its horizon.
// The block shows only while it holds at now.
func accountUsageOf(forecast accountForecast, letters []string, now time.Time) shuttleengine.AccountUsage {
	number := forecast.account.number
	shown := shuttleengine.AccountUsage{Name: accountLabel(letters, number), Number: number, Letters: letters, Active: kindCounts(forecast.active)}
	if forecast.blocked(now) {
		shown.BlockedUntil = forecast.usage.BlockedUntil.UTC()
	}
	for _, window := range forecast.windows {
		reading, read := forecast.usage.Windows[window.window]
		shownWindow := shuttleengine.UsageWindow{Label: statusBarWindowLabels[window.window], Read: read, Absent: window.lacking}
		if !window.lacking {
			shownWindow.Forecast = window.forecast(0)
		}
		if read {
			shownWindow.UsedPercentage = window.used
			shownWindow.ResetsAt = time.Unix(reading.ResetsAt, 0).UTC()
			if reading.ReadAt != 0 {
				shownWindow.ReadAt = time.Unix(reading.ReadAt, 0).UTC()
				shownWindow.Stale = now.Sub(shownWindow.ReadAt) > statusLineWindowLengths[window.window]
			}
		}
		shown.Windows = append(shown.Windows, shownWindow)
	}
	return shown
}

// windowFactText describes one window of an account for a report at now:
// its use, reset, reading age and forecast, or that the account's plan lacks it or it was never read.
func windowFactText(window shuttleengine.UsageWindow, now time.Time) string {
	switch {
	case window.Absent:
		return "absent, the account's plan has no such window"
	case !window.Read:
		return "not read, forecast " + percentText(window.Forecast) + "%"
	}
	text := fmt.Sprintf("%g%% used, resets %s", window.UsedPercentage, window.ResetsAt.Format(time.RFC3339))
	if !window.ReadAt.IsZero() {
		text += ", read " + durfmt.FormatMinutes(now.Sub(window.ReadAt)) + " ago"
	}
	if window.Stale {
		text += ", stale"
	}
	return text + ", forecast " + percentText(window.Forecast) + "%"
}
