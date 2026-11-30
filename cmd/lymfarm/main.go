// Command lymfarm is the farm server: the program on the farm machine that holds a connection to each paired caller.
// It is a binary of its own, and is built with CGO_ENABLED=0 so it is static.
//
// Its one mode, `lymfarm serve`, reads one pairing from stdin and serves every stored pairing until SIGINT or SIGTERM.
// The directory of its own executable is its install directory.
// It exits 3 when another server already serves that directory, 2 on an unknown mode and 1 on any other failure.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"

	"golang.org/x/term"

	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/machinename"
)

// serveMode is the mode that serves the farm.
const serveMode = "serve"

// The exit codes of the program past success.
const (
	exitFailure = 1
	exitUsage   = 2
	exitRunning = 3
)

func main() {
	flag.Parse()
	if flag.NArg() != 1 || flag.Arg(0) != serveMode {
		fmt.Fprintf(os.Stderr, "lymfarm: unknown mode %q; way forward: run `lymfarm %s`\n", flag.Args(), serveMode)
		os.Exit(exitUsage)
	}
	if err := serve(); err != nil {
		fmt.Fprintln(os.Stderr, "lymfarm:", err)
		if errors.Is(err, farmserve.ErrRunning) {
			holdWindow()
			os.Exit(exitRunning)
		}
		os.Exit(exitFailure)
	}
}

// serve runs the serve mode from the directory of this executable until a signal ends it.
func serve() error {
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
		InstallDir: filepath.Dir(executable),
		Pairing:    os.Stdin,
		BuildID:    buildID,
		Machine:    machine,
		Slots:      farmserve.DefaultSlots(runtime.NumCPU()),
		Timing:     farmwire.DefaultTiming(),
		Backoff:    farmserve.DefaultBackoff(),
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
