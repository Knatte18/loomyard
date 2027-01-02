// wiringfamily_treescope_test.go holds the tree-scope step of the wiring family's pair-hub test.
// It reads darn's tree scope through the wiring's verify seams against the pair's merge base and real git.

package loomcli

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// wiringTreeScope pins the tree-scope answer of the template pair's wiring over its committed diff.
// A diff under a tree with no target is scoped over the guard tests alone.
// A diff that also touches a tree with a target is scoped over that target and the guard tests.
// In a hub that lists no language with guard tests, it is scoped over the target alone.
// It stays scoped after a merge that brings in only the parent's production change, which the merge base leaves out.
// The wired reader answers each gate key, adding `--stop-on-fail` to the darn-write key alone,
// and the landing deps' verify command answers the same for the finalize key.
func wiringTreeScope(t *testing.T, hub *hubforge.Hub, location *lymcwd.Location) {
	const slug = hubforge.TemplatePairSlug
	noLanguageGate := strings.Replace(gateslot.ConfigTemplate(), "tiers: {}", `tiers:
  tier0: {command: "go test -json {targets} {args}", all_targets: ./..., timeout_min: 60, counter: go-json}`, 1)
	writeConfigFile(t, boardConfigFile(hub.Path, "gate"), strings.Replace(noLanguageGate, "\nlanguages: {}", "\nlanguages: {go: {}}", 1))

	writeConfigFile(t, boardConfigFile(hub.Path, "darn"), darnConfig("3", "tree_scope: {}", `tree_scope: {"docs": "", "tools": "./tools/..."}`))

	// scopedCall returns the call a tree-scoped site runs: its row key's call followed by the words that scope it.
	scopedCall := func(gateKey, scope string) string {
		return "lym gate test --wait --gate " + gateKey + " " + scope
	}
	c := &loomCLI{recipe: shedrun.RecipeDarn, location: location}
	if err := c.wireTreeScope(location); err != nil {
		t.Fatalf("wireTreeScope() = %v; want nil", err)
	}
	// The values the landing seams under test do not read are left minimal.
	landing := landingDeps(
		location,
		shedrun.RecipeDarn,
		weaverengine.Geometry{RunDir: "/weaver", StencilsDir: "/stencils"},
		"task/"+slug,
		"main",
		true,
		modelspec.Registry{"claude/sonnet-5": {}},
		&shuttleengine.Runner{},
		landingshed.Config{},
		"parent-session",
		nil,
		func() (string, error) { return "", nil },
		c.verifySource(),
		parentLockDeps(location, shedrun.SelfRunID, "", ""),
	)
	assertScoped := func(scope, when string) {
		t.Helper()
		for _, tt := range []struct{ gateKey, want string }{
			{"darn-write", scopedCall("darn-write", scope) + " --stop-on-fail"},
			{"code-burler-fix", scopedCall("code-burler-fix", scope)},
			{"finalize", scopedCall("finalize", scope)},
		} {
			if command, scoped, err := c.env.VerifyTreeScope(tt.gateKey); err != nil || !scoped || command != tt.want {
				t.Errorf("wired VerifyTreeScope(%s) %s = %q, %v, %v; want %q, true, nil", tt.gateKey, when, command, scoped, err, tt.want)
			}
		}
		want := scopedCall("finalize", scope)
		if command, err := landing.VerifyCommand("finalize"); err != nil || command != want {
			t.Errorf("VerifyCommand(finalize) %s = %q, %v; want %q, nil", when, command, err, want)
		}
	}

	commit := func(dir, rel, content, message string) {
		t.Helper()
		gitkit.CommitFile(t, dir, rel, content, message)
	}
	commit(hub.PairCodeWorktree(slug), "docs/a.md", "a\n", "docs change")
	assertScoped("--guards-only", "over a diff of documents alone")

	commit(hub.PairCodeWorktree(slug), "tools/a.go", "package tools\n", "tools change")
	assertScoped("./tools/... --guards", "over a diff of documents and tools")

	prime := hub.PrimeWorktree()
	commit(prime, "internal/p.go", "package internal\n", "parent production change")
	gitkit.Git(t, hub.PairCodeWorktree(slug), "merge", "--no-edit", gitkit.CurrentBranch(t, prime))
	assertScoped("./tools/... --guards", "after a merge bringing in only the parent's production change")

	writeConfigFile(t, boardConfigFile(hub.Path, "gate"), noLanguageGate)
	assertScoped("./tools/...", "in a hub whose gate refuses --guards")
}
