// launch.go holds how the server starts a run's runner: the runner's command line and mount steps.

package farmserve

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/netlog"
)

// The flags of the runner mode.
const (
	runnerFlagMask       = "mask"
	runnerFlagReadOnly   = "read-only"
	runnerFlagWritable   = "writable"
	runnerFlagOwnedCopy  = "owned-copy"
	runnerFlagView       = "view"
	runnerFlagBind       = "bind"
	runnerFlagStandIns   = "stand-ins"
	runnerFlagProbe      = "probe"
	runnerFlagToolchains = "toolchain-parent"
)

// MountSteps is what a runner's mount steps act on.
type MountSteps struct {
	// Masks are the paths each covered by an empty tmpfs, which hides what the host keeps there.
	Masks []string
	// ReadOnly are mount points remounted read-only whatever their file system type.
	ReadOnly []string
	// Writable, for tests, are mount points left writable whatever their file system type.
	// Each path holds no symlink.
	// Empty in every runner outside tests, which so writes no disk but its view's directories.
	Writable []string
	// OwnedCopies are directories each covered by a read-only tmpfs of copies of their regular files.
	// The runner's user owns the copies.
	// In the runner's own user namespace a file of an unmapped uid, root's among them, reads as owned by the overflow uid.
	// A program that accepts only a file of root or its own user refuses such a file but accepts its copy.
	// ssh is one, for each file its config includes.
	OwnedCopies []string
	// View is what the runner sees of the farm's roots;
	// the zero View leaves the root as the server sees it.
	View RunView
}

// RunView is a directory a runner sees in place of the one mounted there.
// It is an empty tmpfs that holds the bound directories alone, so no other run or peer is reached through it.
type RunView struct {
	// Root is the directory the view covers;
	// empty covers none.
	Root string
	// Binds are the directories the view holds, one below another after it.
	Binds []ViewBind
}

// ViewBind is one directory of a RunView, which its runner may write.
type ViewBind struct {
	// Name is the directory's path below the view's root: a plain name, or a directory that an earlier bind's source holds.
	Name string
	// Source is the directory bound there, named as it was before the view covered its root.
	Source string
}

// DefaultMountSteps returns the mount steps of a farm's runners outside tests.
// They mask the directories where the host's daemons, WSL's interop and WSLg keep their sockets,
// and the shared temporary directories.
// They copy the directory whose files ssh's system config includes, so a run's ssh reads that config as the host's does.
func DefaultMountSteps() MountSteps {
	return MountSteps{
		Masks:       []string{"/run", "/mnt/wsl", "/mnt/wslg", "/tmp", "/var/tmp", "/dev/shm"},
		OwnedCopies: []string{"/etc/ssh/ssh_config.d"},
	}
}

// InitOptions is what a runner's init works with.
type InitOptions struct {
	// RunDir is the run's directory.
	RunDir string
	// Steps are the mount steps taken before anything runs.
	Steps MountSteps
	// StandIns bind-mounts each path of Steps.ReadOnly, with the mounts below it, onto itself before the steps,
	// so a test directory stands in for a disk mount.
	// It then does the same with each path of Steps.Writable, which may lie below one of those.
	// It marks the test-only mode, in which a core file size hard limit below 1 is kept instead of refused.
	StandIns bool
	// Probe ends the init once its seccomp filter is installed, with no run and an empty RunDir:
	// the start probe of a runner's namespaces.
	Probe bool
	// ToolchainParent holds the toolchain directory of each language, whose distributions the run's commands may use.
	ToolchainParent string
	// Input, Output and Result become the commands' process's stdin, stdout and file descriptor 3.
	Input, Output, Result *os.File
}

