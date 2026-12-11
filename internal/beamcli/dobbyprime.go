// dobbyprime.go fills seams the hub wiring gives the prime's dobby alone.
// They are its Tick, and the upkeep checks' gate calls and the build cache trim, which read the hub's gate config.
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

// primeTick returns the prime dobby's Tick.
// It restarts the hub's pushers through startPusher and settles a parent target whose push is refused.
// It runs the autonomy module's tick.
// It also reads where the hub's terminal windows stand, at most every few minutes and off the tick.
// It carries the hub's hibernate request and keeps the Slack relay up, and returns their errors joined.
func primeTick(prime *lymcwd.Location, module *autonomyengine.Module, carrier *hibernateengine.Carrier, startPusher func(runpusher.Target) (bool, error)) func(context.Context, dobbyengine.TickInput) (bool, error) {
	var relayEpisodes logger.EpisodeSet
	windowHomes := reedcli.NewWindowHomeReader(prime)
	return func(ctx context.Context, input dobbyengine.TickInput) (bool, error) {
		restartHubPushers(prime, startPusher, runpusher.TargetRefused, func(t runpusher.Target) error { return settleRefusedParent(prime, t) })
		tickAutonomy(ctx, module)
		windowHomes.Tick(ctx, input.Now)
		return false, errors.Join(carrier.Tick(), ensureSlackRelay(prime, &relayEpisodes))
	}
}

// hubUpkeepCalls renders the gate calls of the upkeep checks the prime's board-tidy agent runs, from prime's gate config.
// The call of gateslot.UpkeepGateKey comes first under a language row with Go's extras.
// Only those find the marked tests.
// The whole-tree call of gateslot.AdoptGateKey follows once the hub declares a tier.
// A landing's gate runs only over what its change reaches, so the whole tree runs here.
// A key that does not render is logged and left out, so the calls that render still run.
func hubUpkeepCalls(prime *lymcwd.Location) func() ([]string, error) {
	return func() ([]string, error) {
		cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(prime))
		if err != nil {
			return nil, fmt.Errorf("load the gate config: %w", err)
		}
		var keys []string
		if cfg.GoExtras() {
			keys = append(keys, gateslot.UpkeepGateKey)
		}
		if len(cfg.Tiers) > 0 {
			keys = append(keys, gateslot.AdoptGateKey)
		}
		calls := make([]string, 0, len(keys))
		for _, key := range keys {
			call, err := cfg.AgentGateCall(key)
			if err != nil {
				logger.Warn("beamcli: an upkeep gate call does not render and is left out", "key", key, "error", err)
				continue
			}
			calls = append(calls, call)
		}
		return calls, nil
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
