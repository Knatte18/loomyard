// stop.go is `lym area stop`, which ends every process of a hub, inside its area and outside it.

package areacli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/runproc"
)

// The bounds of a stop's wait for the area's scopes to empty, which covers the user manager's own stop timeout.
const (
	scopeEmptyAttempts     = 1000
	scopeEmptyAttemptPause = 100 * time.Millisecond
)

// The bounds of a stop's wait for the tmux server outside the area to end once it is told to.
const (
	hostServerEndAttempts     = 100
	hostServerEndAttemptPause = 50 * time.Millisecond
)

// maxRecordBytes bounds the read of one run record, which agents write.
const maxRecordBytes = 1 << 20

// The roles a stop names the processes it ends without a record by.
const (
	unrecordedRole  = "unrecorded process of the hub"
	creelDaemonRole = "creel daemon"
)

// scopeSuffix ends the name of a systemd scope unit.
const scopeSuffix = ".scope"

// stopCmd returns `lym area stop`.
func stopCmd() *cobra.Command {
	return verb(&cobra.Command{
		Use:   "stop",
		Short: "end every process of the hub, in its area and outside it",
		Long: `Ends the processes the hub's run records name inside the area, stops every
scope of the area, then ends the hub's processes that run outside it and its
tmux server there. It works with the supervisor alive or dead, and leaves the
area file, so the area stays on.`,
		Args: cobra.NoArgs,
	}, clihelp.AudienceOperator, runStop)
}

// runStop stops the area of the area hub of the working directory.
func runStop(ctx context.Context, out io.Writer, _ []string) int {
	hubPath, ok := outsideAreaHub(ctx, out)
	if !ok {
		return 1
	}
	if err := stop(hubPath, os.Getpid()); err != nil {
		return output.Err(out, err.Error())
	}
	return output.Ok(out, map[string]any{"hub": hubPath})
}

// stop ends every process of the hub at hubPath, a canonical path, but callerPID and its ancestors.
// A failed step does not stop the later ones, and the error names every failed step.
func stop(hubPath string, callerPID int) error {
	p, err := placesOf(hubPath)
	if err != nil {
		return err
	}
	steps := []struct {
		name string
		run  func() error
	}{
		{"end the runs inside the area", func() error { return endAreaRuns(hubPath, p.hubKey, callerPID) }},
		{"stop the area's scopes", func() error { return stopAreaScopes(p.hubKey) }},
		{"end the hub's processes outside the area", func() error { return endOutsideProcesses(hubPath, p.hubKey, callerPID) }},
		{"stop the hub's tmux server outside the area", func() error { return killHostServer(p) }},
	}
	var failures []error
	for _, step := range steps {
		if err := step.run(); err != nil {
			failures = append(failures, fmt.Errorf("area: could not %s: %w", step.name, err))
		}
	}
	return errors.Join(failures...)
}

// endAreaRuns ends the processes the hub's run records name inside the area keyed hubKey.
// The supervisor, and the children it starts outside the area's filter, are inside no area and are left alone.
func endAreaRuns(hubPath, hubKey string, callerPID int) error {
	records, err := readRunRecords(hubPath)
	if err != nil {
		return err
	}
	admit := func(pid int) bool {
		key, inside, err := areaengine.HostProc().Area(pid)
		return err == nil && inside && key == hubKey
	}
	return endAdmitted(records, callerPID, admit)
}

// endAdmitted ends the records whose pid admit accepts, and the processes below them.
// Agents write the records.
// A record's process group is signalled only when its process leads that group and admit accepts every live member.
func endAdmitted(records []runproc.Record, callerPID int, admit func(pid int) bool) error {
	stats, err := proc.ListStats()
	if err != nil {
		return fmt.Errorf("read the processes: %w", err)
	}
	for i, record := range records {
		if record.PGID == 0 {
			continue
		}
		leads := record.PGID == record.PID && slices.ContainsFunc(stats, func(s proc.StatEntry) bool { return s.PID == record.PID && s.PGID == record.PID })
		foreign := slices.ContainsFunc(stats, func(s proc.StatEntry) bool { return s.PGID == record.PGID && !s.Zombie && !admit(s.PID) })
		if !leads || foreign {
			records[i].PGID = 0
		}
	}
	_, err = runproc.EndListed(records, callerPID, admit)
	return err
}

// readRunRecords reads every run record of the hub at hubPath without following a symbolic link.
// A directory or file that a link or anything but a regular file stands in for is skipped.
// A hub with no record directory has none.
func readRunRecords(hubPath string) ([]runproc.Record, error) {
	root, err := filepath.Rel(hubPath, fabriclayout.RunProcDir(hubPath))
	if err != nil {
		return nil, fmt.Errorf("name the run records under the hub: %w", err)
	}
	owners, err := readDirBeneath(hubPath, root)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		logger.Warn("area: the run records are not read", "hub", hubPath, "err", err)
		return nil, nil
	}
	var records []runproc.Record
	for _, owner := range owners {
		ownerDir := filepath.Join(root, owner.Name())
		entries, err := readDirBeneath(hubPath, ownerDir)
		if err != nil {
			logger.Warn("area: an owner's run records are not read", "dir", ownerDir, "err", err)
			continue
		}
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".json") {
				continue
			}
			record, err := readRecordBeneath(hubPath, filepath.Join(ownerDir, entry.Name()))
			if err != nil {
				logger.Warn("area: a run record is not read", "owner", owner.Name(), "file", entry.Name(), "err", err)
				continue
			}
			records = append(records, record)
		}
	}
	return records, nil
}

