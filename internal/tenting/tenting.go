// Package tenting starts a program inside tenter, the standalone confinement program.
// It finds tenter on PATH and renders the shell line or the argument list that runs a program under `tenter run`.
// It resolves the config directory and placeholder values an agent of a hub starts with.
// It checks a start before it is made, so a refusal or a missing layer is known before the session starts.
// It decides nothing about when to confine: each caller reads its own switch and hands a Confinement on.
package tenting

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shell"
)

// Program is the name tenter is looked up by on PATH.
const Program = "tenter"

// ConfigDirEnv is the environment variable that names the directory tenter reads its policy from.
const ConfigDirEnv = "TENTER_CONFIG_DIR"

// grantsFileName is the file in a config directory that holds tenter's policy.
const grantsFileName = "grants.yaml"

// The placeholders an agent's start fills when the config directory declares them.
// Each holds a path that differs between machines, so the shared config names it by placeholder alone.
const (
	// PlaceholderWorktree is the root of the worktree the agent works in.
	PlaceholderWorktree = "worktree"
	// PlaceholderBolt is the hub's Bolt checkout.
	PlaceholderBolt = "bolt"
	// PlaceholderGitCommonDir is the git common directory of the agent's worktree.
	PlaceholderGitCommonDir = "git_common_dir"
	// PlaceholderBoltGitCommonDir is the git common directory of the hub's Bolt checkout.
	// It holds that checkout's hooks and git config.
	PlaceholderBoltGitCommonDir = "bolt_git_common_dir"
)

// hostOS is the one operating system tenter runs on.
const hostOS = "linux"

// envProgram is the program that sets a started program's environment inside the confinement.
const envProgram = "env"

// innerShell and innerFlag are the POSIX shell tenter starts, and its flag, to run a shell line inside the confinement.
const (
	innerShell = "sh"
	innerFlag  = "-c"
)

// shellName matches a variable name a POSIX shell can expand.
var shellName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// setFlag is `tenter run`'s flag that gives a placeholder its value for one start.
const setFlag = "--set"

// checkLine is the shell line a check runs inside tenter: the empty command, which starts nothing more.
const checkLine = ":"

// checkTimeout bounds a check's tenter start, which ends as soon as its empty shell line does.
const checkTimeout = 30 * time.Second

// refusedStatus is tenter's exit status for a start it refuses, such as one on a config not approved.
const refusedStatus = 125

// notEnforcedPrefix opens the line tenter prints for a start that goes on without some layers.
const notEnforcedPrefix = Program + ": not enforced: "

// ErrRefused marks a start tenter refused, such as one on a config directory not approved.
var ErrRefused = errors.New("tenter refused the start")

// Confinement is the tenter a start runs inside, with the directory tenter reads its policy from.
// The zero value starts outside tenter.
type Confinement struct {
	// Tenter is the path of tenter; empty starts outside tenter.
	Tenter string
	// ConfigDir is the directory tenter reads its policy from;
	// empty leaves tenter to find its own from the start's working directory.
	ConfigDir string
	// Values gives placeholders of the config directory their values for this start, by name.
	Values map[string]string
}

