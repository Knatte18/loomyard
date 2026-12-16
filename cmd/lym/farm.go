// farm.go runs the gate farm server's modes, `lym farm <mode>`, on the farm machine, ahead of the cobra root.

package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/peerengine"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// The farm server's modes, each the word after `lym farm`.
const (
	farmServeMode    = farmwire.ServeMode
	farmProbeMode    = farmwire.ProbeMode
	farmRunMode      = farmserve.RunnerMode
	farmCommandsMode = farmserve.CommandsMode
	farmEntryMode    = peerengine.FarmEntryMode
	farmWatchMode    = farmwire.WatchMode
)

// farmTestRAMRootName is the RAM root's directory under the directory the test root flag names.
const farmTestRAMRootName = "ram"

// farmTestStatusName is the status directory under the directory the test root flag names.
const farmTestStatusName = "status"

// farmTestToolchainsName is the toolchain parent under the directory the test root flag names.
const farmTestToolchainsName = "toolchains"

// farmTestSelfCheckMismatchFlag is the probe mode's test-only flag that makes its handshake self-check fail.
const farmTestSelfCheckMismatchFlag = "-test-self-check-mismatch"

// farmTestBackoffFloor is the least wait the test-only backoff flag gives the dial loop.
const farmTestBackoffFloor = time.Second

// farmTestFailStartFlag is the serve mode's test-only flag that fails the start probes of the build it names.
const farmTestFailStartFlag = "test-fail-start"

// farmResultDescriptor is the file descriptor the run and commands modes write their result to.
const farmResultDescriptor = 3

// The exit codes of the farm modes past success.
const (
	farmExitFailure = 1
	farmExitUsage   = 2
	farmExitRunning = farmserve.RunningExit
	// farmExitMachine says the machine failed a start probe.
	farmExitMachine = farmwire.ProbeMachineExit
	// farmExitBinary says the binary failed its own self-check.
	farmExitBinary = farmwire.ProbeBinaryExit
)

// farmModeArgs returns the farm mode words and flags args holds, and whether args names a farm mode.
// `lym farm <mode> ...` names one.
// So do the bare serve and probe modes, with no `farm` ahead of them.
// A farm server of the separate lymfarm program that lym replaced probes and restarts a lym it takes as an update so.
// A farm server of lym restarts in the bare serve form too, so a lymfarm binary it puts back still starts.
func farmModeArgs(args []string) ([]string, bool) {
	switch {
	case len(args) > 0 && args[0] == farmwire.FarmCommand:
		return args[1:], true
	case len(args) > 0 && (args[0] == farmServeMode || args[0] == farmProbeMode):
		return args, true
	}
	return nil, false
}

