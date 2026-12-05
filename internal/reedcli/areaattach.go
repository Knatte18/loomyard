// areaattach.go tells whether an attach is of an area hub, which the area module then carries out.
// It also holds the host form of attach, which a window opened for an area's worktree runs,
// and the window verb's route to the area's supervisor from inside an area.

package reedcli

import (
	"fmt"
	"path/filepath"
	"runtime"

	"github.com/Knatte18/loomyard/internal/areacli"
	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/spf13/cobra"
)

// The flags that tell an attach its hub and worktree, so it reads neither from its working directory.
const (
	hubFlag      = areacli.HostAttachHubFlag
	hubKeyFlag   = areacli.HostAttachHubKeyFlag
	worktreeFlag = areacli.HostAttachWorktreeFlag
)

// attachFlagNames lists the flags of the host form of attach.
var attachFlagNames = []string{hubFlag, hubKeyFlag, worktreeFlag}

// attachNamesHub reports whether any flag of the host form of attach is set on cmd.
func attachNamesHub(cmd *cobra.Command) bool {
	for _, name := range attachFlagNames {
		if cmd.Flags().Changed(name) {
			return true
		}
	}
	return false
}

// attachFromHost runs the host form of attach on the worktree named worktree, directly under the hub root hub.
// The hub is told on a flag and never read from the working directory.
// The window's launcher leaves that directory outside the hub.
// It refuses a partial set of flags, a process inside an area, a hub that is no absolute clean path,
// and a hubKey that is not the hub's.
// It then enters the worktree without following a link, before it reads anything, and attaches there.
// It answers the client's exit code.
func attachFromHost(cmd *cobra.Command, hub, hubKey, worktree string) (int, error) {
	for _, name := range attachFlagNames {
		if !cmd.Flags().Changed(name) {
			return 1, fmt.Errorf("reed: attach takes --%s, --%s and --%s together, and --%s is missing; way forward: give all three or none", hubFlag, hubKeyFlag, worktreeFlag, name)
		}
	}
	_, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return 1, fmt.Errorf("reed: tell whether this process runs inside an area: %w", err)
	}
	if inside {
		return 1, fmt.Errorf("reed: attach with --%s runs on the host, and this process runs inside an area; way forward: run it from a host shell", hubFlag)
	}
	if !filepath.IsAbs(hub) || filepath.Clean(hub) != hub {
		return 1, fmt.Errorf("reed: --%s %q is not an absolute clean path; way forward: give the hub root as a canonical absolute path", hubFlag, hub)
	}
	if areaengine.HubKey(hub) != hubKey {
		return 1, fmt.Errorf("reed: --%s %q is not the key of the hub %s; way forward: run `lym reed window` on the worktree to open its window", hubKeyFlag, hubKey, hub)
	}
	cwd, err := areaengine.ChdirWorktree(hub, worktree)
	if err != nil {
		return 1, fmt.Errorf("reed: %w", err)
	}
	return areacli.Attach(hub, cwd)
}

// windowFromInside asks the supervisor of the area this process runs inside, keyed hubKey, to open a window on dir.
// dir must lie in a worktree directly under the root of the hub the area serves.
// It answers the title the window takes, and opens no terminal itself.
func windowFromInside(hubKey, dir string) (string, error) {
	const wayForward = "way forward: run `lym reed window` on a worktree directory directly under the hub root"
	location, err := lymcwd.ResolveWorktree(dir)
	if err != nil {
		return "", fmt.Errorf("window: %s lies in no worktree; %s", dir, wayForward)
	}
	if areaengine.HubKey(location.HubPath) != hubKey {
		return "", fmt.Errorf("window: %s lies in no worktree of this area's hub; %s", dir, wayForward)
	}
	if err := areaengine.OpenWindowFromInside(hubKey, location.WorktreeName); err != nil {
		return "", fmt.Errorf("window: %w", err)
	}
	return areaengine.WindowTitle(location.WorktreeName), nil
}

// areaAttachment is an attach of an area hub from outside every area.
type areaAttachment struct {
	hubPath      string
	canonicalCwd string
}

// findAreaAttachment answers the area attach that an attach run in cwd is, and nil for an attach reed carries out itself.
// That is one under no area hub, one run inside an area, and every one off Linux, where no area runs.
func findAreaAttachment(cwd string) (*areaAttachment, error) {
	if runtime.GOOS != "linux" {
		return nil, nil
	}
	_, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return nil, fmt.Errorf("reed: tell whether this process runs inside an area: %w", err)
	}
	if inside {
		return nil, nil
	}
	canonical, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, fmt.Errorf("reed: the directory %s does not resolve: %w", cwd, err)
	}
	hubPath, found, err := areacli.FindAreaHub(canonical)
	if err != nil || !found {
		return nil, err
	}
	return &areaAttachment{hubPath: hubPath, canonicalCwd: canonical}, nil
}
