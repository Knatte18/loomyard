// launchroom.go holds a fresh launch in a task worktree on `auto` until an account of the hub admits its session.
// While none admits it, the session ledger keeps the launch's wait, which the account overview lists.

package claudeengine

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// launchWaitLapse is how long a launch's wait shows after its latest ask.
// A waiting launch asks at least once a minute, so a wait past the lapse is one whose launch stopped asking.
const launchWaitLapse = 3 * time.Minute

var _ shuttleengine.LaunchRoomKeeper = (*Claude)(nil)

// launchWait is one fresh launch that waits for account room, as the session ledger keeps it.
type launchWait struct {
	// Hub is the account directory of the hub whose worktree the launch is for.
	Hub string `json:"hub"`
	// Worktree is the name of the worktree the launch is for.
	Worktree string `json:"worktree"`
	// Kind is the kind of the launch's session.
	Kind string `json:"kind"`
	// Model is the model key of the launch's session.
	Model string `json:"model"`
	// Letter is the hub letter of the account the order takes first.
	Letter string `json:"letter,omitempty"`
	// Account is that account's number.
	Account int `json:"account"`
	// Forecast is that account's window forecasts with the session.
	Forecast string `json:"forecast,omitempty"`
	// Reason says why that account admits no session.
	Reason string `json:"reason"`
	// Since is when the launch began to wait.
	Since time.Time `json:"since"`
	// AskedAt is the time of the launch's latest ask.
	AskedAt time.Time `json:"asked_at"`
}

// lapsed reports whether the wait's launch last asked more than launchWaitLapse before now.
func (w launchWait) lapsed(now time.Time) bool {
	return now.Sub(w.AskedAt) > launchWaitLapse
}

// ReserveLaunchRoom implements shuttleengine.LaunchRoomKeeper.
// It holds only a launch in a told task worktree whose account setting, read under its row's pin, is `auto`;
// every other launch, an operator's agent session included, is admitted at once, and nothing is written.
// A worktree holding an open reservation that no launch took is admitted at once while the expected time is unknown.
// That reservation is its room.
// With a known time that reservation is judged afresh: a refusal keeps it, and an admission replaces it.
// Otherwise the accounts the hub's letters map to are ordered for the session spec starts,
// and the first that holds a login decides, under one hold of the session ledger's lock.
// Before that hold it takes a reading itself of each candidate whose stored reading is stale.
// With a known expected session time an account admits only when its windows have room for the session to its end.
// When it admits, the session is reserved on it for the worktree.
// The pick is then recorded and the worktree's wait is dropped.
// When it refuses, the ledger keeps the worktree's wait, started at its first refused ask,
// and the answer names the account with its forecast and the reason.
// A setting that resolves to no account, and `auto` with no logged-in candidate, are refused, naming the way forward.
func (c *Claude) ReserveLaunchRoom(spec shuttleengine.Spec, expected time.Duration) (shuttleengine.LaunchRoom, error) {
	admitted := shuttleengine.LaunchRoom{Admitted: true}
	hub, name := c.worktree.AccountDir, c.worktree.Name
	if c.worktree.Kind != shuttleengine.WorktreeTask || name == "" || hub == "" || spec.ConfigRole == agentconfig.RoleAgent {
		return admitted, nil
	}
	if _, err := c.loadAccountConfig(); err != nil {
		return shuttleengine.LaunchRoom{}, err
	}
	accounts, letters, err := c.accountContext()
	if err != nil {
		return shuttleengine.LaunchRoom{}, err
	}
	candidates, letterOf, auto, err := c.toldCandidates(accounts, letters)
	if err != nil {
		return shuttleengine.LaunchRoom{}, err
	}
	if !auto {
		return admitted, nil
	}
	dir, err := c.machineDir()
	if err != nil {
		return shuttleengine.LaunchRoom{}, err
	}
	c.refreshStaleReadings(candidates)
	session := activeLaunch{Kind: sessionKind(spec.RowName, spec.Role, spec.ConfigRole), Model: modelKey(spec.Model)}
	file, err := readAccountFile(hub)
	if err != nil {
		return shuttleengine.LaunchRoom{}, fmt.Errorf("claudeengine: read the Claude account file: %w", err)
	}
	orchs := c.orchReserveAccounts(file)

	room := admitted
	err = updateCacheRecord(ledgerPath(dir), func(ledger sessionLedger) (sessionLedger, error) {
		now := c.now()
		if expected == 0 && ledger.holdsPending(hub, name, now) {
			ledger.LaunchWaits = withoutLaunchWait(ledger.LaunchWaits, hub, name)
			return ledger, nil
		}
		judged, reserved, err := c.admitAndReserve(ledger.withoutPending(hub, name), candidates, letterOf, orchs, session, expected,
			func() error { return c.noLoginRefusal(accounts, letters) })
		if err != nil {
			return ledger, err
		}
		if reserved.Admitted {
			judged.LaunchWaits = withoutLaunchWait(judged.LaunchWaits, hub, name)
			return judged, nil
		}
		room = shuttleengine.LaunchRoom{Account: reserved.Account, Forecast: reserved.Forecast, Reason: reserved.Reason}
		ledger.LaunchWaits = withLaunchWait(ledger.LaunchWaits, launchWait{
			Hub: hub, Worktree: name, Kind: session.Kind, Model: session.Model,
			Letter: reserved.Account.Letter, Account: reserved.Account.Number, Forecast: reserved.Forecast, Reason: reserved.Reason,
			Since: now, AskedAt: now,
		})
		return ledger, nil
	})
	if err != nil {
		return shuttleengine.LaunchRoom{}, fmt.Errorf("claudeengine: ask for account room for worktree %q: %w", name, err)
	}
	return room, nil
}

