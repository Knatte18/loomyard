// modesownuser.go runs the farm server's serve and probe modes in own-user mode, as the operator's own user.

package farmserve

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

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/lymrelease"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
)

// exitRestart is the exit code of an own-user server that installed a release and ended to restart as its lym.
// Only the process that started that server reads it.
const exitRestart = 6

// runOwnUserMode runs the serve or probe mode over args in own-user mode.
// The first process starts a second one in namespaces of its own, which serves or probes, and takes its exit code.
// A server that ended to restart has the first process replaced by the installed lym under the same args.
func runOwnUserMode(host Host, args []string) int {
	opts, failStart, ok := serveOptions(host, args)
	if !ok {
		return exitUsage
	}
	if slices.Contains(args, OwnUserEnteredFlag) {
		return runOwnUserEntered(host, args[0], opts, failStart)
	}
	lym, err := host.Lym()
	if err != nil {
		return fail(exitFailure, "find the executable:", err)
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	code, err := EnterOwnUser(ctx, lym, args, opts.IDFiles)
	switch {
	case errors.Is(err, ErrMachineProbe):
		return fail(exitMachine, err)
	case err != nil:
		return fail(exitFailure, err)
	case code == exitRestart && ctx.Err() == nil:
		argv := append([]string{lym, farmwire.FarmCommand}, args...)
		return fail(exitFailure, "restart as the installed lym:", syscall.Exec(lym, argv, os.Environ()))
	}
	return code
}

// runOwnUserEntered runs mode, the serve or probe mode's word, over opts in the namespaces own-user mode started it in.
// failStart, when it names this lym's build id, fails the start probes.
func runOwnUserEntered(host Host, mode string, opts Options, failStart string) int {
	// First of all, since no id of this process reads right before.
	starterGone, err := AwaitOwnUserIDs()
	if err != nil {
		return fail(exitFailure, err)
	}
	// The operator's git configuration may name filters, hooks and templates, which no peer's tree is to pass through.
	if err := os.Setenv("GIT_CONFIG_GLOBAL", os.DevNull); err != nil {
		return fail(exitFailure, err)
	}
	if err := LimitCoreDumps(opts.StandIns); err != nil {
		return fail(exitFailure, err)
	}
	opts, err = ownUserOptions(host, opts)
	if err == nil {
		err = serveOwnUser(host, mode, opts, failStart, starterGone)
	}
	code := serveExitCode(serveExitFacts{err: err, ownUser: true})
	// A server that ended to restart has its error read by no one.
	if code == 0 || code == exitRestart {
		return code
	}
	return fail(code, err)
}

// ownUserOptions returns opts as own-user mode serves them for this user, with the mounts it needs made.
func ownUserOptions(host Host, opts Options) (Options, error) {
	account, err := user.Current()
	if err != nil {
		return opts, fmt.Errorf("find the operator's user: %w", err)
	}
	homes, err := OwnUserHomes(account.HomeDir)
	if err != nil {
		return opts, err
	}
	ids, err := opts.IDFiles.Read(account.Username, os.Getuid())
	if err != nil {
		return opts, err
	}
	dirs, err := host.Peers()
	if err != nil {
		return opts, err
	}
	lym, err := host.Lym()
	if err != nil {
		return opts, fmt.Errorf("find the executable: %w", err)
	}
	machine := lymrelease.Machine{
		Dirs: dirs.Release, Lym: lym, Home: account.HomeDir,
		Production: host.Production,
		ProbeBound: farmwire.UpdateProbeBound,
		Probe: func(ctx context.Context, binary string) (string, error) {
			return lymrelease.RunProbe(ctx, binary, farmwire.UpdateProbeBound)
		},
		TempDir: host.TempDir,
	}
	sizeRAMRoot := ownUserRAMRootSize(dirs, opts.Threads)
	ramRootMB, err := sizeRAMRoot()
	if err != nil {
		return opts, err
	}
	if err := MountOwnUser(dirs.State, ramRootMB); err != nil {
		return opts, err
	}
	own := OwnUser{Release: machine, Homes: homes, IDs: ids, Senders: ownUserSenders(dirs, account.HomeDir)}
	opts = opts.AsOwnUser(own, dirs.RecordPath())
	opts.SizeRAMRoot = sizeRAMRoot
	opts.StatusDir = filepath.Join(dirs.State, netdirs.OwnFarmStatusDirName)
	opts.BuildID, err = BuildID(opts.RunnerBinary)
	return opts, err
}

// ownUserRAMRootSize returns the reader of the size in MB an own-user server's RAM root is to have.
// The record at dirs and the machine's memory decide it, read anew at each call;
// threads sizes the slots while the record holds no peer.
func ownUserRAMRootSize(dirs peerengine.Dirs, threads int) func() (int64, error) {
	return func() (int64, error) {
		record, err := peerengine.ReadRecord(dirs)
		if err != nil {
			return 0, err
		}
		size, err := peerengine.SizeRAMRoot(dirs, record, threads)
		return size.MB, err
	}
}

// ownUserSenders returns the reader of the senders an own-user server logs in to:
// the peers of the record at dirs that the machine's farm role covers and that have a destination and no SSH link alone.
// A login names the operator's ssh config in home, or none when home holds no such file.
// The server's user namespace shows the files of /etc/ssh/ssh_config.d as owned by no known user, which ssh refuses,
// and a named config leaves the system's out.
func ownUserSenders(dirs peerengine.Dirs, home string) func() ([]Sender, error) {
	return func() ([]Sender, error) {
		record, err := peerengine.ReadRecord(dirs)
		if err != nil {
			return nil, err
		}
		config := "none"
		userConfig := filepath.Join(home, ".ssh", "config")
		if _, err := os.Stat(userConfig); err == nil {
			config = userConfig
		}
		options := []string{
			"-F", config,
			"-o", "ServerAliveInterval=" + strconv.Itoa(peerengine.SSHAliveSeconds),
			"-o", "ServerAliveCountMax=" + strconv.Itoa(peerengine.SSHAliveCount),
		}
		senders := make([]Sender, 0, len(record.Peers))
		for _, peer := range record.Peers {
			if !record.FarmsFor(peer.Name) || peer.SSHOnly() || peer.SSH == "" {
				continue
			}
			key := dirs.KeyPath(peer.Name)
			senders = append(senders, Sender{
				Name: peer.Name, Destination: peer.SSH,
				Command: func(ctx context.Context, words ...string) *exec.Cmd {
					return peerengine.SSHCommand(ctx, key, peer.SSH, options, words...)
				},
			})
		}
		return senders, nil
	}
}

// serveOwnUser serves over opts until a signal or the starter's end, which closes starterGone, ends it.
// In the probe mode it checks the binary and the machine instead and prints the handshake version.
func serveOwnUser(host Host, mode string, opts Options, failStart string, starterGone <-chan struct{}) error {
	probe := func() error {
		if failStart != "" && failStart == opts.BuildID {
			return fmt.Errorf("%w: -%s names this build", ErrMachineProbe, testFailStartFlag)
		}
		return ProbeMachine(opts)
	}
	if mode == probeMode {
		if err := errors.Join(SelfCheck(context.Background(), SelfCheckToken), probe()); err != nil {
			return err
		}
		fmt.Println(opts.HandshakeVersion)
		return nil
	}
	machine, err := host.Machine()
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
	opts.Ready = func() { fmt.Println(OwnUserReadyLine) }
	return Run(ctx, opts)
}
