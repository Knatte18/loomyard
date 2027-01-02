// profileswitch_integration_test.go switches a darn run to another profile over a pair hub with a bare origin.

package loomcli

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestProfileSwitchPutsTheRunBackAtItsStartUnderTheOtherProfile(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	const slug = hubforge.TemplatePairSlug
	hub := copyHubTemplate(t, pairHubRegistration)
	code := hub.PairCodeWorktree(slug)
	location, err := lymcwd.ResolveWorktree(code)
	if err != nil {
		t.Fatalf("lymcwd.ResolveWorktree() error = %v", err)
	}
	writeConfigFile(t, boardConfigFile(location.HubPath, "darn"), darnConfig("3"))
	board, err := openHubBoard(location)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := board.UpsertTask(map[string]any{
		"slug": slug, "title": "Print the zone", "kind": "task", "labels": []string{"bug"}, "recipe": shedrun.RecipeDarn,
		"body": "In `clock.go`, `Format` shall print the zone.", "touches": []string{"clock.go"}, "profile": "lean",
		"lean_quotes": []any{map[string]any{"where": "In `clock.go`, `Format`", "what": "shall print the zone"}},
	}); err != nil {
		t.Fatalf("seed the board entry: %v", err)
	}
	if err := shedrun.WriteRunUsage(shedrun.UsageDir(location), shedrun.RunUsageRecord{Recipe: shedrun.RecipeDarn, Profile: "lean"}); err != nil {
		t.Fatal(err)
	}
	// The attempts are the operator's own value, which belongs to neither profile.
	filekit.Write(t, configengine.LocalFile(location.AnchorPath(), "darn"), "writer: sonnet[medium]\nswitch_profile_to: light\nverify_attempts: 5\n")
	filekit.Write(t, configengine.LocalFile(location.AnchorPath(), "loom"), "code:\n  max_bounces: 1\n  hard_max_bounces: 2\n  reviewer_fan: \"\"\n  reviewer_model: sonnet[medium]\n")

	git := func(args ...string) string {
		t.Helper()
		return gitkit.Git(t, code, args...)
	}
	start := git("rev-parse", "HEAD")
	filekit.Write(t, filepath.Join(code, "clock.go"), "package clock\n")
	git("add", "clock.go")
	git("commit", "-q", "-m", "print the zone")
	work := git("rev-parse", "HEAD")
	git("push", "-q", "origin", "HEAD")

	deps := darnDeps(location, shedrun.SelfRunID, shedrun.RecipeDarn, "light")
	// The second call stands for the one a run makes after a crash, and must change nothing the first one settled.
	for _, reason := range []string{"two designs", "another reason"} {
		if err := deps.SwitchProfile(reason); err != nil {
			t.Fatalf("SwitchProfile(%q) = %v; want nil", reason, err)
		}

		if head := git("rev-parse", "HEAD"); head != start {
			t.Errorf("task branch = %s; want the run's start commit %s", head, start)
		}
		if tip := remoteBranchTip(t, code); tip != start {
			t.Errorf("task branch on origin = %s; want the run's start commit %s", tip, start)
		}
		if tags := git("tag", "--points-at", work); !strings.Contains(tags, "set-aside/") {
			t.Errorf("tags at the writer's commit = %q; want a set-aside tag", tags)
		}
		entry, found, err := board.GetTask(slug)
		if err != nil || !found || entry.Profile != "light" || len(entry.LeanQuotes) != 1 {
			t.Errorf("board entry = profile %q, quotes %v, %v, %v; want light with its one quote kept", entry.Profile, entry.LeanQuotes, found, err)
		}
		want := loomshed.ProfileSwitch{From: "lean", To: "light", Reason: "two designs"}
		if made, found, err := deps.EarlierSwitch(); err != nil || !found || made != want {
			t.Errorf("EarlierSwitch() = %+v, %v, %v; want %+v, true, nil", made, found, err, want)
		}
		cfg, err := darnengine.LoadConfig(fabricengine.ConfigDirs(location), "darn")
		if err != nil || cfg.Writer != "opus[medium]" || cfg.SwitchProfileTo != "" || cfg.VerifyAttempts != 5 {
			t.Errorf("darn config = writer %q, switch_profile_to %q, verify_attempts %d, %v; want the hub's opus[medium], none and the run's own 5", cfg.Writer, cfg.SwitchProfileTo, cfg.VerifyAttempts, err)
		}
	}
}
