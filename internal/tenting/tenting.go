// Package tenting starts a program inside tenter, the standalone confinement program.
// It finds tenter on PATH and renders the shell line or the argument list that runs a program under `tenter run`.
// It decides nothing about when to confine: each caller reads its own switch and hands a Confinement on.
package tenting

import (
	"maps"
	"os/exec"
	"runtime"
	"slices"

	"github.com/Knatte18/loomyard/internal/shell"
)

// Program is the name tenter is looked up by on PATH.
const Program = "tenter"

// ConfigDirEnv is the environment variable that names the directory tenter reads its policy from.
const ConfigDirEnv = "TENTER_CONFIG_DIR"

// hostOS is the one operating system tenter runs on.
const hostOS = "linux"

// envProgram is the program that sets a started program's environment inside the confinement.
const envProgram = "env"

// innerShell and innerFlag are the POSIX shell tenter starts, and its flag, to run a shell line inside the confinement.
const (
	innerShell = "sh"
	innerFlag  = "-c"
)

// Confinement is the tenter a start runs inside, with the directory tenter reads its policy from.
// The zero value starts outside tenter.
type Confinement struct {
	// Tenter is the path of tenter; empty starts outside tenter.
	Tenter string
	// ConfigDir is the directory tenter reads its policy from;
	// empty leaves tenter to find its own from the start's working directory.
	ConfigDir string
}

// Look answers the path of tenter on PATH, and "" when none is installed or the host cannot run it.
func Look() string {
	if runtime.GOOS != hostOS {
		return ""
	}
	path, err := exec.LookPath(Program)
	if err != nil {
		return ""
	}
	return path
}

// Line returns the line, in sh's dialect, that runs line through a POSIX shell inside c.
// A non-empty ConfigDir is set for tenter alone, as a command-scoped assignment.
// The zero Confinement returns line unchanged.
func (c Confinement) Line(sh shell.Shell, line string) string {
	if c.Tenter == "" {
		return line
	}
	wrapped := sh.Invoke(c.Tenter) + " run -- " + sh.Quote(innerShell) + " " + innerFlag + " " + sh.Quote(line)
	if c.ConfigDir == "" {
		return wrapped
	}
	return sh.WithEnv(ConfigDirEnv, c.ConfigDir, wrapped)
}

// Absence answers why Look finds no tenter: the host cannot run it, or none is on PATH.
func Absence() string {
	if runtime.GOOS != hostOS {
		return Program + " runs on Linux alone"
	}
	return "no " + Program + " is on PATH"
}

// Argv returns the program and the arguments that run program with args, and env set, inside c.
// tenter passes on only the variables its policy keeps,
// so a non-empty env is set inside the confinement by starting program through env:
// an empty value removes its variable, and any other sets it.
// The zero Confinement returns program and args unchanged and leaves env to the caller.
// A ConfigDir is not set, since an argument list sets the program's environment, not tenter's.
func (c Confinement) Argv(program string, args []string, env map[string]string) (string, []string) {
	if c.Tenter == "" {
		return program, args
	}
	argv := []string{"run", "--"}
	if len(env) > 0 {
		names := slices.Sorted(maps.Keys(env))
		argv = append(argv, envProgram)
		// env reads its options before its assignments, so every removal comes first.
		for _, name := range names {
			if env[name] == "" {
				argv = append(argv, "-u", name)
			}
		}
		for _, name := range names {
			if env[name] != "" {
				argv = append(argv, name+"="+env[name])
			}
		}
	}
	return c.Tenter, append(append(argv, program), args...)
}
