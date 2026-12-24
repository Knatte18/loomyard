// Package termwindow opens a desktop terminal window that runs `lym reed attach` in a worktree,
// so the operator can watch a run in a window of its own.
// On native Windows, Windows Terminal (wt.exe) opens the window;
// the Windows Terminal profile's closeOnExit setting decides whether the window closes when the attach exits.
// On WSL, Windows Terminal (wt.exe) opens the window and runs the attach in the Linux environment.
// On other Linux with a graphical session, Konsole opens the window when its program is on PATH.
// Elsewhere `Resolve` reports `ErrNoLauncher`.
// The window is a detached process: once it starts, lym neither waits for it nor learns whether it stays open.
// On Linux and WSL the window closes itself when the run ends:
// after an attach exit of 0, or after any other exit once the run's worktree is removed within a bounded wait.
// Otherwise it keeps an interactive shell and the attach's output.
package termwindow

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/desktoplauncher"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/shell"
)

// ErrNoLauncher reports that no terminal launcher is known on this machine.
var ErrNoLauncher = errors.New("no terminal window launcher known here")

// Launcher opens terminal windows through one platform's terminal program.
type Launcher struct {
	name    string
	program string
	// arguments returns the program's arguments for a window titled title, in dir, that runs "<lymPath> reed attach".
	arguments func(dir, title, lymPath string) []string
	// separate returns the program's arguments for the same window run in a process of its own;
	// it is nil for a program that offers none.
	separate func(dir, title, lymPath string) []string
}

// probe carries the machine facts that choose a launcher, so the choice is testable without the machine.
type probe struct {
	goos       string
	getenv     func(string) string
	lookPath   func(string) (string, error)
	fileExists func(string) bool
}

// Resolve returns the launcher for this machine, or an error that says why there is none.
// errors.Is reports that error as ErrNoLauncher.
func Resolve() (Launcher, error) {
	return resolve(probe{
		goos:     runtime.GOOS,
		getenv:   os.Getenv,
		lookPath: exec.LookPath,
		fileExists: func(path string) bool {
			_, err := os.Stat(path)
			return err == nil
		},
	})
}

// resolve returns the launcher that the machine facts in p select.
func resolve(p probe) (Launcher, error) {
	if p.goos == "windows" {
		program, err := p.lookPath("wt.exe")
		if err != nil {
			return Launcher{}, fmt.Errorf("%w: wt.exe is not on PATH: %v", ErrNoLauncher, err)
		}
		return Launcher{name: "wt.exe", program: program, arguments: nativeWindowsTerminalArguments}, nil
	}
	if p.goos != "linux" {
		return Launcher{}, fmt.Errorf("%w: no launcher for %s", ErrNoLauncher, p.goos)
	}
	// The interop file also says wt.exe, a Windows program, can run.
	if p.getenv(desktoplauncher.WSLDistroEnv) != "" || p.fileExists(desktoplauncher.WSLInteropPath) {
		program, err := p.lookPath("wt.exe")
		if err != nil {
			return Launcher{}, fmt.Errorf("%w: WSL without wt.exe on PATH: %v", ErrNoLauncher, err)
		}
		return Launcher{name: "wt.exe", program: program, arguments: windowsTerminalArguments}, nil
	}
	if p.getenv("DISPLAY") == "" && p.getenv("WAYLAND_DISPLAY") == "" {
		return Launcher{}, fmt.Errorf("%w: no graphical session (neither DISPLAY nor WAYLAND_DISPLAY is set)", ErrNoLauncher)
	}
	program, err := p.lookPath("konsole")
	if err != nil {
		return Launcher{}, fmt.Errorf("%w: konsole is not on PATH: %v", ErrNoLauncher, err)
	}
	return Konsole(program), nil
}

// Konsole returns the launcher that opens windows through the Konsole program at the path program.
func Konsole(program string) Launcher {
	return Launcher{name: "konsole", program: program, arguments: konsoleArguments, separate: separateKonsoleArguments}
}

// IsKonsole reports whether the launcher is Konsole, the one program that can run a window in a process of its own.
func (l Launcher) IsKonsole() bool {
	return l.separate != nil
}

// Open opens one window titled title that runs "<lymPath> reed attach" in dir, and returns once it has started.
// With separate false it returns pid 0.
// With separate true the window runs in a process of its own and the returned pid is that process's.
// The caller must check IsKonsole first: a launcher it reports false for cannot open a window in a process of its own.
func (l Launcher) Open(dir, title, lymPath string, separate bool) (int, error) {
	if !separate {
		return 0, l.OpenAttach(dir, title, lymPath)
	}
	if l.separate == nil {
		return 0, fmt.Errorf("termwindow: launcher %s cannot open a window in a process of its own; the caller must check IsKonsole first", l.name)
	}
	cmd := exec.Command(l.program, l.separate(dir, title, lymPath)...)
	proc.Detach(cmd)
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("termwindow: start %s: %w", l.name, err)
	}
	pid := cmd.Process.Pid
	logger.Info("termwindow: spawned terminal window", "launcher", l.name, "dir", dir, "title", title, "pid", pid)
	proc.Reap(cmd)
	return pid, nil
}

