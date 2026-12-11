// areaboot.go tells reed how the tmux server of a hub that runs in a closed area is started.
// It also refuses the start of such a hub's processes from outside its area,
// and the start of a hub-wide daemon from a session narrowed to one pair or from inside a tent.

package hubgeom

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// areaBoot answers the server boot reed is told for the hub at hubPath, a canonical path.
// It answers nil for a hub with no area and its switch off, where reed starts tmux itself, and everywhere but Linux.
// Such a hub that still has an area file gets a warning, since it runs with none of the confinement its file asks for.
// Inside the hub's own area the boot asks the area's supervisor to start the server.
// Outside it, the boot of an area hub only refuses.
// So does the boot of a hub whose area.enabled is on while it has no area file.
// It fails when it cannot tell whether the hub is an area hub, or read its switch.
func areaBoot(hubPath string) (func() error, error) {
	inside, outside, err := areaStanding(areaengine.HostProc().NewAreaJudge(), hubPath)
	switch {
	case err != nil:
		return nil, err
	case inside:
		hubKey := areaengine.HubKey(hubPath)
		return func() error { return bootThroughSupervisor(hubKey) }, nil
	case outside:
		return func() error { return refuseBootOutsideArea(hubPath) }, nil
	case runtime.GOOS != "linux":
		return nil, nil
	}
	enabled, err := areaengine.Enabled(hubPath)
	switch {
	case err != nil:
		return nil, err
	case enabled:
		return refuseBootWithoutAreaFile, nil
	}
	warnUnusedAreaFile(hubPath)
	return nil, nil
}

// warnedUnusedAreaFile holds the hub paths warnUnusedAreaFile has warned about in this process.
var warnedUnusedAreaFile sync.Map

// warnUnusedAreaFile warns when the hub at hubPath, whose area.enabled is off, has an area file.
// The warning names the file and the write that turns the area on, and is given at most once per hub in a process.
func warnUnusedAreaFile(hubPath string) {
	if _, warned := warnedUnusedAreaFile.Load(hubPath); warned {
		return
	}
	configDir, ok, err := standalonestate.AbsoluteUserConfigDir()
	if err != nil || !ok {
		return
	}
	areaFile := areaengine.AreaFilePath(configDir, areaengine.HubKey(hubPath))
	if _, err := os.Stat(areaFile); err != nil {
		return
	}
	if _, warned := warnedUnusedAreaFile.LoadOrStore(hubPath, true); warned {
		return
	}
	logger.Warn(fmt.Sprintf("reed: the hub has the area file %s but %s is off, so it runs with no area; "+
		"way forward: turn the area on with `lym config %s --set %s=true` from the prime, or remove the area file",
		areaFile, configengine.KeyName(areaengine.ConfigModule, areaengine.EnabledKey), areaengine.ConfigModule, areaengine.EnabledKey),
		"hub", hubPath)
}

// RefuseSpawnOutsideArea refuses the start of a process of the hub at hubPath, a canonical path.
// It refuses when this process is a session narrowed to its own folders, since the process would inherit that domain.
// It refuses inside a tent, where the process would end with the tent's session.
// It refuses when the hub runs in an area and this process is outside it.
// It refuses too when the hub's area.enabled is on while it has no area file.
// It answers nil inside the hub's own area, for a hub with no area, and everywhere but Linux.
// It fails when it cannot tell whether the hub is an area hub, or read its switch.
func RefuseSpawnOutsideArea(hubPath string) error {
	if err := RefuseHubDaemonFromSession("hub-wide daemon", "run `lym beam start` from a host shell outside any tent"); err != nil {
		return err
	}
	inside, outside, err := areaStanding(areaengine.HostProc().NewAreaJudge(), hubPath)
	switch {
	case err != nil:
		return err
	case inside || runtime.GOOS != "linux":
		return nil
	case outside:
		return fmt.Errorf("hubgeom: the hub at %s runs in an area, so no dobby or creel daemon starts for it outside the area; %w",
			hubPath, outsideAreaCause(hubPath, "way forward: start them from a pane of the hub's server"))
	}
	enabled, err := areaengine.Enabled(hubPath)
	if err != nil || !enabled {
		return err
	}
	return fmt.Errorf("hubgeom: %s is on but the hub at %s has no area file, so no dobby or creel daemon starts for it outside an area; %s",
		configengine.KeyName(areaengine.ConfigModule, areaengine.EnabledKey), hubPath, noAreaFileWayForward)
}

// noAreaFileWayForward is the way past a hub whose area.enabled is on while it has no area file.
var noAreaFileWayForward = fmt.Sprintf("way forward: run `lym area init`, then `lym beam start`, from a host shell, "+
	"or turn it off with `lym config %s --set %s=false` from the prime", areaengine.ConfigModule, areaengine.EnabledKey)

// SessionNarrowedEnv is the environment key every process of an area session narrowed to one pair carries.
// Its value is "1".
// A process that must start a hub-wide service reads it and refuses, since the service would inherit the narrowed domain.
const SessionNarrowedEnv = "LYM_AREA_NARROWED"

