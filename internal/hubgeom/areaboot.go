// areaboot.go tells reed how the tmux server of a hub that runs in a closed area is started.
// It also refuses the start of such a hub's processes from outside its area.

package hubgeom

import (
	"errors"
	"fmt"
	"runtime"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// areaBoot answers the server boot reed is told for the hub at hubPath, a canonical path.
// It answers nil for a hub with no area, where reed starts tmux itself, and everywhere but Linux.
// Inside the hub's own area the boot asks the area's supervisor to start the server.
// Outside it, the boot of an area hub only refuses.
// It fails when it cannot tell whether the hub is an area hub.
func areaBoot(hubPath string) (func() error, error) {
	inside, outside, err := areaStanding(hubPath)
	switch {
	case err != nil:
		return nil, err
	case inside:
		hubKey := areaengine.HubKey(hubPath)
		return func() error { return bootThroughSupervisor(hubKey) }, nil
	case outside:
		return refuseBootOutsideArea, nil
	}
	return nil, nil
}

// RefuseSpawnOutsideArea refuses the start of a process of the hub at hubPath, a canonical path.
// It refuses only when the hub runs in an area and this process is outside it.
// It answers nil inside the hub's own area, for a hub with no area, and everywhere but Linux.
// It fails when it cannot tell whether the hub is an area hub.
func RefuseSpawnOutsideArea(hubPath string) error {
	_, outside, err := areaStanding(hubPath)
	if err != nil || !outside {
		return err
	}
	return fmt.Errorf("hubgeom: the hub at %s runs in an area, so no dobby or creel daemon starts for it outside the area; "+
		"way forward: start them from a pane of the hub's server", hubPath)
}

// areaStanding answers where this process stands to the area of the hub at hubPath, a canonical path:
// inside that area, or outside the area of a hub that runs in one.
// Both are false for a hub with no area, and everywhere but Linux.
// It fails when it cannot tell whether the hub is an area hub.
func areaStanding(hubPath string) (inside, outside bool, err error) {
	if runtime.GOOS != "linux" {
		return false, false, nil
	}
	hubKey := areaengine.HubKey(hubPath)
	proc := areaengine.HostProc()
	ownKey, insideAny, err := proc.Self()
	if err != nil {
		return false, false, fmt.Errorf("hubgeom: tell whether this process runs inside an area: %w", err)
	}
	if insideAny && ownKey == hubKey {
		return true, false, nil
	}
	configDir, ok, err := standalonestate.AbsoluteUserConfigDir()
	if err != nil {
		return false, false, fmt.Errorf("hubgeom: the user's lym config directory does not resolve: %w; way forward: set that variable to an absolute path", err)
	}
	if !ok {
		return false, false, errors.New("hubgeom: the user's lym config directory does not resolve; way forward: set HOME or XDG_CONFIG_HOME")
	}
	isAreaHub, err := proc.IsAreaHub(configDir, hubKey)
	if err != nil {
		return false, false, fmt.Errorf("hubgeom: tell whether the hub runs in an area: %w", err)
	}
	return false, isAreaHub, nil
}

// refuseBootOutsideArea is the server boot of an area hub as a process outside the area is told it.
func refuseBootOutsideArea() error {
	return errors.New("reed: the hub runs in an area, so no tmux server starts for it outside the area; " +
		"way forward: run `lym area start`, then `lym reed attach`, from a host shell")
}

// bootThroughSupervisor asks the supervisor of the area keyed hubKey to start the area's tmux server, and no session.
// It runs inside the area.
func bootThroughSupervisor(hubKey string) error {
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return fmt.Errorf("reed: the per-user lym state directory does not resolve: %w; way forward: set HOME to an absolute path", err)
	}
	client, err := areaengine.DialInside(areaengine.StateDir(userStateDir, hubKey))
	if err != nil {
		return err
	}
	defer client.Close()
	answer, err := client.Call(areaengine.Request{Verb: areaengine.VerbBoot})
	if err != nil {
		return err
	}
	if !answer.OK {
		return errors.New(answer.Refusal)
	}
	return nil
}