// runFarm runs the farm mode that args names, whose first element is the mode word, and ends the process.
// The modes run on the farm machine as its unprivileged farm user, and none of the cobra root's wiring runs for them.
// Their git runs without tenter's freeze verb, whatever tenter start the machine has registered.
//
// `lym farm serve` reads one pairing from stdin and serves every stored pairing until SIGINT or SIGTERM.
// The directory of its own executable is its install directory.
// It first sets its core file size to 1, soft and hard, so neither it nor any process it starts writes a core dump.
// It may not raise a hard limit, so a hard limit below 1 ends it with that cause.
// Only the test-only mode keeps such a limit, such as the 0 of a `ulimit -c 0` shell, as both limits instead.
// It then takes the install directory's lock.
// Holding it, it runs every start probe of the machine and refuses to start on one that fails, naming each cause:
// a server run as root fails one.
// Once its RAM root is ready it logs to a file there, and before that to its standard error.
// A start that finds the lock held hands its pairing to the running server and exits 0 once that server serves it.
// That server drains when it speaks another handshake version.
// It drains too when the start's -slots names more slots than it offers.
// The start then waits for it to exit and serves.
// It exits 3 when the running server's handoff socket does not answer.
// It exits 4 when the machine fails a start probe, and 1 on any other failure.
// It also exits 0 once it has drained for a later start.
// `-swapped` starts a server that reads no pairing and serves the stored ones.
// When its start probes fail it puts the previous binary back and restarts as it.
//
// `lym farm --probe` checks the binary and the machine without starting a server.
// It runs the handshake between a farm end and a caller end of this binary over a fixed test token.
// It then runs every start probe of the machine.
// It prints the handshake version alone on a line once both pass.
// It exits 5 when the binary fails its self-check, and 4, naming each cause, when the machine fails a start probe.
// It takes the serve mode's `-test-` flags, and `-test-self-check-mismatch`, which makes the self-check fail.
//
// Both take `-own-user`, which `lym machine start` passes: the operator's own user then serves the machine's peers.
// The process starts another in user and mount namespaces of its own, waits for it and exits as it does.
// That one reads no pairing and prints a line on its standard output once it serves the stored ones.
// It takes its directories from the per-user lym state directory.
// On a machine that cannot start a runner there as a subordinate id it exits 4, naming what to check.
// Where an own-user server runs already it exits 3.
// Once it installed a release a caller pushed and its runs drained, the first process restarts as the installed lym.
// The `-own-user-entered` flag marks the second process.
// `-test-subuid <path>` and `-test-subgid <path>` replace the files the operator's subordinate ids are read from.
//
// `lym farm run [flags] <run directory>` runs one attempt in that directory.
// It runs as the init of the PID namespace the server starts it in.
// Its flags, which the server writes, name the mount steps.
// It takes the mount steps and installs the run's seccomp filter.
// It then starts `lym farm commands <run directory> <toolchain parent>` to run the attempt, and reaps every orphan.
// Its `-toolchain-parent` flag names that toolchain parent, which holds each language's toolchain directory.
// With `-probe` in place of the run directory it ends once the filter is installed: the start probes run it so.
// The commands process reads the request from stdin.
// It writes the commands' output to stdout and the result as JSON to file descriptor 3.
// Stdin that ends once the request is read ends the run, which then writes no result.
// Both modes exit 0 once the run is over, a failing command's run included, and 1 when they cannot run the request;
// `run` also exits 1 when a mount step or the filter fails.
//
// `lym farm refuse-release [-previous] <cause>` records the release the install directory stores as refused for cause.
// The directory of its own executable is that install directory.
// With `-previous` the recorded earlier release then becomes the stored one; without it both are removed.
// It runs no start probe, so a binary whose probe failed still runs it.
// It exits 0 once the record is written, and 1 when it cannot write it.
//
// `lym farm entry <peer>` is the forced command of a peer's SSH login as the farm user.
// It serves the one command the session asked for, which it reads from SSH_ORIGINAL_COMMAND, and none else.
// Those are `forward`, `port <origin>`, `start` and `packages <name>…`.
// It takes the serve mode's `-test-` flags after the peer, and nothing of the asked command ever becomes a flag.
// It exits 1 with one line on stderr when the peer or the command is refused.
//
// `lym farm watch` shows in a terminal what this machine's farm server runs for its peers, one row per run.
// It reads the server's status record, in either serving mode, and runs until SIGINT or SIGTERM, when it exits 0.
// It redraws at most once a second, and less often while nothing runs.
//
// Every mode exits 2 on a command line it does not know.
//
// The serve and probe modes take `-slots <n>`, the run slots the server offers, which a start passes.
// A count of 0 or less, or none, keeps two slots per 16 hardware threads, and at least one.
// A start that hands its pairing to a running server leaves that server's count as it is, unless it names more slots.
// So hubs that name different counts never replace each other's server: the larger count holds.
//
// The serve mode's `-test-` flags exist for tests alone.
// Tests run the server inside a user and mount namespace of their own.
// `-test-root <dir>` selects that mode, puts the RAM root at `<dir>/ram` and the toolchain parent at `<dir>/toolchains`.
// It puts the status directory at `<dir>/status` too.
// The mode's runners bind each `-test-read-only` path onto itself, and keep a hard core file size limit below 1.
// Beside it `-test-toolchains <dir>` puts the toolchain parent at `<dir>`, which test servers of one test binary share.
// `-test-caches <dir>` keeps every language's caches in `<dir>` in the same way, and the RAM root links to each.
// `-test-size <size>` replaces the root's size.
// `-test-bound <MB>` replaces the bound on what the root's caches hold.
// `-test-mask <path>`, repeatable, replaces the runners' masked paths, which are none without it.
// `-test-read-only <path>`, repeatable, names a path each runner binds onto itself and remounts read-only.
// `-test-owned-copy <dir>`, repeatable, replaces the directories each runner covers with copies its user owns.
// They are none without it.
// `-test-swaps <path>`, `-test-mounts <path>` and `-test-wsl-conf <path>` replace the files the start probes read:
// the swap table, the mount table and the WSL settings.
// `-test-closed-port <address>` replaces the closed loopback port they connect to,
// and `-test-refuse-within <duration>` the bound on its refusal.
// `-test-handshake-version <n>` makes the server speak, and the probe print, handshake version n instead of its own.
// `-test-dpkg-status <path>` replaces the dpkg status file it reads the installed packages from.
// `-test-backoff <duration>` replaces the dial loop's backoff, its first wait and its ceiling alike.
// A positive duration below one second counts as one second, with a warning on standard error.
// `-test-fail-start <sha256>` fails the start probes of a server whose own build id it names.
// A broken update's start fails them the same way.
func runFarm(args []string) {
	// A farm runs git only on its own copies, which no tenter start can write,
	// and the freeze verb cannot run inside a runner's namespaces.
	gitexec.SkipFreeze()
	switch {
	case len(args) > 0 && (args[0] == farmServeMode || args[0] == farmProbeMode) && farmNamesOwnUser(args):
		farmOwnUserCommand(args)
	case len(args) > 0 && args[0] == farmServeMode:
		farmServeCommand(args)
	case len(args) > 0 && args[0] == farmProbeMode:
		farmProbeCommand(args)
	case len(args) > 1 && args[0] == farmRunMode:
		farmInitCommand(args)
	case len(args) == 3 && args[0] == farmCommandsMode:
		farmCommandsCommand(args[1], args[2])
	case len(args) > 1 && args[0] == farmwire.RefuseReleaseMode:
		farmRefuseReleaseCommand(args)
	case len(args) > 1 && args[0] == farmEntryMode:
		farmEntryCommand(args)
	case len(args) == 1 && args[0] == farmWatchMode:
		farmWatchCommand()
	default:
		farmExitUnknown(args)
	}
	os.Exit(0)
}

