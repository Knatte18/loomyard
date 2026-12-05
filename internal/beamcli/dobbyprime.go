// dobbyprime.go fills the seams the hub wiring gives the prime's dobby alone that read the hub's gate config:
// the upkeep checks' gate call and the build cache trim.

package beamcli

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/buildcache"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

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
