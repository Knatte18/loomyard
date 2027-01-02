// dobbyprime.go fills the seams only the prime's dobby is given, such as its Tick, the upkeep checks' gate call,
// the watches over the hub's caches, logins, engine versions and farms,
// and the daily jobs on the board branch and origin.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"strings"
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
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/tentconfig"
	"github.com/Knatte18/loomyard/internal/tentengine"
)

// hubLogins returns the keep of the logins of prime's hub.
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

// hubEngineVersions returns the read of the engine versions of prime's hub, each engine's version keyed by its name.
func hubEngineVersions(prime *lymcwd.Location) func() (map[string]string, error) {
	path := hubgeom.UsageFiles(prime).EngineVersions
	return func() (map[string]string, error) {
		held, err := shedrun.ReadEngineVersions(path)
		if err != nil {
			return nil, err
		}
		versions := make(map[string]string, len(held))
		for engine, version := range held {
			versions[engine] = version.Version
		}
		return versions, nil
	}
}

// hubFarmThreads returns the watch of the farms' threads over the gate run records of prime's hub.
func hubFarmThreads(prime *lymcwd.Location) dobbyengine.FarmThreadDeps {
	return dobbyengine.FarmThreadDeps{RunLogDir: gateslot.RunLogDir(hubgeom.GateDir(prime))}
}

// hubCampKeep returns the keep of the tent camp of prime's hub.
// It reads the switches at each keep, and with all of them off it does nothing.
func hubCampKeep(prime *lymcwd.Location) func(context.Context) error {
	dirs, geometry := fabricengine.ConfigDirs(prime), hubgeom.TentGeometry(prime.HubPath)
	return func(ctx context.Context) error {
		switches, err := tentconfig.LoadConfig(dirs)
		if err != nil || !switches.On() {
			return err
		}
		return tentengine.EnsureCamp(ctx, geometry)
	}
}

// primeTick returns the prime dobby's Tick.
// It restarts the hub's pushers through startPusher and settles a parent target whose push is refused.
// It runs the run relay's tick and the autonomy module's.
// It also reads where the hub's terminal windows stand, at most every few minutes and off the tick.
// That read takes a window that its full home passed on back there once a tile is free.
// It carries the hub's hibernate request and keeps the Slack relay up.
// It returns their errors joined.
func primeTick(prime *lymcwd.Location, programs dobbyPrograms, carrier *hibernateengine.Carrier, startPusher func(runpusher.Target) (bool, error)) func(context.Context, dobbyengine.TickInput) (bool, error) {
	var relayEpisodes logger.EpisodeSet
	windowHomes := reedcli.NewWindowHomeReader(prime)
	return func(ctx context.Context, input dobbyengine.TickInput) (bool, error) {
		restartHubPushers(prime, startPusher, runpusher.TargetRefused, func(t runpusher.Target) error { return settleRefusedParent(prime, t) })
		programs.tick(ctx, input)
		windowHomes.Tick(ctx, input.Now)
		return false, errors.Join(carrier.Tick(), ensureSlackRelay(prime, &relayEpisodes))
	}
}

// hubUpkeepCall returns the renderer of the upkeep checks' gate call, from prime's gate config.
// In a hub none of whose languages takes Go's extras it renders none, since only those find the marked tests.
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
// Squash squashes the branch with the skip switches of the environment.
// Each local change its replays lost or refused is recorded in the hub's event record, with the dobby as actor.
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
// Expire goes by the retention as it stands at its own call:
// one turned off since Enabled read it expires nothing.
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

// hubCacheTrim returns the trim of the build caches of the hub's languages, as prime's gate config names them.
// The trim removes the entries no build used for a day.
// It returns a line naming, for each language, the entries and bytes removed and the cache, or why it read no cache.
func hubCacheTrim(prime *lymcwd.Location) func(ctx context.Context, now time.Time) (string, error) {
	return func(ctx context.Context, now time.Time) (string, error) {
		cfg, err := gateslot.LoadConfig(fabricengine.ConfigDirs(prime))
		if err != nil {
			return "", fmt.Errorf("load the gate config: %w", err)
		}
		reports, err := buildcache.Trim(ctx, cfg.HubLanguageRows(), now, true)
		line := cacheTrimLine(reports)
		if err != nil && line != "" {
			return "", fmt.Errorf("%s; %w", line, err)
		}
		return line, err
	}
}

// cacheTrimLine returns the outcomes of reports on one line, each trim or skip in order.
// A report of a cache that was not found leaves nothing on it.
func cacheTrimLine(reports []buildcache.Report) string {
	var outcomes []string
	for _, report := range reports {
		switch {
		case report.Skipped != "":
			outcomes = append(outcomes, "skipped: "+report.Skipped)
		case report.Dir != "":
			outcomes = append(outcomes, fmt.Sprintf("removed %d entries, %d MB, from %s", report.RemovedFiles, report.RemovedBytes>>20, report.Dir))
		}
	}
	return strings.Join(outcomes, "; ")
}
