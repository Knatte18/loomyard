// cardverify_integration_test.go drives `lym gate card-verify` in-process.
// It runs over a git worktree outside every hub holding a plan, whose card lines spawn a shell,
// so it is Tier 1: it spawns git and the shell.
// Two worktrees serve every row: one holding a plan of three cards, one holding none.

package gatecli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// verifyCard returns a plan card whose `**Verify:**` line is verify.
func verifyCard(number int, slug, verify string) plankit.Card {
	return plankit.Card{Number: number, Slug: slug, Verify: verify, Groups: []plankit.Group{{Label: "Edit", Targets: []string{"x.go"}}}}
}

func TestGateCardVerify(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	// worktree returns a git worktree outside every hub holding a plan of cards, or no plan when cards is empty.
	worktree := func(t *testing.T, cards ...plankit.Card) string {
		t.Helper()
		dir := t.TempDir()
		gitkit.Git(t, dir, "init", "-q")
		if len(cards) > 0 {
			plankit.Write(t, planparser.PlanDir(dir), plankit.Plan{Approved: true, Cards: cards})
		}
		return dir
	}
	// The rows only read the two worktrees, so they share them and run in parallel.
	planned := worktree(t, verifyCard(1, "alpha", "true"), verifyCard(2, "beta", ""), verifyCard(3, "gamma", "echo from-the-line; exit 3"))
	unplanned := worktree(t)

	tests := []struct {
		name      string
		dir       string
		id        string
		wantExit  int
		wantParts []string
	}{
		{
			name:      "an unknown id is refused naming the plan's ids",
			dir:       planned,
			id:        "9",
			wantExit:  1,
			wantParts: []string{"names no card", "1-alpha, 2-beta, 3-gamma", "way forward"},
		},
		{
			name:      "a worktree with no plan is refused naming the task worktree",
			dir:       unplanned,
			id:        "1",
			wantExit:  1,
			wantParts: []string{"holds no plan", "run it from the task worktree whose _lym/plan holds the card"},
		},
		{
			name:      "a card with no verify line passes saying so",
			dir:       planned,
			id:        "2",
			wantParts: []string{"card 2-beta has no **Verify:** line"},
		},
		{
			name:      "a line's output reaches the verb's output with its exit code",
			dir:       planned,
			id:        "3-gamma",
			wantExit:  3,
			wantParts: []string{"from-the-line", "exited 3"},
		},
		{
			name:     "a worktree outside every hub runs the line unslotted and passes",
			dir:      planned,
			id:       "01",
			wantExit: 0,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			if got := clihelp.ExecuteIn(Command(), tt.dir, &out, []string{"card-verify", tt.id}); got != tt.wantExit {
				t.Errorf("card-verify %s exit = %d, output %q; want %d", tt.id, got, out.String(), tt.wantExit)
			}
			for _, part := range tt.wantParts {
				if !strings.Contains(out.String(), part) {
					t.Errorf("card-verify %s output = %q; want it to hold %q", tt.id, out.String(), part)
				}
			}
		})
	}

	t.Run("the verb is annotated for the role audience", func(t *testing.T) {
		t.Parallel()
		if got := cardVerifyCmd(defaultDetachSeams()).Annotations[clihelp.AudienceAnnotation]; got != clihelp.AudienceRole {
			t.Errorf("audience annotation = %q; want %q", got, clihelp.AudienceRole)
		}
	})
}
