// inside.go holds the hidden verbs of the supervisor, its launcher and a session's boot, and the area's choice of tmux.

package areacli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/areaengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/orchengine"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// The names of the hidden verbs and their flags, as the supervisor and a start spell them.
const (
	superviseVerb   = "supervise"
	execVerb        = "exec"
	bootSessionVerb = "boot-session"
	hubFlag         = "hub"
	supervisorFlag  = "supervisor"
)

const (
	// handedFD is the descriptor a starter hands its child: the supervisor's release pipe or the launcher's socket.
	handedFD = 3
	// releaseByte is what a start writes into the release pipe once the supervisor is in its scope.
	releaseByte = 1
)

// gitHost is the host whose git credential the area's helper answers, since lym works on GitHub repositories alone.
// It is a constant rather than a read of the hub's origin, which agents write.
const gitHost = "github.com"

// tmuxName is the tmux binary looked up on PATH when the area file names none.
const tmuxName = "tmux"

// superviseCmd returns the hidden `lym area supervise`.
func superviseCmd() *cobra.Command {
	var hubPath string
	cmd := verb(&cobra.Command{
		Use:   superviseVerb + " --" + hubFlag + " <hub>",
		Short: "run a hub's area supervisor",
		Long: `Runs the supervisor of the hub's area once its starter releases it through the
pipe it holds, and refuses without that pipe.`,
		Args: cobra.NoArgs,
	}, clihelp.AudienceInternal, func(ctx context.Context, out io.Writer, _ []string) int {
		if err := awaitRelease(); err != nil {
			return output.Err(out, err.Error())
		}
		if err := supervise(ctx, hubPath); err != nil {
			logger.Error("area: the supervisor failed", "hub", hubPath, "err", err)
			return output.Err(out, err.Error())
		}
		return 0
	})
	cmd.Flags().StringVar(&hubPath, hubFlag, "", "the hub's canonical root directory")
	_ = cmd.MarkFlagRequired(hubFlag)
	return cmd
}

// awaitRelease waits for the release byte on the pipe the starter handed this process.
func awaitRelease() error {
	const wayForward = "way forward: run `lym area start` from a host shell, which starts the supervisor"
	refused := errors.New("area: `lym area supervise` runs only under `lym area start`, which holds its release pipe; " + wayForward)
	pipe := os.NewFile(handedFD, "release")
	if pipe == nil {
		return refused
	}
	info, err := pipe.Stat()
	if err != nil || info.Mode()&os.ModeNamedPipe == 0 {
		return refused
	}
	defer pipe.Close()
	var released [1]byte
	if _, err := io.ReadFull(pipe, released[:]); err != nil || released[0] != releaseByte {
		return fmt.Errorf("area: the start that spawned this supervisor never released it: %v; %s", err, wayForward)
	}
	return nil
}

// supervise gathers the area of the hub at hubPath and runs its supervisor until no process of its tree is left.
func supervise(ctx context.Context, hubPath string) error {
	// The supervisor's log takes the rules it starts with, and every process it and its launcher start.
	logger.SetVerbosity(1)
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
	geom, err := hostGeometry(hubPath, file, grants)
	if err != nil {
		return err
	}
	areaRoot, err := lymtemp.OpenAreaRoot(hubPath)
	if err != nil {
		return fmt.Errorf("area: %w", err)
	}
	runDir, err := areaRoot.NewRun()
	if err != nil {
		return fmt.Errorf("area: create the area's run directory: %w", err)
	}
	binary, err := selfexec.LymBinary()
	if err != nil {
		return fmt.Errorf("area: find the running lym binary: %w", err)
	}
	stateHome, err := standalonestate.UserStateHome()
	if err != nil {
		return fmt.Errorf("area: the base of the per-user lym state directory does not resolve: %w; way forward: set HOME to an absolute path", err)
	}
	tmux, err := areaTmux(file)
	if err != nil {
		return err
	}
	cfg := areaengine.SuperviseConfig{
		HubRoot:  hubPath,
		HubKey:   p.hubKey,
		StateDir: p.stateDir,
		AreaRoot: geom.AreaRoot,
		Rules:    areaengine.Ruleset(geom, file),
		Env: areaengine.Env(os.Environ(), areaengine.EnvRoots{
			RunDirectory:     runDir,
			AreaRoot:         geom.AreaRoot,
			GoBuildCache:     geom.GoBuildCache,
			GoModCache:       geom.GoModCache,
			HubAreaDirectory: areaengine.HubAreaDir(hubPath),
			StateHome:        stateHome,
			GitHost:          gitHost,
			LymBinary:        binary,
			SSHAgentSocket:   geom.SSHAgentSocket,
			Path:             areaPathOf(grants, file, geom, os.Getenv(pathEnv)),
			KeptNames:        areaengine.KeptNames(grants),
			ShellRC:          shellRCOf(grants, hubPath),
		}),
		Tmux:        tmux,
		LymBinary:   binary,
		CreelRoot:   geom.CreelRoot,
		HubCreelDir: geom.HubCreelDir,
		Now:         time.Now,
	}
	wireSlackRelay(&cfg, binary, file.Shortname)
	wireHostExits(&cfg, file.PlacementMode())
	return areaengine.Supervise(ctx, cfg)
}

