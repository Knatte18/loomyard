// start.go is `lym area start`: the checks a start passes, what it prepares, and the supervisor it spawns.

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
	"time"

	"github.com/Knatte18/tenter/tenter"
	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// The bounds of a start's wait on the supervisor it spawned.
const (
	// supervisorAttempts is how many times a start looks for the supervisor's record and socket.
	supervisorAttempts = 200
	// supervisorAttemptPause is the wait between two of those looks.
	supervisorAttemptPause = 50 * time.Millisecond
	// bootAnswerTimeout bounds the wait for a boot's answer, which covers the supervisor's own wait on the server.
	bootAnswerTimeout = 3 * time.Minute
)

const (
	// pathEnv names the host's search path, from which the area's PATH is built.
	pathEnv = "PATH"
	// supervisorLogName is the file in the area state directory that takes the supervisor's output.
	supervisorLogName = "supervisor.log"
	// privateDirMode is the mode of a directory a start creates outside the hub.
	privateDirMode = 0o700
)

// restartWayForward is the way past an area whose processes no supervisor answers for.
const restartWayForward = "way forward: run `lym area stop`, then `lym area start`, from a host shell"

// startCmd returns `lym area start`.
func startCmd() *cobra.Command {
	return verb(&cobra.Command{
		Use:   "start",
		Short: "boot the hub's area and its tmux server",
		Long: `Checks the area file and the kernel, then starts the area's supervisor in a
scope of its own and boots the hub's tmux server under the area. With a live
supervisor it only asks for the server.
It refuses while a scope of the area holds a process with no supervisor, and
while a process of the hub runs outside the area.`,
		Args: cobra.NoArgs,
	}, clihelp.AudienceOperator, runStart)
}

// runStart starts the area of the area hub of the working directory.
func runStart(ctx context.Context, out io.Writer, _ []string) int {
	hubPath, ok := outsideAreaHub(ctx, out)
	if !ok {
		return 1
	}
	if err := start(hubPath); err != nil {
		return output.Err(out, err.Error())
	}
	return output.Ok(out, map[string]any{"hub": hubPath})
}

// start boots the area of the hub at hubPath, a canonical path, or the server of a live supervisor.
// A refusal names the way forward.
func start(hubPath string) error {
	p, err := placesOf(hubPath)
	if err != nil {
		return err
	}
	file, err := loadAreaFile(p)
	if err != nil {
		return err
	}
	grants, err := areaengine.LoadGrants(p.grantsFile())
	if err != nil {
		return err
	}
	// The machine record exists before the geometry is gathered, so its read grant resolves.
	if len(areaengine.GrantsOf(grants, areaengine.GrantKindMachineID)) > 0 {
		if _, err := boardengine.EnsureIdentity(); err != nil {
			return fmt.Errorf("area: write this machine's id before the area starts: %w", err)
		}
	}
	// Each write grant's directory in the hub's area directory exists before the geometry is gathered, so it resolves.
	if err := makeAreaWriteDirs(hubPath, grants); err != nil {
		return err
	}
	geom, err := hostGeometry(hubPath, file, grants)
	if err != nil {
		return err
	}
	if err := checkStartInputs(geom, file, p); err != nil {
		return err
	}
	if err := tenter.CheckKernel(tenter.LandlockABI()); err != nil {
		return fmt.Errorf("area: this kernel cannot confine an area: %w", err)
	}
	if live, err := bootLiveSupervisor(p.stateDir); live || err != nil {
		return err
	}
	held, err := areaengine.HostProc().ScopeHoldsProcess(p.hubKey)
	if err != nil {
		return err
	}
	if held {
		return errors.New("area: a scope of the area still holds a process and no supervisor answers; " + restartWayForward)
	}
	outside, err := findOutside(hubPath, p.hubKey, os.Getpid())
	if err != nil {
		return err
	}
	if !outside.none() {
		return fmt.Errorf("area: the hub has processes outside the area: %s; %s", outside.describe(), restartWayForward)
	}
	if err := prepareStart(hubPath, file, grants, geom, p); err != nil {
		return err
	}
	pid, err := spawnSupervisor(hubPath, p)
	if err != nil {
		return err
	}
	return awaitSupervisor(p.stateDir, pid)
}

// makeAreaWriteDirs creates the directory of each write grant of grants in the area directory of the hub at hubPath.
// Each is left private to the user, one that already exists included, since it holds session state.
// It follows no symbolic link under the hub, since agents write there.
func makeAreaWriteDirs(hubPath string, grants map[string]areaengine.Grant) error {
	for _, dir := range areaengine.AreaWriteDirs(grants, areaengine.HubAreaDir(hubPath)) {
		relative, err := filepath.Rel(hubPath, dir)
		if err != nil {
			return fmt.Errorf("area: name the write grant's directory %s under the hub: %w", dir, err)
		}
		if err := mkdirPrivateBeneath(hubPath, relative); err != nil {
			return fmt.Errorf("area: create the write grant's directory %s: %w; way forward: remove the link or file on that path, then run `lym area start`", dir, err)
		}
	}
	return nil
}

