// modes.go runs the farm server's command line modes, `lym farm <mode>`, for the program that hands in its facts.

package farmserve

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

	"github.com/Knatte18/lymnet/farmjob"
	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/peerservice"
	"github.com/Knatte18/lymnet/tailnet"
)

// The mode words past those of the runner, each the word after `lym farm`.
const (
	serveMode = farmwire.ServeMode
	probeMode = farmwire.ProbeMode
	entryMode = peerengine.FarmEntryMode
	keysMode  = peerengine.FarmKeysMode
)

// testRAMRootName is the RAM root's directory under the directory the test root flag names.
const testRAMRootName = "ram"

// testStatusName is the status directory under the directory the test root flag names.
const testStatusName = "status"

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

// The exit codes of the modes past success.
const (
	exitFailure = 1
	exitUsage   = 2
	// exitMachine says the machine failed a start probe.
	exitMachine = farmwire.ProbeMachineExit
	// exitBinary says the binary failed its own self-check.
	exitBinary = farmwire.ProbeBinaryExit
)

// Host is what the program that serves the farm modes hands in.
// A mode calls a function of it only when it needs that fact.
// A runner's processes run where the program's own files are masked.
type Host struct {
	// Jobs runs the commands of a run and tends the prebuilt binaries it keeps.
	Jobs farmjob.Jobs
	// Languages are the facts of the languages the farm runs.
	Languages farmlang.Table
	// Floors are the oldest git and tmux a Provision admits.
	Floors ToolFloors
	// Production says the program is a production build, which the release check of own-user mode goes by.
	Production bool
	// HubFacts reads the hubs this machine serves, which the peer service names to its peers.
	// The peer service mode fails when it is nil.
	HubFacts peerservice.HubFacts
	// Mail is the mail between the orchs of this machine and those of its peers, which the peer service's links carry.
	// Nil carries none.
	Mail peerservice.MachineMail
	// Lym returns the program's path.
	Lym func() (string, error)
	// Machine returns the machine's name.
	Machine func() (string, error)
	// Peers returns the directories of the machine's peer link.
	Peers func() (peerengine.Dirs, error)
	// TempDir returns the process's temp directory.
	TempDir func() (string, error)
}

// ModeArgs returns the farm mode words and flags args holds, and whether args names a farm mode.
// `lym farm <mode> ...` names one.
// So do the bare serve and probe modes, with no `farm` ahead of them.
// A farm server of the separate lymfarm program that lym replaced probes and restarts a lym it takes as an update so.
// A farm server of lym restarts in the bare serve form too, so a lymfarm binary it puts back still starts.
func ModeArgs(args []string) ([]string, bool) {
	switch {
	case len(args) > 0 && args[0] == farmwire.FarmCommand:
		return args[1:], true
	case len(args) > 0 && (args[0] == serveMode || args[0] == probeMode):
		return args, true
	}
	return nil, false
}

