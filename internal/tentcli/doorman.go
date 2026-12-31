// doorman.go is both ends of lym's door in a tent: the call out from inside, and the doorman outside that admits it.

package tentcli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/tentconfig"
	"github.com/Knatte18/loomyard/internal/tentdoor"
	"github.com/Knatte18/loomyard/internal/tentengine"
)

// SendOut has the call of args, the words after `lym`, run outside the tent when it is one that leaves.
// It returns the call's exit code and whether the call was dealt with here, refusals included.
// Outside a tent, and for a call that stays inside, it does nothing.
func SendOut(args []string, input *os.File, stdout, stderr io.Writer) (code int, sent bool) {
	if os.Getenv(agentname.TentEnv) == "" {
		return 0, false
	}
	call, leaves, err := tentdoor.Leaving(args, input)
	if !leaves {
		return 0, false
	}
	if err != nil {
		return output.Err(stdout, err.Error()), true
	}
	defer call.Input.Close()
	code, err = tentengine.RunOutside(call.Words, call.Input, stdout, stderr)
	if err != nil {
		return output.Err(stdout, err.Error()), true
	}
	return code, true
}

// DoormanWords returns the words a tent sends when args start the doorman, and whether they do.
func DoormanWords(args []string) (words []string, ok bool) {
	if len(args) < 2 || args[0] != "tent" || args[1] != "doorman" {
		return nil, false
	}
	return args[2:], true
}

// Admission is a call the doorman admitted.
type Admission struct {
	// Args are the words after `lym` to run.
	Args []string
	held *lock.FileLock
}

// End says that the call has ended.
func (a Admission) End() {
	_ = a.held.Release()
}

// Admit judges words, which a tent sends, for the agent tenter says the tent is of.
// It leaves this process the environment of a command that agent runs.
// An error is a refusal, which names its way forward.
func Admit(words []string) (Admission, error) {
	caller, location, err := callerOfTent()
	if err != nil {
		return Admission{}, err
	}
	args, err := tentdoor.Judge(caller, words, tentdoor.Facts{
		GatesInTents: func() (bool, error) {
			switches, err := tentconfig.LoadConfig(fabricengine.ConfigDirs(location))
			return switches.Gates, err
		},
		BoardEntry: func(selector any) (boardengine.Task, bool, error) {
			board, err := boardengine.OpenHub(location.HubPath)
			if err != nil {
				return boardengine.Task{}, false, err
			}
			return board.GetTask(selector)
		},
	})
	if err != nil {
		return Admission{}, err
	}
	held, err := tentengine.HoldDoor(hubgeom.TentGeometry(location.HubPath))
	if err != nil {
		return Admission{}, fmt.Errorf("tent: the lock on the tents' door was not taken: %w; way forward: run the same command again", err)
	}
	mark := location.WorktreePath()
	if caller.IsOrch() {
		mark = hubgeom.HubDoorMark(location.HubPath)
	}
	if err := takeCallersEnvironment(caller.Name, mark); err != nil {
		_ = held.Release()
		return Admission{}, fmt.Errorf("tent: the command's environment cannot be set: %w; way forward: run the same command again", err)
	}
	return Admission{Args: args, held: held}, nil
}

// callerOfTent returns the agent of the tent that this process runs outside for, and the agent's worktree.
// Tenter alone says which tent that is.
func callerOfTent() (tentdoor.Caller, *lymcwd.Location, error) {
	refuse := func(reason string) (tentdoor.Caller, *lymcwd.Location, error) {
		return tentdoor.Caller{}, nil, fmt.Errorf("tent: %s; way forward: ask your parent, since only the start of the tent sets this right", reason)
	}
	folder := os.Getenv(tentengine.FolderEnv)
	if folder == "" {
		return tentdoor.Caller{}, nil, fmt.Errorf("tent: only tenter starts the doorman; way forward: run the lym command itself")
	}
	label := os.Getenv(tentengine.LabelEnv)
	name, err := agentname.Parse(label)
	if err != nil {
		return refuse(fmt.Sprintf("the tent's label %q is no agent's name", label))
	}
	location, err := lymcwd.ResolveInside(folder)
	if err != nil {
		return refuse(fmt.Sprintf("the tent's folder %s is in no worktree of a hub: %v", folder, err))
	}
	shortname, found := fabricengine.ReadShortname(fabriclayout.BoardDir(location.HubPath))
	if !found || shortname != name.Shortname {
		return refuse(fmt.Sprintf("%s is no agent of the hub %s", name, location.HubPath))
	}
	own := location.WorktreeName == name.Slug
	if name.Slug == "" {
		if own, err = hubgeom.IsPrime(location); err != nil {
			return refuse(err.Error())
		}
	}
	if !own {
		return refuse(fmt.Sprintf("%s has its tent in %s, which is not its own worktree", name, folder))
	}

	caller := tentdoor.Caller{Name: name}
	roots := []string{location.WorktreePath(), fabricengine.RecordsWorktree(location)}
	if caller.IsOrch() {
		roots = []string{location.HubPath}
	}
	for _, root := range roots {
		resolved, err := filepath.EvalSymlinks(root)
		if err != nil {
			return refuse(fmt.Sprintf("the folder %s cannot be read: %v", root, err))
		}
		caller.Roots = append(caller.Roots, resolved)
	}
	cwd, err := lymcwd.Getwd()
	if err == nil {
		caller.Dir, err = filepath.EvalSymlinks(cwd)
	}
	if err != nil {
		return refuse(fmt.Sprintf("the folder of the call cannot be read: %v", err))
	}
	return caller, location, nil
}

// takeCallersEnvironment gives this process the name of the agent it runs for and the mark of a call from a tent.
// It takes away what tenter said of the tent, so that nothing the command starts is taken for a doorman.
func takeCallersEnvironment(name agentname.Name, mark string) error {
	for _, key := range []string{tentengine.FolderEnv, tentengine.WriteEnv, tentengine.LabelEnv, agentname.TentEnv} {
		if err := os.Unsetenv(key); err != nil {
			return err
		}
	}
	if err := os.Setenv(agentname.DoorEnv, mark); err != nil {
		return err
	}
	return os.Setenv(agentname.StrandNameEnv, name.String())
}
