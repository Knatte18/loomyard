// priorplan.go renders the prior-plan block that is appended to a respawned Plan-Write session's prompt.
// It reads the loom-template-prior-plan stencil from stencilsDir at call time.

package loomengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// PriorPlanBlock renders the "loom-template-prior-plan" stencil from stencilsDir.
// archiveDir names the directory the earlier plan was moved into;
// movedFiles names the moved files, and the block lists each as one backtick-wrapped bullet.
// It writes nothing to disk and derives no path.
func PriorPlanBlock(stencilsDir, archiveDir string, movedFiles []string) (string, error) {
	template, err := stencilstore.Read(stencilsDir, "loom-template-prior-plan")
	if err != nil {
		return "", err
	}

	var list strings.Builder
	for i, name := range movedFiles {
		if i > 0 {
			list.WriteString("\n")
		}
		list.WriteString("- `" + name + "`")
	}

	rendered, err := stencil.Fill(template, map[string]string{
		"archive_dir": archiveDir,
		"moved_files": list.String(),
	})
	if err != nil {
		return "", fmt.Errorf("loom: render prior-plan block: %w", err)
	}
	return string(rendered), nil
}