// NarrowedSession reports whether this process belongs to an area session narrowed to one task pair.
// Every process such a session starts inherits its domain.
// That domain reaches neither the hub's other pairs nor its tmux socket.
// It answers the slug of the pair, read from the session's strand name, empty when that name does not parse.
func NarrowedSession() (slug string, narrowed bool) {
	if os.Getenv(SessionNarrowedEnv) == "" {
		return "", false
	}
	name, err := agentname.Parse(os.Getenv(agentname.StrandNameEnv))
	if err != nil {
		return "", true
	}
	return name.Slug, true
}

// RefuseHubDaemonFromNarrowedSession refuses the start of the hub-wide daemon named daemon from a narrowed session.
// The daemon would serve the whole hub from the session's domain, so it answers nil only outside such a session.
func RefuseHubDaemonFromNarrowedSession(daemon string) error {
	if _, narrowed := NarrowedSession(); !narrowed {
		return nil
	}
	return fmt.Errorf("hubgeom: this session is narrowed to its own pair, so a %s it started would inherit that domain "+
		"and reach neither the hub's other pairs nor its tmux socket; "+
		"way forward: start it from a session that keeps the area's domain, such as the prime's or the orch's", daemon)
}

// RefuseHubDaemonInTent refuses the start of the hub daemon named daemon from a process inside a tent.
// The daemon would live in the tent's PID namespace and behind its network, and end with the tent's session,
// so it answers nil only outside a tent.
// wayForward is the step that starts the daemon instead, which the refusal ends with.
func RefuseHubDaemonInTent(daemon, wayForward string) error {
	if !tenting.Inside() {
		return nil
	}
	return fmt.Errorf("hubgeom: this process runs inside a tent, so a %s it started would end with the tent's session "+
		"and sit behind the tent's network; way forward: %s", daemon, wayForward)
}

// RefuseHubDaemonFromSession refuses the start of the hub daemon named daemon from a session that cannot host it:
// one narrowed to its own pair, or one inside a tent.
// tentWayForward is the step that starts the daemon instead, which the refusal inside a tent ends with.
func RefuseHubDaemonFromSession(daemon, tentWayForward string) error {
	if err := RefuseHubDaemonFromNarrowedSession(daemon); err != nil {
		return err
	}
	return RefuseHubDaemonInTent(daemon, tentWayForward)
}

// areaStanding answers where this process stands to the area of the hub at hubPath, a canonical path:
// inside that area, or outside the area of a hub that runs in one.
// Both are false for a hub with no area, and everywhere but Linux.
// It fails when it cannot tell whether the hub is an area hub.
// A caller that asks about several hubs at one moment passes them all one judge, so the processes are read once.
func areaStanding(judge *areaengine.AreaJudge, hubPath string) (inside, outside bool, err error) {
	if runtime.GOOS != "linux" {
		return false, false, nil
	}
	hubKey := areaengine.HubKey(hubPath)
	ownKey, insideAny, err := areaengine.HostProc().Self()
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
	isAreaHub, err := judge.IsAreaHub(configDir, hubPath)
	if err != nil {
		return false, false, fmt.Errorf("hubgeom: tell whether the hub runs in an area: %w", err)
	}
	return false, isAreaHub, nil
}

// refuseBootOutsideArea is the server boot of the area hub at hubPath as a process outside the area is told it.
func refuseBootOutsideArea(hubPath string) error {
	return fmt.Errorf("reed: the hub runs in an area, so no tmux server starts for it outside the area; %w",
		outsideAreaCause(hubPath, "way forward: run `lym beam start`, then `lym reed attach`, from a host shell"))
}

// outsideAreaCause answers the way past a start from outside the area of the area hub at hubPath.
// While the hub's area file exists and its area.enabled is on, it is onWayForward, a start inside the area.
// Otherwise a process of the area still runs, so turning the area off changes nothing and the way forward names the stop.
// It answers the failure to read the hub's area switch when that read fails.
func outsideAreaCause(hubPath, onWayForward string) error {
	configDir, ok, err := standalonestate.AbsoluteUserConfigDir()
	if err != nil {
		return fmt.Errorf("hubgeom: the user's lym config directory does not resolve: %w; way forward: set that variable to an absolute path", err)
	}
	if !ok {
		return errors.New("hubgeom: the user's lym config directory does not resolve; way forward: set HOME or XDG_CONFIG_HOME")
	}
	on, err := areaengine.AreaOn(configDir, hubPath)
	if err != nil {
		return err
	}
	if on {
		return errors.New(onWayForward)
	}
	return fmt.Errorf("a process of the area of %s still runs though its area file is gone or %s is off; "+
		"way forward: run `lym area stop` in the hub from a host shell",
		hubPath, configengine.KeyName(areaengine.ConfigModule, areaengine.EnabledKey))
}

// refuseBootWithoutAreaFile is the server boot of a hub whose area.enabled is on while it has no area file.
// The hub asks for an area it cannot have yet, so it starts neither inside one nor outside.
func refuseBootWithoutAreaFile() error {
	return fmt.Errorf("reed: %s is on but the hub has no area file, so no tmux server starts for it outside an area; %s",
		configengine.KeyName(areaengine.ConfigModule, areaengine.EnabledKey), noAreaFileWayForward)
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
