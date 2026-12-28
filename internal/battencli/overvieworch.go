// overvieworch.go reads the orch sessions' state and thresholds for a beam's window.
// It renders the orch lines drawn below the beam's dobby.

package battencli

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/statuspane"
)

const (
	overviewOrchBroken   = "state unreadable"
	overviewWatcherDown  = "watcher down"
	overviewOrchModule   = "orch"
	overviewTokensSuffix = "k"
)

// newOrchStateCache returns an empty cache of the orch state file paths locates, which logs each failed poll.
func newOrchStateCache(paths orchengine.Paths) *statuspane.Cache[orchengine.State] {
	return statuspane.NewCache(
		func(string) (orchengine.State, bool, error) { return orchengine.PeekState(paths) },
		func(err error) { logger.Debug("batten: polling the orch state for the overview failed", "err", err) },
	)
}

// overviewThresholds is the orch config's context thresholds, as the overview draws them.
type overviewThresholds struct {
	// Soft is the token count at which the watcher may cycle at a natural break.
	Soft int
	// Hard is the token count that forces a cycle.
	Hard int
	// Known reports that Soft and Hard were loaded; false draws `-` for both.
	Known bool
}

// loadOverviewThresholds loads the soft and hard thresholds from the orch config of location's stack.
// A config that does not load logs a warning and returns the zero value,
// so a broken orch.yaml never refuses the overview.
func loadOverviewThresholds(location *lymcwd.Location) overviewThresholds {
	cfg, err := orchengine.LoadConfig(fabricengine.ConfigDirs(location), overviewOrchModule)
	if err != nil {
		logger.Warn("batten: loading the orch thresholds for the overview failed", "err", err)
		return overviewThresholds{}
	}
	return overviewThresholds{Soft: cfg.SoftThreshold(), Hard: cfg.Threshold(), Known: true}
}

// overviewLabeledOrchLine renders the orch line for orch against thresholds of the orch that label names.
// While orch's state records no watcher exit, the line draws the thresholds the watcher recorded there.
// A watcher killed without an exit record leaves its last thresholds drawn.
// With none recorded, the line draws the thresholds passed in.
// label is the beam's slug, or empty for the prime's line.
// It reports false when there is no orch state file to show.
// The prime's line reads `orch  <tokens> / soft <soft> / hard <hard>  <phase>  cycles <n>`.
// A beam's line reads `orch <label>  ...`.
// The line ends with `  watcher down` once the watcher has exited.
func overviewLabeledOrchLine(label string, orch statuspane.Poll[orchengine.State], thresholds overviewThresholds) (string, bool) {
	prefix := overviewOrchModule
	if label != "" {
		prefix += " " + label
	}
	if orch.Unreadable {
		return prefix + overviewColumnGap + overviewOrchBroken, true
	}
	if !orch.Found {
		return "", false
	}

	tokens, soft, hard := overviewUnknown, overviewUnknown, overviewUnknown
	if orch.Value.LastContextKnown {
		tokens = overviewTokens(orch.Value.LastContextTokens)
	}
	switch {
	case orch.Value.WatcherExit == "" && orch.Value.WatcherThresholdTokens > 0:
		soft, hard = overviewTokens(orch.Value.WatcherSoftThresholdTokens), overviewTokens(orch.Value.WatcherThresholdTokens)
	case thresholds.Known:
		soft, hard = overviewTokens(thresholds.Soft), overviewTokens(thresholds.Hard)
	}
	var line strings.Builder
	fmt.Fprintf(&line, "%s  %s / soft %s / hard %s  %s  cycles %d", prefix, tokens, soft, hard, orch.Value.Phase, orch.Value.CycleCount)
	if orch.Value.WatcherExit != "" {
		line.WriteString(overviewColumnGap + overviewWatcherDown)
	}
	return line.String(), true
}

// overviewTokens renders a token count: the plain number under 1000, otherwise thousands rounded down with a `k` suffix.
func overviewTokens(n int) string {
	if n < 1000 {
		return fmt.Sprint(n)
	}
	return fmt.Sprint(n/1000) + overviewTokensSuffix
}