// areaTmux answers the tmux binary of an area: the one file names, else the one on PATH, never one hub config names.
func areaTmux(file areaengine.File) (string, error) {
	if file.Tmux != "" {
		return file.Tmux, nil
	}
	tmux, err := exec.LookPath(tmuxName)
	if err != nil {
		return "", fmt.Errorf("area: find tmux on PATH: %w; way forward: install tmux, or name it in the area file", err)
	}
	return tmux, nil
}

// execCmd returns the hidden `lym area exec`.
func execCmd() *cobra.Command {
	var supervisorPID int
	cmd := verb(&cobra.Command{
		Use:   execVerb + " --" + supervisorFlag + " <pid>",
		Short: "run the launcher every process of an area descends from",
		Long: `Restricts itself to the rules its supervisor sends and starts the processes the
supervisor asks for, over the socket pair the supervisor hands it, and refuses
without it.`,
		Args: cobra.NoArgs,
	}, clihelp.AudienceInternal, func(_ context.Context, out io.Writer, _ []string) int {
		conn, err := launcherSocket()
		if err != nil {
			return output.Err(out, err.Error())
		}
		if err := areaengine.ServeLauncher(conn, supervisorPID); err != nil {
			logger.Error("area: the launcher failed", "err", err)
			return output.Err(out, err.Error())
		}
		return 0
	})
	cmd.Flags().IntVar(&supervisorPID, supervisorFlag, 0, "the supervisor's process id")
	_ = cmd.MarkFlagRequired(supervisorFlag)
	return cmd
}

// launcherSocket answers the unix socket the supervisor handed this process, and refuses a descriptor that is none.
func launcherSocket() (*net.UnixConn, error) {
	refused := errors.New("area: `lym area exec` runs only under the area's supervisor, which hands it a socket; way forward: run `lym area start` from a host shell")
	handed := os.NewFile(handedFD, "launcher")
	if handed == nil {
		return nil, refused
	}
	conn, err := net.FileConn(handed)
	if err != nil {
		return nil, refused
	}
	// The connection holds a descriptor of its own.
	_ = handed.Close()
	socket, ok := conn.(*net.UnixConn)
	if !ok {
		_ = conn.Close()
		return nil, refused
	}
	return socket, nil
}

// bootSessionCmd returns the hidden `lym area boot-session`.
func bootSessionCmd() *cobra.Command {
	return verb(&cobra.Command{
		Use:   bootSessionVerb + " <worktree>",
		Short: "boot a worktree's session and the hub's watchdog inside an area",
		Long: `Boots the reed session of the worktree and the hub's watchdog when they are
missing. It runs only inside an area, where the supervisor's boot starts it.`,
		Args: cobra.ExactArgs(1),
	}, clihelp.AudienceInternal, func(_ context.Context, out io.Writer, args []string) int {
		if err := bootSession(args[0]); err != nil {
			return output.Err(out, err.Error())
		}
		return output.Ok(out, map[string]any{"worktree": args[0]})
	})
}

// bootSession boots the session of the worktree rooted at worktree, and the hub's watchdog.
func bootSession(worktree string) error {
	_, inside, err := areaengine.HostProc().Self()
	if err != nil {
		return err
	}
	if !inside {
		return errors.New("area: `lym area boot-session` runs only inside an area; way forward: run `lym reed attach` from a host shell")
	}
	location, err := lymcwd.ResolveWorktree(worktree)
	if err != nil {
		return fmt.Errorf("area: %w; way forward: run it for a worktree directly under the hub root", err)
	}
	if err := fabricengine.RequireDrivableWorktree(location); err != nil {
		return fmt.Errorf("area: a session boots only in a worktree of the hub: %w; way forward: boot the hub's prime or a task worktree", err)
	}
	cfg, err := reedengine.LoadConfig(fabricengine.ConfigDirs(location), "reed")
	if err != nil {
		return err
	}
	geom, err := hubgeom.ReedGeometry(location)
	if err != nil {
		return err
	}
	engine, err := shuttleengines.InProcessReed(cfg, geom, "lym area boot-session")
	if err != nil {
		return err
	}
	dirs := fabricengine.ConfigDirs(location)
	engine.SetRevival(shuttleengine.RevivalWrap(dirs, geom.WorktreeRoot, geom.AnchorPath, orchengine.RevivalFilter(dirs), hubgeom.TentAccounts(location)))
	if _, err := engine.EnsureSession(); err != nil {
		return err
	}
	// A test binary named as the watchdog would run its whole suite again.
	reedengine.SpawnWatchdog(location.HubPath, engine.TmuxPath(), engine.ShellPath(), testing.Testing())
	return nil
}