// Check is what tenter reports of a start it lets go on.
type Check struct {
	// NotEnforced names each layer the machine lacks, as tenter lists them, such as `namespaces (...)`;
	// empty when every layer is enforced.
	NotEnforced string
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

// ForAgent returns the Confinement an agent of a hub starts in, under the tenter at tenterPath.
// Every agent of the hub reads the one config directory in the hub's Bolt checkout at boltDir.
// No worktree, task or role has a policy of its own, and a config directory in a worktree is never read.
// The worktree root, the Bolt checkout and the git common directory of each differ between machines,
// so each is passed as the value of its placeholder, and only for a placeholder the config directory declares:
// a value fills what the policy names and grants nothing of its own.
// An empty boltDir, for a start outside a hub, leaves tenter to find its own config directory.
// It fails when the grants file cannot be read or parsed, or when a declared git common directory cannot be found.
func ForAgent(tenterPath, boltDir, worktreeRoot string) (Confinement, error) {
	confinement := Confinement{Tenter: tenterPath}
	if boltDir == "" {
		return confinement, nil
	}
	confinement.ConfigDir = filepath.Join(boltDir, lymdirs.TenterConfigDirName)
	declared, err := DeclaredPlaceholders(confinement.ConfigDir)
	if err != nil {
		return Confinement{}, err
	}
	values := map[string]string{}
	if declared[PlaceholderWorktree] {
		values[PlaceholderWorktree] = worktreeRoot
	}
	if declared[PlaceholderBolt] {
		values[PlaceholderBolt] = boltDir
	}
	if declared[PlaceholderGitCommonDir] {
		geometry, err := dotgit.Read(worktreeRoot)
		if err != nil {
			return Confinement{}, fmt.Errorf("tenting: find the git common directory of %s for the placeholder %s: %w; way forward: repair the .git entry of %s", worktreeRoot, PlaceholderGitCommonDir, err, worktreeRoot)
		}
		values[PlaceholderGitCommonDir] = geometry.CommonDir
	}
	if declared[PlaceholderBoltGitCommonDir] {
		geometry, err := dotgit.Read(boltDir)
		if err != nil {
			return Confinement{}, fmt.Errorf("tenting: find the git common directory of %s for the placeholder %s: %w; way forward: repair the .git entry of %s", boltDir, PlaceholderBoltGitCommonDir, err, boltDir)
		}
		values[PlaceholderBoltGitCommonDir] = geometry.CommonDir
	}
	if len(values) > 0 {
		confinement.Values = values
	}
	return confinement, nil
}

// DeclaredPlaceholders answers the names of the placeholders the grants file in configDir declares.
// It reads the `placeholders` section alone and leaves every other check of the file to tenter.
// A missing config directory or grants file declares none, and tenter refuses the start that names it.
func DeclaredPlaceholders(configDir string) (map[string]bool, error) {
	path := filepath.Join(configDir, grantsFileName)
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tenting: read %s: %w; way forward: make the file readable", path, err)
	}
	var file struct {
		Placeholders map[string]yaml.Node `yaml:"placeholders"`
	}
	if err := yaml.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("tenting: parse the placeholders of %s: %w; way forward: fix the file, then approve it with %s", path, err, Confinement{ConfigDir: configDir}.ApproveLine())
	}
	declared := make(map[string]bool, len(file.Placeholders))
	for name := range file.Placeholders {
		declared[name] = true
	}
	return declared, nil
}

// Line returns the line, in sh's dialect, that runs line through a POSIX shell inside c.
// A non-empty ConfigDir is set for tenter alone, as a command-scoped assignment.
// The zero Confinement returns line unchanged.
func (c Confinement) Line(sh shell.Shell, line string) string {
	return c.LineWithEnv(sh, line, nil)
}

// LineWithEnv returns the line, in sh's dialect, that runs line through a POSIX shell inside c.
// The variable each NAME=value entry of env names is set for that shell.
// tenter passes on only the variables its policy keeps, so they are set inside the confinement, through env.
// The returned line holds each name alone, so a log of it shows no value:
// the value is the one the outer shell holds, which the caller sets in that shell's environment.
// A name the shell cannot expand is left out.
// A non-empty ConfigDir is set for tenter alone.
// The zero Confinement returns line unchanged.
func (c Confinement) LineWithEnv(sh shell.Shell, line string, env []string) string {
	if c.Tenter == "" {
		return line
	}
	words := []string{sh.Invoke(c.Tenter), "run"}
	for _, name := range slices.Sorted(maps.Keys(c.Values)) {
		words = append(words, setFlag, sh.Quote(name+"="+c.Values[name]))
	}
	words = append(words, "--")
	if len(env) > 0 {
		words = append(words, sh.Quote(envProgram))
		for _, entry := range env {
			// The name is checked before it goes into the line unquoted.
			if name, _, _ := strings.Cut(entry, "="); shellName.MatchString(name) {
				words = append(words, name+`="$`+name+`"`)
			}
		}
	}
	words = append(words, sh.Quote(innerShell), innerFlag, sh.Quote(line))
	wrapped := strings.Join(words, " ")
	if c.ConfigDir == "" {
		return wrapped
	}
	return sh.WithEnv(ConfigDirEnv, c.ConfigDir, wrapped)
}

