// sandboxhub.go holds the permit: whether a run session of one hub may write another hub of the machine as a sandbox,
// and the reads of the machine record of hubs and of the owning hub's sandbox list it rests on.

package sandboxhub

import (
	"fmt"
	"path/filepath"
	"slices"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelconfig"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// Permits reports whether strandName is a run session of a hub whose sandbox list names target.
// target is the shortname of the hub written.
// sandboxesOf answers the sandbox list of the hub of a shortname, and its error is returned.
// It reports false and reads no list for a name that does not parse or carries no task slug.
// It does the same for an empty target and for a target that is the session's own hub.
func Permits(strandName, target string, sandboxesOf func(owner string) ([]string, error)) (bool, error) {
	name, err := agentname.Parse(strandName)
	if err != nil || name.Slug == "" || target == "" || name.Shortname == target {
		return false, nil
	}
	sandboxes, err := sandboxesOf(name.Shortname)
	if err != nil {
		return false, err
	}
	return slices.Contains(sandboxes, target), nil
}

// RunMayWrite reports Permits for a write into the hub at hubPath.
// It reads that hub's shortname from its Bolt record; a hub with none is no sandbox.
// It reads the sandbox list from the creel.yaml of the session's hub.
// The machine record of hubs under the per-user state directory locates that hub by shortname.
// A listed shortname permits the write only when that record holds it at hubPath.
// A state directory, record or config that does not read is an error naming its cause.
// A listed shortname the record does not hold at hubPath, as its one hub, is an error too.
func RunMayWrite(strandName, hubPath string) (bool, error) {
	target, _ := fabricengine.ReadShortname(fabriclayout.BoltDir(hubPath))
	permitted, err := Permits(strandName, target, recordedSandboxes)
	if err != nil || !permitted {
		return false, err
	}
	recorded, err := recordedHub(target)
	if err != nil {
		return false, err
	}
	if filepath.Clean(recorded) != filepath.Clean(hubPath) {
		return false, fmt.Errorf("two hubs on this machine read the shortname %s: %s, which the machine record holds, and %s; "+
			"way forward: write the hub at %s instead; or, to keep %s, the operator deletes or moves the directory %s "+
			"from a shell outside any lym session and runs lym creel inbox once in a worktree of %s, "+
			"since no lym verb removes a hub or changes a recorded shortname",
			target, recorded, hubPath, recorded, hubPath, recorded, hubPath)
	}
	return true, nil
}

// recordedHub answers the path of the one hub on this machine that recorded shortname.
func recordedHub(shortname string) (string, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("read the per-user state directory to find the hub %s: %w", shortname, err)
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		return "", fmt.Errorf("open the machine record of hubs to find the hub %s: %w", shortname, err)
	}
	hubPath, err := records.Lookup(shortname)
	if err != nil {
		return "", fmt.Errorf("find the hub %s: %w", shortname, err)
	}
	return hubPath, nil
}

// recordedSandboxes answers creel.sandbox_hubs of the hub on this machine that recorded the shortname owner.
func recordedSandboxes(owner string) ([]string, error) {
	hubPath, err := recordedHub(owner)
	if err != nil {
		return nil, err
	}
	cfg, err := creelconfig.LoadConfig(configengine.Dirs{Board: fabriclayout.BoltDir(hubPath)})
	if err != nil {
		return nil, fmt.Errorf("read %s of the hub %s: %w", creelconfig.KeyName(creelconfig.SandboxHubsKey), owner, err)
	}
	return cfg.SandboxHubs, nil
}
