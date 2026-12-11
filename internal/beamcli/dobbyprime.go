// dobbyprime.go fills seams the hub wiring gives the prime's dobby alone:
// its Tick, and the upkeep checks' gate call and the build cache trim, which read the hub's gate config.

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
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hibernateengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/reedcli"
	"github.com/Knatte18/loomyard/internal/runpusher"
)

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