// ParseRunnerArgs reads the arguments a runner is started with, those after the mode word.
// They name one run directory, or none with the probe flag.
// It returns the options of the runner's init, with no input, output or result.
func ParseRunnerArgs(args []string) (InitOptions, error) {
	flags := flag.NewFlagSet(RunnerMode, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	var opts InitOptions
	flags.Func(runnerFlagMask, "", func(path string) error {
		opts.Steps.Masks = append(opts.Steps.Masks, path)
		return nil
	})
	flags.Func(runnerFlagReadOnly, "", func(path string) error {
		opts.Steps.ReadOnly = append(opts.Steps.ReadOnly, path)
		return nil
	})
	flags.Func(runnerFlagWritable, "", func(path string) error {
		opts.Steps.Writable = append(opts.Steps.Writable, path)
		return nil
	})
	flags.Func(runnerFlagOwnedCopy, "", func(path string) error {
		opts.Steps.OwnedCopies = append(opts.Steps.OwnedCopies, path)
		return nil
	})
	flags.StringVar(&opts.Steps.View.Root, runnerFlagView, "", "")
	flags.Func(runnerFlagBind, "", func(bind string) error {
		name, source, found := strings.Cut(bind, "=")
		if !found || !filepath.IsLocal(name) || filepath.Clean(name) == "." {
			return fmt.Errorf("the bind %q names no directory of the view", bind)
		}
		opts.Steps.View.Binds = append(opts.Steps.View.Binds, ViewBind{Name: name, Source: source})
		return nil
	})
	flags.BoolVar(&opts.StandIns, runnerFlagStandIns, false, "")
	flags.BoolVar(&opts.Probe, runnerFlagProbe, false, "")
	flags.StringVar(&opts.ToolchainParent, runnerFlagToolchains, netdirs.FarmToolchainParent, "")
	if err := flags.Parse(args); err != nil {
		return InitOptions{}, fmt.Errorf("farmserve: read the runner's arguments %q: %w", args, err)
	}
	directories := 1
	if opts.Probe {
		directories = 0
	}
	if flags.NArg() != directories {
		return InitOptions{}, fmt.Errorf("farmserve: the runner takes one run directory, or none with -%s, got %q",
			runnerFlagProbe, flags.Args())
	}
	opts.RunDir = flags.Arg(0)
	return opts, nil
}

// launch is how the server starts each run's runner.
type launch struct {
	// binary is the farm server binary whose runner mode runs the run.
	binary string
	// toolchains holds the toolchain directories of the runs;
	// empty leaves the runner the farm's toolchain parent.
	toolchains string
	// standIns starts the runner in the test-only mode:
	// each path of steps.ReadOnly, then each of steps.Writable, is bind-mounted onto itself first.
	standIns bool
	steps    MountSteps
	// log takes the runner's standard error;
	// nil leaves it the server's.
	log *os.File
	// as is the identity the runner and the run's every process run as.
	as runIdentity
}

// bind sets the namespaces and the identity cmd, a runner's process, runs in.
// nested puts the namespaces in a user namespace of their own.
// A runner of another identity than the server's gets nothing of the server's environment but its PATH.
// The run's commands may read their runner's environment, and the operator's may hold secrets.
func (l launch) bind(cmd *exec.Cmd, nested bool) {
	cmd.SysProcAttr = runnerAttributes(nested, l.as)
	if l.as.separate() {
		cmd.Env = []string{"PATH=" + os.Getenv("PATH")}
		// The server's own directory may be one the identity cannot reach.
		cmd.Dir = "/"
	}
}

// args returns the runner mode's command line, after the binary, for the run of dir.
// The runner sees that run's directory and its peer's caches alone.
func (l launch) args(dir runDir) []string {
	l.steps.View = dir.runView()
	return append(l.modeArgs(), dir.view)
}

// probeArgs returns the runner mode's command line, after the binary, of the start probe of a runner's namespaces.
func (l launch) probeArgs() []string {
	return append(l.modeArgs(), "-"+runnerFlagProbe)
}

// startInNamespaces calls start, which starts a process in a runner's namespaces, with nested set:
// the namespaces then sit in a user namespace of their own, which is what lets a server without root make them.
// When the kernel refuses that process a user namespace of its own, start is called again with nested unset,
// so the namespaces sit in the server's user namespace.
// The error after two failed starts wraps both starts' errors.
// A runner of another identity than the server's is never started in the server's user namespace.
func (l launch) startInNamespaces(start func(nested bool) error) error {
	nestedErr := start(true)
	if nestedErr == nil || l.as.separate() || !refusesUserNamespace(nestedErr) {
		return nestedErr
	}
	netlog.Warn("farmserve: a runner's own user namespace was refused, so its namespaces sit in the server's", "err", nestedErr)
	if err := start(false); err != nil {
		return fmt.Errorf("in a user namespace of its own: %w; in the server's user namespace: %w", nestedErr, err)
	}
	return nil
}

// modeArgs returns the farm command word, the runner mode's word and its flags, which name the mount steps.
func (l launch) modeArgs() []string {
	args := []string{farmwire.FarmCommand, RunnerMode}
	for _, path := range l.steps.Masks {
		args = append(args, "-"+runnerFlagMask, path)
	}
	for _, path := range l.steps.ReadOnly {
		args = append(args, "-"+runnerFlagReadOnly, path)
	}
	for _, path := range l.steps.Writable {
		args = append(args, "-"+runnerFlagWritable, path)
	}
	for _, path := range l.steps.OwnedCopies {
		args = append(args, "-"+runnerFlagOwnedCopy, path)
	}
	if l.steps.View.Root != "" {
		args = append(args, "-"+runnerFlagView, l.steps.View.Root)
	}
	for _, bind := range l.steps.View.Binds {
		args = append(args, "-"+runnerFlagBind, bind.Name+"="+bind.Source)
	}
	if l.standIns {
		args = append(args, "-"+runnerFlagStandIns)
	}
	if l.toolchains != "" {
		args = append(args, "-"+runnerFlagToolchains, l.toolchains)
	}
	return args
}
