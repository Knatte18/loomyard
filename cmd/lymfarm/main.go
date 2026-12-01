// Command lymfarm is the farm server: the program on the farm machine that holds a connection to each paired caller.
// It is a binary of its own, and is built with CGO_ENABLED=0 so it is static.
//
// `lymfarm serve` reads one pairing from stdin and serves every stored pairing until SIGINT or SIGTERM.
// The directory of its own executable is its install directory.
// It first sets its core file size to 1, soft and hard, so neither it nor any process it starts writes a core dump.
// A server not run as root keeps a lower hard limit, such as the 0 of a `ulimit -c 0` shell, as both limits instead.
// Once its RAM root is ready it logs to a file there, and before that to its standard error.
// It exits 3 when another server already serves that directory, and 1 on any other failure.
//
// `lymfarm run [flags] <run directory>` runs one attempt in that directory.
// It runs as the init of the PID namespace the server starts it in.
// Its flags, which the server writes, name the run user and the mount steps.
// It takes the mount steps and installs the run's seccomp filter.
// It then starts `lymfarm commands <run directory>` to run the attempt, and reaps every orphan.
// The commands process reads the request from stdin.
// It writes the commands' output to stdout and the result as JSON to file descriptor 3.
// Stdin that ends once the request is read ends the run, which then writes no result.
// Both modes exit 0 once the run is over, a failing command's run included, and 1 when they cannot run the request;
// `run` also exits 1 when a mount step or the filter fails.
//
// Every mode exits 2 on a command line it does not know.
//
// The serve mode's `-test-` flags exist for tests alone.
// Tests run the server without root, inside a user and mount namespace of their own.
// `-test-root <dir>` selects that mode and puts the RAM root at `<dir>/ram`.
// The mode makes no run user, and starts each runner in a user namespace of its own when the kernel allows one.
// Beside it `-test-size <size>` replaces the root's size, and `-test-slots <n>` the number of run slots.
// `-test-mask <path>`, repeatable, replaces the runners' masked paths, which are none without it.
// `-test-read-only <path>`, repeatable, names a path each runner binds onto itself and remounts read-only.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"golang.org/x/term"

	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/machinename"
)

// The modes of the program.
const (
	serveMode    = "serve"
	runMode      = farmserve.RunnerMode
	commandsMode = farmserve.CommandsMode
)

// testRAMRootName is the RAM root's directory under the directory the test root flag names.
const testRAMRootName = "ram"

// resultDescriptor is the file descriptor the run and commands modes write their result to.
const resultDescriptor = 3

// The exit codes of the program past success.
const (
	exitFailure = 1
	exitUsage   = 2
	exitRunning = 3
)

func main() {
	args := os.Args[1:]
	switch {
	case len(args) > 0 && args[0] == serveMode:
		serveCommand(args)
	case len(args) > 1 && args[0] == runMode:
		initCommand(args)
	case len(args) == 2 && args[0] == commandsMode:
		commandsCommand(args[1])
	default:
		exitUnknown(args)
	}
}

// exitUnknown ends the program on a command line it does not know.
func exitUnknown(args []string) {
	fmt.Fprintf(os.Stderr, "lymfarm: unknown mode %q; way forward: run `lymfarm %s`, `lymfarm %s <run directory>` "+
		"or `lymfarm %s <run directory>`\n", args, serveMode, runMode, commandsMode)
	os.Exit(exitUsage)
}

// serveCommand runs the serve mode over args, whose first element is the mode word.
func serveCommand(args []string) {
	flags := flag.NewFlagSet(serveMode, flag.ContinueOnError)
	// The flags are for tests, so no usage text lists them.
	flags.SetOutput(io.Discard)
	testRoot := flags.String("test-root", "", "")
	testSize := flags.String("test-size", "", "")
	testSlots := flags.Int("test-slots", 0, "")
	var testSteps farmserve.MountSteps
	flags.Func("test-mask", "", func(path string) error {
		testSteps.Masks = append(testSteps.Masks, path)
		return nil
	})
	flags.Func("test-read-only", "", func(path string) error {
		testSteps.ReadOnly = append(testSteps.ReadOnly, path)
		return nil
	})
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		exitUnknown(args)
	}
	opts := farmserve.Options{
		RAMRoot:     lymdirs.FarmRAMRootDir,
		RAMRootSize: lymdirs.FarmRAMRootSize,
		Slots:       farmserve.DefaultSlots(runtime.NumCPU()),
		Steps:       farmserve.DefaultMountSteps(),
	}
	if *testRoot != "" {
		opts.RAMRoot, opts.NonRoot, opts.Steps = filepath.Join(*testRoot, testRAMRootName), true, testSteps
		if *testSize != "" {
			opts.RAMRootSize = *testSize
		}
		if *testSlots > 0 {
			opts.Slots = *testSlots
		}
	}
	// Only root may raise a hard limit, and the server runs as root in production.
	if err := farmserve.LimitCoreDumps(opts.NonRoot || os.Geteuid() != 0); err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm:", err)
		os.Exit(exitFailure)
	}
	if err := serve(opts); err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm:", err)
		if errors.Is(err, farmserve.ErrRunning) {
			holdWindow()
			os.Exit(exitRunning)
		}
		os.Exit(exitFailure)
	}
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

// commandsCommand runs the commands mode in the run directory runDir.
func commandsCommand(runDir string) {
	// A command would otherwise inherit the descriptor, and so would every process it leaves behind.
	closeOnExec(resultDescriptor)
	if err := runAttempt(runDir); err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm:", err)
		os.Exit(exitFailure)
	}
}

// runAttempt gives this process the HOME and TMPDIR of the run at runDir and runs the run's attempt.
func runAttempt(runDir string) error {
	home := filepath.Join(runDir, lymdirs.FarmRunHomeName)
	tmp := filepath.Join(runDir, lymdirs.FarmRunTmpName)
	// Set before anything asks for a temp directory, since the first such call fixes it for the process.
	if err := errors.Join(os.Setenv("HOME", home), os.Setenv("TMPDIR", tmp)); err != nil {
		return fmt.Errorf("set the run's environment: %w", err)
	}
	return farmserve.RunRunner(context.Background(), farmserve.RunnerOptions{
		RunDir: runDir,
		Home:   home,
		Tmp:    tmp,
		Input:  os.Stdin,
		Output: os.Stdout,
		Result: os.NewFile(resultDescriptor, "result"),
	})
}

// serve runs the serve mode of opts from the directory of this executable, which serves as its runner too.
// It runs until a signal ends it.
func serve(opts farmserve.Options) error {
	executable, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find the executable: %w", err)
	}
	buildID, err := farmserve.BuildID(executable)
	if err != nil {
		return fmt.Errorf("read the executable: %w", err)
	}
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
	opts.RunnerBinary = executable
	opts.Timing = farmwire.DefaultTiming()
	opts.Backoff = farmserve.DefaultBackoff()
	return farmserve.Run(ctx, opts)
}

// holdWindow waits for a key on the controlling terminal, so a window opened for this program stays readable.
// A process with no controlling terminal returns at once.
func holdWindow() {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		return
	}
	defer tty.Close()
	fmt.Fprintln(tty, "Press a key to close this window.")
	// Without raw mode the read waits for a whole line, which Enter still ends.
	if previous, err := term.MakeRaw(int(tty.Fd())); err == nil {
		defer term.Restore(int(tty.Fd()), previous)
	}
	_, _ = tty.Read(make([]byte, 1))
}
