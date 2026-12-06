// Command lymfarm is the farm server: the program on the farm machine that holds a connection to each paired caller.
// It is a binary of its own, and is built with CGO_ENABLED=0 so it is static.
//
// `lymfarm serve` reads one pairing from stdin and serves every stored pairing until SIGINT or SIGTERM.
// The directory of its own executable is its install directory.
// It runs as the farm machine's unprivileged farm user.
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
// A caller of another build updates it.
// The server probes the caller's binary and puts it in place, keeping its own as the previous binary.
// It then restarts as the new binary with `-swapped`.
// `-swapped` starts a server that reads no pairing and serves the stored ones.
// When its start probes fail it puts the previous binary back and restarts as it.
//
// `lymfarm --probe` checks the binary and the machine without starting a server.
// It runs the handshake between a farm end and a caller end of this binary over a fixed test token.
// It then runs every start probe of the machine.
// It prints the handshake version alone on a line once both pass.
// It exits 5 when the binary fails its self-check, and 4, naming each cause, when the machine fails a start probe.
// It takes the serve mode's `-test-` flags, and `-test-self-check-mismatch`, which makes the self-check fail.
//
// `lymfarm run [flags] <run directory>` runs one attempt in that directory.
// It runs as the init of the PID namespace the server starts it in.
// Its flags, which the server writes, name the mount steps.
// It takes the mount steps and installs the run's seccomp filter.
// It then starts `lymfarm commands <run directory> <toolchain parent>` to run the attempt, and reaps every orphan.
// Its `-toolchain-parent` flag names that toolchain parent, which holds each language's toolchain directory.
// With `-probe` in place of the run directory it ends once the filter is installed: the start probes run it so.
// The commands process reads the request from stdin.
// It writes the commands' output to stdout and the result as JSON to file descriptor 3.
// Stdin that ends once the request is read ends the run, which then writes no result.
// Both modes exit 0 once the run is over, a failing command's run included, and 1 when they cannot run the request;
// `run` also exits 1 when a mount step or the filter fails.
//
// Every mode exits 2 on a command line it does not know.
//
// The serve and probe modes take `-slots <n>`, the run slots the server offers, which a start script passes.
// A count of 0 or less, or none, keeps two slots per 16 hardware threads, and at least one.
// A start that hands its pairing to a running server leaves that server's count as it is, unless it names more slots.
// So hubs that name different counts never replace each other's server: the larger count holds.
//
// The serve mode's `-test-` flags exist for tests alone.
// Tests run the server inside a user and mount namespace of their own.
// `-test-root <dir>` selects that mode, puts the RAM root at `<dir>/ram` and the toolchain parent at `<dir>/toolchains`.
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
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
)

// The modes of the program.
const (
	serveMode    = farmwire.ServeMode
	probeMode    = farmwire.ProbeMode
	runMode      = farmserve.RunnerMode
	commandsMode = farmserve.CommandsMode
)

// testRAMRootName is the RAM root's directory under the directory the test root flag names.
const testRAMRootName = "ram"

// testToolchainsName is the toolchain parent under the directory the test root flag names.
const testToolchainsName = "toolchains"

// testSelfCheckMismatchFlag is the probe mode's test-only flag that makes its handshake self-check fail.
const testSelfCheckMismatchFlag = "-test-self-check-mismatch"

// testBackoffFloor is the least wait the test-only backoff flag gives the dial loop.
const testBackoffFloor = time.Second

// testFailStartFlag is the serve mode's test-only flag that fails the start probes of the build it names.
const testFailStartFlag = "test-fail-start"

// resultDescriptor is the file descriptor the run and commands modes write their result to.
const resultDescriptor = 3

// The exit codes of the program past success.
const (
	exitFailure = 1
	exitUsage   = 2
	exitRunning = 3
	// exitMachine says the machine failed a start probe.
	exitMachine = farmwire.ProbeMachineExit
	// exitBinary says the binary failed its own self-check.
	exitBinary = farmwire.ProbeBinaryExit
)

func main() {
	args := os.Args[1:]
	switch {
	case len(args) > 0 && args[0] == serveMode:
		serveCommand(args)
	case len(args) > 0 && args[0] == probeMode:
		probeCommand(args)
	case len(args) > 1 && args[0] == runMode:
		initCommand(args)
	case len(args) == 3 && args[0] == commandsMode:
		commandsCommand(args[1], args[2])
	default:
		exitUnknown(args)
	}
}

// exitUnknown ends the program on a command line it does not know.
func exitUnknown(args []string) {
	fmt.Fprintf(os.Stderr, "lymfarm: unknown mode %q; way forward: run `lymfarm %s`, `lymfarm %s`, "+
		"`lymfarm %s <run directory>` or `lymfarm %s <run directory> <toolchain parent>`\n", args, serveMode, probeMode, runMode, commandsMode)
	os.Exit(exitUsage)
}

