// agentpolicy_test.go checks that lym's agent policy keeps each autorun file at a task worktree's root read-only.

package autorunfiles_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/tenter/tenter"

	"github.com/Knatte18/loomyard/internal/autorunfiles"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// agentPolicyPath is lym's agent policy, relative to the package directory a test runs in.
var agentPolicyPath = filepath.Join("..", "tenting", "agentpolicy", "grants.yaml")

// TestAgentPolicy_KeepsEachAutorunFileAtTheWorktreeRootReadOnly pins a read_only entry for each autorun file.
// Each entry of lym's agent policy names the file at the root of a task worktree and is under missing: forbid.
// A file present at a start then stays as it is, and a missing one cannot appear.
// A new entry of the list fails here until the policy covers it.
func TestAgentPolicy_KeepsEachAutorunFileAtTheWorktreeRootReadOnly(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	data, err := os.ReadFile(agentPolicyPath)
	if err != nil {
		t.Fatalf("read %s: %v", agentPolicyPath, err)
	}
	policy, err := tenter.ParsePolicy(agentPolicyPath, data)
	if err != nil {
		t.Fatalf("ParsePolicy(%s): %v", agentPolicyPath, err)
	}
	covered := map[string]string{}
	for _, entry := range policy.ReadOnly {
		covered[entry.Path] = entry.Missing
	}
	for _, pattern := range autorunfiles.Patterns {
		want := "${" + tenting.PlaceholderWorktree + "}/" + strings.TrimSuffix(pattern, "/")
		if missing, found := covered[want]; !found || missing != tenter.MissingForbid {
			t.Errorf("read_only entry of %s for %s: found %v, missing %q; want one under missing %q", agentPolicyPath, want, found, missing, tenter.MissingForbid)
		}
	}
}
