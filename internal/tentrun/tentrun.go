// Package tentrun puts the start of a program into a tent, for the packages that run what an agent wrote.
//
// A Tent is where such programs run, and a nil Tent is outside, where they run as this process does.
// A caller builds its command as for a start outside, with an environment that begins with Environ.
// It calls Enter right before the start and End right after the wait.
// A file both sides of a tent read or write lies in a directory of MkdirTemp.
//
// # What passes into a tent
//
// A tent starts with an environment of its own, so the command's environment is carried in through a file.
// That file is readable by its owner alone, and it is gone before the program runs.
// So no value stands on a command line, and nothing of this process's own environment gets in by itself.
// A process that becomes its tent hands the file over with StartByFile.
// It cannot clean up when the tent's command fails after the process has become it.
// The next start in the same folder removes what is left there, and so does RemoveStartFiles.
// The names a tent sets for itself keep the tent's values: the home folder, the user, PATH and TMPDIR.
//
// # A refusal
//
// A program that never started judged nothing.
// End tells that from a program that ran by the environment file, which only the start inside the tent removes.
// It never goes by the exit code, which a program can choose.
// Bound: a program can put such a file back, and its run then reads as a refusal and never as a pass.
//
// A program's two output streams stay in order when the command gives both the same writer.
// What tenter itself says then reaches the log and a refusal alone, never the program's output.
package tentrun

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shell"
)

const (
	// envFileName is the file in a start's directory that holds the program's environment until the program starts.
	envFileName = "env"
	// startFilePrefix begins the name of each file that StartByFile hands an environment over in.
	startFilePrefix = envFileName + "-"
	// startDirPattern names the directory of one start.
	startDirPattern = "start-"
	// leftoverAge is how old an entry of a tent's directory is before it counts as left by a killed process.
	leftoverAge = 48 * time.Hour
	// maxSaidBytes bounds how much of what tenter says is kept.
	maxSaidBytes = 16 << 10
	// tenterLinePrefix starts each line tenter itself writes.
	tenterLinePrefix = "tenter: "
)

// The scripts that take the environment file and then the program with its arguments.
// Each reads the environment, removes its file and becomes the program.
const (
	enterScript       = `. "$1" && rm "$1" && shift && exec "$@"`
	enterMergedScript = enterScript + ` 2>&1`
)

// tentOwned are the variables a tent sets for itself.
var tentOwned = []string{"HOME", "USER", "PATH", "TMPDIR"}

// exportable is the grammar of a variable name a shell can export.
var exportable = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Tent is where a program that an agent can write runs.
// A nil Tent is outside: its methods leave a start as it is.
type Tent struct {
	// Command returns the command line that runs program in a tent, or why none starts.
	// The line begins with the path of its executable, which is not looked up on the PATH.
	Command func(ctx context.Context, program []string) ([]string, error)
	// Env are the NAME=value entries every program in the tent gets.
	Env []string
	// Dir is the absolute path of a directory that a program in the tent can write; it need not exist yet.
	// The program must not be able to write the folder that holds it.
	Dir string
}

// Refusal is the error of a program that never ran, since its tent did not start.
// It says nothing of the program.
type Refusal struct {
	cause error
}

// Error returns the cause, which names its way forward.
func (r *Refusal) Error() string { return "no tent started, so nothing ran: " + r.cause.Error() }

// Unwrap returns the cause.
func (r *Refusal) Unwrap() error { return r.cause }

// IsRefusal reports whether err says that a program never ran for want of its tent.
func IsRefusal(err error) bool {
	var refusal *Refusal
	return errors.As(err, &refusal)
}

// Environ returns the environment a command for the tent begins with, which outside is this process's.
// It is never nil.
func (t *Tent) Environ() []string {
	if t == nil {
		return os.Environ()
	}
	return append([]string{}, t.Env...)
}

// MkdirTemp makes a new directory that this process and a program in the tent can both write, and returns its path.
// pattern names it as in os.MkdirTemp, and the caller removes it.
func (t *Tent) MkdirTemp(pattern string) (string, error) {
	if t == nil {
		return lymtemp.MkdirTemp(pattern)
	}
	if err := os.MkdirAll(t.Dir, 0o700); err != nil {
		return "", err
	}
	t.removeLeftovers(time.Now())
	return os.MkdirTemp(t.Dir, pattern)
}

