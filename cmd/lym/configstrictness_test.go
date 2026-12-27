// configstrictness_test.go enforces the Config Strictness Invariant (`PATTERN-config-layers`):
// the pinned sets of non-test callers of configengine.LoadOrTemplate (degrading) and configengine.Load (strict) are exact.
// A call through an alias or a function value passes undetected.

package main

import (
	"path"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// configStrictnessDegradingSet is the pinned set of package directories that call configengine.LoadOrTemplate.
// Each entry is a module-relative, slash-separated path.
// That is the degrading loading policy:
// an absent _lym/ directory or absent config file resolves the caller's embedded template instead of erroring.
// See `PATTERN-config-layers` for the membership rule:
// a module belongs here when it has, or is slated to have, a standalone entry point.
// It also belongs here when a hub with no base file for it must still load.
var configStrictnessDegradingSet = map[string]bool{
	"internal/shuttleengine":              true,
	"internal/shuttleengine/claudeengine": true,
	"internal/shuttleengine/codexengine":  true,
	"internal/reedengine":                 true,
	"internal/weaverengine":               true,
	"internal/batcher":                    true,
	"internal/orchengine":                 true,
	"internal/loggerconfig":               true,
	"internal/battenshed":                 true,
	"internal/sheddriver":                 true,
	"internal/languageconfig":             true,
	"internal/agentconfig":                true,
	"internal/lenses":                     true,
	"internal/desktophook":                true,
	"internal/heddleengine":               true,
	"internal/hibernateconfig":            true,
	"internal/envconfig":                  true,
	"internal/ideconfig":                  true,
	"internal/reportconfig":               true,
	"internal/selfreportconfig":           true,
	"internal/creelconfig":                true,
	"internal/slackengine":                true,
	"internal/viewconfig":                 true,
	"internal/actionconfig":               true,
}

// configStrictnessStrictSet is the pinned set of package directories that call configengine.Load.
// That is the strict loading policy:
// an absent _lym/ directory or absent config file is an error.
// See `PATTERN-config-layers`:
// a module belongs here when no reason to degrade holds for it, since an absent config then means the hub is broken.
// Two packages load strictly for one purpose each:
// configcli validates a hub-wide module's file before committing it, and configreg answers a recipe row's setting.
var configStrictnessStrictSet = map[string]bool{
	"internal/fabricengine":  true,
	"internal/boardengine":   true,
	"internal/loomengine":    true,
	"internal/landingshed":   true,
	"internal/darnengine":    true,
	"internal/driftengine":   true,
	"internal/samplerengine": true,
	"internal/dobbyengine":   true,
	"internal/gateslot":      true,
	"internal/hardenshed":    true,
	"internal/configcli":     true,
	"internal/configreg":     true,
}

// configStrictnessMinScannedFiles is the vacuous-scan floor for this guard's whole-module walk.
// The module has far more non-test .go files than the floor,
// so a scan that finds fewer means the walk or module-root resolution is misconfigured.
const configStrictnessMinScannedFiles = 50

//lym:guard
//lym:only darn-guards finalize
func TestConfigStrictness_PinnedCallSiteSets(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	collectedDegrading := map[string]bool{}
	collectedStrict := map[string]bool{}

	scanned := scankit.Walk(t, scankit.Options{}, func(f *scankit.File) {
		relDir := path.Dir(f.Rel)
		// configengine declares both entry points, so it belongs to neither set.
		if relDir == "internal/configengine" {
			return
		}
		content := string(f.Data)
		if strings.Contains(content, "configengine.LoadOrTemplate(") {
			collectedDegrading[relDir] = true
		}
		if strings.Contains(content, "configengine.Load(") {
			collectedStrict[relDir] = true
		}
	})

	scankit.RequireFloor(t, scanned, configStrictnessMinScannedFiles, "config strictness guard")

	if diff := configStrictnessDiffSets(configStrictnessDegradingSet, collectedDegrading); diff != "" {
		t.Errorf("`PATTERN-config-layers` violated: configengine.LoadOrTemplate( call-site package set drifted from the pinned degrading set:\n%s", diff)
	}
	if diff := configStrictnessDiffSets(configStrictnessStrictSet, collectedStrict); diff != "" {
		t.Errorf("`PATTERN-config-layers` violated: configengine.Load( call-site package set drifted from the pinned strict set:\n%s", diff)
	}
}

// configStrictnessDiffSets returns a description of how got differs from want, or "" if identical.
// Its failure text is worded for this guard.
func configStrictnessDiffSets(want, got map[string]bool) string {
	var missing, unexpected []string
	for name := range want {
		if !got[name] {
			missing = append(missing, name)
		}
	}
	for name := range got {
		if !want[name] {
			unexpected = append(unexpected, name)
		}
	}
	if len(missing) == 0 && len(unexpected) == 0 {
		return ""
	}
	sort.Strings(missing)
	sort.Strings(unexpected)

	var b strings.Builder
	if len(missing) > 0 {
		b.WriteString("  pinned but no matching call found: " + strings.Join(missing, ", ") + "\n")
	}
	if len(unexpected) > 0 {
		b.WriteString("  matching call found but not pinned: " + strings.Join(unexpected, ", ") + "\n")
	}
	return b.String()
}