// runArgs returns `run` and a `--set <name>=<value>` pair for each of c's Values, in name order.
func (c Confinement) runArgs() []string {
	args := []string{"run"}
	for _, name := range slices.Sorted(maps.Keys(c.Values)) {
		args = append(args, setFlag, name+"="+c.Values[name])
	}
	return args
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
// A ConfigDir is not set, since an argument list sets the program's environment, not tenter's:
// the caller sets ConfigDirEnv in tenter's own environment.
func (c Confinement) Argv(program string, args []string, env map[string]string) (string, []string) {
	if c.Tenter == "" {
		return program, args
	}
	argv := append(c.runArgs(), "--")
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

// ApproveLine returns the command the operator runs, from a terminal outside tenter, to review and approve c's config.
func (c Confinement) ApproveLine() string {
	if c.ConfigDir == "" {
		return "`" + Program + " approve` in the start's worktree"
	}
	return "`" + ConfigDirEnv + "=" + c.ConfigDir + " " + Program + " approve`"
}

// Check starts tenter under c once from dir, running an empty shell line, as a session's start from dir would.
// It answers the layers tenter reports it does not enforce.
// A start tenter refuses, or whose shell cannot run, is an error that matches ErrRefused and holds tenter's output.
// A config directory not approved, or approved on a layer that is missing now, is such a refusal.
// A change to the config, such as one a pull brought in, therefore stops the next start until the operator approves it.
// A tenter that cannot be started at all is an error that does not match ErrRefused.
// The check runs in the caller's namespaces and environment, less any inherited ConfigDirEnv,
// so it predicts a pane's start only when the caller runs outside tenter and the pane inherits no ConfigDirEnv.
func (c Confinement) Check(dir string) (Check, error) {
	return c.CheckLine(dir, checkLine)
}

// CheckLine starts tenter under c once from dir, running line through a POSIX shell.
// A caller can so prove what a start from dir may reach before code depends on it.
// It answers the layers tenter reports it does not enforce.
// A start tenter refuses, or a line that exits non-zero, is an error that matches ErrRefused.
// That error holds the start's standard error.
// A tenter that cannot be started at all is an error that does not match ErrRefused.
func (c Confinement) CheckLine(dir, line string) (Check, error) {
	ctx, cancel := context.WithTimeout(context.Background(), checkTimeout)
	defer cancel()
	program, args := c.Argv(innerShell, []string{innerFlag, line}, nil)
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	// An inherited config directory would steer tenter away from the one c names, or the one dir leads it to.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool { return strings.HasPrefix(entry, ConfigDirEnv+"=") })
	if c.ConfigDir != "" {
		cmd.Env = append(cmd.Env, ConfigDirEnv+"="+c.ConfigDir)
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	logger.Info("tenting: spawning a check of a tenter start", "exe", program, "args", args, "dir", dir, "configDir", c.ConfigDir)
	err := cmd.Run()
	logger.Info("tenting: the check of a tenter start ended", "dir", dir, "error", err)
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return checkOf(0, stderr.String())
	case errors.As(err, &exitErr) && exitErr.ExitCode() > 0:
		return checkOf(exitErr.ExitCode(), stderr.String())
	}
	return Check{}, fmt.Errorf("tenting: start %s for a check from %s: %w", program, dir, err)
}

// LayerNames answers the names of the layers in notEnforced, as Check reports them, without their reasons:
// `namespaces (user namespaces are restricted), terminal (...)` names namespaces and terminal.
func LayerNames(notEnforced string) []string {
	var names []string
	depth, start := 0, 0
	for i, r := range notEnforced + "," {
		switch {
		case r == '(':
			depth++
		case r == ')':
			depth--
		case r == ',' && depth == 0:
			name, _, _ := strings.Cut(strings.TrimSpace(notEnforced[start:i]), " ")
			if name != "" {
				names = append(names, name)
			}
			start = i + 1
		}
	}
	return names
}

// checkOf reads a check's exit status and standard error into what tenter reported.
// A status of 0 lets the start go on, with the layers of tenter's `not enforced` line;
// any other status is a refusal holding tenter's output.
func checkOf(status int, stderr string) (Check, error) {
	output := strings.TrimSpace(stderr)
	if status != 0 {
		if status != refusedStatus {
			output = fmt.Sprintf("the start's shell exited %d: %s", status, output)
		}
		return Check{}, fmt.Errorf("%w: %s", ErrRefused, output)
	}
	for line := range strings.Lines(output) {
		if layers, found := strings.CutPrefix(strings.TrimSpace(line), notEnforcedPrefix); found {
			return Check{NotEnforced: layers}, nil
		}
	}
	return Check{}, nil
}
