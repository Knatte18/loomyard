// launch.go holds how the server starts a run's runner: the runner's command line, run user and mount steps.

package farmserve

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strconv"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// The flags of the runner mode, which the server writes and the runner reads.
const (
	runnerFlagUID        = "uid"
	runnerFlagGID        = "gid"
	runnerFlagMask       = "mask"
	runnerFlagReadOnly   = "read-only"
	runnerFlagStandIns   = "stand-ins"
	runnerFlagProbe      = "probe"
	runnerFlagToolchains = "toolchain-parent"
)

// RunUser is the identity of the farm's run user, which the commands of every run run as.
type RunUser struct {
	UID uint32
	GID uint32
}

// MountSteps is what a runner's mount steps act on.
type MountSteps struct {
	// Masks are the paths each covered by an empty tmpfs, which hides what the host keeps there.
	Masks []string
	// ReadOnly are mount points remounted read-only whatever their file system type.
	ReadOnly []string
}

// DefaultMountSteps returns the mount steps of a farm's runners outside tests.
// They mask the directories where the host's daemons, WSL's interop and WSLg keep their sockets,
// and the shared temporary directories.
func DefaultMountSteps() MountSteps {
	return MountSteps{Masks: []string{"/run", "/mnt/wsl", "/mnt/wslg", "/tmp", "/var/tmp", "/dev/shm"}}
}

// InitOptions is what a runner's init works with.
type InitOptions struct {
	// RunDir is the run's directory.
	RunDir string
	// Steps are the mount steps taken before anything runs.
	Steps MountSteps
	// StandIns bind-mounts each path of Steps.ReadOnly onto itself before the steps,
	// so a test directory stands in for a disk mount.
	// It marks the test-only non-root mode, in which a core file size hard limit below 1 is kept instead of refused.
	StandIns bool
	// User is the identity the commands drop to; nil keeps the init's own.
	User *RunUser
	// Probe ends the init once its seccomp filter is installed, with no run and an empty RunDir:
	// the start probe of a runner's namespaces.
	Probe bool
	// ToolchainParent holds the toolchain directory of each language, whose distributions the run's commands may use.
	ToolchainParent string
	// Input, Output and Result become the commands' process's stdin, stdout and file descriptor 3.
	Input, Output, Result *os.File
}

// ParseRunnerArgs reads the arguments the server starts a runner with, those after the mode word.
// They name one run directory, or none with the probe flag.
// It returns the options of the runner's init, with no input, output or result.
// It returns an error for arguments the server never writes.
func ParseRunnerArgs(args []string) (InitOptions, error) {
	flags := flag.NewFlagSet(RunnerMode, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	uid := flags.Int64(runnerFlagUID, -1, "")
	gid := flags.Int64(runnerFlagGID, -1, "")
	var opts InitOptions
	flags.Func(runnerFlagMask, "", func(path string) error {
		opts.Steps.Masks = append(opts.Steps.Masks, path)
		return nil
	})
	flags.Func(runnerFlagReadOnly, "", func(path string) error {
		opts.Steps.ReadOnly = append(opts.Steps.ReadOnly, path)
		return nil
	})
	flags.BoolVar(&opts.StandIns, runnerFlagStandIns, false, "")
	flags.BoolVar(&opts.Probe, runnerFlagProbe, false, "")
	flags.StringVar(&opts.ToolchainParent, runnerFlagToolchains, lymdirs.FarmToolchainParent, "")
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
	if *uid >= 0 {
		opts.User = &RunUser{UID: uint32(*uid), GID: uint32(*gid)}
	}
	return opts, nil
}

// launch is how the server starts each run's runner.
type launch struct {
	// binary is the farm server binary whose runner mode runs the run.
	binary string
	// user is the run user the commands drop to, who owns the run's directory; nil keeps the server's identity.
	user *RunUser
	// toolchains holds the toolchain directories of the runs; empty leaves the runner the farm's toolchain parent.
	toolchains string
	// nonRoot starts the runner as the non-root mode does.
	// It gets a user namespace of its own when the kernel allows one, else it shares the server's.
	// Each path of steps.ReadOnly is bind-mounted onto itself first.
	nonRoot bool
	steps   MountSteps
	// log takes the runner's standard error; nil leaves it the server's.
	log *os.File
}

// args returns the runner mode's command line, after the binary, for the run directory runDir.
func (l launch) args(runDir string) []string {
	return append(l.modeArgs(), runDir)
}

// probeArgs returns the runner mode's command line, after the binary, of the start probe of a runner's namespaces.
func (l launch) probeArgs() []string {
	return append(l.modeArgs(), "-"+runnerFlagProbe)
}

// startInNamespaces calls start, which starts a process in a runner's namespaces, with nested set in the non-root mode.
// When the kernel refuses that process a user namespace of its own, start is called again with nested unset,
// so the namespaces sit in the server's user namespace.
func (l launch) startInNamespaces(start func(nested bool) error) error {
	err := start(l.nonRoot)
	if err != nil && l.nonRoot && refusesUserNamespace(err) {
		logger.Warn("farmserve: a runner's own user namespace was refused, so its namespaces sit in the server's", "err", err)
		err = start(false)
	}
	return err
}

// modeArgs returns the mode word and the flags of the runner mode, which name the run user and the mount steps.
func (l launch) modeArgs() []string {
	args := []string{RunnerMode}
	if l.user != nil {
		args = append(args,
			"-"+runnerFlagUID, strconv.FormatUint(uint64(l.user.UID), 10),
			"-"+runnerFlagGID, strconv.FormatUint(uint64(l.user.GID), 10))
	}
	for _, path := range l.steps.Masks {
		args = append(args, "-"+runnerFlagMask, path)
	}
	for _, path := range l.steps.ReadOnly {
		args = append(args, "-"+runnerFlagReadOnly, path)
	}
	if l.nonRoot {
		args = append(args, "-"+runnerFlagStandIns)
	}
	if l.toolchains != "" {
		args = append(args, "-"+runnerFlagToolchains, l.toolchains)
	}
	return args
}
