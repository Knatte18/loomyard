// Package farmjob declares the one interface through which a farm runs a tier's commands:
// a job goes in as a tree, its commands and its toolchain, and a result comes out.
//
// Every field of a job is data of one of two sides.
// The caller's request gives the tier's label, the commands' lines and directories, the guards and the timeout.
// It also gives a prebuild's parallel, revision and modified mark.
// The farm, from its run directory, gives the tree, the toolchain's path and the overrides.
// It also gives a prebuild's store and environment and the hook on the first command.
// The farm composes each command's environment from entries of both.
package farmjob

import (
	"context"
	"io"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
)

// Jobs runs a farm's jobs and keeps the store of the binaries their prebuilds leave.
// One implementer serves both, since how a prebuild keeps and holds a binary is its own.
type Jobs interface {
	// Run runs job, writing the output of its commands to output, and returns how it ended.
	// A job that cannot run names why in the result's Refusal.
	// The end of ctx ends every process of the job.
	Run(ctx context.Context, job Job, output io.Writer) farmwire.RunResult

	// RemovePrebuilt removes the binary at path from a store of prebuilt binaries and reports whether it did.
	// It removes no binary that a job holds.
	RemovePrebuilt(path string) bool

	// IsPrebuiltHold reports whether the file at path marks a job's hold on a binary of a prebuilt store.
	// A trim of the store leaves such a mark alone.
	IsPrebuiltHold(path string) bool
}

// Job is one run of a tier's commands in a tree.
type Job struct {
	// Tier is the label of the tier.
	Tier string
	// Tree is the root directory of the files the commands run on.
	Tree string
	// Commands run in this order, and the Env of each is its whole environment.
	Commands []farmwire.TierCommand
	// Toolchain is the path of the toolchain program the run uses.
	// Each command's PATH already opens with its directory, so an implementer needs it only to build with it.
	Toolchain string
	// Final wins over every command's environment.
	Final Overrides
	// Guards bounds the commands' processes.
	Guards Guards
	// Timeout is how long the job may run.
	Timeout time.Duration
	// Prebuild asks for the program under test to be built before the commands; nil asks for none.
	Prebuild *Prebuild
	// FirstPassed is called once the first command passed and before the next starts; nil asks for no call.
	FirstPassed func()
}

// Overrides are the changes to every command's environment that win over what the command holds.
type Overrides struct {
	// Set holds the entries to set, each as NAME=value.
	Set []string
	// Unset holds the names of the variables to unset.
	Unset []string
	// GoFlags holds the flags to append to GOFLAGS.
	GoFlags []string
}

// Guards are the bounds a job's processes run under.
type Guards struct {
	// PipeWaitDelay is how long a command's output is still read after its shell exits.
	PipeWaitDelay time.Duration
	// SamplePeriod is how often the guards sample the commands' processes.
	SamplePeriod time.Duration
	// BusyQuit is the CPU watchdog's busy window.
	BusyQuit time.Duration
	// Watching turns the CPU watchdog on.
	Watching bool
	// MemoryQuit is how many bytes a test binary's process tree may hold before the memory guard kills it.
	MemoryQuit int64
	// MemoryGuarding turns the memory guard on.
	MemoryGuarding bool
}

// Prebuild is the build of the program under test that runs once, before a job's commands.
type Prebuild struct {
	// Parallel is the `-p` value of the build.
	Parallel int
	// StoreDir is the directory of the store the built binary is kept in.
	StoreDir string
	// Env is the environment of the build.
	Env []string
	// Revision is the caller's commit, which the build records.
	Revision string
	// Modified reports uncommitted changes in the caller's worktree, which the build records too.
	Modified bool
}