// RunMode runs the farm mode that args names, whose first element is the mode word, and returns the exit code.
// The modes run on the farm machine as its unprivileged farm user.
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
// `lym farm entry <peer>` is what the farm user's login runs for a peer's SSH session.
// It serves the one command the session asked for, which it reads from SSH_ORIGINAL_COMMAND, and none else.
// Those are `forward`, `port <origin>`, `start` and `packages <name>…`.
// It takes the serve mode's `-test-` flags after the peer, and nothing of the asked command ever becomes a flag.
// It exits 1 with one line on stderr when the peer or the command is refused.
//
// `lym farm keys <user>` is what sshd runs, as the farm user, for the authorized keys of a user who logs in.
// For the farm user it prints one line for each peer the policy names, and for any other user nothing.
// It takes the serve mode's `-test-` flags after the user, writes nothing and starts no process.
// It exits 0 once it printed, a missing policy file included.
// Run as root, or over a policy it cannot read or render, it exits 1 with one line on stderr.
// sshd reads that as no keys.
//
// `lym farm peer-service` keeps the policy file in step with the peer record until SIGINT or SIGTERM, and then exits 0.
// It runs discovery beside that, runs as the operator's user and holds a lock in the peers directory while it runs.
// It exits 3 when another peer service holds that lock, and 1 when it cannot start.
// Once it installed a release a peer pushed, the process replaces itself with the installed lym under the same args.
// Its `-test-listen <host:port>` and `-test-peer <host:port>` flags, given together, exist for tests alone:
// discovery listens and dials on those loopback addresses in place of the tailnet's.
// There is no farm user, no WSL and a policy file under the state directory.
// `-test-recheck <duration>`, at least a second, caps each wait of discovery.
// A test address that is not loopback exits 2.
//
// `lym farm tailnet-feed` reads one `tailscale status --json` of the Windows host from stdin.
// It keeps that status for the peer service of a WSL distribution.
// It takes no argument. It exits 1 when it refuses what it read, which leaves the earlier status, or cannot write it.
//
// `lym farm watch` shows in a terminal whether this machine's farm server runs and which peers are connected to it.
// It also shows what that server runs for them, one row per run.
// It reads the server's status record, in either serving mode, and runs until SIGINT or SIGTERM, when it exits 0.
// It redraws at most once a second, and less often while nothing runs.
// Its `-window` flag is for the window that holds WSL up: the first line then also says that closing it stops the farm.
// The program draws that view itself, so RunMode does not serve it.
//
// Every mode exits 2 on a command line it does not know.
//
// The server's pool of run slots is its policy's, resized as the policy changes.
// The serve and probe modes take `-slots <n>` and ignore it, since a server of an earlier build passes it on a restart.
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
// These flags replace the files the start probes read.
// They are `-test-swaps <path>` for the swap table and `-test-mounts <path>` for the mount table.
// `-test-wsl-conf <path>` is for the WSL settings, and `-test-kernel-release <path>` for the kernel's release.
// `-test-wsl-interop <path>` is for the WSLInterop file.
// `-test-closed-port <address>` replaces the closed loopback port they connect to,
// and `-test-refuse-within <duration>` the bound on its refusal.
// `-test-handshake-version <n>` makes the server speak, and the probe print, handshake version n instead of its own.
// `-test-dpkg-status <path>` replaces the dpkg status file it reads the installed packages from.
// `-test-backoff <duration>` replaces the dial loop's backoff, its first wait and its ceiling alike.
// A positive duration below one second counts as one second, with a warning on standard error.
// `-test-fail-start <sha256>` fails the start probes of a server whose own build id it names.
// A broken update's start fails them the same way.
func RunMode(host Host, args []string) int {
	UseLanguages(host.Languages)
	switch {
	case len(args) > 0 && (args[0] == serveMode || args[0] == probeMode) && slices.Contains(args, OwnUserFlag):
		return runOwnUserMode(host, args)
	case len(args) > 0 && args[0] == serveMode:
		return runServeMode(host, args)
	case len(args) > 0 && args[0] == probeMode:
		return runProbeMode(host, args)
	case len(args) > 1 && args[0] == RunnerMode:
		return runInitMode(args)
	case len(args) == 3 && args[0] == CommandsMode:
		return runCommandsMode(host, args[1], args[2])
	case len(args) > 1 && args[0] == farmwire.RefuseReleaseMode:
		return runRefuseReleaseMode(args)
	case len(args) > 1 && args[0] == entryMode:
		return runEntryMode(host, args)
	case len(args) > 1 && args[0] == keysMode:
		return runKeysMode(host, args)
	case len(args) > 0 && args[0] == peerServiceMode:
		return runPeerServiceMode(host, args)
	case len(args) == 1 && args[0] == peerengine.TailnetFeedMode:
		return runTailnetFeedMode(host, args)
	default:
		return refuseUnknownMode(args)
	}
}

// fail prints err as the modes' one line on stderr and returns code.
func fail(code int, err ...any) int {
	fmt.Fprintln(os.Stderr, append([]any{"lym farm:"}, err...)...)
	return code
}

// refuseUnknownMode prints the refusal of a command line no mode knows and returns its exit code.
func refuseUnknownMode(args []string) int {
	fmt.Fprintf(os.Stderr, "lym farm: unknown mode %q; way forward: run `lym farm %s`, `lym farm %s`, "+
		"`lym farm %s <run directory>`, `lym farm %s <run directory> <toolchain parent>`, `lym farm %s [%s] <cause>`, "+
		"`lym farm %s <peer>`, `lym farm %s <user>`, `lym farm %s`, `lym farm %s` or `lym farm %s [%s]`; "+
		"the -test-listen, -test-peer and -test-recheck flags of `lym farm peer-service` exist for tests alone, "+
		"as the serve mode's -test- flags do\n",
		args, serveMode, probeMode, RunnerMode, CommandsMode, farmwire.RefuseReleaseMode, farmwire.RefusePreviousFlag,
		entryMode, keysMode, peerServiceMode, peerengine.TailnetFeedMode, peerengine.FarmWatchMode, peerengine.FarmWindowFlag)
	return exitUsage
}