// loadAreaFile reads the area file of p, and refuses an area hub that has none.
func loadAreaFile(p places) (areaengine.File, error) {
	if _, err := os.Stat(p.areaFile()); errors.Is(err, fs.ErrNotExist) {
		return areaengine.File{}, fmt.Errorf("area: the area file %s is gone while a scope of the area holds a process; way forward: run `lym area stop`, then `lym area init` and `lym area start`, from a host shell", p.areaFile())
	}
	return areaengine.LoadFile(p.areaFile())
}

// checkStartInputs refuses a local marketplace inside the hub, a write grant that reaches an input outside the area,
// and a row of the area file whose path does not exist.
func checkStartInputs(geom areaengine.Geometry, file areaengine.File, p places) error {
	m, err := gatherMachine()
	if err != nil {
		return err
	}
	// A marketplace inside the hub is also an input a write grant meets, and this refusal names its own way forward.
	if err := areaengine.CheckMarketplaces(geom.HubRoot, m.marketplaces); err != nil {
		return err
	}
	if err := areaengine.CheckWrites(geom, file); err != nil {
		return err
	}
	rows := []struct {
		key   string
		paths []string
	}{{"read", file.Read}, {"exec", file.Exec}, {"write", file.Write}, {"connect", file.Connect}}
	for _, row := range rows {
		for _, path := range row.paths {
			if _, err := os.Stat(path); err != nil {
				return fmt.Errorf("area: the %s row %s of the area file cannot be used: %w; way forward: create it, or drop the row from %s",
					row.key, path, err, p.areaFile())
			}
		}
	}
	return nil
}

// bootLiveSupervisor asks the recorded supervisor of stateDir to boot the server, and answers false when none is live.
func bootLiveSupervisor(stateDir string) (bool, error) {
	record, found, err := areaengine.ReadRecord(stateDir)
	if err != nil {
		return false, err
	}
	if !found || !proc.IsRunning(record.PID) {
		return false, nil
	}
	client, err := areaengine.Dial(stateDir)
	if err != nil {
		logger.Info("area: the recorded supervisor does not answer", "pid", record.PID, "err", err)
		return false, nil
	}
	return true, askBoot(client, "")
}

// askBoot asks the supervisor behind client for the area's tmux server, and closes client.
// A worktree that is not empty has its session and the hub's watchdog booted too.
func askBoot(client *areaengine.Client, worktree string) error {
	defer client.Close()
	answer, err := client.Call(areaengine.Request{Verb: areaengine.VerbBoot, Worktree: worktree, Timeout: bootAnswerTimeout})
	if err != nil {
		return err
	}
	if !answer.OK {
		return errors.New(answer.Refusal)
	}
	return nil
}

// prepareStart creates what the area's grants and readers need, opens the area root.
// It writes the area shell's rc file from the shell rc grant of grants, and records the hub in the area registry.
// It removes every socket left in the hub's creel directory, so the area starts with no outside daemon's socket in it.
func prepareStart(hubPath string, file areaengine.File, grants map[string]areaengine.Grant, geom areaengine.Geometry, p places) error {
	socket := hubgeom.CreelSocketPath(geom.HostTempRoot, file.Shortname, hubPath)
	const creelWayForward = "way forward: remove the directory, or give it to the user with mode 0700, then run `lym area start`"
	if err := hubgeom.MakeCreelSocketDir(socket); err != nil {
		return fmt.Errorf("area: %w; %s", err, creelWayForward)
	}
	if err := removeSockets(geom.HubCreelDir); err != nil {
		return fmt.Errorf("area: empty the creel directory %s: %w; %s", geom.HubCreelDir, err, creelWayForward)
	}
	for _, dir := range []string{geom.TokenDir, geom.SlackDir, geom.HubDir, geom.StrandIdentityDir} {
		if err := os.MkdirAll(dir, privateDirMode); err != nil {
			return fmt.Errorf("area: create the directory %s: %w", dir, err)
		}
	}
	for _, cache := range []string{geom.GoBuildCache, geom.GoModCache} {
		relative, err := filepath.Rel(hubPath, cache)
		if err != nil {
			return fmt.Errorf("area: name the cache %s under the hub: %w", cache, err)
		}
		if err := mkdirBeneath(hubPath, relative); err != nil {
			return fmt.Errorf("area: create the cache %s: %w; way forward: remove the link or file on that path, then run `lym area start`", cache, err)
		}
	}
	if err := writeShellRC(hubPath, grants, file, geom, p); err != nil {
		return err
	}
	records, err := hubregistry.Open(p.userStateDir)
	if err != nil {
		return err
	}
	// A read of the records takes each one's shared lock, which creates the lock file a reader inside the area opens.
	if _, err := records.Live(); err != nil {
		return err
	}
	if _, err := lymtemp.OpenAreaRoot(hubPath); err != nil {
		return fmt.Errorf("area: %w", err)
	}
	return records.RecordArea(hubregistry.Entry{
		HubPath:    hubPath,
		Shortname:  file.Shortname,
		Repository: file.Repository,
		SocketPath: socket,
		RecordedAt: time.Now().UTC(),
	})
}