// farmEntryCommand runs the entry mode over args: the mode word, the peer and the serve mode's flags.
// It serves the command in SSH_ORIGINAL_COMMAND from the standard streams, and ends the process when it cannot.
func farmEntryCommand(args []string) {
	opts, _ := farmServeOptions(append([]string{args[0]}, args[2:]...))
	executable, err := os.Executable()
	if err != nil {
		farmFail(farmExitFailure, "find the executable:", err)
	}
	lym, err := selfexec.LymBinary()
	if err != nil {
		farmFail(farmExitFailure, err)
	}
	machine, err := machinename.Name()
	if err != nil {
		farmFail(farmExitFailure, err)
	}
	opts.InstallDir, opts.RunnerBinary, opts.Machine = filepath.Dir(executable), lym, machine
	if err := farmserve.RunEntry(opts, args[1], os.Getenv(peerengine.OriginalCommandEnv), os.Stdin, os.Stdout); err != nil {
		farmFail(farmExitFailure, err)
	}
}

// farmFail prints err as the farm modes' one line on stderr and exits with code.
func farmFail(code int, err ...any) {
	fmt.Fprintln(os.Stderr, append([]any{"lym farm:"}, err...)...)
	os.Exit(code)
}

// farmExitUnknown ends the process on a farm command line it does not know.
func farmExitUnknown(args []string) {
	fmt.Fprintf(os.Stderr, "lym farm: unknown mode %q; way forward: run `lym farm %s`, `lym farm %s`, "+
		"`lym farm %s <run directory>`, `lym farm %s <run directory> <toolchain parent>`, `lym farm %s [%s] <cause>`, `lym farm %s <peer>` or `lym farm %s`\n",
		args, farmServeMode, farmProbeMode, farmRunMode, farmCommandsMode, farmwire.RefuseReleaseMode, farmwire.RefusePreviousFlag,
		farmEntryMode, farmWatchMode)
	os.Exit(farmExitUsage)
}

