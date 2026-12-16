// Package sandboxhub decides whether a run session of one hub may write another hub of the machine as a sandbox.
// Such a write is one a run session is otherwise refused there:
// writing its hub-wide config, creating tasks on its board, or pausing, resuming or reviving its runs.
// The permit leaves a hub's creel.yaml refused, since its lists would let an owner run reach its own hub.
// A hub names the hubs it owns as sandboxes, by shortname, in its creel.sandbox_hubs,
// and its run sessions make those writes on the hubs listed there alone, never on their own hub.
// A piecer is the exception for runs: it pauses, resumes and revives none but the one it was started for.
// A run session is a session whose strand name carries a task slug; its shortname names the hub it runs in.
// A shortname resolves per machine, so a sandbox hub is one beside the owning hub on the same machine.
// The hub written must be the one the machine record holds under its shortname, so another clone of a sandbox is not one.
// Like the refusals it lifts, the decision guards a mistaken write, not a determined agent:
// it reads the strand name the caller passes and nothing else about the session.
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
		return false, fmt.Errorf("the machine record holds the hub %s at %s, not at %s; way forward: write the recorded hub, or remove the extra clone",
			target, recorded, hubPath)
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
