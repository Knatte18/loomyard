// farmthrottle.go implements `lym gate farm throttle`, which holds a farm machine at one slot and a parallel of 2.
// The throttle is machine state in the farm machine's directory under the per-user lym state directory.
// The file also lists this machine's farm machines with whether each is paired with a hub.
// It keeps this machine's runs on a throttled one to one at a time, and renders the farm field of reed's status bar.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/farmcore"
	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/state"
)

const (
	// throttleSlots is how many runs this machine holds at once on a throttled farm machine.
	throttleSlots = 1
	// throttleParallel is the parallel, and the GOMAXPROCS a tier's env sets, of every run on a throttled farm machine.
	throttleParallel = 2
	// throttleDefaultFor is how long a throttle holds when `throttle on` names no duration.
	throttleDefaultFor = 4 * time.Hour
	// throttleForFlag is the flag of `throttle on` that names how long the throttle holds.
	throttleForFlag = "for"
)

// pairedFarmMachine is one farm machine that a hub on this machine paired with.
type pairedFarmMachine struct {
	// name is the farm machine's directory name, `<host>-<port>` of its SSH destination.
	name string
	// dir is that directory under the per-user lym state directory.
	dir string
}

// host returns the SSH host part of the farm machine's name.
func (m pairedFarmMachine) host() string {
	if at := strings.LastIndex(m.name, "-"); at >= 0 {
		return m.name[:at]
	}
	return m.name
}

// port returns the SSH port part of the farm machine's name.
func (m pairedFarmMachine) port() string {
	return m.name[strings.LastIndex(m.name, "-")+1:]
}

// listPairedFarmMachines returns, by name, each farm machine whose directory under stateDir holds a farm machine record.
func listPairedFarmMachines(stateDir string) ([]pairedFarmMachine, error) {
	root := filepath.Join(stateDir, lymdirs.FarmMachinesDirName)
	entries, err := os.ReadDir(root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the paired farm machines in %s: %w", root, err)
	}
	var machines []pairedFarmMachine
	for _, entry := range entries {
		dir := filepath.Join(root, entry.Name())
		if _, err := os.Stat(filepath.Join(dir, lymdirs.FarmMachineRecordName)); entry.IsDir() && err == nil {
			machines = append(machines, pairedFarmMachine{name: entry.Name(), dir: dir})
		}
	}
	return machines, nil
}

// machineNames returns the names of machines, joined for a message.
func machineNames(machines []pairedFarmMachine) string {
	names := make([]string, len(machines))
	for i, machine := range machines {
		names[i] = machine.name
	}
	return strings.Join(names, ", ")
}