// runTailnetFeedMode runs the status feed mode over args, the mode word alone: it keeps the status on stdin.
func runTailnetFeedMode(host Host, args []string) int {
	dirs, err := host.Peers()
	if err != nil {
		return fail(exitFailure, err)
	}
	if err := tailnet.WriteFeed(dirs.TailnetFeedPath(), os.Stdin); err != nil {
		return fail(exitFailure, args[0]+":", err)
	}
	return 0
}

// runEntryMode runs the entry mode over args: the mode word, the peer and the serve mode's flags.
// It serves the command in SSH_ORIGINAL_COMMAND from the standard streams.
func runEntryMode(host Host, args []string) int {
	opts, _, ok := serveOptions(host, append([]string{args[0]}, args[2:]...))
	if !ok {
		return exitUsage
	}
	executable, err := os.Executable()
	if err != nil {
		return fail(exitFailure, "find the executable:", err)
	}
	lym, err := host.Lym()
	if err != nil {
		return fail(exitFailure, err)
	}
	machine, err := host.Machine()
	if err != nil {
		return fail(exitFailure, err)
	}
	opts.InstallDir, opts.RunnerBinary, opts.Machine = filepath.Dir(executable), lym, machine
	if err := RunEntry(opts, args[1], os.Getenv(peerengine.OriginalCommandEnv), os.Stdin, os.Stdout); err != nil {
		return fail(exitFailure, err)
	}
	return 0
}

// runKeysMode runs the keys mode over args: the mode word, the user who logs in and the serve mode's flags.
// It prints the authorized-key lines of the policy for the farm user, and nothing for any other user.
func runKeysMode(host Host, args []string) int {
	opts, _, ok := serveOptions(host, append([]string{args[0]}, args[2:]...))
	if !ok {
		return exitUsage
	}
	// sshd runs the mode as the farm user, so a run as root means a broken drop-in.
	if err := probeNotRoot(os.Geteuid()); err != nil {
		return fail(exitFailure, err)
	}
	if args[1] != netdirs.FarmUserName {
		return 0
	}
	policy, err := peerengine.ReadPolicy(opts.PolicyFile)
	if err != nil {
		return fail(exitFailure, fmt.Errorf("%w; way forward: run `lym peer start` on this machine, which writes the policy anew", err))
	}
	lines, err := peerengine.KeyLines(policy)
	if err != nil {
		return fail(exitFailure, err)
	}
	fmt.Print(lines)
	return 0
}

// runRefuseReleaseMode runs the refuse mode over args: the mode word, an optional flag and the cause.
// It gives up the release stored beside this executable.
func runRefuseReleaseMode(args []string) int {
	promote := len(args) == 3 && args[1] == farmwire.RefusePreviousFlag
	if !promote && len(args) != 2 {
		return refuseUnknownMode(args)
	}
	executable, err := os.Executable()
	if err != nil {
		return fail(exitFailure, "find the executable:", err)
	}
	if err := RefuseStoredRelease(filepath.Dir(executable), args[len(args)-1], promote); err != nil {
		return fail(exitFailure, err)
	}
	return 0
}

// runServeMode runs the serve mode over args, whose first element is the mode word.
func runServeMode(host Host, args []string) int {
	opts, failStart, ok := serveOptions(host, args)
	if !ok {
		return exitUsage
	}
	// Only the test-only mode may keep a lower hard limit: a production runner may not raise one in its user namespace,
	// so a server under one exits here with that cause instead of failing every runner.
	if err := LimitCoreDumps(opts.StandIns); err != nil {
		return fail(exitFailure, err)
	}
	err := serveFromExecutable(host, opts, failStart)
	if code := serveExitCode(serveExitFacts{err: err}); code != 0 {
		return fail(code, err)
	}
	return 0
}

