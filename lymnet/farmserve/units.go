// units.go keeps and reads the systemd user units of the peer service and the own-user farm server, and lingering.

package farmserve

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/records"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/spawn"
)

// systemdRunningDir is the directory that exists while systemd runs as the machine's init.
const systemdRunningDir = "/run/systemd/system"

// noSessionAnswer is what `loginctl show-user` writes of a user who is neither logged in nor lingering.
const noSessionAnswer = "is not logged in or lingering"

// ErrNoUserBus says systemctl could not reach the bus of the user's systemd manager, so no unit can be used.
var ErrNoUserBus = errors.New("farmserve: the user's systemd manager is not reachable")

// Unit is a systemd user unit: its file's name and text.
type Unit struct {
	Name string
	Text string
}

// UnitState is what systemd knows of a unit: whether its file is loaded, whether it is enabled and whether it runs.
type UnitState struct {
	Loaded  bool
	Enabled bool
	Active  bool
}

// UserUnits reaches the systemd manager of the operator's user.
type UserUnits struct {
	// Dir is the directory of the user's unit files.
	Dir string
	// Booted reports whether systemd runs the machine; nil reads as no.
	Booted func() bool
	// Run runs program, systemctl or loginctl, with args and returns its standard output and standard error together.
	// It must be set.
	Run func(ctx context.Context, program string, args ...string) ([]byte, error)
}

// UserUnitsOf returns the units of the user whose config home is configHome.
// The config home is $XDG_CONFIG_HOME, or .config in the user's home.
func UserUnitsOf(configHome string) UserUnits {
	return UserUnits{
		Dir: filepath.Join(configHome, "systemd", "user"),
		Booted: func() bool {
			_, err := os.Stat(systemdRunningDir)
			return err == nil
		},
		Run: runUnitProgram,
	}
}

// runUnitProgram runs program with args to its end and returns everything it wrote.
// A process started through `wsl.exe -u` has no XDG_RUNTIME_DIR, without which systemctl finds no user manager,
// so it is set to the user's runtime directory when the environment has none.
func runUnitProgram(ctx context.Context, program string, args ...string) ([]byte, error) {
	cmd := spawn.Command(ctx, program, args...)
	if os.Getenv("XDG_RUNTIME_DIR") == "" {
		cmd.Env = append(os.Environ(), "XDG_RUNTIME_DIR=/run/user/"+strconv.Itoa(os.Getuid()))
	}
	var written bytes.Buffer
	cmd.Stdout, cmd.Stderr = &written, &written
	err := spawn.Run(cmd, "a command of the user's systemd manager")
	return written.Bytes(), err
}

// PeerServiceUnit returns the unit that runs the peer service of the lym at path lym, with env in its environment.
// env holds NAME=value entries, for what the user's systemd manager does not inherit from the operator's shell.
// It restarts the service however it ends, except with the one status of a service that is not to run:
// another one holds its lock, or the machine has not joined.
func PeerServiceUnit(lym string, env []string) Unit {
	return Unit{
		Name: netdirs.PeerServiceUnitName,
		Text: unitText("lym peer service", lym, []string{farmwire.FarmCommand, peerServiceMode}, env,
			"always", strconv.Itoa(RunningExit)),
	}
}

// OwnUserServerUnit returns the unit that runs the own-user farm server of the lym at path lym.
// The server gets env in its environment.
// env holds NAME=value entries, for what the user's systemd manager does not inherit from the operator's shell.
// It restarts a server that failed, except where another one runs or the machine fails a start probe.
func OwnUserServerUnit(lym string, env []string) Unit {
	return Unit{
		Name: netdirs.OwnFarmServerUnitName,
		Text: unitText("lym farm server", lym, OwnUserServeArgs(), env,
			"on-failure", strconv.Itoa(RunningExit)+" "+strconv.Itoa(farmwire.ProbeMachineExit)),
	}
}

// unitText returns the text of a unit that runs program with args from the user's login on.
// env holds its NAME=value entries.
// restart is its Restart= value, and finalExits the exit statuses that are never restarted.
func unitText(description, program string, args, env []string, restart, finalExits string) string {
	var environment strings.Builder
	for _, entry := range env {
		environment.WriteString("Environment=" + unitQuote(entry) + "\n")
	}
	return "[Unit]\nDescription=" + description + "\n\n" +
		"[Service]\n" + environment.String() +
		"ExecStart=" + unitQuote(program) + " " + strings.Join(args, " ") + "\n" +
		"Restart=" + restart + "\nRestartPreventExitStatus=" + finalExits + "\n\n" +
		"[Install]\nWantedBy=default.target\n"
}

// unitQuote returns word as one quoted word of a unit file's setting, with systemd's % specifiers escaped.
func unitQuote(word string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(word) + `"`
}