// farmRefuseReleaseCommand runs the refuse mode over args: the mode word, an optional flag and the cause.
// It gives up the release stored beside this executable, and ends the process when it cannot.
func farmRefuseReleaseCommand(args []string) {
	promote := len(args) == 3 && args[1] == farmwire.RefusePreviousFlag
	if !promote && len(args) != 2 {
		farmExitUnknown(args)
	}
	executable, err := os.Executable()
	if err != nil {
		farmFail(farmExitFailure, "find the executable:", err)
	}
	if err := farmserve.RefuseStoredRelease(filepath.Dir(executable), args[len(args)-1], promote); err != nil {
		farmFail(farmExitFailure, err)
	}
}

// farmServeCommand runs the serve mode over args, whose first element is the mode word.
func farmServeCommand(args []string) {
	opts, failStart := farmServeOptions(args)
	// Only the test-only mode may keep a lower hard limit: a production runner may not raise one in its user namespace,
	// so a server under one exits here with that cause instead of failing every runner.
	if err := farmserve.LimitCoreDumps(opts.StandIns); err != nil {
		farmFail(farmExitFailure, err)
	}
	if err := farmServe(opts, failStart); err != nil {
		switch {
		case errors.Is(err, farmserve.ErrRunning):
			farmFail(farmExitRunning, err)
		case errors.Is(err, farmserve.ErrMachineProbe):
			farmFail(farmExitMachine, err)
		}
		farmFail(farmExitFailure, err)
	}
}

// farmProbeCommand runs the probe mode over args, whose first element is the mode's flag.
// It runs the handshake's self-check and then every start probe, and prints the handshake version once both pass.
func farmProbeCommand(args []string) {
	// The flag is for tests: it hands the self-check a caller token that differs from the farm's, so the self-check fails.
	callerToken := bytes.Clone(farmserve.SelfCheckToken)
	if mismatch := slices.Index(args, farmTestSelfCheckMismatchFlag); mismatch >= 0 {
		callerToken[0] ^= 0xff
		args = slices.Delete(slices.Clone(args), mismatch, mismatch+1)
	}
	opts, _ := farmServeOptions(args)
	if err := farmserve.SelfCheck(context.Background(), callerToken); err != nil {
		farmFail(farmExitBinary, err)
	}
	executable, err := os.Executable()
	if err != nil {
		farmFail(farmExitBinary, "find the executable:", err)
	}
	opts.RunnerBinary = executable
	if err := farmserve.ProbeMachine(opts); err != nil {
		farmFail(farmExitMachine, err)
	}
	fmt.Println(opts.HandshakeVersion)
}

