// tenting.go resolves the tenter a gate call's local tier commands and build step run inside.

package gatecli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// gateConfinement returns the tenter a gate call at location runs its local shells inside, with the gate's own policy.
// The tenting switch is read through the worktree's config layers, of which only the hub's default layer may set it.
// The policy is the gate config directory in the hub's Bolt checkout, outside every worktree,
// so no agent edits the policy that confines its own code.
// With the switch off it returns the zero Confinement.
// With it on and no tenter to run, or no gate config directory, it prints one warning to stderr, opening with verb.
// It then returns the zero Confinement, so the call runs its shells outside tenter.
func gateConfinement(verb string, location *lymcwd.Location, inHub bool, stderr io.Writer) tenting.Confinement {
	switchName := configengine.KeyName(shuttleengine.ConfigSpec().Name, shuttleengine.TentingKey)
	cfg, err := shuttleengine.LoadConfig(configDirs(location, inHub), shuttleengine.ConfigSpec().Name)
	if err != nil {
		warnUnconfined(stderr, verb, fmt.Sprintf("%s could not be read (%v)", switchName, err), "take the step the error names")
		return tenting.Confinement{}
	}
	if !cfg.Tenting {
		return tenting.Confinement{}
	}
	tenterPath := tenting.Look()
	if tenterPath == "" {
		warnUnconfined(stderr, verb, fmt.Sprintf("%s is on but %s", switchName, tenting.Absence()), "run the gate on Linux with "+tenting.Program+" on PATH")
		return tenting.Confinement{}
	}
	if !inHub {
		warnUnconfined(stderr, verb, fmt.Sprintf("%s is on but the worktree lies in no hub, whose Bolt checkout holds %s", switchName, lymdirs.TenterGateConfigDirName), "run the gate from a worktree of a hub")
		return tenting.Confinement{}
	}
	configDir := filepath.Join(fabriclayout.BoltDir(location.HubPath), lymdirs.TenterGateConfigDirName)
	if info, err := os.Stat(configDir); err != nil || !info.IsDir() {
		warnUnconfined(stderr, verb, fmt.Sprintf("%s is on but the gate's tenter config directory %s does not exist", switchName, configDir), "create it with the gate's grants.yaml")
		return tenting.Confinement{}
	}
	return tenting.Confinement{Tenter: tenterPath, ConfigDir: configDir}
}

// resolveConfinement sets the tenter the call's local shells run inside, unless the call has resolved it already,
// so a call resolves it, and warns of a missing tenter, once.
// The warning opens with verb, the name of the call.
func (request *testRequest) resolveConfinement(verb string, location *lymcwd.Location, inHub bool) {
	if request.confinementResolved {
		return
	}
	request.confinement, request.confinementResolved = gateConfinement(verb, location, inHub, request.stderr), true
}

// warnUnconfined prints and logs the warning that a gate call runs its shells outside tenter because of cause.
// The warning opens with verb, the name of the call.
func warnUnconfined(stderr io.Writer, verb, cause, wayForward string) {
	line := fmt.Sprintf("%s: %s, so this call runs its tier commands and build step without tenter; way forward: %s", verb, cause, wayForward)
	logger.Warn(line)
	printLine(stderr, line)
}
