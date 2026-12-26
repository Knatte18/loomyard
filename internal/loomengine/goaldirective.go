// goaldirective.go renders the goal interview directive, an optional section of the Discussion lead's prompt.
// The section makes the Discussion the interview a goal project starts with.

package loomengine

import (
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// GoalDirectiveMarker is the optional marker of the Discussion lead's prompt that the goal interview directive fills.
const GoalDirectiveMarker = "goal_directive"

// goalDirectiveStencil names the stencil that holds the goal interview directive's text.
const goalDirectiveStencil = "loom-directive-goal-interview"

// goalProjectToken is the literal token of the directive stencil that the project's slug replaces.
const goalProjectToken = "{{.goal_project}}"

// GoalInterviewDirective returns the section that makes a Discussion the goal interview of the project slug.
// It reads the text from stencilsDir.
// The section opens and ends with a newline, and it goes into the prompt as it is.
func GoalInterviewDirective(stencilsDir, project string) (string, error) {
	content, err := stencilstore.Read(stencilsDir, goalDirectiveStencil)
	if err != nil {
		return "", fmt.Errorf("loom: goal interview directive: %w", err)
	}
	rendered := strings.ReplaceAll(stencil.StripLeadingComment(string(content)), goalProjectToken, project)
	return "\n" + strings.TrimSpace(rendered) + "\n", nil
}