// farmServeOptions returns the options of a server from the flags in args, whose first element is the mode word or flag.
// It also returns the build id whose start probes the test-only flag fails, "" without the flag.
// It ends the process on a command line it does not know.
func farmServeOptions(args []string) (farmserve.Options, string) {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	// A start passes the slot count and tests the rest, so no usage text lists them.
	flags.SetOutput(io.Discard)
	slots := flags.Int(strings.TrimPrefix(farmwire.SlotsFlag, "-"), 0, "")
	testRoot := flags.String("test-root", "", "")
	testToolchains := flags.String(strings.TrimPrefix(farmwire.TestToolchainsFlag, "-"), "", "")
	testCaches := flags.String(strings.TrimPrefix(farmwire.TestCachesFlag, "-"), "", "")
	testSize := flags.String("test-size", "", "")
	testBound := flags.Int64("test-bound", 0, "")
	var testSteps farmserve.MountSteps
	flags.Func("test-mask", "", func(path string) error {
		testSteps.Masks = append(testSteps.Masks, path)
		return nil
	})
	flags.Func("test-read-only", "", func(path string) error {
		testSteps.ReadOnly = append(testSteps.ReadOnly, path)
		return nil
	})
	flags.Func("test-owned-copy", "", func(dir string) error {
		testSteps.OwnedCopies = append(testSteps.OwnedCopies, dir)
		return nil
	})
	probes := farmserve.DefaultProbes()
	flags.StringVar(&probes.Swaps, "test-swaps", probes.Swaps, "")
	flags.StringVar(&probes.Mounts, "test-mounts", probes.Mounts, "")
	flags.StringVar(&probes.WSLConf, "test-wsl-conf", probes.WSLConf, "")
	flags.StringVar(&probes.ClosedPort, "test-closed-port", probes.ClosedPort, "")
	flags.DurationVar(&probes.RefuseWithin, "test-refuse-within", probes.RefuseWithin, "")
	handshakeVersion := flags.Int("test-handshake-version", farmwire.HandshakeVersion, "")
	dpkgStatus := flags.String("test-dpkg-status", "", "")
	testBackoff := flags.Duration("test-backoff", 0, "")
	testPolicy := flags.String("test-policy", "", "")
	testPolicyRecheck := flags.Duration("test-policy-recheck", 0, "")
	testHubsRecheck := flags.Duration("test-hubs-recheck", 0, "")
	failStart := flags.String(farmTestFailStartFlag, "", "")
	swapped := flags.Bool(strings.TrimPrefix(farmwire.SwappedFlag, "-"), false, "")
	// Read from the command line itself before the flags are parsed.
	flags.Bool(strings.TrimPrefix(farmserve.OwnUserFlag, "-"), false, "")
	flags.Bool(strings.TrimPrefix(farmserve.OwnUserEnteredFlag, "-"), false, "")
	var idFiles farmserve.IDFiles
	flags.StringVar(&idFiles.UIDs, "test-subuid", "", "")
	flags.StringVar(&idFiles.GIDs, "test-subgid", "", "")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		farmExitUnknown(args)
	}
	opts := farmserve.Options{
		StatusDir:        lymdirs.FarmStatusDir,
		RAMRoot:          lymdirs.FarmRAMRootDir,
		RAMRootSize:      lymdirs.FarmRAMRootSize,
		Slots:            farmserve.DefaultSlots(runtime.NumCPU()),
		Threads:          runtime.NumCPU(),
		Steps:            farmserve.DefaultMountSteps(),
		Probes:           probes,
		HandshakeVersion: *handshakeVersion,
		DpkgStatus:       *dpkgStatus,
		Args:             slices.Clone(args[1:]),
		Swapped:          *swapped,
		Backoff:          farmserve.DefaultBackoff(),
		IDFiles:          idFiles,
		PolicyFile:       filepath.Join(lymdirs.FarmPolicyDir, lymdirs.FarmPolicyFileName),
	}
	if *slots > 0 {
		opts.Slots, opts.NamedSlots = *slots, *slots
	}
	if *testBackoff > 0 {
		if *testBackoff < farmTestBackoffFloor {
			fmt.Fprintf(os.Stderr, "lym farm: -test-backoff %s is below the floor, so %s stands\n", *testBackoff, farmTestBackoffFloor)
		}
		wait := max(*testBackoff, farmTestBackoffFloor)
		opts.Backoff = farmserve.Backoff{First: wait, Max: wait}
	}
	if *testRoot != "" {
		opts.RAMRoot, opts.StandIns, opts.Steps = filepath.Join(*testRoot, farmTestRAMRootName), true, testSteps
		opts.StatusDir = filepath.Join(*testRoot, farmTestStatusName)
		opts.AnyLoopback = true
		opts.ToolchainParent = filepath.Join(*testRoot, farmTestToolchainsName)
		if *testToolchains != "" {
			opts.ToolchainParent = *testToolchains
		}
		opts.SharedCaches = *testCaches
		if *testSize != "" {
			opts.RAMRootSize = *testSize
		}
		opts.CacheBoundMB = *testBound
		// Honoured only beside -test-root: a start without it reads the operator's policy file whatever its argv says.
		if *testPolicy != "" {
			opts.PolicyFile = *testPolicy
		}
		opts.PolicyRecheck = *testPolicyRecheck
		opts.HubsRecheck = *testHubsRecheck
	}
	return opts, *failStart
}

