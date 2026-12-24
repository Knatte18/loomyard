// entry.go serves the command words of the farm user's login, which `lym farm entry` runs.

package farmserve

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/filelock"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/spawn"
)

const (
	// serverStopBound bounds the wait for a stopped farm server to end.
	serverStopBound = time.Minute
	// startAnswerPoll separates two looks for the socket of a server that starts.
	startAnswerPoll = 200 * time.Millisecond //lym:one-shot polls one start, which farmServerBound ends
)

// RunEntry serves the one command a login to the farm user asked for, printing to out.
// The commands are the peerengine words.
// `start` starts the farm server and returns once a server serves, also when one ran already.
// `stop` ends the farm server and returns once none runs.
// Any other command is refused.
func RunEntry(ctx context.Context, opts Options, command string, out io.Writer) error {
	var done string
	var err error
	switch strings.TrimSpace(command) {
	case peerengine.EntryStart:
		done, err = "the farm server serves", startEntryServer(ctx, opts)
	case peerengine.EntryStop:
		done, err = "no farm server runs", stopEntryServer(opts)
	default:
		return fmt.Errorf("farmserve: command %.60q is neither `%s` nor `%s`; "+
			"way forward: run `lym peer start` on this machine, whose peer service then asks for one of those words",
			command, peerengine.EntryStart, peerengine.EntryStop)
	}
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, done)
	return err
}

// startEntryServer starts the farm server detached from the caller and returns once a server serves.
// A server that ends before that is an error that carries what it wrote.
func startEntryServer(ctx context.Context, opts Options) error {
	logPath := filepath.Join(opts.InstallDir, netdirs.FarmStartLogName)
	log, err := os.OpenFile(logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return fmt.Errorf("farmserve: open the start log: %w", err)
	}
	defer log.Close()
	// Earlier starts wrote to the log too, so this start's lines are told by where they begin.
	info, err := log.Stat()
	if err != nil {
		return fmt.Errorf("farmserve: read the start log: %w", err)
	}

	arguments := append([]string{farmwire.FarmCommand, farmwire.ServeMode}, opts.Args...)
	// The server outlives this login, so no context of the login binds it.
	cmd := spawn.Command(context.Background(), opts.RunnerBinary, arguments...)
	cmd.Stdout, cmd.Stderr = log, log
	spawn.Detach(cmd)
	const what = "the farm user's farm server"
	if err := spawn.Start(cmd, what); err != nil {
		return fmt.Errorf("farmserve: start the farm server %s: %w", opts.RunnerBinary, err)
	}
	ended := make(chan error, 1)
	go func() { ended <- spawn.Wait(cmd, what) }()

	bound := time.NewTimer(farmServerBound)
	defer bound.Stop()
	poll := time.NewTicker(startAnswerPoll)
	defer poll.Stop()
	for {
		select {
		case err := <-ended:
			if exited := (*exec.ExitError)(nil); errors.As(err, &exited) && exited.ExitCode() == RunningExit {
				return nil
			}
			return endedBeforeServing(err, logPath, info.Size())
		case <-poll.C:
			if answers(ctx, opts.StatusDir) {
				return nil
			}
		case <-bound.C:
			return fmt.Errorf("farmserve: the farm server has not taken connections within %s; way forward: read %s",
				farmServerBound, logPath)
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// endedBeforeServing returns the error of a farm server that ended with err before it served.
// It is what the server wrote to the log at logPath from offset begin on, or err when it wrote nothing.
func endedBeforeServing(err error, logPath string, begin int64) error {
	written, readErr := os.ReadFile(logPath)
	if readErr == nil && int64(len(written)) > begin {
		return errors.New(strings.TrimSpace(string(written[begin:])))
	}
	cause := errors.Join(err, readErr)
	if cause == nil {
		cause = errors.New("it wrote nothing")
	}
	return fmt.Errorf("the farm server ended before it served: %w; way forward: read %s", cause, logPath)
}

// stopEntryServer ends the farm server of the install directory and returns once it let go of its lock.
func stopEntryServer(opts Options) error {
	lockPath := filepath.Join(opts.InstallDir, netdirs.FarmServerLockName)
	if _, err := os.Stat(lockPath); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	held, free, err := filelock.TryAcquire(lockPath)
	if err == nil && !free {
		// The holder removes its pid file before it lets go of the lock, so the pid names no later process.
		pid := holderPid(filepath.Join(opts.InstallDir, netdirs.FarmServerPidName))
		if err := terminate(pid); err != nil {
			return err
		}
		held, free, err = filelock.AcquireWithin(lockPath, serverStopBound)
		if err == nil && !free {
			return fmt.Errorf("farmserve: the farm server %s has not ended within %s; way forward: end that process as root",
				describeHolder(lockPath, filepath.Join(opts.InstallDir, netdirs.FarmServerPidName)), serverStopBound)
		}
	}
	if err != nil {
		return fmt.Errorf("farmserve: check the farm server's lock: %w", err)
	}
	return held.Release()
}

// terminate asks the process with the decimal pid to end, and does nothing for an empty pid or a process that is gone.
func terminate(pid string) error {
	if pid == "" {
		return nil
	}
	number, err := strconv.Atoi(pid)
	if err != nil {
		return fmt.Errorf("farmserve: the pid %q: %w", pid, err)
	}
	process, err := os.FindProcess(number)
	if err == nil {
		err = process.Signal(syscall.SIGTERM)
	}
	if err != nil && !errors.Is(err, os.ErrProcessDone) {
		return fmt.Errorf("farmserve: end the farm server with pid %s: %w", pid, err)
	}
	return nil
}