// readDirBeneath lists the directory rel under root, and fails on a link anywhere on rel.
func readDirBeneath(root, rel string) ([]os.DirEntry, error) {
	// A pipe planted at the path would otherwise hold the open until a writer comes.
	directory, err := areaengine.OpenBeneath(root, rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	return directory.ReadDir(-1)
}

// readRecordBeneath reads the run record in the regular file rel under root, and fails on a link anywhere on rel.
func readRecordBeneath(root, rel string) (runproc.Record, error) {
	file, err := areaengine.OpenBeneath(root, rel, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return runproc.Record{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return runproc.Record{}, err
	}
	if !info.Mode().IsRegular() {
		return runproc.Record{}, fmt.Errorf("%s is no regular file", file.Name())
	}
	data, err := io.ReadAll(io.LimitReader(file, maxRecordBytes))
	if err != nil {
		return runproc.Record{}, err
	}
	return runproc.DecodeRecord(data)
}

// stopAreaScopes stops every scope of the area keyed hubKey and waits until none holds a process.
func stopAreaScopes(hubKey string) error {
	const wayForward = "way forward: run `lym area stop` again from a desktop terminal, such as a Konsole window, whose session reaches the user bus"
	units, err := proc.UnitsWithPrefix(strings.TrimSuffix(areaengine.SupervisorScope(hubKey), scopeSuffix))
	if errors.Is(err, proc.ErrNoUserBus) {
		return fmt.Errorf("%w; %s", err, wayForward)
	}
	if err != nil {
		return err
	}
	var failures []error
	for _, unit := range units {
		if !areaengine.IsScopeOf(unit, hubKey) {
			continue
		}
		logger.Info("area: stop a scope", "unit", unit)
		if err := proc.StopScope(unit); err != nil {
			failures = append(failures, err)
		}
	}
	if err := errors.Join(failures...); err != nil {
		return err
	}
	for range scopeEmptyAttempts {
		held, err := areaengine.HostProc().ScopeHoldsProcess(hubKey)
		if err != nil || !held {
			return err
		}
		time.Sleep(scopeEmptyAttemptPause)
	}
	return errors.New("a scope of the area still holds a process; way forward: run `lym area stop` again")
}

// endOutsideProcesses ends the lym processes and the creel daemon of the hub at hubPath outside the area keyed hubKey.
// A process a run record names ends with the processes below it.
func endOutsideProcesses(hubPath, hubKey string, callerPID int) error {
	var failures []error
	pids, err := outsideLymProcesses(hubPath, hubKey, callerPID)
	if err != nil {
		failures = append(failures, err)
	}
	roles := map[int]string{}
	for _, pid := range pids {
		roles[pid] = unrecordedRole
	}
	daemon, err := creelDaemonPID(hubPath, callerPID)
	if err != nil {
		failures = append(failures, err)
	}
	if daemon != 0 {
		roles[daemon] = creelDaemonRole
	}
	// The start times are read before anything is signalled, so a reused pid is never taken for the process found.
	startTimes := map[int]string{}
	for pid := range roles {
		if startTime, ok := proc.StartTime(pid); ok {
			startTimes[pid] = startTime
		}
	}
	records, err := readRunRecords(hubPath)
	if err != nil {
		failures = append(failures, err)
	}
	named := slices.DeleteFunc(records, func(record runproc.Record) bool {
		startTime, found := startTimes[record.PID]
		return !found || startTime != record.StartTime
	})
	recorded := map[int]bool{}
	for _, record := range named {
		recorded[record.PID] = true
	}
	admit := func(pid int) bool {
		_, found := startTimes[pid]
		return found
	}
	if err := endAdmitted(named, callerPID, admit); err != nil {
		failures = append(failures, err)
	}
	for pid, startTime := range startTimes {
		if recorded[pid] {
			continue
		}
		if _, err := runproc.EndProcess(pid, startTime, roles[pid]); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// killHostServer stops the tmux server of the hub of p that runs outside the area, when one answers,
// and returns once its socket no longer answers.
func killHostServer(p places) error {
	socket := filepath.Join(hostTmuxDir(), p.hubKey)
	_, answers, err := areaengine.HostTmuxServer(socket)
	if err != nil || !answers {
		return err
	}
	// An area file that no longer loads must not keep the server alive, so it then names no tmux.
	file, loadErr := areaengine.LoadFile(p.areaFile())
	if loadErr != nil {
		file = areaengine.File{}
	}
	tmux, err := areaTmux(file)
	if err != nil {
		return err
	}
	cmd := exec.Command(tmux, "-S", socket, "kill-server")
	logger.Info("area: stop the tmux server outside the area", "argv", cmd.Args)
	out, err := cmd.CombinedOutput()
	logger.Info("area: tmux answered", "err", err)
	if err != nil {
		return fmt.Errorf("stop the tmux server on %s: %w: %s", socket, err, strings.TrimSpace(string(out)))
	}
	// kill-server returns before the server exits, and a start that finds the socket still answering refuses.
	for range hostServerEndAttempts {
		if _, answers, err := areaengine.HostTmuxServer(socket); err != nil || !answers {
			return err
		}
		time.Sleep(hostServerEndAttemptPause)
	}
	return fmt.Errorf("the tmux server on %s still answers after kill-server; way forward: run `lym area stop` again", socket)
}
