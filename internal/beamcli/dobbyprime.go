// dobbyprime.go fills seams the hub wiring gives the prime's dobby alone.
// They are its Tick, and the upkeep checks' gate call and the build cache trim, which read the hub's gate config.
// They are also the watch of the hub's tenter policy and the alerts on its budget events.
// The last is the keep of the hub's account logins.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/buildcache"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hibernateengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// hubLogins returns the keep of the logins of prime's hub, through the engine registry's account keeper.
// It reads the accounts at each keep.
// It renews logins only while the tenting switch is on, since a session outside tenter stores the logins it renews.
// With no engine keeping accounts it keeps nothing, and with one that keeps no logins it renews nothing.
func hubLogins(prime *lymcwd.Location) dobbyengine.LoginDeps {
	dirs := fabricengine.ConfigDirs(prime)
	if _, kept := shuttleengines.AccountKeeper(dirs, hubgeom.EngineWorktree(prime)); !kept {
		return dobbyengine.LoginDeps{}
	}
	return dobbyengine.LoginDeps{
		Accounts: func() ([]shuttleengine.AccountUsage, error) {
			overview, _, err := hubgeom.ReadAccountOverview(prime)
			return overview.Accounts, err
		},
		Renew: func(due time.Time) error {
			cfg, err := shuttleengine.LoadConfig(dirs, shuttleengine.ConfigSpec().Name)
			if err != nil {
				return shuttleengine.TentingUnreadable(err)
			}
			if !cfg.Tenting {
				return nil
			}
			keeper, _ := shuttleengines.AccountKeeper(dirs, hubgeom.EngineWorktree(prime))
			renewer, renews := keeper.(shuttleengine.LoginKeeper)
			if !renews {
				return nil
			}
			return renewer.RenewDueLogins(due)
		},
	}
}

// hubTenterPolicy returns the watch of the tenter policy in the Bolt checkout of prime's hub.
// It reads the tenting switch at each read and watches nothing while the switch is off.
// tenter then confines no session, so no approval is due.
func hubTenterPolicy(prime *lymcwd.Location) dobbyengine.TenterPolicyDeps {
	confinement := tenting.Confinement{ConfigDir: tenting.ConfigDirOf(fabriclayout.BoltDir(prime.HubPath))}
	return dobbyengine.TenterPolicyDeps{
		Fingerprint: func() (string, error) {
			cfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(prime), shuttleengine.ConfigSpec().Name)
			if err != nil {
				return "", shuttleengine.TentingUnreadable(err)
			}
			if !cfg.Tenting {
				return "", nil
			}
			return tenting.PolicyFingerprint(confinement.ConfigDir)
		},
		ChangeLine: fmt.Sprintf("[tenter] the hub's %s policy in %s changed; sessions already running keep the policy approved at their start, and unless this content is already approved on this machine, %s refuses the next launch or restart; way forward: review and approve it with %s from your own terminal, outside tenter",
			tenting.Program, confinement.ConfigDir, tenting.Program, confinement.ApproveLine()),
	}
}

// hubTenterBudget returns the alerts on the budget events of the tenter policy in the Bolt checkout of prime's hub.
// It reads the tenting switch at each read and alerts on nothing while the switch is off.
// tenter then runs no proxy for the hub's sessions.
func hubTenterBudget(prime *lymcwd.Location) dobbyengine.TenterBudgetDeps {
	configDir := tenting.ConfigDirOf(fabriclayout.BoltDir(prime.HubPath))
	return dobbyengine.TenterBudgetDeps{
		EventsPath: func() (string, error) {
			cfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(prime), shuttleengine.ConfigSpec().Name)
			if err != nil {
				return "", shuttleengine.TentingUnreadable(err)
			}
			if !cfg.Tenting {
				return "", nil
			}
			return tenting.EventsPath(configDir)
		},
	}
}

// ensureCreelWhileTenting starts creel's daemon for prime's hub when none answers, while the tenting switch is on.
// A tented session reaches creel's daemon for the strand broker.
// A daemon that exited on a binary replace must therefore come back.
// With the switch off it starts nothing, and a switch that does not read returns its error and starts nothing.
func ensureCreelWhileTenting(prime *lymcwd.Location) error {
	cfg, err := shuttleengine.LoadConfig(fabricengine.ConfigDirs(prime), shuttleengine.ConfigSpec().Name)
	if err != nil {
		return shuttleengine.TentingUnreadable(err)
	}
	if !cfg.Tenting {
		return nil
	}
	return creelcli.StartHubDaemon(prime)
}

// primeTick returns the prime dobby's Tick.
// It restarts the hub's pushers through startPusher and settles a parent target whose push is refused.
// It runs the autonomy module's tick.
// It also reads where the hub's terminal windows stand, at most every few minutes and off the tick.
// It carries the hub's hibernate request and keeps the Slack relay up.
// While the tenting switch is on it also keeps creel's daemon up.
// It returns their errors joined.
func primeTick(prime *lymcwd.Location, module *autonomyengine.Module, carrier *hibernateengine.Carrier, startPusher func(runpusher.Target) (bool, error)) func(context.Context, dobbyengine.TickInput) (bool, error) {
	var relayEpisodes logger.EpisodeSet
	windowHomes := reedcli.NewWindowHomeReader(prime)
	return func(ctx context.Context, input dobbyengine.TickInput) (bool, error) {
		restartHubPushers(prime, startPusher, runpusher.TargetRefused, func(t runpusher.Target) error { return settleRefusedParent(prime, t) })
		tickAutonomy(ctx, module)
		windowHomes.Tick(ctx, input.Now)
		return false, errors.Join(carrier.Tick(), ensureSlackRelay(prime, &relayEpisodes), ensureCreelWhileTenting(prime))
	}
}

// hubUpkeepCall renders the gate call of the upkeep checks the prime's board-tidy agent runs, from prime's gate config.
// Under a language row without Go's extras it renders none, since only those find the marked tests.
func hubUpkeepCall(prime *lymcwd.Location) func() (string, error) {
	return func() (string, error) {
		cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(prime))
		if err != nil {
			return "", fmt.Errorf("load the gate config: %w", err)
		}
		if !cfg.GoExtras() {
			return "", nil
		}
		return cfg.AgentGateCall(gateslot.UpkeepGateKey)
	}
}

// hubCacheTrim trims the build cache of the language row prime's gate config names.
// It removes the entries no build used for a day.
// It returns a line naming the entries and bytes removed and the cache, or why it read no cache.
// A trim that removed some entries and failed on others names the removed ones beside its error.
func hubCacheTrim(prime *lymcwd.Location) func(ctx context.Context, now time.Time) (string, error) {
	return func(ctx context.Context, now time.Time) (string, error) {
		cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(prime))
		if err != nil {
			return "", fmt.Errorf("load the gate config: %w", err)
		}
		report, err := buildcache.Trim(ctx, cfg.Language(), now, true)
		if report.Skipped != "" {
			return "skipped: " + report.Skipped, err
		}
		if report.Dir == "" {
			return "", err
		}
		line := fmt.Sprintf("removed %d entries, %d MB, from %s", report.RemovedFiles, report.RemovedBytes>>20, report.Dir)
		if err != nil {
			return "", fmt.Errorf("%s; %w", line, err)
		}
		return line, nil
	}
}
