// move.go holds the move itself: its request, its report and the order of the checks, the rename and the mending.

package hubmove

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/proc"
)

// Request is one call of the move.
type Request struct {
	// Hub is the absolute path of the hub's folder before the move.
	Hub string
	// NewParent is the absolute path of the folder the hub is to stand in.
	NewParent string
	// Cwd is the absolute working directory of the caller.
	Cwd string
	// AgentSession is the name of the agent session that calls, empty for none.
	AgentSession string
}

// Deps are the parts of a move that reach outside the hub's own files.
type Deps struct {
	// ServerAnswers reports whether the tmux server named server answers, asked with the tmux of the hub at hub.
	ServerAnswers func(hub, server string) (bool, error)
	// Steps are the mending steps, run in order.
	Steps []Step
}

// ProductionDeps returns the parts a move on this machine uses.
func ProductionDeps() Deps {
	return Deps{ServerAnswers: tmuxServerAnswers, Steps: Steps()}
}

// Change counts the things of one kind that a move changed.
type Change struct {
	Kind  string `json:"kind"`
	Count int    `json:"count"`
}

// Unmended is one thing that still names the hub's old place.
type Unmended struct {
	What       string `json:"what"`
	Cause      string `json:"cause"`
	WayForward string `json:"way_forward"`
}

// Report is what a move did.
type Report struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Moved reports whether this call renamed the folder; false when the hub already stood in the new place.
	Moved bool `json:"moved"`
	// Changed holds one entry per kind that changed, in the order of the steps.
	Changed []Change `json:"changed"`
	// Left holds what could not be mended.
	Left []Unmended `json:"left"`
	// Warnings are the notes that stopped nothing.
	Warnings []string `json:"warnings,omitempty"`
}

// route is where a hub's folder stands and where the move takes it.
type route struct {
	hub MovedHub
	// standing is the folder the hub stands in before this call renames anything.
	standing string
}

// moves reports whether the folder is still to be renamed.
func (r route) moves() bool {
	return r.standing != r.hub.Path
}

// Move moves the hub of req into its new parent folder and mends what named the old place.
// An error is a refusal, and nothing was changed.
// Once the folder stands in the new place, a step that fails is named in the report and the other steps still run.
// A step that concludes the move is then left out and named too.
func Move(req Request, deps Deps) (Report, error) {
	if req.AgentSession != "" {
		return Report{}, fmt.Errorf("the agent session %s may not move a hub; "+
			"way forward: the operator runs the command in a shell outside any lym session", req.AgentSession)
	}
	r, err := locate(req)
	if err != nil {
		return Report{}, err
	}
	if err := refuseHubInUse(r, req, deps); err != nil {
		return Report{}, err
	}
	if err := r.addRecordedFolders(); err != nil {
		return Report{}, err
	}

	report := Report{From: r.hub.Former[0], To: r.hub.Path, Changed: []Change{}, Left: []Unmended{}}
	if r.moves() {
		if warning := programsInHub(r.standing, r.hub.Path); warning != "" {
			report.Warnings = append(report.Warnings, warning)
		}
		if err := rename(r.standing, r.hub.Path); err != nil {
			return Report{}, err
		}
		report.Moved = true
	}
	recordErr := r.recordUnfinished()
	if recordErr != nil {
		report.leaveRecord(recordErr)
	}
	if report.runSteps(r.hub, deps.Steps, recordErr != nil) {
		if err := orchcli.ClearUnfinishedMove(r.hub.Path); err != nil {
			report.leaveRecord(err)
		}
	}
	return report, nil
}

// recordUnfinished records the move as unfinished, unless the call finds the hub whole where it stands.
// The record outlasts a call that is cut off, whatever the steps had mended by then.
func (r route) recordUnfinished() error {
	// A whole hub gets none: a call naming a folder it never stood in would leave it refused once a step failed.
	if !r.moves() && orchcli.RefuseMovedHub(r.hub.Path) == nil {
		return nil
	}
	return orchcli.RecordUnfinishedMove(r.hub.Path, append(slices.Clone(r.hub.Former), r.hub.Path))
}

// wayForwardAgain is the way forward of a thing that was left for a cause of its own.
const wayForwardAgain = "fix the cause it names, then run the same command again"

// leaveRecord names the record of the unfinished move as left for cause.
func (report *Report) leaveRecord(cause error) {
	report.Left = append(report.Left, Unmended{What: "the record of the unfinished move", Cause: cause.Error(), WayForward: wayForwardAgain})
}

// runSteps runs steps on hub in order and adds what each did to the report.
// A step that concludes the move is left out once something failed, as failed says of what came before the steps.
// It reports whether a concluding step ran and ended without an error.
func (report *Report) runSteps(hub MovedHub, steps []Step, failed bool) bool {
	concluded := false
	for _, step := range steps {
		if step.Concludes && failed {
			report.Left = append(report.Left, Unmended{
				What:       step.Name,
				Cause:      "something before it failed, so this link was not looked at; while it names the old place, `lym s` refuses to start the hub",
				WayForward: "follow the way forward of what failed, then run the same command again",
			})
			continue
		}
		outcome, err := step.Mend(hub)
		if err != nil {
			failed = true
			outcome.Left = append(outcome.Left, Unmended{What: step.Name, Cause: err.Error(), WayForward: wayForwardAgain})
		} else if step.Concludes {
			concluded = true
		}
		for _, change := range outcome.Changed {
			if change.Count > 0 {
				report.Changed = append(report.Changed, change)
			}
		}
		report.Left = append(report.Left, outcome.Left...)
		report.Warnings = append(report.Warnings, outcome.Warnings...)
	}
	return concluded
}

