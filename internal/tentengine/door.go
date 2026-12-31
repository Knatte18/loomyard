// door.go holds lym's part of the door in a tent: the call out, whom a call outside is for,
// and the lock that keeps the camp's renewal from cutting a call.

package tentengine

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/proc"
)

const (
	// DoorCommand is the name the policy lists lym's doorman under.
	// It is not `lym`, since tenter would then put its own program in the place of lym in the tent.
	DoorCommand = "lym-outside"
	// outsideCommand is the command of tenter that has a listed command run outside the tent.
	outsideCommand = "outside"
	// doorProcess is the first argument of the process of tenter that starts the commands outside.
	doorProcess = "door-process"
	// doorLockName is the file in the hub's scratch directory that each call through the door holds shared.
	doorLockName = "door.lock"
)

// The variables tenter gives a command outside, which say whose tent asks for it.
const (
	// FolderEnv holds the folder the tent was started in.
	FolderEnv = "TENTER_FOLDER"
	// WriteEnv holds the folders the tent may write.
	WriteEnv = "TENTER_WRITE"
	// LabelEnv holds the label of the tent, which is its agent's full name.
	LabelEnv = "TENTER_LABEL"
)

// RunOutside has lym's doorman run words from inside a tent, and returns the exit code.
// words are those after `lym`, and input is what the command reads.
// An error means that nothing ran, and it names its way forward.
func RunOutside(words []string, input io.Reader, stdout, stderr io.Writer) (int, error) {
	tenter, err := exec.LookPath(tenterProgram)
	if err != nil {
		return 0, fmt.Errorf("the command was not run outside the tent: %w; way forward: ask your parent to run it", err)
	}
	cmd := exec.Command(tenter, append([]string{outsideCommand, DoorCommand}, words...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = input, stdout, stderr
	// At a higher level, a hook that goes out at every tool call would leave a trace file each time.
	logger.Debug("tentengine: running a command outside the tent", "words", len(words))
	// A call that is killed takes tenter's program along, and tenter then stops the command outside.
	tied, err := proc.StartTied(cmd)
	if err == nil {
		err = tied.Wait()
	}
	var ended *exec.ExitError
	switch {
	case errors.As(err, &ended) && ended.Exited():
		return ended.ExitCode(), nil
	case err != nil:
		return 0, fmt.Errorf("the command outside the tent did not run to its end: %w; way forward: run it again", err)
	}
	return 0, nil
}

// DoorLabel returns the label of the tent that tenter started the process pid outside for.
// It reports false for any process that the door process of a camp did not start itself.
// Another process of the user can make itself look like the door process.
// So the label may tell who a caller is in a check against mistakes, and never proves an orch's authority.
func DoorLabel(pid int) (label string, ok bool) {
	parent, ok := proc.ParentPID(pid)
	if !ok {
		return "", false
	}
	started := proc.Arguments(parent)
	if len(started) < 2 || started[1] != doorProcess || filepath.Base(started[0]) != tenterProgram {
		return "", false
	}
	return proc.StartedWithEnv(pid, LabelEnv)
}

// HoldDoor returns a lock that a call through the door holds while it runs, so that lym renews no camp under it.
func HoldDoor(geometry Geometry) (*lock.FileLock, error) {
	if err := os.MkdirAll(geometry.ScratchDir, 0o755); err != nil {
		return nil, err
	}
	return lock.AcquireReadLock(filepath.Join(geometry.ScratchDir, doorLockName))
}
