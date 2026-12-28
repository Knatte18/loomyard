// deploy_test.go covers the reads and the release of a deploy over a real hub, whose deploy script never runs.

package slackdeploy

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/buildvcs"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/slackengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDeployIsPlannedFromOriginAndReleasedForOneCommit(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	hub := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := hub.Location
	installed := gitkit.RevParse(t, hub.PrimeWorktree(), "HEAD")
	if _, err := planDeploy(context.Background(), prime, buildvcs.Identity{Revision: installed}); err == nil || !strings.Contains(err.Error(), "action.scripts") {
		t.Fatalf("planDeploy() with no script = %v; want an error that names action.scripts", err)
	}

	hubforge.SeedBoltConfig(t, hub, map[string]string{"action": "scripts:\n  ship:\n    command: exit 1\n    operator_release: true\n    replaces_lym: true\n"})
	branch := gitkit.CurrentBranch(t, hub.PrimeWorktree())
	gitkit.CommitOnBare(t, hub.CodeBare, branch, "one.txt", "1\n", "First landing\n\nIts body.")
	tip := gitkit.CommitOnBare(t, hub.CodeBare, branch, "two.txt", "2\n", "Second landing")
	unknown := "0123456789abcdef0123456789abcdef01234567"
	for _, tt := range []struct {
		installed string
		want      slackengine.DeployPlan
	}{
		{installed, slackengine.DeployPlan{Script: "ship", Installed: installed[:12], Commit: tip, Listed: true, Landings: []string{"Second landing", "First landing"}}},
		{tip, slackengine.DeployPlan{Script: "ship", Installed: tip[:12], Current: true, Commit: tip, Listed: true}},
		{unknown, slackengine.DeployPlan{Script: "ship", Installed: unknown[:12], Commit: tip}},
		{"", slackengine.DeployPlan{Script: "ship", Installed: "unknown", Commit: tip}},
	} {
		got, err := planDeploy(context.Background(), prime, buildvcs.Identity{Revision: tt.installed})
		if err != nil {
			t.Fatalf("planDeploy(%q) = %v; want nil", tt.installed, err)
		}
		if diff := cmp.Diff(tt.want, got); diff != "" {
			t.Errorf("planDeploy(%q) mismatch (-want +got):\n%s", tt.installed, diff)
		}
	}

	action, err := releaseDeploy(prime, tip)
	if err != nil {
		t.Fatalf("releaseDeploy() = %v; want nil", err)
	}
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(hub.Path))
	if err != nil {
		t.Fatalf("ReadTasks() = %v", err)
	}
	if !slices.ContainsFunc(tasks, func(task boardengine.Task) bool {
		return task.Slug == action.Slug && task.Status == nil && task.OperatorRelease == "ship" && task.OperatorReleaseCommit == tip
	}) {
		t.Errorf("board = %+v; want the action %s released by the operator for %s", tasks, action.Slug, tip)
	}
	if result, err := deployResult(prime, action.Slug); err != nil || result != "" {
		t.Errorf("deployResult() of a released action = %q, %v; want none yet", result, err)
	}
	if _, err := releaseDeploy(prime, tip); err == nil {
		t.Error("a second releaseDeploy() = nil; want a refusal while the first is released")
	}
}