// pickFarmMachine returns the machine of machines that name names.
// name matches a machine's name, or its SSH host when no other machine has that host.
// An empty name picks the one machine there is.
// Failing that it picks the one machine of hubMachines, the farm machines the hub the verb runs in is paired with.
func pickFarmMachine(machines []pairedFarmMachine, name string, hubMachines []pairedFarmMachine) (pairedFarmMachine, error) {
	if len(machines) == 0 {
		return pairedFarmMachine{}, fmt.Errorf("no farm machine is paired with this machine; way forward: run `lym gate farm pair --%s ssh://%s@<farm machine>:2222` from a hub's prime",
			sshFlag, lymdirs.FarmUserName)
	}
	if name == "" {
		switch {
		case len(machines) == 1:
			return machines[0], nil
		case len(hubMachines) == 1:
			return hubMachines[0], nil
		}
		return pairedFarmMachine{}, fmt.Errorf("%d farm machines are paired with this machine: %s; way forward: name one of them", len(machines), machineNames(machines))
	}
	var matches []pairedFarmMachine
	for _, machine := range machines {
		if machine.name == name {
			return machine, nil
		}
		if machine.host() == farmMachineDirChars.ReplaceAllString(name, "_") {
			matches = append(matches, machine)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return pairedFarmMachine{}, fmt.Errorf("no paired farm machine is named %q; way forward: name one of %s", name, machineNames(machines))
	}
	return pairedFarmMachine{}, fmt.Errorf("several paired farm machines have the SSH host %q; way forward: name one of %s", name, machineNames(matches))
}

// hubFarmMachines returns the machines of machines whose record lists the hub at hubPath among its paired hubs.
// A record that cannot be read lists no hub.
func hubFarmMachines(machines []pairedFarmMachine, hubPath string) []pairedFarmMachine {
	var paired []pairedFarmMachine
	for _, machine := range machines {
		listed, err := machine.listsHub(hubPath)
		if err != nil {
			logger.Debug("gate farm: a farm machine record cannot be read, so it lists no hub", "machine", machine.name, "err", err)
			continue
		}
		if listed {
			paired = append(paired, machine)
		}
	}
	return paired
}

// listsHub reports whether the machine's record lists the hub at hubPath among its paired hubs.
func (m pairedFarmMachine) listsHub(hubPath string) (bool, error) {
	path := filepath.Join(m.dir, lymdirs.FarmMachineRecordName)
	record, _, err := state.ReadJSON[farmMachine](path, path+".lock")
	if err != nil {
		return false, err
	}
	_, listed := record.Packages[hubPath]
	return listed, nil
}

// FarmMachine is one farm machine paired with this machine, with whether it is paired with one hub.
type FarmMachine struct {
	// Name is the name `lym gate farm throttle status` lists, the SSH host and port joined by a dash.
	Name string
	// Dir is the machine's directory under the per-user lym state directory.
	Dir string
	// SSHHost and SSHPort are the host and port of the machine's name.
	SSHHost string
	SSHPort string
	// PairedWithHub reports that the machine's record lists the hub.
	PairedWithHub bool
	// RecordCause is why the machine's record does not read, and empty when it reads.
	RecordCause string
}

// FarmMachines returns every farm machine under stateDir, by name.
// Each says whether it is paired with the hub at hubPath.
// A machine whose record does not read carries the cause and is not paired.
// The list is empty when no farm machine is paired with this machine.
func FarmMachines(stateDir, hubPath string) ([]FarmMachine, error) {
	machines, err := listPairedFarmMachines(stateDir)
	if err != nil {
		return nil, err
	}
	listed := make([]FarmMachine, 0, len(machines))
	for _, machine := range machines {
		row := FarmMachine{Name: machine.name, Dir: machine.dir, SSHHost: machine.host(), SSHPort: machine.port()}
		if row.PairedWithHub, err = machine.listsHub(hubPath); err != nil {
			row.RecordCause = strings.ReplaceAll(err.Error(), "\n", " ")
		}
		listed = append(listed, row)
	}
	return listed, nil
}

// activeThrottle is a throttle that holds over a hub's farm runs: its farm machine and when it ends.
// The zero activeThrottle is no throttle.
type activeThrottle struct {
	machine pairedFarmMachine
	until   time.Time
}

// on reports whether t is a throttle at all.
func (t activeThrottle) on() bool {
	return t.machine.dir != ""
}

// throttleOf returns the first throttle of paired, the farm machines a hub is paired with, that holds at now.
// A machine whose throttle record cannot be read is passed over, and its error is returned beside the others' throttle.
func throttleOf(paired []pairedFarmMachine, now time.Time) (activeThrottle, error) {
	var unread []error
	for _, machine := range paired {
		throttle, err := gateslot.ReadFarmThrottle(machine.dir)
		if err != nil {
			unread = append(unread, fmt.Errorf("the farm machine %s: %w", machine.name, err))
			continue
		}
		if throttle.On(now) {
			return activeThrottle{machine: machine, until: throttle.Until}, errors.Join(unread...)
		}
	}
	return activeThrottle{}, errors.Join(unread...)
}

// reachedAt reports whether the machine is the farm machine that destination, an SSH destination, names.
// A record that names the destination it was last paired at matches by user, host and port.
// A record from before the destination was kept matches by its name, the host and port joined by a dash.
// A record that cannot be read matches none.
// A destination whose host ssh resolves to another name than it is written with matches no record of the second kind.
func (m pairedFarmMachine) reachedAt(destination string) bool {
	want, parsed := farmcore.ParseDestination(destination)
	if !parsed {
		return false
	}
	path := filepath.Join(m.dir, lymdirs.FarmMachineRecordName)
	record, _, err := state.ReadJSON[farmMachine](path, path+".lock")
	if err != nil {
		logger.Debug("gate farm: a farm machine record cannot be read, so it names no peer's destination", "machine", m.name, "err", err)
		return false
	}
	if record.SSH != "" {
		got, parsed := farmcore.ParseDestination(record.SSH)
		return parsed && got == want
	}
	return m.name == farmMachineDirChars.ReplaceAllString(want.Host, "_")+"-"+want.Port
}

// hubThrottle returns the throttle that holds at now over the farm machine at destination, for the hub at hubPath.
// It reads the records under stateDir, and returns none when no machine the hub is paired with is at destination.
func hubThrottle(stateDir, hubPath, destination string, now time.Time) (activeThrottle, error) {
	machines, err := listPairedFarmMachines(stateDir)
	if err != nil {
		return activeThrottle{}, err
	}
	named := slices.DeleteFunc(hubFarmMachines(machines, hubPath), func(machine pairedFarmMachine) bool { return !machine.reachedAt(destination) })
	return throttleOf(named, now)
}

// farmThrottle returns the throttle the call's farm runs on the live peer named peer are under now.
// A record that cannot be read counts as no throttle, and the call warns of it once.
// A peer that serves as its own user is under none, and so is a peer the call does not list.
// Such a peer writes no farm machine record to throttle.
func (e *execution) farmThrottle(peer string) activeThrottle {
	at := slices.IndexFunc(e.peer.Live, func(live farmcore.PeerEntry) bool { return live.Name == peer })
	if at < 0 || e.peer.Live[at].OwnUser {
		return activeThrottle{}
	}
	stateDir, err := standalonestate.UserStateDir()
	var throttle activeThrottle
	if err == nil {
		throttle, err = hubThrottle(stateDir, e.location.HubPath, e.peer.Live[at].Destination, time.Now())
	}
	if err != nil {
		e.throttleWarning.Do(func() {
			logger.Warn("gate test: could not read a farm machine's throttle, so it counts as none", "cause", err)
		})
	}
	return throttle
}

// holdThrottleSlot takes this machine's one slot on the throttled farm machine whose directory is dir.
// Waiting runs take the slot in the order their lock tries win it, not by the farm queue's priority.
// A run waiting on the lock is in no farm queue report, so the machine choice of other runs does not count it.
// It tries the slot's lock once each every, while ctx lasts and holds reports the throttle still on.
// It returns no lock and no error once the throttle ends first, since the run then needs no slot of this machine's.
// A cancelled ctx returns its error.
func holdThrottleSlot(ctx context.Context, dir string, holds func() bool, every time.Duration) (*lock.FileLock, error) {
	path := filepath.Join(dir, lymdirs.FarmThrottleSlotLockName)
	ticker := time.NewTicker(every)
	defer ticker.Stop()
	for {
		held, acquired, err := lock.TryAcquireWriteLock(path)
		switch {
		case err != nil:
			return nil, fmt.Errorf("take this machine's slot on the throttled farm machine: %w", err)
		case acquired:
			return held, nil
		case !holds():
			return nil, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
		}
	}
}

// throttledLease is a farm lease that also holds this machine's one slot on a throttled farm machine.
type throttledLease struct {
	farmLease
	// release gives up the lease and then the slot, once.
	release func() error
}

// Release implements farmLease, giving the throttled farm machine's slot up with the lease.
func (l throttledLease) Release() error {
	return l.release()
}

// requestFarmLease asks leaser for the slots request names.
// Under throttle it first waits for this machine's one slot on the throttled farm machine, trying it once each every.
// The lease then holds that slot until it is released.
func requestFarmLease(ctx context.Context, leaser farmLeaser, request farmwire.LeaseRequest, throttle activeThrottle, every time.Duration) (farmLease, error) {
	if !throttle.on() {
		return leaser.Request(ctx, request)
	}
	// A record that cannot be read keeps the throttle, so the wait never ends on a write in progress.
	holds := func() bool {
		current, err := gateslot.ReadFarmThrottle(throttle.machine.dir)
		return err != nil || current.On(time.Now())
	}
	slot, err := holdThrottleSlot(ctx, throttle.machine.dir, holds, every)
	if err != nil {
		return nil, err
	}
	if slot == nil {
		return leaser.Request(ctx, request)
	}
	logger.Info("gate test: holding this machine's one slot on the throttled farm machine", "machine", throttle.machine.name, "tier", request.Tier)
	lease, err := leaser.Request(ctx, request)
	if err != nil {
		if releaseErr := slot.Release(); releaseErr != nil {
			logger.Warn("gate test: could not give up the throttled farm machine's slot", "cause", releaseErr)
		}
		return nil, err
	}
	return throttledLease{farmLease: lease, release: sync.OnceValue(func() error {
		return errors.Join(lease.Release(), slot.Release())
	})}, nil
}

// throttleEnd renders until as the bar and the verbs show a throttle's end:
// its local time of day, with the weekday when it is not on now's day.
func throttleEnd(until, now time.Time) string {
	until, now = until.Local(), now.Local()
	if until.Year() == now.Year() && until.YearDay() == now.YearDay() {
		return until.Format("15:04")
	}
	return until.Format("Mon 15:04")
}

// The states the farm field of reed's status bar shows of a hub's farm.
const (
	farmBarUp = "up"
	// farmBarIdle is a farm whose listener does not run, which the hub's next gate call starts.
	farmBarIdle = "idle"
	// farmBarDown is a farm that takes no run, or whose state cannot be read.
	farmBarDown = "down"
)

// farmBarState returns the state of a hub's farm from its listener's record, liveness and read error.
// The farm is up while any peer's farm takes runs.
func farmBarState(record farmlisten.State, live bool, readErr error) string {
	switch {
	case readErr != nil:
		return farmBarDown
	case !live && record.BindCause == "":
		return farmBarIdle
	case record.HubDownReason(live) != "":
		return farmBarDown
	}
	return farmBarUp
}

// farmBarText returns the farm field of reed's status bar.
// It says farmState, then gateHost, the hub's beam.gate_host, which is empty when unread.
// A throttle that holds follows, with its end.
func farmBarText(farmState, gateHost string, throttle activeThrottle, now time.Time) string {
	parts := []string{"farm " + farmState}
	if gateHost != "" {
		parts = append(parts, gateHost)
	}
	if throttle.on() {
		parts = append(parts, reedengine.FarmThrottledWord+" to "+throttleEnd(throttle.until, now))
	}
	return strings.Join(parts, " · ")
}

// FarmBarLine returns the farm field of reed's status bar for the hub at hubPath at now.
// It is empty for a hub that no farm machine on this machine is paired with and whose listener names no peer.
// Such a hub draws no field.
// A peer that dials in writes no farm machine record.
// So a listener that names a peer draws the field with no throttle part.
// The field says whether a farm is connected to the hub's listener, the prime's beam.gate_host,
// and the throttle of the hub's farm machine with its end while one holds.
// A part that cannot be read is left out or reads as down, logged at Debug, since the bar is display only.
// Reed's watchdog computes it and pushes it into the bar, so a redraw starts no process.
func FarmBarLine(hubPath string, now time.Time) string {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		logger.Debug("gate farm: the per-user lym state directory is unknown, so the bar shows no farm field", "err", err)
		return ""
	}
	machines, err := listPairedFarmMachines(stateDir)
	if err != nil {
		logger.Debug("gate farm: the paired farm machines cannot be listed, so the bar shows no farm field", "err", err)
		return ""
	}
	paired := hubFarmMachines(machines, hubPath)
	record, live, listenerErr := readListener(farmlisten.NewPaths(fabriclayout.HubScratchDir(hubPath)))
	if len(paired) == 0 && (listenerErr != nil || record.Peer == "") {
		return ""
	}
	throttle, err := throttleOf(paired, now)
	if err != nil {
		logger.Debug("gate farm: a farm machine's throttle cannot be read, so the bar counts it as none", "hub", hubPath, "err", err)
	}
	if listenerErr != nil {
		logger.Debug("gate farm: the farm listener's state cannot be read, so the bar shows the farm down", "hub", hubPath, "err", listenerErr)
	}
	return farmBarText(farmBarState(record, live, listenerErr), primeGateHost(hubPath), throttle, now)
}