// holdsPending reports whether the ledger holds an open reservation of worktree in hub that no launch took.
func (l sessionLedger) holdsPending(hub, worktree string, now time.Time) bool {
	for _, held := range l.Reservations {
		if !held.Taken && held.open(now) && held.Hub == hub && held.Worktree == worktree {
			return true
		}
	}
	return false
}

// withLaunchWait returns waits with wait in place of its worktree's earlier wait.
// An earlier wait whose launch asked within launchWaitLapse goes on, so wait keeps its start.
func withLaunchWait(waits []launchWait, wait launchWait) []launchWait {
	for i, held := range waits {
		if held.Hub != wait.Hub || held.Worktree != wait.Worktree {
			continue
		}
		if !held.lapsed(wait.AskedAt) {
			wait.Since = held.Since
		}
		waits[i] = wait
		return waits
	}
	return append(waits, wait)
}

// withoutLaunchWait returns waits with the wait of worktree in hub left out.
func withoutLaunchWait(waits []launchWait, hub, worktree string) []launchWait {
	return slices.DeleteFunc(waits, func(held launchWait) bool { return held.Hub == hub && held.Worktree == worktree })
}

// launchWaits returns the waits for account room the session ledger keeps for the told worktree's hub at now.
// The longest waiting comes first.
// A wait whose launch last asked more than launchWaitLapse before now is left out.
func (c *Claude) launchWaits(now time.Time) ([]shuttleengine.LaunchWait, error) {
	dir, err := c.machineDir()
	if err != nil {
		return nil, err
	}
	ledger, err := readCacheRecord[sessionLedger](ledgerPath(dir))
	if err != nil {
		return nil, fmt.Errorf("claudeengine: read the session ledger: %w", err)
	}
	var waits []shuttleengine.LaunchWait
	for _, held := range ledger.LaunchWaits {
		if held.Hub != c.worktree.AccountDir || held.lapsed(now) {
			continue
		}
		waits = append(waits, shuttleengine.LaunchWait{
			Worktree: held.Worktree, Kind: held.Kind, Account: shuttleengine.AccountPick{Letter: held.Letter, Number: held.Account},
			Forecast: held.Forecast, Reason: held.Reason, Since: held.Since.UTC(),
		})
	}
	slices.SortFunc(waits, func(a, b shuttleengine.LaunchWait) int {
		return cmp.Or(a.Since.Compare(b.Since), strings.Compare(a.Worktree, b.Worktree))
	})
	return waits, nil
}
