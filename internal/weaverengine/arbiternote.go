// arbiternote.go renders the sentence that tells where Weaver's run files sit.

package weaverengine

import (
	"fmt"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/planparser"
)

// ArbiterNote renders the sentence that tells where Weaver's run files sit under anchorRoot.
// It names the plan directory, the state file, the reports directory and the journal.
func ArbiterNote(anchorRoot string) string {
	runDir := Dir(anchorRoot)
	return fmt.Sprintf("The implementer is Weaver; its plan is `%s`, its state `%s`, its batch reports `%s` and its journal `%s`.",
		planparser.PlanDir(anchorRoot), filepath.Join(runDir, stateFileName), ReportsDir(anchorRoot), JournalPath(runDir))
}