// primeGateHost returns the beam.gate_host of the prime of the hub at hubPath, empty when it cannot be read.
func primeGateHost(hubPath string) string {
	bolt, err := lymcwd.ResolveWorktree(fabriclayout.BoltDir(hubPath))
	var prime *lymcwd.Location
	if err == nil {
		prime, err = hubgeom.PrimeWithoutGit(bolt)
	}
	host := ""
	if err == nil {
		host, err = lookupGateHost(prime)
	}
	if err != nil {
		logger.Debug("gate farm: the prime's gate host cannot be read, so the bar's farm field leaves it out", "hub", hubPath, "err", err)
	}
	return host
}

// throttleClick names the reed status bar a click ran a throttle verb from; the zero throttleClick is a terminal's call.
type throttleClick struct {
	socket, tmux, client string
}

// farmThrottleStatusVerb is the leaf of `lym gate farm throttle` that lists each paired farm machine's throttle.
const farmThrottleStatusVerb = "status"

// farmThrottleCmd builds the `lym gate farm throttle` group and its on, off and status leaves.
func farmThrottleCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   reedengine.FarmThrottleVerb,
		Short: "hold a farm machine at one slot and a parallel of 2 for a while",
		Long: `A throttle holds a farm machine at one run slot and a parallel of 2 for every tier this machine sends there, from every hub on this machine.
It is machine state under the per-user lym state directory, never a config edit, so ending it leaves no config behind.
While no throttle is on, ` + keyName(gateslot.FarmSlotsKey) + ` and ` + keyName(gateslot.FarmTierParallelKey) + ` apply.
` + "`lym gate farm throttle on`" + ` sets one, ` + "`lym gate farm throttle off`" + ` ends it,
and ` + "`lym gate farm throttle status`" + ` lists each paired farm machine's.`,
		// ArbitraryArgs lets a mistyped subcommand reach GroupRunE, which names it.
		Args: cobra.ArbitraryArgs,
		RunE: clihelp.GroupRunE,
	}
	status := &cobra.Command{
		Use:         farmThrottleStatusVerb,
		Short:       "show each paired farm machine's throttle",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `status prints, for each farm machine this machine is paired with, whether a throttle is on and when it ends.
A machine whose throttle record cannot be read is listed with the cause and the way forward instead.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), runFarmThrottleStatus(cmd.OutOrStdout()))
			return nil
		},
	}
	cmd.AddCommand(farmThrottleSetCmd(true), farmThrottleSetCmd(false), status)
	return cmd
}

// farmThrottleSetCmd builds `lym gate farm throttle on` when on holds, and `lym gate farm throttle off` otherwise.
func farmThrottleSetCmd(on bool) *cobra.Command {
	var duration time.Duration
	var click throttleClick
	verb, short := reedengine.FarmThrottleOffVerb, "end a farm machine's throttle"
	long := `off ends the throttle of the farm machine named, so the gate config's ` + keyName(gateslot.FarmSlotsKey) + ` and ` +
		keyName(gateslot.FarmTierParallelKey) + ` apply again to the runs placed after it.`
	if on {
		verb, short = reedengine.FarmThrottleOnVerb, "hold a farm machine at one slot and a parallel of 2 for a while"
		long = `on holds the farm machine named at one run slot and a parallel of 2 for every tier this machine sends there,
from every hub on this machine, until --for runs out or ` + "`lym gate farm throttle off`" + ` ends it.
A run already on the farm keeps its settings; the runs placed after it wait for this machine's one slot there.
A gate call placed while the throttle is on says so in its placement record and its summary line.`
	}
	cmd := &cobra.Command{
		Use:         verb + " [<farm-machine>]",
		Short:       short,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: long + `
The farm machine is named as ` + "`lym gate farm throttle status`" + ` lists it, or by its SSH host.
With one farm machine paired the name may be left out, and inside a hub paired with one it names that hub's.
A click on the farm field of reed's status bar runs this verb, and shows its outcome there.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			name := ""
			if len(args) == 1 {
				name = args[0]
			}
			if !on {
				duration = 0
			}
			clihelp.SetExit(cmd.Context(), runFarmThrottleSet(cmd.Context(), cmd.OutOrStdout(), name, on, duration, click))
			return nil
		},
	}
	if on {
		cmd.Flags().DurationVar(&duration, throttleForFlag, throttleDefaultFor, "how long the throttle holds")
	}
	cmd.Flags().StringVar(&click.socket, "socket", "", "socket path of the tmux server whose bar was clicked")
	cmd.Flags().StringVar(&click.tmux, "tmux", "", "path of the tmux binary")
	cmd.Flags().StringVar(&click.client, "client", "", "the clicking tmux client")
	for _, flag := range []string{"socket", "tmux", "client"} {
		// A flag name that cobra does not know is the only error, and the lines above register each.
		if err := cmd.Flags().MarkHidden(flag); err != nil {
			panic(err)
		}
	}
	return cmd
}

// runFarmThrottleStatus prints each paired farm machine's throttle, and returns the verb's exit code.
func runFarmThrottleStatus(out io.Writer) int {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate farm throttle: the per-user lym state directory is unknown: %v; way forward: set %s to an absolute path", err, standalonestate.StateHomeEnv))
	}
	machines, err := farmThrottles(stateDir, time.Now())
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate farm throttle: %v; way forward: re-run the same command", err))
	}
	return output.Ok(out, map[string]any{"machines": machines})
}

// farmThrottles returns each farm machine paired under stateDir with whether a throttle holds at now and its end.
// A machine whose throttle record cannot be read carries an error with the cause and the way forward instead.
func farmThrottles(stateDir string, now time.Time) ([]map[string]any, error) {
	machines, err := listPairedFarmMachines(stateDir)
	if err != nil {
		return nil, err
	}
	listed := []map[string]any{}
	for _, machine := range machines {
		throttle, err := gateslot.ReadFarmThrottle(machine.dir)
		if err != nil {
			listed = append(listed, map[string]any{"machine": machine.name, "error": fmt.Sprintf("%v; way forward: run `lym gate farm %s %s %s`, which rewrites the record",
				err, reedengine.FarmThrottleVerb, reedengine.FarmThrottleOffVerb, machine.name)})
			continue
		}
		entry := map[string]any{"machine": machine.name, "throttled": throttle.On(now)}
		if throttle.On(now) {
			entry["until"] = throttle.Until.Format(time.RFC3339)
		}
		listed = append(listed, entry)
	}
	return listed, nil
}

// setFarmThrottle sets the throttle of the farm machine paired under stateDir that name names to end at until.
// An until not after now ends it.
// hubPath is the hub the verb runs in, empty outside every hub, whose farm machine an empty name picks.
// It returns the machine it set.
func setFarmThrottle(stateDir, hubPath, name string, until time.Time) (pairedFarmMachine, error) {
	machines, err := listPairedFarmMachines(stateDir)
	if err != nil {
		return pairedFarmMachine{}, err
	}
	var hubMachines []pairedFarmMachine
	if hubPath != "" {
		hubMachines = hubFarmMachines(machines, hubPath)
	}
	machine, err := pickFarmMachine(machines, name, hubMachines)
	if err != nil {
		return pairedFarmMachine{}, err
	}
	path := gateslot.FarmThrottlePath(machine.dir)
	if err := state.WriteJSON(path, path+".lock", gateslot.FarmThrottle{Until: until}); err != nil {
		return pairedFarmMachine{}, fmt.Errorf("write the throttle of the farm machine %s: %w; way forward: re-run the same command", machine.name, err)
	}
	return machine, nil
}

// runFarmThrottleSet turns on the throttle of the farm machine name names for duration, and returns the verb's exit code.
// With on false it ends the throttle instead.
// A change that succeeds asks every hub paired with the machine to refresh its status bar.
// A run from a click on reed's status bar also shows the outcome on the clicking client's bar.
func runFarmThrottleSet(ctx context.Context, out io.Writer, name string, on bool, duration time.Duration, click throttleClick) int {
	hubPath := ""
	if cwd, err := lymcwd.CwdFrom(ctx); err == nil {
		if location, inHub, err := resolveHub(cwd); err == nil && inHub {
			hubPath = location.HubPath
		}
	}
	now := time.Now()
	machine, err := applyFarmThrottle(hubPath, name, on, duration, now)
	if err == nil {
		requestPairedBarRefreshes(machine)
	}
	if click.socket != "" {
		message := "lym: the farm machine " + machine.name + " is no longer throttled"
		if on {
			message = fmt.Sprintf("lym: the farm machine %s is held at %d slot and -p=%d until %s", machine.name, throttleSlots, throttleParallel, throttleEnd(now.Add(duration), now))
		}
		if err != nil {
			logger.Warn("gate farm throttle: a click on the farm field failed", "err", err)
			message = "lym: " + err.Error()
		}
		reedengine.ShowToggleOutcome(click.tmux, click.socket, click.client, message)
	}
	if err != nil {
		return output.Err(out, "gate farm throttle: "+err.Error())
	}
	fields := map[string]any{"machine": machine.name, "throttled": on}
	if on {
		fields["until"], fields["slots"], fields["parallel"] = now.Add(duration).Format(time.RFC3339), throttleSlots, throttleParallel
	}
	return output.Ok(out, fields)
}

// requestPairedBarRefreshes asks every hub paired with machine to refresh its status bar.
// A record that cannot be read names no hub.
func requestPairedBarRefreshes(machine pairedFarmMachine) {
	path := filepath.Join(machine.dir, lymdirs.FarmMachineRecordName)
	record, _, err := state.ReadJSON[farmMachine](path, path+".lock")
	if err != nil {
		logger.Debug("gate farm: a farm machine record cannot be read, so no hub's bar is refreshed", "path", path, "err", err)
		return
	}
	for hub := range record.Packages {
		reedengine.RequestBarRefresh(hub)
	}
}

// applyFarmThrottle sets the throttle runFarmThrottleSet asks for, from now, in the per-user lym state directory.
func applyFarmThrottle(hubPath, name string, on bool, duration time.Duration, now time.Time) (pairedFarmMachine, error) {
	if on && duration <= 0 {
		return pairedFarmMachine{}, fmt.Errorf("--%s %s is no positive duration; way forward: pass one such as --%s 2h", throttleForFlag, duration, throttleForFlag)
	}
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return pairedFarmMachine{}, fmt.Errorf("the per-user lym state directory is unknown: %v; way forward: set %s to an absolute path", err, standalonestate.StateHomeEnv)
	}
	until := time.Time{}
	if on {
		until = now.Add(duration)
	}
	return setFarmThrottle(stateDir, hubPath, name, until)
}