// serveCommand runs the serve mode over args, whose first element is the mode word.
func serveCommand(args []string) {
	opts, failStart := serveOptions(args)
	// Only the test-only mode may keep a lower hard limit: a production runner may not raise one in its user namespace,
	// so a server under one exits here with that cause instead of failing every runner.
	if err := farmserve.LimitCoreDumps(opts.StandIns); err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm:", err)
		os.Exit(exitFailure)
	}
	if err := serve(opts, failStart); err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm:", err)
		switch {
		case errors.Is(err, farmserve.ErrRunning):
			os.Exit(exitRunning)
		case errors.Is(err, farmserve.ErrMachineProbe):
			os.Exit(exitMachine)
		}
		os.Exit(exitFailure)
	}
}

// probeCommand runs the probe mode over args, whose first element is the mode's flag.
// It runs the handshake's self-check and then every start probe, and prints the handshake version once both pass.
func probeCommand(args []string) {
	// The flag is for tests: it hands the self-check a caller token that differs from the farm's, so the self-check fails.
	callerToken := bytes.Clone(farmserve.SelfCheckToken)
	if mismatch := slices.Index(args, testSelfCheckMismatchFlag); mismatch >= 0 {
		callerToken[0] ^= 0xff
		args = slices.Delete(slices.Clone(args), mismatch, mismatch+1)
	}
	opts, _ := serveOptions(args)
	if err := farmserve.SelfCheck(context.Background(), callerToken); err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm:", err)
		os.Exit(exitBinary)
	}
	executable, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm: find the executable:", err)
		os.Exit(exitBinary)
	}
	opts.RunnerBinary = executable
	if err := farmserve.ProbeMachine(opts); err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm:", err)
		os.Exit(exitMachine)
	}
	fmt.Println(opts.HandshakeVersion)
}

// serveOptions returns the options of a server from the flags in args, whose first element is the mode word or flag.
// It also returns the build id whose start probes the test-only flag fails, "" without the flag.
// It ends the program on a command line it does not know.
func serveOptions(args []string) (farmserve.Options, string) {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	// A start script passes the slot count and tests the rest, so no usage text lists them.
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
	failStart := flags.String(testFailStartFlag, "", "")
	swapped := flags.Bool(strings.TrimPrefix(farmwire.SwappedFlag, "-"), false, "")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		exitUnknown(args)
	}
	opts := farmserve.Options{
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
	}
	if *slots > 0 {
		opts.Slots, opts.NamedSlots = *slots, *slots
	}
	if *testBackoff > 0 {
		if *testBackoff < testBackoffFloor {
			fmt.Fprintf(os.Stderr, "lymfarm: -test-backoff %s is below the floor, so %s stands\n", *testBackoff, testBackoffFloor)
		}
		wait := max(*testBackoff, testBackoffFloor)
		opts.Backoff = farmserve.Backoff{First: wait, Max: wait}
	}
	if *testRoot != "" {
		opts.RAMRoot, opts.StandIns, opts.Steps = filepath.Join(*testRoot, testRAMRootName), true, testSteps
		opts.ToolchainParent = filepath.Join(*testRoot, testToolchainsName)
		if *testToolchains != "" {
			opts.ToolchainParent = *testToolchains
		}
		opts.SharedCaches = *testCaches
		if *testSize != "" {
			opts.RAMRootSize = *testSize
		}
		opts.CacheBoundMB = *testBound
	}
	return opts, *failStart
}

// initCommand runs the run mode over args, whose first element is the mode word.
func initCommand(args []string) {
	opts, err := farmserve.ParseRunnerArgs(args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm:", err)
		exitUnknown(args)
	}
	// Only the commands process, which gets it as its own descriptor 3, is to hold the descriptor.
	closeOnExec(resultDescriptor)
	opts.Input, opts.Output, opts.Result = os.Stdin, os.Stdout, os.NewFile(resultDescriptor, "result")
	code, err := farmserve.RunInit(opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm:", err)
		os.Exit(exitFailure)
	}
	os.Exit(code)
}

// commandsCommand runs the commands mode in the run directory runDir, with the toolchain directories under toolchains.
func commandsCommand(runDir, toolchains string) {
	// A command would otherwise inherit the descriptor, and so would every process it leaves behind.
	closeOnExec(resultDescriptor)
	if err := runAttempt(runDir, toolchains); err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm:", err)
		os.Exit(exitFailure)
	}
}

// runAttempt gives this process the HOME and TMPDIR of the run at runDir and runs the run's attempt.
// The attempt takes its toolchain distribution from the toolchain directories under toolchains.
func runAttempt(runDir, toolchains string) error {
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
		Result:          os.NewFile(resultDescriptor, "result"),
	})
}

// serve runs the serve mode of opts from the directory of this executable, which serves as its runner too.
// It refuses to start on a machine that fails a start probe, and otherwise runs until a signal ends it.
// A start that finds another server running hands it the pairing instead.
// failStart, when it names this executable's build id, fails the start probes.
func serve(opts farmserve.Options, failStart string) error {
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
			return fmt.Errorf("%w: -%s names this build", farmserve.ErrMachineProbe, testFailStartFlag)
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