// farmInitCommand runs the run mode over args, whose first element is the mode word.
func farmInitCommand(args []string) {
	opts, err := farmserve.ParseRunnerArgs(args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "lym farm:", err)
		farmExitUnknown(args)
	}
	// Only the commands process, which gets it as its own descriptor 3, is to hold the descriptor.
	closeOnExec(farmResultDescriptor)
	opts.Input, opts.Output, opts.Result = os.Stdin, os.Stdout, os.NewFile(farmResultDescriptor, "result")
	code, err := farmserve.RunInit(opts)
	if err != nil {
		farmFail(farmExitFailure, err)
	}
	os.Exit(code)
}

// farmCommandsCommand runs the commands mode in the run directory runDir.
// The run's toolchain directories lie under toolchains.
func farmCommandsCommand(runDir, toolchains string) {
	// A command would otherwise inherit the descriptor, and so would every process it leaves behind.
	closeOnExec(farmResultDescriptor)
	if err := farmRunAttempt(runDir, toolchains); err != nil {
		farmFail(farmExitFailure, err)
	}
}

// farmRunAttempt gives this process the HOME and TMPDIR of the run at runDir and runs the run's attempt.
// The attempt takes its toolchain distribution from the toolchain directories under toolchains.
func farmRunAttempt(runDir, toolchains string) error {
	home := filepath.Join(runDir, lymdirs.FarmRunHomeName)
	tmp := filepath.Join(runDir, lymdirs.FarmRunTmpName)
	// Set before anything asks for a temp directory, since the first such call fixes it for the process.
	if err := errors.Join(os.Setenv("HOME", home), os.Setenv("TMPDIR", tmp)); err != nil {
		return fmt.Errorf("set the run's environment: %w", err)
	}
	return farmserve.RunRunner(context.Background(), farmserve.RunnerOptions{
		RunDir:          runDir,
		Home:            home,
		Tmp:             tmp,
		ToolchainParent: toolchains,
		Input:           os.Stdin,
		Output:          os.Stdout,
		Result:          os.NewFile(farmResultDescriptor, "result"),
	})
}

// farmServe runs the serve mode of opts from the directory of this executable, which serves as its runner too.
// It refuses to start on a machine that fails a start probe, and otherwise runs until a signal ends it.
// A start that finds another server running hands it the pairing instead.
// failStart, when it names this executable's build id, fails the start probes.
func farmServe(opts farmserve.Options, failStart string) error {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find the executable: %w", err)
	}
	opts.RunnerBinary = executable
	buildID, err := farmserve.BuildID(executable)
	if err != nil {
		return fmt.Errorf("read the executable: %w", err)
	}
	probed := opts
	opts.Probe = func() error {
		if failStart != "" && failStart == buildID {
			return fmt.Errorf("%w: -%s names this build", farmserve.ErrMachineProbe, farmTestFailStartFlag)
		}
		return farmserve.ProbeMachine(probed)
	}
	opts.Notices = os.Stderr
	machine, err := machinename.Name()
	if err != nil {
		return err
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	opts.InstallDir = filepath.Dir(executable)
	opts.Pairing = os.Stdin
	opts.BuildID = buildID
	opts.Machine = machine
	opts.Timing = farmwire.DefaultTiming()
	return farmserve.Run(ctx, opts)
}