// addRecordedFolders adds to the folders the hub left each further one that the record of an unfinished move names.
// The new place is never added, since what names it is right once the hub stands there.
func (r *route) addRecordedFolders() error {
	recorded, err := orchcli.FoldersOfUnfinishedMove(r.standing)
	if err != nil {
		return err
	}
	for _, folder := range recorded {
		if folder != r.hub.Path && !slices.Contains(r.hub.Former, folder) {
			r.hub.Former = append(r.hub.Former, folder)
		}
	}
	return nil
}

// locate finds the hub of req in its old or its new place.
// It refuses a hub that stands in neither, and a new place that is taken or lies inside the hub.
func locate(req Request) (route, error) {
	parent, err := filepath.EvalSymlinks(req.NewParent)
	if err == nil && !isDir(parent) {
		err = errors.New("it is no folder")
	}
	if err != nil {
		return route{}, fmt.Errorf("the new parent folder %s cannot be used: %w; way forward: make the folder, or name one that exists", req.NewParent, err)
	}
	if strings.Contains(parent, "'") {
		return route{}, fmt.Errorf("the path of the new parent folder %s holds a single quote, which the stored launch lines of the sessions cannot take; "+
			"way forward: name a folder without one, and move a hub that already stands there by hand to it", parent)
	}
	given := filepath.Clean(req.Hub)
	info, err := os.Lstat(given)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return route{}, fmt.Errorf("the hub folder %s cannot be read: %w; way forward: fix the cause it names, then run the command again", given, err)
	}
	stands := err == nil
	if stands && info.Mode()&fs.ModeSymlink != 0 {
		return route{}, fmt.Errorf("%s is a link and not the hub's folder; "+
			"way forward: name the folder it points to, or remove the link when the hub was moved there by hand, then run the command again", given)
	}

	real := realSpelling(given)
	r := route{hub: MovedHub{Path: filepath.Join(parent, filepath.Base(given)), Former: slices.Compact([]string{real, given})}, standing: real}
	if !stands {
		if !isHub(r.hub.Path) {
			return route{}, fmt.Errorf("no hub stands at %s, and none at %s; way forward: name the folder the hub stood in and the folder it is to stand in", given, r.hub.Path)
		}
		r.standing = r.hub.Path
		return r, nil
	}
	return r, refuseNewPlace(r, given)
}

// refuseNewPlace refuses a standing folder that is no hub, and a new place the hub cannot be renamed to.
func refuseNewPlace(r route, given string) error {
	const anotherParent = "way forward: name another new parent folder"
	switch {
	case !isHub(r.standing) && isHub(r.hub.Path):
		return fmt.Errorf("the hub already stands at %s, and the folder at %s is a leftover that is no hub; "+
			"way forward: move that folder away, then run the same command again", r.hub.Path, given)
	case !isHub(r.standing):
		return fmt.Errorf("%s is no hub, since it holds no Bolt checkout %s; way forward: name the folder that holds the hub's worktrees", given, fabriclayout.BoltDirName)
	case r.hub.Path == r.standing:
		return fmt.Errorf("the hub already stands at %s; %s", r.standing, anotherParent)
	case liesIn(r.standing, r.hub.Path):
		return fmt.Errorf("the new place %s lies inside the hub; %s", r.hub.Path, anotherParent)
	}
	_, err := os.Lstat(r.hub.Path)
	switch {
	case err == nil:
		return fmt.Errorf("the new place %s is taken; %s, or move away what stands there", r.hub.Path, anotherParent)
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("the new place %s cannot be read: %w; %s", r.hub.Path, err, anotherParent)
	}
	return nil
}

// rename renames the folder from to the path to, and refuses a path on another filesystem.
func rename(from, to string) error {
	err := os.Rename(from, to)
	if errors.Is(err, syscall.EXDEV) {
		return fmt.Errorf("the new place %s lies on another filesystem than the hub, where a folder cannot be renamed to; "+
			"way forward: name a new parent folder on the filesystem of %s", to, from)
	}
	if err != nil {
		return fmt.Errorf("the hub's folder was not moved: %w; way forward: fix the cause it names, then run the command again", err)
	}
	return nil
}

// programsInHub returns a warning naming every program with its working directory in the hub at hub, "" for none.
// Such a program goes on in the renamed folder but keeps the old path in mind.
func programsInHub(hub, newPath string) string {
	processes, err := proc.ListProcesses()
	if errors.Is(err, errors.ErrUnsupported) {
		return ""
	}
	if err != nil {
		return fmt.Sprintf("the programs that work in the hub's folder could not be listed (%v); way forward: restart each one in %s", err, newPath)
	}
	var programs []string
	for _, process := range processes {
		if process.PID != os.Getpid() && liesIn(hub, process.Cwd) {
			programs = append(programs, fmt.Sprintf("%s (pid %d)", filepath.Base(process.Exe), process.PID))
		}
	}
	if len(programs) == 0 {
		return ""
	}
	return fmt.Sprintf("these programs work in the hub's folder and may still use its old path: %s; way forward: restart each one in %s", strings.Join(programs, ", "), newPath)
}

// isHub reports whether the folder at path holds a Bolt checkout.
func isHub(path string) bool {
	_, err := os.Stat(filepath.Join(fabriclayout.BoltDir(path), ".git"))
	return err == nil
}

// isDir reports whether a folder stands at path.
func isDir(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// liesIn reports whether path is root or lies below it, by their spelling alone.
func liesIn(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

// realSpelling returns path with the symlinks of its longest existing part resolved.
func realSpelling(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}
	parent := filepath.Dir(path)
	if parent == path {
		return path
	}
	return filepath.Join(realSpelling(parent), filepath.Base(path))
}