// runProbeMode runs the probe mode over args, whose first element is the mode's flag.
// It runs the handshake's self-check and then every start probe, and prints the handshake version once both pass.
func runProbeMode(host Host, args []string) int {
	// The flag is for tests: it hands the self-check a caller token that differs from the farm's, so the self-check fails.
	callerToken := bytes.Clone(SelfCheckToken)
	if mismatch := slices.Index(args, testSelfCheckMismatchFlag); mismatch >= 0 {
		callerToken[0] ^= 0xff
		args = slices.Delete(slices.Clone(args), mismatch, mismatch+1)
	}
	opts, _, ok := serveOptions(host, args)
	if !ok {
		return exitUsage
	}
	err := SelfCheck(context.Background(), callerToken)
	if code := probeExitCode(probeExitFacts{selfCheckErr: err}); code != 0 {
		return fail(code, err)
	}
	executable, err := os.Executable()
	if code := probeExitCode(probeExitFacts{executableErr: err}); code != 0 {
		return fail(code, "find the executable:", err)
	}
	opts.RunnerBinary = executable
	err = ProbeMachine(opts)
	if code := probeExitCode(probeExitFacts{probeErr: err}); code != 0 {
		return fail(code, err)
	}
	fmt.Println(opts.HandshakeVersion)
	return 0
}

// serveOptions returns the options of a server from the flags in args, whose first element is the mode word or flag.
// It also returns the build id whose start probes the test-only flag fails, "" without the flag.
// On a command line it does not know it prints the refusal and reports false.
func serveOptions(host Host, args []string) (Options, string, bool) {
	flags := flag.NewFlagSet(args[0], flag.ContinueOnError)
	// A server of an earlier build passes the slot count, which is ignored, and tests the rest, so no usage text lists them.
	flags.SetOutput(io.Discard)
	flags.Int(strings.TrimPrefix(farmwire.SlotsFlag, "-"), 0, "")
	testRoot := flags.String("test-root", "", "")
	testToolchains := flags.String(strings.TrimPrefix(farmwire.TestToolchainsFlag, "-"), "", "")
	testCaches := flags.String(strings.TrimPrefix(farmwire.TestCachesFlag, "-"), "", "")
	testSize := flags.String("test-size", "", "")
	testBound := flags.Int64("test-bound", 0, "")
	var testSteps MountSteps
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
	probes := DefaultProbes()
	flags.StringVar(&probes.Swaps, "test-swaps", probes.Swaps, "")
	flags.StringVar(&probes.Mounts, "test-mounts", probes.Mounts, "")
	flags.StringVar(&probes.WSLConf, "test-wsl-conf", probes.WSLConf, "")
	flags.StringVar(&probes.KernelRelease, "test-kernel-release", probes.KernelRelease, "")
	flags.StringVar(&probes.WSLInterop, "test-wsl-interop", probes.WSLInterop, "")
	flags.StringVar(&probes.ClosedPort, "test-closed-port", probes.ClosedPort, "")
	flags.DurationVar(&probes.RefuseWithin, "test-refuse-within", probes.RefuseWithin, "")
	handshakeVersion := flags.Int("test-handshake-version", farmwire.HandshakeVersion, "")
	dpkgStatus := flags.String("test-dpkg-status", "", "")
	testBackoff := flags.Duration("test-backoff", 0, "")
	testPolicy := flags.String("test-policy", "", "")
	testPolicyRecheck := flags.Duration("test-policy-recheck", 0, "")
	testHubsRecheck := flags.Duration("test-hubs-recheck", 0, "")
	failStart := flags.String(testFailStartFlag, "", "")
	swapped := flags.Bool(strings.TrimPrefix(farmwire.SwappedFlag, "-"), false, "")
	// Read from the command line itself before the flags are parsed.
	flags.Bool(strings.TrimPrefix(OwnUserFlag, "-"), false, "")
	flags.Bool(strings.TrimPrefix(OwnUserEnteredFlag, "-"), false, "")
	var idFiles IDFiles
	flags.StringVar(&idFiles.UIDs, "test-subuid", "", "")
	flags.StringVar(&idFiles.GIDs, "test-subgid", "", "")
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		refuseUnknownMode(args)
		return Options{}, "", false
	}
	opts := Options{
		StatusDir:        netdirs.FarmStatusDir,
		RAMRoot:          netdirs.FarmRAMRootDir,
		RAMRootSize:      fmt.Sprintf("%dm", peerengine.FarmRAMRootLeastMB),
		Threads:          runtime.NumCPU(),
		Steps:            DefaultMountSteps(),
		Probes:           probes,
		HandshakeVersion: *handshakeVersion,
		DpkgStatus:       *dpkgStatus,
		Floors:           host.Floors,
		Jobs:             host.Jobs,
		TempDir:          host.TempDir,
		Args:             slices.Clone(args[1:]),
		Swapped:          *swapped,
		Backoff:          DefaultBackoff(),
		IDFiles:          idFiles,
		PolicyFile:       filepath.Join(netdirs.FarmPolicyDir, netdirs.FarmPolicyFileName),
		ReleaseShare:     netdirs.FarmReleaseShareDir,
	}
	if *testBackoff > 0 {
		if *testBackoff < testBackoffFloor {
			fmt.Fprintf(os.Stderr, "lym farm: -test-backoff %s is below the floor, so %s stands\n", *testBackoff, testBackoffFloor)
		}
		wait := max(*testBackoff, testBackoffFloor)
		opts.Backoff = Backoff{First: wait, Max: wait}
	}
	if *testRoot != "" {
		opts.RAMRoot, opts.StandIns, opts.Steps = filepath.Join(*testRoot, testRAMRootName), true, testSteps
		opts.StatusDir = filepath.Join(*testRoot, testStatusName)
		opts.AnyLoopback = true
		opts.ToolchainParent = filepath.Join(*testRoot, testToolchainsName)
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
		// A test's server never takes the release the machine running the test shares.
		opts.ReleaseShare = ""
	}
	return opts, *failStart, true
}

