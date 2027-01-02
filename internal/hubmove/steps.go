// steps.go holds the list of mending steps, and the steps for the links, the list of hubs and the launch scripts.

package hubmove

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubregistry"
	"github.com/Knatte18/loomyard/internal/lymtemp"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// MovedHub is a hub whose folder stands in its new place.
type MovedHub struct {
	// Path is the hub's present folder, with its symlinks resolved.
	Path string
	// Former holds each spelling of each folder the hub left.
	// The first is the folder the call names, with its symlinks resolved.
	Former []string
}

// Step mends one kind of state that names a hub's path.
type Step struct {
	// Name says what the step mends.
	Name string
	// Mend acts only on what still names the folder the hub left, so a second call changes nothing.
	// An error means that the step stopped; what the outcome holds was done before it.
	Mend func(hub MovedHub) (Outcome, error)
	// Concludes marks a step that runs only when every step before it ended without an error.
	Concludes bool
}

// Outcome is what one step changed and what it could not mend.
type Outcome struct {
	Changed []Change
	Left    []Unmended
	// Warnings are the notes on what the step leaves as it is on purpose.
	Warnings []string
}

// Steps returns the mending steps in the order they run.
// The links come first, since the later steps read the hub through them.
// The git link of the Bolt checkout comes last:
// while it names the folder the hub left, lym brings up no worktree of the hub and moves it no further.
func Steps() []Step {
	return []Step{
		{Name: "the links of git and lym", Mend: mendLinks},
		{Name: "this machine's list of hubs", Mend: listHub},
		{Name: "the launch scripts of the old place", Mend: deleteLaunchScripts},
		{Name: "the sessions of the agents", Mend: moveSessions},
		{Name: "the stored paths of the worktrees", Mend: mendWorktreeState},
		{Name: "the hub view's list of hubs", Mend: mendHubView},
		{Name: "the editor workspace files", Mend: rewriteWorkspaces},
		{Name: "the tent camp of the old place", Mend: findLeftCamp},
		{Name: "the build folders of the worktrees", Mend: findBoundBuilds},
		{Name: "the git link of the Bolt checkout", Mend: mendBoltLink, Concludes: true},
	}
}

// mendLinks makes git's links between the hub's worktrees and the links into their records name the present folder.
// It leaves the git link of the Bolt checkout.
// A link left unmended is an error.
func mendLinks(hub MovedHub) (Outcome, error) {
	mend, err := fabricengine.MendMovedHub(hub.Former, hub.Path)
	outcome := Outcome{Changed: []Change{
		{Kind: "worktrees with their git links rewritten", Count: mend.GitWorktrees},
		{Kind: "links into the records made anew", Count: mend.Links},
	}}
	for _, left := range mend.Left {
		outcome.Left = append(outcome.Left, Unmended{What: left.Path, Cause: left.Cause, WayForward: left.WayForward})
	}
	if err == nil && len(mend.Left) > 0 {
		err = errors.New("some links were left unmended, and the entries beside this one name each with its way forward")
	}
	return outcome, err
}

// mendBoltLink makes the git link of the Bolt checkout name the present folder.
func mendBoltLink(hub MovedHub) (Outcome, error) {
	mended, err := fabricengine.MendMovedBolt(hub.Former, hub.Path)
	return Outcome{Changed: []Change{{Kind: "git links of the Bolt checkout rewritten", Count: countOf(mended)}}}, err
}

// listHub enters the hub at its present folder in this machine's list of hubs, unless it is listed there.
// The entry of the folder the hub left goes at the same time, since no hub stands there.
// A hub with no shortname has no place in the list.
func listHub(hub MovedHub) (Outcome, error) {
	if _, named := fabricengine.ReadShortname(fabriclayout.BoltDir(hub.Path)); !named {
		return Outcome{}, nil
	}
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return Outcome{}, err
	}
	records, err := hubregistry.Open(stateDir)
	if err != nil {
		return Outcome{}, err
	}
	if _, listed, err := records.Find(hub.Path); err != nil || listed {
		return Outcome{}, err
	}
	tempRoot, err := lymtemp.ProcessRoot()
	if err != nil {
		return Outcome{}, fmt.Errorf("open the temp root: %w", err)
	}
	creel, err := hubgeom.CreelGeometry(hub.Path, tempRoot.Path())
	if err != nil {
		return Outcome{}, err
	}
	entry := hubregistry.Entry{HubPath: creel.HubPath, Shortname: creel.Shortname, SocketPath: creel.SocketPath, RecordedAt: time.Now()}
	if err := records.RecordHub(entry); err != nil {
		return Outcome{}, err
	}
	return Outcome{Changed: []Change{{Kind: "entries in this machine's list of hubs", Count: 1}}}, nil
}

// deleteLaunchScripts deletes the launch scripts of every worktree at the path it had in the folder the hub left.
// The next launch writes its script under the present path.
func deleteLaunchScripts(hub MovedHub) (Outcome, error) {
	worktrees, err := pairedWorktrees(hub.Path)
	if err != nil {
		return Outcome{}, err
	}
	deleted := Change{Kind: "folders of launch scripts deleted"}
	var failures []error
	for _, worktree := range worktrees {
		for _, former := range hub.Former {
			anchor := filepath.Join(former, worktree.WorktreeName, worktree.AnchorRel)
			scripts, err := reedengine.LaunchScriptDir(anchor)
			if err != nil {
				return Outcome{Changed: []Change{deleted}}, err
			}
			if _, err := os.Stat(scripts); errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err := reedengine.RemoveLaunchScriptDir(anchor); err != nil {
				failures = append(failures, err)
				continue
			}
			deleted.Count++
		}
	}
	return Outcome{Changed: []Change{deleted}}, errors.Join(failures...)
}