// Keep writes unit's file when it is missing or differs, and enables the unit when it is not enabled.
// It reports whether it changed anything.
func (u UserUnits) Keep(ctx context.Context, unit Unit) (bool, error) {
	changed := false
	path := filepath.Join(u.Dir, unit.Name)
	text, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("farmserve: read the unit file: %w", err)
	}
	if string(text) != unit.Text {
		if err := os.MkdirAll(u.Dir, 0o755); err != nil {
			return false, fmt.Errorf("farmserve: make the unit directory: %w", err)
		}
		if err := records.WriteFile(path, []byte(unit.Text), 0o644); err != nil {
			return false, fmt.Errorf("farmserve: write the unit file: %w", err)
		}
		if _, err := u.systemctl(ctx, "daemon-reload"); err != nil {
			return false, err
		}
		changed = true
	}
	state, err := u.State(ctx, unit.Name)
	if err != nil {
		return changed, err
	}
	if state.Enabled {
		return changed, nil
	}
	if _, err := u.systemctl(ctx, "enable", unit.Name); err != nil {
		return changed, err
	}
	return true, nil
}

// State returns what systemd knows of the unit name.
func (u UserUnits) State(ctx context.Context, name string) (UnitState, error) {
	output, err := u.systemctl(ctx, "show", "--property=LoadState,UnitFileState,ActiveState", name)
	if err != nil {
		return UnitState{}, err
	}
	return parseUnitState(output)
}

// Start starts the unit name.
// It returns once systemd started the unit's process, which may still fail after that.
func (u UserUnits) Start(ctx context.Context, name string) error {
	_, err := u.systemctl(ctx, "start", name)
	return err
}

// Restart stops the unit name and starts it again, and starts one that does not run.
func (u UserUnits) Restart(ctx context.Context, name string) error {
	_, err := u.systemctl(ctx, "restart", name)
	return err
}

// Disable disables the unit name, and with stop also stops it.
// A unit systemd has not loaded, and one there is nothing to change of, is left as it is.
func (u UserUnits) Disable(ctx context.Context, name string, stop bool) error {
	state, err := u.State(ctx, name)
	if err != nil {
		return err
	}
	if !state.Loaded || !state.Enabled && !(stop && state.Active) {
		return nil
	}
	args := []string{"disable"}
	if stop {
		args = append(args, "--now")
	}
	_, err = u.systemctl(ctx, append(args, name)...)
	return err
}

// systemctl runs `systemctl --user` with args and returns what it wrote.
// It returns ErrNoUserBus when the command could not reach the user manager's bus.
func (u UserUnits) systemctl(ctx context.Context, args ...string) ([]byte, error) {
	args = append([]string{"--user"}, args...)
	output, err := u.Run(ctx, "systemctl", args...)
	if err == nil {
		return output, nil
	}
	written := strings.TrimSpace(string(output))
	if strings.Contains(written, "Failed to connect to ") && strings.Contains(written, "bus") {
		return nil, fmt.Errorf("%w: %s", ErrNoUserBus, written)
	}
	return nil, fmt.Errorf("farmserve: systemctl %s: %w: %s", strings.Join(args, " "), err, written)
}

// KeepLinger makes systemd run user's units with no login, and reports whether it does.
// It reports false with no error when the machine refuses the change, which takes a root step there.
func (u UserUnits) KeepLinger(ctx context.Context, user string) (bool, error) {
	output, err := u.Run(ctx, "loginctl", "show-user", user, "--property=Linger")
	switch value := strings.TrimSpace(string(output)); {
	case err != nil && strings.Contains(value, noSessionAnswer):
		// loginctl knows no user who is neither logged in nor lingering, which enabling lingering ends.
	case err != nil:
		return false, fmt.Errorf("farmserve: read whether %s lingers: %w: %s", user, err, value)
	case value == "Linger=yes":
		return true, nil
	case value == "Linger=no":
	default:
		return false, fmt.Errorf("farmserve: read whether %s lingers: loginctl answered %q", user, value)
	}
	if _, err := u.Run(ctx, "loginctl", "enable-linger", user); err != nil {
		return false, ctx.Err()
	}
	return true, nil
}

// parseUnitState reads the Key=Value lines `systemctl show` writes of a unit's load, file and active states.
func parseUnitState(output []byte) (UnitState, error) {
	values := map[string]string{}
	for line := range strings.Lines(string(output)) {
		if key, value, ok := strings.Cut(strings.TrimSpace(line), "="); ok {
			values[key] = value
		}
	}
	for _, key := range []string{"LoadState", "UnitFileState", "ActiveState"} {
		if _, ok := values[key]; !ok {
			return UnitState{}, fmt.Errorf("farmserve: systemctl wrote no %s: %q", key, output)
		}
	}
	return UnitState{
		Loaded:  values["LoadState"] == "loaded",
		Enabled: values["UnitFileState"] == "enabled",
		Active:  values["ActiveState"] == "active",
	}, nil
}