// konsoleArguments returns the arguments that open a new Konsole window, never a tab, with its tab titled title.
// Its login shell runs the attach line.
func konsoleArguments(dir, title, lymPath string) []string {
	return []string{"--workdir", dir, "-p", "tabtitle=" + title, "-e", "bash", "-lc", attachLine(lymPath, dir)}
}

// separateKonsoleArguments returns the arguments that open a new titled window running the attach line in a Konsole process of its own.
// The Konsole single-process setting does not change that.
func separateKonsoleArguments(dir, title, lymPath string) []string {
	return append([]string{"--separate"}, konsoleArguments(dir, title, lymPath)...)
}

// windowsTerminalArguments returns the arguments that open a new Windows Terminal window that runs wsl.exe in dir.
// Its login shell runs the attach line.
func windowsTerminalArguments(dir, title, lymPath string) []string {
	return []string{"-w", "new", "--title", title, "wsl.exe", "--cd", dir, "--", "bash", "-lc", escapeWindowsTerminal(attachLine(lymPath, dir))}
}

// nativeWindowsTerminalArguments returns the arguments that open a new Windows Terminal window in dir that runs the attach with no shell around it.
func nativeWindowsTerminalArguments(dir, title, lymPath string) []string {
	return []string{"-w", "new", "--title", escapeWindowsTerminal(title), "-d", escapeWindowsTerminal(dir), escapeWindowsTerminal(lymPath), "reed", "attach"}
}

// escapeWindowsTerminal escapes each ";" in argument as "\;", since Windows Terminal splits its own command line on ";".
func escapeWindowsTerminal(argument string) string {
	return strings.ReplaceAll(argument, ";", `\;`)
}

// OpenAttach opens one window titled title that runs `<lymPath> reed attach` in dir.
// It returns once the launcher process has started.
// On Linux and WSL the window closes when the attach exits 0.
// A tmux detach-client, or a session killed while its server keeps running, also exits 0 and closes the window.
// After any other attach exit, the window closes as soon as dir is removed within a bounded wait;
// otherwise it stays open as a shell.
// On native Windows, the Windows Terminal profile decides whether the window closes when the attach exits.
func (l Launcher) OpenAttach(dir, title, lymPath string) error {
	cmd := exec.Command(l.program, l.arguments(dir, title, lymPath)...)
	proc.Detach(cmd)
	logger.Info("termwindow: spawning terminal window", "launcher", l.name, "dir", dir, "title", title)
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("termwindow: start %s: %w", l.name, err)
	}
	proc.Reap(cmd)
	return nil
}

// pairGoneWaitSeconds bounds how long a window waits for the run's worktree to be removed after a nonzero attach exit.
// Past the bound, the window keeps an interactive shell.
const pairGoneWaitSeconds = 30

// attachLine returns the window's shell line,
// which waits up to pairGoneWaitSeconds seconds for the run's worktree to be removed after a nonzero attach exit.
func attachLine(lymPath, dir string) string {
	return attachLineWaiting(lymPath, dir, pairGoneWaitSeconds, time.Second)
}

// attachLineWaiting returns the window's shell line, which runs `<lymPath> reed attach`.
// The line exits with status 0 when the attach does.
// After any other exit, it prints the attach's status,
// then waits for `dir` to be removed, for at most `polls` times `pollInterval`.
// The line exits once `dir` is removed;
// if `dir` is still there when the wait ends, it keeps an interactive shell so the attach's output stays on screen.
func attachLineWaiting(lymPath, dir string, polls int, pollInterval time.Duration) string {
	sh := shell.Posix()
	pollSleep := strconv.FormatFloat(pollInterval.Seconds(), 'f', -1, 64)
	waitBound := time.Duration(polls) * pollInterval
	gone := "[ -d " + sh.Quote(dir) + " ] || exit 0"
	return sh.Chain(
		sh.Invoke(lymPath)+" reed attach",
		"status=$?",
		"if [ $status -eq 0 ]; then exit 0; fi",
		"echo "+sh.Quote("reed attach ended with status")+" $status "+sh.Quote(fmt.Sprintf("- waiting up to %s for the run worktree to be removed", waitBound)),
		"i=0",
		fmt.Sprintf("while [ $i -lt %d ]; do %s; sleep %s; i=$((i+1)); done", polls, gone, pollSleep),
		gone,
		"exec bash",
	)
}
