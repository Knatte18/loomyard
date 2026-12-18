// accountreserve.go implements the reservation of a session on an account ahead of its launch.
// A reservation is admitted under the session ledger's lock, taken by the worktree's next fresh launch or released.

package claudeengine

import (
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// ReserveAccount implements shuttleengine.AccountKeeper.
// It reads the told worktree's account setting under the pin of its row.
// Under auto the candidates are the accounts the hub's letters map to; under a letter the one account of the letter.
// The candidates are ordered as an auto pick orders them for the session, and the first that holds a login decides.
// A usage limit's block refuses it.
// With pacing on, its five-hour window must forecast no more than the five-hour target with the session,
// and its seven-day window must be below its limit.
// The fallback cap holds it too while no rate is measured on it.
// The cap lifts while its live five-hour reading is used below the fallback threshold.
// The judgment and the reservation happen under one hold of the session ledger's lock.
// Before that hold it takes a reading itself of each candidate whose stored reading is stale.
// An admitted reservation replaces the worktree's earlier one that no launch took, and records the pick.
// Otherwise nothing is written, and the outcome names the account the order takes first with the reason it refuses.
// It refuses an engine told no worktree, a setting that resolves to no account, and auto with no logged-in candidate.
func (c *Claude) ReserveAccount(kind, model string) (shuttleengine.AccountReservation, error) {
	if _, err := c.loadAccountConfig(); err != nil {
		return shuttleengine.AccountReservation{}, err
	}
	hub, name := c.worktree.AccountDir, c.worktree.Name
	if name == "" || hub == "" {
		return shuttleengine.AccountReservation{}, errNoWorktreeTold
	}
	accounts, letters, err := c.accountContext()
	if err != nil {
		return shuttleengine.AccountReservation{}, err
	}
	candidates, letterOf, _, err := c.toldCandidates(accounts, letters)
	if err != nil {
		return shuttleengine.AccountReservation{}, err
	}
	dir, err := c.machineDir()
	if err != nil {
		return shuttleengine.AccountReservation{}, err
	}
	session := activeLaunch{Kind: kind, Model: model}
	c.refreshStaleReadings(candidates)
	file, err := readAccountFile(hub)
	if err != nil {
		return shuttleengine.AccountReservation{}, fmt.Errorf("claudeengine: read the Claude account file: %w", err)
	}
	orchs := c.orchReserveAccounts(file)

	var outcome shuttleengine.AccountReservation
	err = updateCacheRecord(ledgerPath(dir), func(ledger sessionLedger) (sessionLedger, error) {
		// The worktree's earlier untaken reservation is replaced, so it does not count in its successor's forecast.
		judged, reserved, err := c.admitAndReserve(ledger.withoutPending(hub, name), candidates, letterOf, orchs, session, 0,
			func() error { return c.noLoginRefusal(accounts, letters) })
		outcome = reserved
		if err != nil || !reserved.Admitted {
			return ledger, err
		}
		return judged, nil
	})
	if err != nil {
		return shuttleengine.AccountReservation{}, fmt.Errorf("claudeengine: reserve an account for worktree %q: %w", name, err)
	}
	return outcome, nil
}

// admitAndReserve orders candidates for session over ledger, and the first that holds a login decides.
// A non-zero expected is how long the session is expected to run,
// and an account admits it only when its windows also have room for the session to that time's end.
// orchs holds the numbers of the accounts kept for the hub's orchs.
// One of them, past the orch reserve, admits the session only when no other logged-in account does.
// When it admits, the session is reserved on it for the told worktree and the pick is recorded;
// the returned ledger holds both, with the records past their age pruned.
// The outcome names that account with its forecast, and the reason when it refuses; the ledger is then returned as it is.
// With no candidate holding a login it returns the refusal noLogin gives.
// ledger holds its own reservation map, which is never nil.
// It never reads the account file, since its callers hold the ledger's lock,
// and a writer of the account file takes the ledger's lock while it holds the account file's.
func (c *Claude) admitAndReserve(ledger sessionLedger, candidates []numberedAccount, letterOf map[int]string, orchs map[int]bool, session activeLaunch, expected time.Duration, noLogin func() error) (sessionLedger, shuttleengine.AccountReservation, error) {
	forecasts, pacing, err := c.judgeAccountsOver(candidates, ledger)
	if err != nil {
		return ledger, shuttleengine.AccountReservation{}, err
	}
	now := c.now()
	order := orderCandidates(forecasts, session, pacing, now)
	if expected > 0 {
		order = fitOrder(order, forecasts, session, expected, pacing)
	}
	holdsLogin := func(account numberedAccount) bool { return loggedIn(runtime.GOOS, account) }
	order = holdOrchReserve(order, orchs, 0, pacing, holdsLogin)
	// An account that admits ranks before every one that refuses, so the first with a login is the one to reserve on.
	first := slices.IndexFunc(order, func(candidate pickCandidate) bool { return holdsLogin(candidate.account) })
	if first < 0 {
		return ledger, shuttleengine.AccountReservation{}, noLogin()
	}
	chosen := order[first]
	number := chosen.account.number
	forecast := forecastsOf(forecasts, []numberedAccount{chosen.account})[0]
	outcome := shuttleengine.AccountReservation{
		Account:  shuttleengine.AccountPick{Letter: letterOf[number], Number: number},
		Reason:   chosen.refusal,
		Forecast: forecastText(forecast, session, pacing),
	}
	if chosen.refusal != "" {
		return ledger, outcome, nil
	}
	id, err := newSessionID()
	if err != nil {
		return ledger, shuttleengine.AccountReservation{}, fmt.Errorf("mint reservation id: %w", err)
	}
	ledger.Reservations[id] = reservation{
		Account: chosen.account.id(), Kind: session.Kind, Model: session.Model, At: now,
		Hub: c.worktree.AccountDir, Worktree: c.worktree.Name,
	}
	ledger.Picks = append(ledger.Picks, newPickRecord(order, number, session, now))
	ledger.pruneRecords(now)
	outcome.ID, outcome.Admitted = id, true
	return ledger, outcome, nil
}

// withoutPending returns the ledger with the reservations of worktree in hub that no launch took left out.
// The returned ledger holds its own reservation map, which is never nil.
func (l sessionLedger) withoutPending(hub, worktree string) sessionLedger {
	kept := maps.Clone(l.Reservations)
	if kept == nil {
		kept = map[string]reservation{}
	}
	maps.DeleteFunc(kept, func(_ string, held reservation) bool {
		return held.Hub == hub && held.Worktree == worktree && !held.Taken
	})
	l.Reservations = kept
	return l
}

// forecastText names the forecast of each window the account's plan holds with the session, such as `5h 82%, 7d 60%`.
func forecastText(forecast accountForecast, session activeLaunch, pacing pacingSettings) string {
	var parts []string
	for _, window := range forecast.windows {
		if window.lacking {
			continue
		}
		rate, _ := window.rates.rateOf(session, pacing.minimumActiveTime)
		parts = append(parts, statusBarWindowLabels[window.window]+" "+percentText(window.forecast(rate))+"%")
	}
	return strings.Join(parts, ", ")
}

// takeReservation takes the open reservation the told worktree holds that no launch took yet.
// It marks the reservation taken, renews it and gives it the kind and model of session, all under the ledger's lock.
// It returns the reservation and its id, and reports false when the worktree holds none.
func (c *Claude) takeReservation(session activeLaunch) (reservation, string, bool, error) {
	dir, err := c.machineDir()
	if err != nil {
		return reservation{}, "", false, err
	}
	now := c.now()
	var taken reservation
	var takenID string
	var found bool
	err = updateCacheRecord(ledgerPath(dir), func(ledger sessionLedger) (sessionLedger, error) {
		for _, id := range slices.Sorted(maps.Keys(ledger.Reservations)) {
			held := ledger.Reservations[id]
			if held.Taken || !held.open(now) || held.Hub != c.worktree.AccountDir || held.Worktree != c.worktree.Name {
				continue
			}
			held.Taken, held.At, held.Kind, held.Model = true, now, session.Kind, session.Model
			ledger.Reservations[id] = held
			taken, takenID, found = held, id, true
			break
		}
		return ledger, nil
	})
	if err != nil {
		return reservation{}, "", false, fmt.Errorf("claudeengine: take the reservation of worktree %q: %w", c.worktree.Name, err)
	}
	return taken, takenID, found, nil
}

// releaseReservation deletes the reservation id from the session ledger, under its lock.
// A launch that does not run on its reserved account releases it, so it counts in no account's burn.
func (c *Claude) releaseReservation(id string) error {
	dir, err := c.machineDir()
	if err != nil {
		return err
	}
	err = updateCacheRecord(ledgerPath(dir), func(ledger sessionLedger) (sessionLedger, error) {
		delete(ledger.Reservations, id)
		return ledger, nil
	})
	if err != nil {
		return fmt.Errorf("claudeengine: release reservation %s: %w", id, err)
	}
	return nil
}
