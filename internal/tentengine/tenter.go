// tenter.go finds the installed tenter and runs its commands that only read, and reads its list of camps.

package tentengine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tentconfig"
)

const (
	// tenterProgram is the name of tenter on the PATH.
	tenterProgram = "tenter"
	// policyDirName is the folder of a project that holds tenter's policy, and policyFileName the policy in it.
	policyDirName  = "_tenter"
	policyFileName = "policy.yaml"
	// recordsDirName is the folder beside the policy's that tenter keeps a project's records in.
	recordsDirName = ".tenter"
	// readTimeout bounds one command that only reads, and readWaitDelay the wait for its output after that.
	readTimeout   = 30 * time.Second
	readWaitDelay = time.Second
)

// Geometry is what the engine is told of one hub.
type Geometry struct {
	// HubPath is the absolute path of the hub's folder.
	HubPath string
	// ScratchDir is the hub's never-tracked directory for the lock and the log of a camp's start.
	ScratchDir string
}

// campState is how a camp stands, in tenter's words but for campNone.
type campState string

const (
	campNone     campState = "none"
	campRunning  campState = "running"
	campStopping campState = "stopping"
	campCrashed  campState = "crashed"
)

// camp is one camp as `tenter camps --json` lists it; a nil field is one tenter could not tell.
type camp struct {
	State   *campState `json:"state"`
	Tents   *int       `json:"tents"`
	Started *string    `json:"started"`
	// Policy is the path of the folder that holds the camp's policy, with its symlinks resolved.
	Policy *string `json:"policy"`
	// Door is how the process stands that runs commands outside the tents, nil for a camp that lists none.
	Door *string `json:"door"`
	// Fault is tenter's word on what it could not read of the camp, empty when it read all.
	Fault string `json:"fault"`
}

// switchOffWayForward tells how the operator goes on without tents.
var switchOffWayForward = fmt.Sprintf("or sets %s to false and %s to [] with `lym config %s` from the prime",
	configengine.KeyName(tentconfig.ModuleName, tentconfig.GatesKey),
	configengine.KeyName(tentconfig.ModuleName, tentconfig.AgentsKey), tentconfig.ModuleName)

// tenterPath returns the path of the installed tenter.
func tenterPath() (string, error) {
	if runtime.GOOS == "windows" {
		return "", fmt.Errorf("a tent cannot start: Windows has no tents; way forward: the operator runs the hub on Linux, %s", switchOffWayForward)
	}
	path, err := exec.LookPath(tenterProgram)
	if err != nil {
		return "", fmt.Errorf("a tent cannot start: %w; way forward: the operator installs tenter, %s", err, switchOffWayForward)
	}
	return path, nil
}

// policyDir returns the folder of the hub's policy with its symlinks resolved, as tenter names it.
func policyDir(geometry Geometry) (string, error) {
	dir := filepath.Join(geometry.HubPath, policyDirName)
	if _, err := os.Stat(filepath.Join(dir, policyFileName)); err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("a tent cannot start: the hub's policy cannot be read: %w; way forward: the operator fixes the cause it names", err)
		}
		return "", fmt.Errorf("a tent cannot start: the hub has no policy %s; way forward: the operator makes one with `tenter init %s` and writes in it what the tents open, %s",
			filepath.Join(dir, policyFileName), fabriclayout.CommandPath(geometry.HubPath), switchOffWayForward)
	}
	return filepath.EvalSymlinks(dir)
}

// readTenter runs a command of tenter that only reads, in the directory dir, and returns what it printed.
// It has no terminal, so no command it runs can ask for a yes.
func readTenter(ctx context.Context, tenter, dir string, args ...string) ([]byte, error) {
	bounded, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	cmd := exec.CommandContext(bounded, tenter, args...)
	cmd.Dir = dir
	cmd.Env = campEnv(os.Environ())
	cmd.WaitDelay = readWaitDelay
	var said bytes.Buffer
	cmd.Stderr = &said
	logger.Debug("tentengine: reading from tenter", "exe", tenter, "args", args, "dir", dir)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("`tenter %s` failed: %w: %s; way forward: the operator runs it in %s and follows what it says",
			strings.Join(args, " "), err, strings.TrimSpace(said.String()), dir)
	}
	return out, nil
}