// removeLeftovers removes the entries of the tent's directory that a process killed long before now left.
func (t *Tent) removeLeftovers(now time.Time) {
	entries, err := os.ReadDir(t.Dir)
	if err != nil {
		logger.Warn("tentrun: could not look for what a killed start left", "dir", t.Dir, "cause", err)
		return
	}
	for _, entry := range entries {
		info, err := entry.Info()
		if err != nil || now.Sub(info.ModTime()) < leftoverAge {
			continue
		}
		if err := lymtemp.RemoveTree(filepath.Join(t.Dir, entry.Name())); err != nil {
			logger.Warn("tentrun: could not remove what a killed start left", "entry", entry.Name(), "cause", err)
		}
	}
}

// Stay is one start in a tent, from right before it to its end.
// A nil Stay is a start outside.
type Stay struct {
	ctx  context.Context
	cmd  *exec.Cmd
	dir  string
	said *headWriter
}

// Enter changes cmd, which is ready to start, into the start of the same program in a tent.
// The program gets cmd's environment, or the tent's own entries when cmd has none.
// The caller starts and waits for cmd as it would outside, and then calls End.
// An error is a Refusal, or that of ctx when it has ended, and cmd must then not be started.
func (t *Tent) Enter(ctx context.Context, cmd *exec.Cmd) (*Stay, error) {
	if t == nil {
		return nil, nil
	}
	dir, err := t.MkdirTemp(startDirPattern)
	if err != nil {
		return nil, &Refusal{fmt.Errorf("the start's directory cannot be made: %w; way forward: fix the cause it names, then run the same command again", err)}
	}
	stay := &Stay{ctx: ctx, cmd: cmd, dir: dir, said: &headWriter{}}
	env := cmd.Env
	if env == nil {
		env = t.Env
	}
	if err := os.WriteFile(stay.envFile(), []byte(exports(env)), 0o600); err != nil {
		stay.close()
		return nil, &Refusal{fmt.Errorf("the program's environment cannot be written: %w; way forward: fix the cause it names, then run the same command again", err)}
	}
	script := enterScript
	if sameWriter(cmd.Stdout, cmd.Stderr) {
		script = enterMergedScript
		cmd.Stderr = stay.said
	} else if cmd.Stderr == nil {
		cmd.Stderr = stay.said
	} else {
		cmd.Stderr = io.MultiWriter(cmd.Stderr, stay.said)
	}
	line, err := t.Command(ctx, enterWords(script, stay.envFile(), cmd.Args))
	if err != nil {
		stay.close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &Refusal{err}
	}
	// The program need not be on the PATH outside, so a failed lookup of it there does not count.
	cmd.Path, cmd.Args, cmd.Err = line[0], line, nil
	cmd.Env = os.Environ()
	logger.Info("tentrun: the next start runs in a tent", "tenter", line[0], "dir", cmd.Dir)
	return stay, nil
}

// End closes the stay once its command was waited for, and returns waitErr, the error of that start or wait.
// It returns a Refusal in its place when tenter ended with the program never run.
// A cancelled start gets no Refusal, and neither does a waitErr that says no memory cap could be set.
func (s *Stay) End(waitErr error) error {
	if s == nil {
		return waitErr
	}
	defer s.close()
	said := s.said.tenterLines()
	if said != "" {
		logger.Info("tentrun: tenter said", "text", said)
	}
	// A scope that never ran the command is not tenter's refusal.
	if errors.Is(waitErr, proc.ErrMemoryCap) {
		return waitErr
	}
	if _, err := os.Lstat(s.envFile()); err != nil || s.cmd.Process == nil || s.ctx.Err() != nil {
		return waitErr
	}
	return &Refusal{fmt.Errorf("`tenter run` ended before the program started (%v): %s; "+
		"way forward: the operator does what it says, and `lym tent status` shows how the hub's tents stand; then run the same command again", waitErr, said)}
}

