// landlock.go puts the probe's own process under a closed area's restriction, so a report shows its cost.

package main

import (
	"fmt"
	"os"

	"github.com/Knatte18/loomyard/internal/areacli"
	"github.com/Knatte18/loomyard/internal/areaengine"
)

// tempDirEnv names the system temp folder, under which the probe makes its own temp folder.
const tempDirEnv = "TMPDIR"

// restrictToArea puts this process, and every process it starts later, under a closed area's restriction.
// The area is that of the hub whose worktree holds the working directory.
// The restriction is the area's Landlock ruleset, then its seccomp filter.
// It first points the system temp folder at the area's temp root, the one temp folder the ruleset lets the probe write.
// lymBinary is the lym the probe starts, which the ruleset lets it execute; empty names none.
// It answers the number of Landlock rules applied.
func restrictToArea(lymBinary string) (int, error) {
	restriction, err := areacli.RestrictionToMeasure(lymBinary)
	if err != nil {
		return 0, err
	}
	if err := os.Setenv(tempDirEnv, restriction.AreaRoot); err != nil {
		return 0, fmt.Errorf("point %s at %s: %w", tempDirEnv, restriction.AreaRoot, err)
	}
	if err := areaengine.Restrict(restriction.Rules); err != nil {
		return 0, err
	}
	return len(restriction.Rules), nil
}
