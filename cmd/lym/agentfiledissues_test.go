// agentfiledissues_test.go enforces `PATTERN-github-auth`:
// lym files a GitHub issue only through `lym selfreport create`.
// An agent or the operator runs that verb,
// so no production package outside the selfreport module calls selfreportengine.CreateIssue.

package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// agentFiledIssuesAllowlist names the package directories permitted to reference the issue-creating call:
// the selfreport CLI that backs `lym selfreport create`, and the engine that declares it.
var agentFiledIssuesAllowlist = []scankit.Entry{
	{Key: "internal/selfreportcli/", Why: "the `lym selfreport create` verb"},
	{Key: "internal/selfreportengine/", Why: "declares CreateIssue"},
}

// createIssueCall is the qualified call no other production package may contain.
const createIssueCall = "selfreportengine.CreateIssue"

// TestAgentFiledIssues_NoCreateIssueOutsideSelfreport walks every non-test *.go file under the module root.
// It fails on a file outside the allowlisted selfreport directories that contains selfreportengine.CreateIssue.
//
//lym:guard
//lym:only darn-guards parent-align finalize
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
		t.Errorf("`PATTERN-github-auth` violated:\n%s", strings.Join(failures, "\n"))
	}
}
