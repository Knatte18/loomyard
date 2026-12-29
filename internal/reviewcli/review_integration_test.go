// review_integration_test.go drives `lym review` over a fixture hub whose origin holds a colleague's branch.

package reviewcli_test

import (
	"bytes"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/reviewcli"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReviewFilesOnlyUnderASlugAPairMayTake(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	clone := t.TempDir()
	gitkit.MustRun(t, clone, "git", "clone", "--quiet", h.CodeBare, ".")
	gitkit.MustRun(t, clone, "git", "push", "--quiet", "origin", "HEAD:refs/heads/hanf/login")
	review := func(args ...string) string {
		var out bytes.Buffer
		clihelp.ExecuteIn(reviewcli.Command(), h.PrimeWorktree(), &out, args)
		return out.String()
	}

	// A configured junction name may name no pair, so the board refuses a new task of that slug.
	hubforge.SeedFabricConfig(t, h, "pathspec: login\n")
	envelope.RequireErr(t, review("hanf/login"), "reserved for lym hub geometry")
	envelope.RequireOK(t, review("hanf/login", "--slug", "login-review"))

	tasks, err := boardengine.ReadTasks(h.BoardDir())
	if err != nil {
		t.Fatal(err)
	}
	if len(tasks) != 1 || tasks[0].Slug != "login-review" || !boardengine.Queued(tasks[0]) {
		t.Errorf("board entries = %+v; want the released review login-review alone", tasks)
	}
}
