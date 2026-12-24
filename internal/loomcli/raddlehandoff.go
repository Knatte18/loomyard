// raddlehandoff.go holds the hand-off line for the orch of a beam whose project a raddle run filed.

package loomcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// raddleHandOff reads the raddle store of the hub of location and returns the hand-off line for a beam's orch.
// The line hands the orch the Sketch and the proposal of the stored entry that filed project.
// found is false when no stored proposal filed project.
func raddleHandOff(location *lymcwd.Location, project string) (line string, found bool, err error) {
	store, err := boardengine.ReadRaddleStore(fabriclayout.BoardDir(location.HubPath))
	if err != nil {
		return "", false, err
	}
	entry, held := store.Holds(project)
	if !held || entry.Project != project {
		return "", false, nil
	}
	return fmt.Sprintf("this beam was filed by a raddle run from the Sketch %s: read the Sketch's decision record with `lym board get %s --record` and the approved proposal with `lym board raddle %s`", entry.Sketch, project, project), true, nil
}
