// launcher.go keeps the hub's desktop launcher on this machine:
// a dobby start adds it for a worktree this machine owns,
// and a catch-up removes it once this machine owns nothing in the hub.

package dobbyengine

import (
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/desktoplauncher"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/selfexec"
)

// Launcher names a hub's desktop launcher.
// Its zero value keeps no launcher.
type Launcher struct {
	// BoardDir is the hub's board directory, whose owners tell whether this machine owns anything in the hub.
	BoardDir string
	// Shortname is the hub's shortname, which its launcher starts it by; empty keeps no launcher.
	Shortname string
	// Hubs lists the live hubs of this machine with the names their launchers show, this hub among them.
	// It is set whenever Shortname is.
	Hubs func() ([]desktoplauncher.Hub, error)
}

// OwnsAnything reports whether this machine, here, owns anything in the hub whose owners are owners.
// That is the prime, or a beam not done whose recorded owner reads as here through the board's machine registry.
func OwnsAnything(owners boardengine.Owners, here machinename.Identity) bool {
	if owners.Registry.ReadsAsHere(owners.Prime, here) {
		return true
	}
	for _, entry := range owners.Entries {
		if !entry.Done && owners.Registry.ReadsAsHere(entry.Owner, here) {
			return true
		}
	}
	return false
}

// addLauncher adds the hub's desktop launcher, running the dobby's lym binary.
// It adds one only when this dobby's worktree reads owned by this machine.
// It also gives the standing launchers of the machine's other live hubs their current titles.
// A Launcher with no shortname adds none.
// A dev build and a machine with no desktop add none; any other failure is logged at Warn, and the dobby goes on.
func (d *daemon) addLauncher() {
	shortname := d.deps.CatchUp.Launcher.Shortname
	if shortname == "" || d.deps.Owner == nil {
		return
	}
	owner, elsewhere, err := d.deps.Owner()
	if err != nil {
		logger.Warn("dobbyengine: the owner read for the desktop launcher failed, so no launcher was added", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	if owner == "" || elsewhere {
		return
	}
	lymPath, err := selfexec.ResolveLymBinary(func() (string, error) { return d.geom.LymExecutable, nil })
	if err != nil {
		logger.Warn("dobbyengine: the lym binary for the desktop launcher did not resolve, so no launcher was added", "worktree", d.geom.WorktreeName, "error", err)
		return
	}
	desktop, found := locateDesktop()
	if !found {
		return
	}
	hubs, err := d.deps.CatchUp.Launcher.Hubs()
	if err != nil {
		logger.Warn("dobbyengine: the live hubs did not read, so the hub's desktop launcher was left as it stands", "shortname", shortname, "error", err)
		return
	}
	if err := desktop.Add(lymPath, shortname, hubs); err != nil {
		logger.Warn("dobbyengine: the hub's desktop launcher was not added", "shortname", shortname, "error", err)
	}
}

// removeLauncherIfOwnsNothing removes the launcher of the hub launcher names once this machine owns nothing there.
// Ownership is as the hub's local board records it.
// A Launcher with no shortname, a dev build and a machine with no desktop remove nothing; a failure is logged at Warn.
func removeLauncherIfOwnsNothing(launcher Launcher) {
	if launcher.Shortname == "" {
		return
	}
	owners, err := boardengine.ReadOwners(launcher.BoardDir)
	if err != nil {
		logger.Warn("dobbyengine: the owners did not read, so the hub's desktop launcher was left as it stands", "shortname", launcher.Shortname, "error", err)
		return
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		logger.Warn("dobbyengine: this machine's name did not read, so the hub's desktop launcher was left as it stands", "shortname", launcher.Shortname, "error", err)
		return
	}
	if OwnsAnything(owners, here) {
		return
	}
	desktop, found := locateDesktop()
	if !found {
		return
	}
	if err := desktop.Remove(launcher.Shortname); err != nil {
		logger.Warn("dobbyengine: the hub's desktop launcher was not removed", "shortname", launcher.Shortname, "error", err)
	}
}

// locateDesktop returns the desktop whose launchers this binary keeps, and false when it keeps none.
func locateDesktop() (desktoplauncher.Desktop, bool) {
	desktop, err := desktoplauncher.Locate()
	if err != nil {
		logger.Debug("dobbyengine: no desktop launcher is added or removed", "cause", err)
		return desktoplauncher.Desktop{}, false
	}
	return desktop, true
}
