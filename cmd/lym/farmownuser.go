// farmownuser.go runs the farm server's serve and probe modes in own-user mode, as the operator's own user.

package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"os/user"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"

	"github.com/Knatte18/loomyard/internal/buildinfo"
	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/netstate"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/peerengine"
)

// farmExitRestart is the exit code of an own-user server that installed a release and ended to restart as its lym.
// Only the process that started that server reads it.
const farmExitRestart = 6

// farmNamesOwnUser reports whether args, a serve or probe command line, selects own-user mode.
func farmNamesOwnUser(args []string) bool {
	return slices.Contains(args, farmserve.OwnUserFlag)
}

// farmOwnUserCommand runs the serve or probe mode over args in own-user mode and ends the process.
// The first process starts a second one in namespaces of its own, which serves or probes, and takes its exit code.
// A server that ended to restart has the first process replaced by the installed lym under the same args.
func farmOwnUserCommand(args []string) {
	opts, failStart := farmServeOptions(args)
	if slices.Contains(args, farmserve.OwnUserEnteredFlag) {
		farmOwnUserEntered(args[0], opts, failStart)
		return
	}
	lym, err := selfexec.LymBinary()
	if err != nil {
		farmFail(farmExitFailure, "find the executable:", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	code, err := farmserve.EnterOwnUser(ctx, lym, args, opts.IDFiles)
	switch {
	case errors.Is(err, farmserve.ErrMachineProbe):
		farmFail(farmExitMachine, err)
	case err != nil:
		farmFail(farmExitFailure, err)
	case code == farmExitRestart && ctx.Err() == nil:
		argv := append([]string{lym, farmwire.FarmCommand}, args...)
		farmFail(farmExitFailure, "restart as the installed lym:", syscall.Exec(lym, argv, os.Environ()))
	}
	os.Exit(code)
}

// farmOwnUserEntered runs mode, the serve or probe mode's word, over opts in the namespaces own-user mode started it in.
// failStart, when it names this lym's build id, fails the start probes.
func farmOwnUserEntered(mode string, opts farmserve.Options, failStart string) {
	// First of all, since no id of this process reads right before.
	starterGone, err := farmserve.AwaitOwnUserIDs()
	if err != nil {
		farmFail(farmExitFailure, err)
	}
	// The operator's git configuration may name filters, hooks and templates, which no peer's tree is to pass through.
	if err := os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull); err != nil {
		farmFail(farmExitFailure, err)
	}
	if err := farmserve.LimitCoreDumps(opts.StandIns); err != nil {
		farmFail(farmExitFailure, err)
	}
	opts, err = farmOwnUserOptions(opts)
	if err == nil {
		err = farmOwnUserRun(mode, opts, failStart, starterGone)
	}
	switch {
	case err == nil:
	case errors.Is(err, farmserve.ErrRestart):
		os.Exit(farmExitRestart)
	case errors.Is(err, farmserve.ErrRunning):
		farmFail(farmserve.RunningExit, err)
	case errors.Is(err, farmserve.ErrMachineProbe):
		farmFail(farmExitMachine, err)
	case errors.Is(err, farmserve.ErrSelfCheck):
		farmFail(farmExitBinary, err)
	default:
		farmFail(farmExitFailure, err)
	}
}

// farmOwnUserOptions returns opts as own-user mode serves them for this user, with the mounts it needs made.
func farmOwnUserOptions(opts farmserve.Options) (farmserve.Options, error) {
	account, err := user.Current()
	if err != nil {
		return opts, fmt.Errorf("find the operator's user: %w", err)
	}
	homes, err := farmserve.OwnUserHomes(account.HomeDir)
	if err != nil {
		return opts, err
	}
	ids, err := opts.IDFiles.Read(account.Username, os.Getuid())
	if err != nil {
		return opts, err
	}
	dirs, err := netstate.PeerDirs()
	if err != nil {
		return opts, err
	}
	lym, err := selfexec.LymBinary()
	if err != nil {
		return opts, fmt.Errorf("find the executable: %w", err)
	}
	machine := lymrelease.Machine{
		Dirs: dirs.Release, Lym: lym, Home: account.HomeDir,
		Production: buildinfo.IsProduction(),
		ProbeBound: farmwire.UpdateProbeBound,
		Probe: func(ctx context.Context, binary string) (string, error) {
			return lymrelease.RunProbe(ctx, binary, farmwire.UpdateProbeBound)
		},
		TempDir: lymtemp.Dir,
	}
	if err := farmserve.MountOwnUser(dirs.State, lymdirs.FarmRAMRootSize); err != nil {
		return opts, err
	}
	own := farmserve.OwnUser{Release: machine, Homes: homes, IDs: ids, Senders: farmOwnUserSenders(dirs, account.HomeDir)}
	opts = opts.AsOwnUser(own, dirs.RecordPath())
	opts.StatusDir = filepath.Join(dirs.State, lymdirs.OwnFarmStatusDirName)
	opts.BuildID, err = farmserve.BuildID(opts.RunnerBinary)
	return opts, err
}

// farmOwnUserSenders returns the reader of the senders an own-user server logs in to: the peers of the record at dirs.
// A login names the operator's ssh config in home, or none when home holds no such file.
// The server's user namespace shows the files of /etc/ssh/ssh_config.d as owned by no known user, which ssh refuses,
// and a named config leaves the system's out.
func farmOwnUserSenders(dirs peerengine.Dirs, home string) func() ([]farmserve.Sender, error) {
	return func() ([]farmserve.Sender, error) {
		record, err := peerengine.ReadRecord(dirs)
		if err != nil {
			return nil, err
		}
		config := "none"
		if userConfig := filepath.Join(home, ".ssh", "config"); fileExists(userConfig) {
			config = userConfig
		}
		options := []string{
			"-F", config,
			"-o", "ServerAliveInterval=" + strconv.Itoa(peerengine.SSHAliveSeconds),
			"-o", "ServerAliveCountMax=" + strconv.Itoa(peerengine.SSHAliveCount),
		}
		senders := make([]farmserve.Sender, len(record.Peers))
		for i, peer := range record.Peers {
			key := dirs.KeyPath(peer.Name)
			senders[i] = farmserve.Sender{
				Name: peer.Name, Destination: peer.SSH,
				Command: func(ctx context.Context, words ...string) *exec.Cmd {
					return peerengine.SSHCommand(ctx, key, peer.SSH, options, words...)
				},
			}
		}
		return senders, nil
	}
}

// fileExists reports whether a file or directory is at path.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// farmOwnUserRun serves over opts until a signal or the starter's end, which closes starterGone, ends it.
// In the probe mode it checks the binary and the machine instead and prints the handshake version.
func farmOwnUserRun(mode string, opts farmserve.Options, failStart string, starterGone <-chan struct{}) error {
	probe := func() error {
		if failStart != "" && failStart == opts.BuildID {
			return fmt.Errorf("%w: -%s names this build", farmserve.ErrMachineProbe, farmTestFailStartFlag)
		}
		return farmserve.ProbeMachine(opts)
	}
	if mode == farmProbeMode {
		if err := errors.Join(farmserve.SelfCheck(context.Background(), farmserve.SelfCheckToken), probe()); err != nil {
			return err
		}
		fmt.Println(opts.HandshakeVersion)
		return nil
	}
	machine, err := machinename.Name()
	if err != nil {
		return err
	}
	signalled, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	ctx, cancel := context.WithCancel(signalled)
	defer cancel()
	go func() {
		<-starterGone
		cancel()
	}()
	// A server that restarted prints its line to a reader that is long gone, which would otherwise end it.
	// Notify, unlike Ignore, leaves the signal as it was for the processes this one starts.
	signal.Notify(make(chan os.Signal, 1), syscall.SIGPIPE)
	opts.Probe, opts.Machine, opts.Timing = probe, machine, farmwire.DefaultTiming()
	opts.Ready = func() { fmt.Println(farmserve.OwnUserReadyLine) }
	return farmserve.Run(ctx, opts)
}
