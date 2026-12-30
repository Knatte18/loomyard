// shortnamecommit.go declares CommitShortname, the verb that records a repo shortname on a live hub's board.
// Never commit the whole board for it: that would sweep any pending board change in.

package fabricengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

// CommitShortname writes shortname to the hub's .lym-shortname record and commits that file alone onto weft:main.
// It holds the board write lock for both steps and never pushes.
// A hub that records shortname already keeps its file, and one that records another shortname is refused.
// rec accumulates the file write and, when a commit was made, the commit.
// It writes nothing while files of an unfinished branch move may be uncommitted.
func CommitShortname(hub, shortname, message string, rec *Mutations) (sha string, committed bool, err error) {
	boardDir := fabriclayout.BoltDir(hub)
	return NewBolt(boardDir).commitBoard(rec, SyncOptions{}, boardCommit{
		message:       message,
		failurePrefix: "fabricengine: commit " + fabriclayout.ShortnameFileName + ": ",
		write: func() ([]string, error) {
			recorded, found := ReadShortname(boardDir)
			if found && recorded != shortname {
				return nil, fmt.Errorf("this hub's recorded shortname is %q, not %q; refusing to change it, since that would orphan every name already in use — pass %q or no argument", recorded, shortname, recorded)
			}
			if found {
				return []string{fabriclayout.ShortnameFileName}, nil
			}
			if err := WriteShortname(boardDir, shortname); err != nil {
				return nil, err
			}
			rec.Append(fabriclayout.KindFileWritten, filepath.Join(boardDir, fabriclayout.ShortnameFileName), "")
			return []string{fabriclayout.ShortnameFileName}, nil
		},
	})
}