// writeShellRC writes the area shell's rc file under the hub at hubPath from the first shell rc grant of grants.
// The file sets the PATH the area's environment takes.
// It writes nothing when grants hold no shell rc grant.
// It follows no symbolic link under the hub, since agents write it.
func writeShellRC(hubPath string, grants map[string]areaengine.Grant, file areaengine.File, geom areaengine.Geometry, p places) error {
	rcs := areaengine.GrantsOf(grants, areaengine.GrantKindShellRC)
	if len(rcs) == 0 {
		return nil
	}
	history, err := areaengine.ExpandGrantPath(rcs[0].History, grantPlaces(hubPath, p, geom))
	if err != nil {
		return fmt.Errorf("area: the shell rc grant's history file %w", err)
	}
	rcFile := areaengine.ShellRCFile(hubPath)
	relative, err := filepath.Rel(hubPath, rcFile)
	if err != nil {
		return fmt.Errorf("area: name the shell's rc file %s under the hub: %w", rcFile, err)
	}
	const wayForward = "way forward: remove the link or file on that path, then run `lym area start`"
	if err := mkdirBeneath(hubPath, filepath.Dir(relative)); err != nil {
		return fmt.Errorf("area: create the directory of the shell's rc file %s: %w; %s", rcFile, err, wayForward)
	}
	rc := areaengine.ShellRC(rcs[0].Prompt, history, areaPathOf(grants, file, geom, os.Getenv(pathEnv)))
	if err := replaceBeneath(hubPath, relative, []byte(rc), 0o644); err != nil {
		return fmt.Errorf("area: write the shell's rc file %s: %w; %s", rcFile, err, wayForward)
	}
	return nil
}

// spawnSupervisor starts `lym area supervise` detached, moves it into the supervisor's scope and then releases it,
// so no child of the supervisor starts outside that scope.
// It answers the supervisor's pid, and ends the child when no scope can be made.
func spawnSupervisor(hubPath string, p places) (int, error) {
	binary, err := selfexec.LymBinary()
	if err != nil {
		return 0, fmt.Errorf("area: find the running lym binary: %w", err)
	}
	if err := os.MkdirAll(p.stateDir, privateDirMode); err != nil {
		return 0, fmt.Errorf("area: create the area state directory %s: %w", p.stateDir, err)
	}
	log, err := os.OpenFile(filepath.Join(p.stateDir, supervisorLogName), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return 0, fmt.Errorf("area: open the supervisor's log: %w", err)
	}
	defer log.Close()
	released, release, err := os.Pipe()
	if err != nil {
		return 0, fmt.Errorf("area: create the supervisor's release pipe: %w", err)
	}
	defer release.Close()

	cmd := exec.Command(binary, groupName, superviseVerb, "--"+hubFlag, hubPath)
	cmd.Dir = p.stateDir
	cmd.Stdout, cmd.Stderr = log, log
	cmd.ExtraFiles = []*os.File{released}
	proc.Detach(cmd)
	logger.Info("area: spawn the supervisor", "argv", cmd.Args, "log", log.Name())
	err = cmd.Start()
	_ = released.Close()
	if err != nil {
		return 0, fmt.Errorf("area: start the supervisor %s: %w", binary, err)
	}
	proc.Reap(cmd)
	pid := cmd.Process.Pid
	if _, err := proc.StartScope(pid, areaengine.SupervisorScope(p.hubKey)); err != nil {
		killErr := cmd.Process.Kill()
		logger.Info("area: killed the supervisor, which got no scope", "pid", pid, "err", killErr)
		return 0, fmt.Errorf("area: no scope could be made for the supervisor: %w; way forward: run it from a desktop terminal, such as a Konsole window, whose session reaches the user bus", err)
	}
	if _, err := release.Write([]byte{releaseByte}); err != nil {
		return 0, fmt.Errorf("area: release the supervisor: %w; %s", err, restartWayForward)
	}
	return pid, nil
}

// awaitSupervisor waits for the supervisor pid to record itself and answer, then asks it to boot the server.
func awaitSupervisor(stateDir string, pid int) error {
	var lastErr error
	for range supervisorAttempts {
		record, found, err := areaengine.ReadRecord(stateDir)
		if err != nil {
			return err
		}
		if found && record.PID == pid {
			client, err := areaengine.Dial(stateDir)
			if err == nil {
				return askBoot(client, "")
			}
			lastErr = err
		}
		if !proc.IsRunning(pid) {
			break
		}
		time.Sleep(supervisorAttemptPause)
	}
	return fmt.Errorf("area: the supervisor never answered, and its log %s says why (last connect: %v); %s",
		filepath.Join(stateDir, supervisorLogName), lastErr, restartWayForward)
}
