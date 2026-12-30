// movedhub.go refuses to start anything in a hub whose folder was moved or copied without its links.

package orchcli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// RefuseMovedHubAbove returns the refusal of the nearest hub at or above dir when its folder was moved or copied by hand.
// It returns nil for any other hub, and for a dir in no hub.
func RefuseMovedHubAbove(dir string) error {
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	for {
		if _, err := os.Stat(fabriclayout.BoltDir(dir)); err == nil {
			return RefuseMovedHub(dir)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return nil
		}
		dir = parent
	}
}

// RefuseMovedHub returns nil when the git link of the hub's Bolt checkout names this hub.
// A link that names another folder means that the hub at hubPath was moved or copied by hand.
// Git run here would then act on that folder or fail.
// The refusal then names the call that mends the hub.
func RefuseMovedHub(hubPath string) error {
	bolt := fabriclayout.BoltDir(hubPath)
	gitDir, err := dotgit.GitDirOutside(bolt, hubPath)
	if err != nil {
		return fmt.Errorf("the git link of %s does not read, so it is unknown whether the hub was moved: %w; "+
			"way forward: restore the file %s, then run the command again", bolt, err, filepath.Join(bolt, ".git"))
	}
	if gitDir == "" {
		return nil
	}
	// The git dir is `<hub>/<records>/.git/worktrees/<id>`.
	former := filepath.Dir(filepath.Dir(filepath.Dir(filepath.Dir(gitDir))))
	parent, name := filepath.Split(filepath.Clean(hubPath))
	parent = filepath.Clean(parent)
	mend := fmt.Sprintf("run `lym hub move %s %s` from outside the hub",
		fabriclayout.CommandPath(former), fabriclayout.CommandPath(parent))
	refusal := fmt.Sprintf("the hub %s still has its git links in the folder %s", hubPath, former)

	// keep are the steps that keep the hub at hubPath, whose folder takes the former name before it is mended.
	keep := mend
	formerName := filepath.Base(former)
	if renamed := filepath.Join(parent, formerName); formerName != name {
		if renamed == former {
			keep = fmt.Sprintf("rename %s to %s", hubPath, former)
		} else {
			keep = fmt.Sprintf("rename %s to %s, then %s", hubPath, renamed, mend)
		}
	}
	if _, err := os.Stat(fabriclayout.BoltDir(former)); err == nil {
		return fmt.Errorf("%s, which is a hub too, so one of the two is a copy; "+
			"way forward: to keep the hub at %s, remove %s; to keep the one here, move %s to another place and %s",
			refusal, former, hubPath, former, keep)
	}
	if formerName != name {
		return fmt.Errorf("%s, and a hub keeps its folder name; way forward: %s", refusal, keep)
	}
	return fmt.Errorf("%s, so it was moved by hand; way forward: %s", refusal, keep)
}