// runInitMode runs the run mode over args, whose first element is the mode word.
func runInitMode(args []string) int {
	opts, err := ParseRunnerArgs(args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "lym farm:", err)
		return refuseUnknownMode(args)
	}
	// Only the commands process, which gets it as its own descriptor 3, is to hold the descriptor.
	closeOnExec(resultDescriptor)
	opts.Input, opts.Output, opts.Result = os.Stdin, os.Stdout, os.NewFile(resultDescriptor, "result")
	code, err := RunInit(opts)
	if err != nil {
		return fail(exitFailure, err)
	}
	return code
}

// runCommandsMode runs the commands mode in the run directory runDir.
// The run's toolchain directories lie under toolchains.
func runCommandsMode(host Host, runDir, toolchains string) int {
	// A command would otherwise inherit the descriptor, and so would every process it leaves behind.
	closeOnExec(resultDescriptor)
	if err := runAttemptInRunDir(host, runDir, toolchains); err != nil {
		return fail(exitFailure, err)
	}
	return 0
}

// runAttemptInRunDir gives this process the HOME and TMPDIR of the run at runDir and runs the run's attempt.
// The attempt takes its toolchain distribution from the toolchain directories under toolchains.
func runAttemptInRunDir(host Host, runDir, toolchains string) error {
	home := filepath.Join(runDir, netdirs.FarmRunHomeName)
	tmp := filepath.Join(runDir, netdirs.FarmRunTmpName)
	// Set before anything asks for a temp directory, since the first such call fixes it for the process.
	if err := errors.Join(os.Setenv("HOME", home), os.Setenv("TMPDIR", tmp)); err != nil {
		return fmt.Errorf("set the run's environment: %w", err)
	}
	return RunRunner(context.Background(), RunnerOptions{
		RunDir:          runDir,
		Home:            home,
		Tmp:             tmp,
		ToolchainParent: toolchains,
		Input:           os.Stdin,
		Output:          os.Stdout,
		Result:          os.NewFile(resultDescriptor, "result"),
		Jobs:            host.Jobs,
		// A nested lym shares the run's temp root, which keeps its tmux socket paths within the system's limit.
		TempDir: host.TempDir,
	})
}

// serveFromExecutable runs the serve mode of opts from the directory of this executable, which serves as its runner too.
// It refuses to start on a machine that fails a start probe, and otherwise runs until a signal ends it.
// A start that finds another server running hands it the pairing instead.
// failStart, when it names this executable's build id, fails the start probes.
func serveFromExecutable(host Host, opts Options, failStart string) error {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find the executable: %w", err)
	}
	opts.RunnerBinary = executable
	buildID, err := BuildID(executable)
	if err != nil {
		return fmt.Errorf("read the executable: %w", err)
	}
	probed := opts
	opts.Probe = func() error {
		if failStart != "" && failStart == buildID {
			return fmt.Errorf("%w: -%s names this build", ErrMachineProbe, testFailStartFlag)
		}
		return ProbeMachine(probed)
	}
	opts.Notices = os.Stderr
	machine, err := host.Machine()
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
	return Run(ctx, opts)
}
