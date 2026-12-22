// dobbyprime.go fills seams the hub wiring gives the prime's dobby alone.
// They are its Tick, and the upkeep checks' gate call and the build cache trim, which read the hub's gate config.
// The keep of the hub's account logins is another.
// The last are the daily squash of the board branch and the daily expiry of the records store's archive tags on origin.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/buildcache"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hibernateengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/runpusher"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
)

// hubLogins returns the keep of the logins of prime's hub, through the engine registry's account keeper.
// It reads the accounts at each keep.
// With no engine keeping accounts it keeps nothing.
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
	}
}

// primeTick returns the prime dobby's Tick.
// It restarts the hub's pushers through startPusher and settles a parent target whose push is refused.
// It runs the run relay's tick and the autonomy module's.
// It also reads where the hub's terminal windows stand, at most every few minutes and off the tick.
// It carries the hub's hibernate request and keeps the Slack relay up.
// It returns their errors joined.
func primeTick(prime *lymcwd.Location, programs dobbyPrograms, carrier *hibernateengine.Carrier, startPusher func(runpusher.Target) (bool, error)) func(context.Context, dobbyengine.TickInput) (bool, error) {
	var relayEpisodes logger.EpisodeSet
	windowHomes := reedcli.NewWindowHomeReader(prime)
	return func(ctx context.Context, input dobbyengine.TickInput) (bool, error) {
		restartHubPushers(prime, startPusher, runpusher.TargetRefused, func(t runpusher.Target) error { return settleRefusedParent(prime, t) })
		programs.tick(ctx)
		windowHomes.Tick(ctx, input.Now)
		return false, errors.Join(carrier.Tick(), ensureSlackRelay(prime, &relayEpisodes))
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

// hubBoltSquash returns the seams of the daily squash of the board branch of prime's hub.
// Enabled reads the hub's squash switch from the layered fabric config at each call.
// Squash runs the fabric verb on the hub's Bolt, with the skip switches of the environment, and maps its result.
// Each local change the verb's replays lost or refused is recorded in the hub's event record, with the dobby as actor.
func hubBoltSquash(prime *lymcwd.Location, geom dobbyengine.Geometry) dobbyengine.BoltSquashDeps {
	return dobbyengine.BoltSquashDeps{
		Enabled: func() (bool, error) {
			cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(prime))
			if err != nil {
				return false, fmt.Errorf("load the fabric config: %w", err)
			}
			return cfg.BoltSquash, nil
		},
		Squash: func(_ context.Context, now time.Time) (dobbyengine.BoltSquashReport, error) {
			result, err := fabricengine.NewBolt(geom.BoardDir).Squash(now, fabricengine.EnvSyncOptions())
			if len(result.Losses) > 0 {
				boardengine.AppendReplayLosses(geom.BoardDir, dobbyActor(geom.HubRoot, geom.Slug), result.Losses)
			}
			report := dobbyengine.BoltSquashReport{
				Outcome: string(result.Outcome),
				OldTip:  result.OldTip,
				NewTip:  result.NewTip,
			}
			for _, fold := range result.Folds {
				report.Folds = append(report.Folds, dobbyengine.BoltSquashFold{Value: fold.Value, Commits: fold.Commits})
			}
			return report, err
		},
	}
}

// hubArchiveTagExpiry returns the seams of the daily expiry of the records store's archive tags on origin of prime's hub.
// Enabled reads whether the hub's origin retention is on, from the layered fabric config at each call.
// Expire reads the retention again and runs the fabric verb with it; a retention turned off since then expires nothing.
func hubArchiveTagExpiry(prime *lymcwd.Location) dobbyengine.ArchiveTagExpiryDeps {
	retention := func() (time.Duration, bool, error) {
		cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(prime))
		if err != nil {
			return 0, false, fmt.Errorf("load the fabric config: %w", err)
		}
		kept, on := cfg.OriginArchiveTagRetention()
		return kept, on, nil
	}
	return dobbyengine.ArchiveTagExpiryDeps{
		Enabled: func() (bool, error) {
			_, on, err := retention()
			return on, err
		},
		Expire: func(_ context.Context, now time.Time, proceed func() error) (dobbyengine.ArchiveTagExpiryReport, error) {
			kept, on, err := retention()
			if err != nil || !on {
				return dobbyengine.ArchiveTagExpiryReport{Listed: err == nil}, err
			}
			result, err := fabricengine.ExpireOriginArchiveTags(prime, now, kept, proceed)
			return dobbyengine.ArchiveTagExpiryReport{
				Listed: result.Listed, Stopped: result.Stopped,
				Deleted: result.Deleted, Kept: result.Kept, Refused: result.Refused,
			}, err
		},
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
