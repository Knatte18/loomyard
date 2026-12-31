// agentfiledissues_test.go enforces who files issues:
// lym files a GitHub issue only through `lym selfreport create`, run by an agent or the operator,
// so no production package outside the selfreport module calls selfreportengine.CreateIssue.

package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// agentFiledIssuesAllowlist names the package directories permitted to reference the issue-creating call.
var agentFiledIssuesAllowlist = []scankit.Entry{
	{Key: "internal/selfreportcli/", Why: "the `lym selfreport create` verb"},
	{Key: "internal/selfreportengine/", Why: "declares CreateIssue"},
}

// createIssueCall is the qualified call no other production package may contain.
const createIssueCall = "selfreportengine.CreateIssue"

//lym:guard
//lym:only darn-guards finalize
func TestAgentFiledIssues_NoCreateIssueOutsideSelfreport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	allow := scankit.NewAllowlist(agentFiledIssuesAllowlist)
	var failures []string

	scanned := scankit.Walk(t, scankit.Options{}, func(f *scankit.File) {
		if allow.Allowed(f.Rel) {
			return
		}
		if strings.Contains(string(f.Data), createIssueCall) {
			failures = append(failures, fmt.Sprintf(
				"%s: contains %s -- file an issue through `lym selfreport create`, run by an agent or the operator",
				f.Rel, createIssueCall,
			))
		}
	})

	scankit.RequireFloor(t, scanned, 20, "agent-filed issues")
	allow.RequireNoStale(t)

	if len(failures) > 0 {
		t.Errorf("a GitHub issue is filed only through `lym selfreport create`:\n%s", strings.Join(failures, "\n"))
	}
}