// envFile returns the path of the file that holds the program's environment.
func (s *Stay) envFile() string { return filepath.Join(s.dir, envFileName) }

// close removes the start's directory.
func (s *Stay) close() {
	if err := os.RemoveAll(s.dir); err != nil {
		logger.Warn("tentrun: could not remove the directory of a start", "dir", s.dir, "cause", err)
	}
}

// StartByFile returns the command line that starts program in a tent with env, which passes in a new file in dir.
// Only the file's owner can read it, and the start in the tent removes it.
// command returns the line that runs the words it is given in a tent, or why none starts; no file then stays.
// A line that is run and starts no tent leaves the file.
// Files that earlier starts left in dir are removed first, so no other start by a file in dir may be under way.
// The entries whose names a tent owns or no shell can export are left out of the file.
func StartByFile(dir string, env, program []string, command func(program []string) ([]string, error)) ([]string, error) {
	RemoveStartFiles(dir)
	file, err := os.CreateTemp(dir, startFilePrefix+"*")
	if err != nil {
		return nil, startFileError(err)
	}
	// The values are written only once a tent can start, since finding that out can take long enough to be killed in.
	line, err := command(enterWords(enterScript, file.Name(), program))
	if err != nil {
		_ = file.Close()
		RemoveStartFiles(dir)
		return nil, err
	}
	_, err = file.WriteString(exports(env))
	if err = errors.Join(err, file.Close()); err != nil {
		RemoveStartFiles(dir)
		return nil, startFileError(err)
	}
	return line, nil
}

// startFileError returns err, which kept a start's environment from its file, with its way forward.
func startFileError(err error) error {
	return fmt.Errorf("write the environment of the program's tent: %w; way forward: fix the cause it names, then start the program again", err)
}

// RemoveStartFiles removes the environment files that starts by file left in dir because no tent started.
// One that cannot be removed is only logged.
func RemoveStartFiles(dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			logger.Warn("tentrun: could not look for the environment files of refused starts", "dir", dir, "cause", err)
		}
		return
	}
	for _, entry := range entries {
		if !strings.HasPrefix(entry.Name(), startFilePrefix) {
			continue
		}
		if err := os.Remove(filepath.Join(dir, entry.Name())); err != nil && !errors.Is(err, os.ErrNotExist) {
			logger.Warn("tentrun: could not remove the environment file of a refused start", "dir", dir, "file", entry.Name(), "cause", err)
		}
	}
}

// enterWords returns the command line that runs script over envFile and program.
func enterWords(script, envFile string, program []string) []string {
	return slices.Concat([]string{"sh", "-c", script, "sh", envFile}, program)
}

// exports returns the shell lines that export the entries of env, the last of each name.
// An entry whose name the tent owns or no shell can export is left out.
func exports(env []string) string {
	values := map[string]string{}
	var names []string
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		if slices.Contains(tentOwned, name) || !exportable.MatchString(name) {
			continue
		}
		if _, seen := values[name]; !seen {
			names = append(names, name)
		}
		values[name] = value
	}
	quote := shell.Posix().Quote
	var lines strings.Builder
	for _, name := range names {
		lines.WriteString("export " + name + "=" + quote(values[name]) + "\n")
	}
	return lines.String()
}

// sameWriter reports whether a and b are one writer; two of a type that cannot be compared are not.
func sameWriter(a, b io.Writer) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}

// headWriter keeps the first bytes written to it and drops the rest.
type headWriter struct {
	kept bytes.Buffer
}

// Write implements io.Writer.
func (w *headWriter) Write(data []byte) (int, error) {
	if room := maxSaidBytes - w.kept.Len(); room > 0 {
		w.kept.Write(data[:min(room, len(data))])
	}
	return len(data), nil
}

// tenterLines returns the lines that tenter wrote, joined to one.
func (w *headWriter) tenterLines() string {
	var said []string
	for line := range strings.Lines(w.kept.String()) {
		if strings.HasPrefix(line, tenterLinePrefix) {
			said = append(said, strings.TrimSpace(line))
		}
	}
	return strings.Join(said, " / ")
}
