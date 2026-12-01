// Command lymfarm is the farm server: the program on the farm machine that holds a connection to each paired caller.
// It is a binary of its own, and is built with CGO_ENABLED=0 so it is static.
//
// `lymfarm serve` reads one pairing from stdin and serves every stored pairing until SIGINT or SIGTERM.
// The directory of its own executable is its install directory.
// It exits 3 when another server already serves that directory, and 1 on any other failure.
//
// `lymfarm run <run directory>` runs one attempt in that directory.
// It reads the request from stdin, writes the commands' output to stdout and the result as JSON to file descriptor 3.
// Stdin that ends once the request is read ends the run, which then writes no result.
// It exits 0 once the run is over, a failing command's run included, and 1 when it cannot run the request.
//
// Either mode exits 2 on a command line it does not know.
//
// The serve mode's `-test-` flags exist for tests alone.
// Tests run the server without root, inside a user and mount namespace of their own.
// `-test-root <dir>` puts the RAM root at `<dir>/ram`.
// Beside it `-test-size <size>` replaces the root's size, and `-test-slots <n>` the number of run slots.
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
	serveMode = "serve"
	runMode   = farmserve.RunnerMode
)

// testRAMRootName is the RAM root's directory under the directory the test root flag names.
const testRAMRootName = "ram"

// resultDescriptor is the file descriptor the run mode writes its result to.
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
	case len(args) == 2 && args[0] == runMode:
		runCommand(args[1])
	default:
		exitUnknown(args)
	}
}

// exitUnknown ends the program on a command line it does not know.
func exitUnknown(args []string) {
	fmt.Fprintf(os.Stderr, "lymfarm: unknown mode %q; way forward: run `lymfarm %s` or `lymfarm %s <run directory>`\n",
		args, serveMode, runMode)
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
	if flags.Parse(args[1:]) != nil || flags.NArg() != 0 {
		exitUnknown(args)
	}
	ramRoot, ramRootSize := lymdirs.FarmRAMRootDir, lymdirs.FarmRAMRootSize
	slots := farmserve.DefaultSlots(runtime.NumCPU())
	if *testRoot != "" {
		ramRoot = filepath.Join(*testRoot, testRAMRootName)
		if *testSize != "" {
			ramRootSize = *testSize
		}
		if *testSlots > 0 {
			slots = *testSlots
		}
	}
	if err := serve(ramRoot, ramRootSize, slots); err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm:", err)
		if errors.Is(err, farmserve.ErrRunning) {
			holdWindow()
			os.Exit(exitRunning)
		}
		os.Exit(exitFailure)
	}
}

// runCommand runs the run mode in the run directory runDir.
func runCommand(runDir string) {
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

// serve runs the serve mode from the directory of this executable.
// Its RAM root of ramRootSize is at ramRoot, and it has slots run slots.
// It runs until a signal ends it.
func serve(ramRoot, ramRootSize string, slots int) error {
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
	return farmserve.Run(ctx, farmserve.Options{
		InstallDir:   filepath.Dir(executable),
		RAMRoot:      ramRoot,
		RAMRootSize:  ramRootSize,
		Pairing:      os.Stdin,
		BuildID:      buildID,
		Machine:      machine,
		Slots:        slots,
		RunnerBinary: executable,
		Timing:       farmwire.DefaultTiming(),
		Backoff:      farmserve.DefaultBackoff(),
	})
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
