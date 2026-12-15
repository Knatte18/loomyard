// freeze.go runs a git child through tenter's freeze verb while a tenter start that checks git trees is registered.
// It decides whether a child runs through the verb, builds the verb's command line and reads the verb's refusals.
// It also waits for a git under the verb to start.

package gitexec

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/tenting"
)

// freezeVerb is tenter's verb that runs a command while every start that can write what it reads is frozen and checked.
const freezeVerb = "freeze"

// freezeRefusedStatus is the exit status of a freeze verb that refused and ran no command.
const freezeRefusedStatus = 125

// freezeCannotRunStatus is the exit status of a freeze verb that could not run its command.
const freezeCannotRunStatus = 126

// freezeStartStep is the step the verb names when it refuses because it could not start its command.
const freezeStartStep = "start the command in the cgroup"

// gitStartPoll is how often an attempt under the verb looks for the first line git traces.
const gitStartPoll = time.Second

// freezeHostOS is the one operating system tenter runs on.
const freezeHostOS = "linux"

// runtimeDirEnv names the user's runtime directory, under which tenter's starts register.
const runtimeDirEnv = "XDG_RUNTIME_DIR"

// runtimeDirFallbackRoot holds the user's runtime directory, by uid, where runtimeDirEnv is no absolute path.
const runtimeDirFallbackRoot = "/run/user"

// registrationDirName is the directory under the user's runtime directory that tenter's git-checking starts register in.
const registrationDirName = "tenter"

// registrationSuffix ends the name of each start's registration file.
const registrationSuffix = ".json"

// lymBinary answers the lym binary that runs tenter's freeze verb.
// It is a variable only so a test can run the verb through its own binary.
var lymBinary = selfexec.LymBinary

// freezeSkipped is set once SkipFreeze is called.
var freezeSkipped atomic.Bool

// SkipFreeze makes every later git child of this process run without tenter's freeze verb.
// A process calls it when it runs git only on trees no tenter start can write, such as a gate farm's own copies.
// The verb may not run in such a process at all.
// A tenter start registered on the machine then neither holds nor refuses that git.
func SkipFreeze() {
	freezeSkipped.Store(true)
}

// FreezeRefusedError reports that tenter's freeze verb refused a git command, so git did not run.
// The verb refuses while a start it must hold holds a git lock, and when its hold times out.
// It also refuses when its check finds a change it cannot settle, and when it cannot make the command's cgroup.
// It refuses too while a matching start is orphaned or unsettled, or its registration lock stays held,
// and its line then names the way forward.
// Stderr holds the verb's lines, the refusal's way forward among them.
type FreezeRefusedError struct {
	Args   []string
	Dir    string
	Stderr string
}

// Error renders "git <args>: not run, `lym tenter freeze` refused it".
// It appends ": <trimmed stderr>" only when the trimmed stderr is not empty.
func (e *FreezeRefusedError) Error() string {
	rendered := make([]string, len(e.Args))
	for i, arg := range e.Args {
		rendered[i] = renderArg(arg)
	}
	msg := fmt.Sprintf("git %s: not run, `%s %s %s` refused it", strings.Join(rendered, " "), tenting.HostCommand, tenting.Program, freezeVerb)
	if stderr := strings.TrimSpace(e.Stderr); stderr != "" {
		msg += ": " + stderr
	}
	return msg
}

// gitCommandLine returns the program and arguments that start a git child, which program runs with argv.
// It is program itself, or the lym binary running tenter's freeze verb over program, with frozen set.
// A child runs through the verb on Linux while a start is registered, unless this process runs inside a tent:
// a tented process cannot hold a start, and its own git is confined with it.
// It runs without the verb too once SkipFreeze was called.
// Under go test the lym binary is the test binary, so the child runs without the verb.
// It fails when the lym binary cannot be found while a start is registered.
// git run then could meet what a start's program wrote unchecked.
func gitCommandLine(program string, argv []string) (startProgram string, args []string, frozen bool, err error) {
	if runtime.GOOS != freezeHostOS || tenting.Inside() || freezeSkipped.Load() || !startRegistered() {
		return program, argv, false, nil
	}
	lym, err := lymBinary()
	if errors.Is(err, selfexec.ErrTestBinary) {
		return program, argv, false, nil
	}
	if err != nil {
		return "", nil, false, fmt.Errorf("gitexec: find the lym binary that runs git under `%s %s %s`: %w",
			tenting.HostCommand, tenting.Program, freezeVerb, err)
	}
	return lym, append([]string{tenting.Program, freezeVerb, "--", program}, argv...), true, nil
}

// freezeStartRefusedForEAGAIN reports whether the verb's exit code and stderr say git's start was refused for EAGAIN.
// The verb exits with one status or the other by whether it held a start, and prints the start's own error.
// A refusal of another step can carry EAGAIN from a lasting limit, so at the refusal status only a refused start counts.
func freezeStartRefusedForEAGAIN(exitCode int, stderr string) bool {
	refusedStart := exitCode == freezeRefusedStatus && strings.Contains(stderr, freezeStartStep)
	return (refusedStart || exitCode == freezeCannotRunStatus) && strings.Contains(stderr, syscall.EAGAIN.Error())
}

// armOnceGitStarts calls arm once the file at tracePath holds the first line git traces, which it writes as it starts.
// It returns a function that ends the wait and stops what arm started.
func armOnceGitStarts(tracePath string, arm func() (stop func() bool)) (stop func()) {
	ended := make(chan struct{})
	finished := make(chan struct{})
	var stopArmed func() bool
	go func() {
		defer close(finished)
		tick := time.NewTicker(gitStartPoll)
		defer tick.Stop()
		for {
			select {
			case <-ended:
				return
			case <-tick.C:
				if info, err := os.Stat(tracePath); err == nil && info.Size() > 0 {
					stopArmed = arm()
					return
				}
			}
		}
	}()
	return func() {
		close(ended)
		<-finished
		if stopArmed != nil {
			stopArmed()
		}
	}
}

// startRegistered reports whether tenter's registration directory may hold a start's registration file.
// A directory that cannot be read counts as holding one, so the freeze verb decides.
func startRegistered() bool {
	entries, err := os.ReadDir(registrationDir())
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), registrationSuffix) {
			return true
		}
	}
	return false
}

// registrationDir returns the directory tenter's git-checking starts register in:
// tenter's directory under the user's runtime directory, which is runtimeDirEnv when that is an absolute path.
func registrationDir() string {
	runtimeDir := os.Getenv(runtimeDirEnv)
	if !filepath.IsAbs(runtimeDir) {
		runtimeDir = filepath.Join(runtimeDirFallbackRoot, strconv.Itoa(os.Getuid()))
	}
	return filepath.Join(runtimeDir, registrationDirName)
}
