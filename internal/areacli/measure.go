// measure.go gathers the restriction a hub's area puts on its processes, for a process that measures what it costs.

package areacli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
)

// MeasuredRestriction is the restriction of one hub's area, gathered so a measuring process can apply it to itself.
type MeasuredRestriction struct {
	// HubPath is the canonical path of the hub whose area it is.
	HubPath string
	// AreaRoot is the area's temp root, the one temp directory the rules grant writes in.
	AreaRoot string
	// Rules are the area's Landlock rules whose paths exist on this machine.
	Rules []areaengine.Rule
}

// RestrictionToMeasure gathers the restriction of the area of the hub whose worktree holds the working directory.
// The rules come from the hub's area file or, for a hub with none, from the file `lym area init` would write.
// lymBinary is the lym the area executes, and empty for none.
// It skips the checks that refuse to start an area, such as a local plugin marketplace inside the hub.
// A rule whose path does not exist is left out: Landlock refuses it, and no access falls under it.
// It creates the area's temp root, the lym temp root and lym's machine-wide Claude account directory when absent.
// It writes nothing else.
func RestrictionToMeasure(lymBinary string) (MeasuredRestriction, error) {
	workingDir, err := lymcwd.Getwd()
	if err != nil {
		return MeasuredRestriction{}, fmt.Errorf("area: read the working directory: %w", err)
	}
	canonical, err := canonicalDir(workingDir)
	if err != nil {
		return MeasuredRestriction{}, err
	}
	location, err := lymcwd.ResolveWorktree(canonical)
	if err != nil {
		return MeasuredRestriction{}, fmt.Errorf("area: %w; way forward: run it from a worktree of the hub", err)
	}
	hubPath := location.HubPath
	p, err := placesOf(hubPath)
	if err != nil {
		return MeasuredRestriction{}, err
	}
	m, err := gatherMachineFor(lymBinary)
	if err != nil {
		return MeasuredRestriction{}, err
	}
	file, err := measuredAreaFile(hubPath, p, m)
	if err != nil {
		return MeasuredRestriction{}, err
	}
	cfg, err := areaengine.HubConfig(hubPath)
	if err != nil {
		return MeasuredRestriction{}, err
	}
	geom, err := hostGeometryOf(hubPath, file, cfg, m)
	if err != nil {
		return MeasuredRestriction{}, err
	}
	areaRoot, err := lymtemp.OpenAreaRoot(hubPath)
	if err != nil {
		return MeasuredRestriction{}, fmt.Errorf("area: open the area root: %w", err)
	}
	var rules []areaengine.Rule
	for _, rule := range areaengine.Ruleset(geom, file) {
		if ifExists(rule.Path) != "" {
			rules = append(rules, rule)
		}
	}
	return MeasuredRestriction{HubPath: hubPath, AreaRoot: areaRoot.Path(), Rules: rules}, nil
}

// measuredAreaFile answers the area file of the hub at hubPath, or the one init would write on m when the hub has none.
func measuredAreaFile(hubPath string, p places, m machine) (areaengine.File, error) {
	if _, err := os.Stat(p.areaFile()); errors.Is(err, fs.ErrNotExist) {
		return initialAreaFile(hubPath, m)
	}
	return areaengine.LoadFile(p.areaFile())
}