// checkPolicy returns nil when tenter accepts the hub's policy for a tent that starts in the hub's folder.
// The tent it judges is one without the packs in without.
// The hub must have a camp.
// A login or a command outside the tents that still needs a yes is no error.
func checkPolicy(ctx context.Context, tenter string, geometry Geometry, without []string) error {
	args := []string{"show"}
	for _, pack := range without {
		args = append(args, withoutFlag, pack)
	}
	if _, err := readTenter(ctx, tenter, geometry.HubPath, args...); err != nil {
		return fmt.Errorf("a tent cannot start: the hub's policy does not pass tenter's check: %w", err)
	}
	return nil
}

// readCamp returns the camp of the policy in the folder policy and how it stands.
func readCamp(ctx context.Context, tenter, dir, policy string) (camp, campState, error) {
	out, err := readTenter(ctx, tenter, dir, "camps", "--json")
	if err != nil {
		return camp{}, "", err
	}
	var camps []camp
	if err := json.Unmarshal(out, &camps); err != nil {
		return camp{}, "", fmt.Errorf("the output of `tenter camps --json` cannot be read: %w; way forward: the operator updates tenter or lym, whichever is older", err)
	}
	return findCamp(camps, policy)
}

// findCamp returns the camp in camps of the policy in the folder policy, and campNone when it is not there.
// A camp whose policy or state tenter could not tell is an error where it may be the one looked for.
func findCamp(camps []camp, policy string) (camp, campState, error) {
	unread := func(found camp) error {
		return fmt.Errorf("tenter cannot tell how a camp stands that may be the one of %s: %s; way forward: the operator runs `tenter camps` and follows what it says", policy, found.Fault)
	}
	for _, found := range camps {
		if found.Policy == nil || *found.Policy != policy {
			continue
		}
		if found.State == nil {
			return camp{}, "", unread(found)
		}
		return found, *found.State, nil
	}
	for _, other := range camps {
		if other.Policy == nil {
			return camp{}, "", unread(other)
		}
	}
	return camp{}, campNone, nil
}

// CampStands reports whether tenter still has a camp of the policy a hub at hubPath holds or held.
// hubPath has its symlinks resolved, and no hub need stand there any more.
// A machine without tenter has no camp.
func CampStands(ctx context.Context, hubPath string) (bool, error) {
	folder := filepath.Join(hubPath, policyDirName)
	resolved, err := filepath.EvalSymlinks(folder)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		resolved = folder
	case err != nil:
		return false, fmt.Errorf("the hub's policy folder cannot be read: %w; way forward: the operator fixes the cause it names", err)
	}
	return campStandsAt(ctx, resolved)
}

// LeftCampStands reports whether tenter still has a camp for a hub's former place, formerPath.
// The hub's folder stands at hubPath now.
// Both paths have their symlinks resolved.
// A policy folder that the hub at both places links to serves the new place too, so no camp of it counts.
func LeftCampStands(ctx context.Context, hubPath, formerPath string) (bool, error) {
	if !HasCampTraces(hubPath) {
		return false, nil
	}
	folder := filepath.Join(hubPath, policyDirName)
	held := filepath.Join(formerPath, policyDirName)
	// A folder that is no link, or is gone, was held at the former place under its own name.
	if target, err := os.Readlink(folder); err == nil {
		if filepath.IsAbs(target) {
			held = filepath.Clean(target)
		} else {
			held = filepath.Join(formerPath, target)
		}
		if resolved, err := filepath.EvalSymlinks(folder); err == nil && resolved == held {
			return false, nil
		}
	}
	return campStandsAt(ctx, held)
}

// campStandsAt reports whether tenter has a camp of the policy in the folder policy.
func campStandsAt(ctx context.Context, policy string) (bool, error) {
	tenter, err := exec.LookPath(tenterProgram)
	if err != nil {
		return false, nil
	}
	_, state, err := readCamp(ctx, tenter, string(filepath.Separator), policy)
	return err == nil && state != campNone, err
}

// HasCampTraces reports whether the hub at hubPath holds a folder that a camp for its tents reads or writes.
// A link to such a folder counts.
func HasCampTraces(hubPath string) bool {
	return slices.ContainsFunc([]string{policyDirName, recordsDirName}, func(name string) bool {
		_, err := os.Lstat(filepath.Join(hubPath, name))
		return err == nil
	})
}
