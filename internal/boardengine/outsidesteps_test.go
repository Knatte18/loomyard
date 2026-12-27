// outsidesteps_test.go tests the warning on a task body naming steps or gate calls a run's session is refused.

package boardengine_test

import (
	"fmt"
	"testing"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/gatecli"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestStepsWarningNamesTheStepsATaskBodyAsksOfItsRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const allSteps = "The task asked its writer to clone a sandbox hub, configure it, start one run and make a throwaway worktree there."
	const worktreeStep = "adding or removing a worktree on another hub (a sandbox hub included)"
	const everyStep = "cloning a hub, writing hub-wide config, creating tasks on another hub, " + worktreeStep
	tests := []struct {
		name string
		// defaultRecipe is the board's default_recipe, "" for none.
		defaultRecipe string
		// prior is upserted before the write under test when not nil.
		prior map[string]any
		// fields is the payload of the upsert under test.
		// With promote set, it is upserted first and the entry promoted.
		fields  map[string]any
		promote bool
		// wantSteps is the list of steps the warning names, or "" for no warning.
		wantSteps string
	}{
		{"NewTaskNamingEveryStepWarnsOfEach", "", nil, map[string]any{"kind": "task", "body": allSteps}, false, everyStep},
		{
			"HubWideConfigWarnsOfConfigOnly", "", nil,
			map[string]any{"kind": "task", "body": "Set the gate's scoper in the hub-wide config."}, false,
			"writing hub-wide config",
		},
		{
			"TaskOnAHubNamedByItsNameWarns", "", nil,
			map[string]any{"kind": "task", "body": "File one task on the ts hub and start its run."}, false,
			"creating tasks on another hub",
		},
		{
			"ConfigOfTheHubWarns", "", nil,
			map[string]any{"kind": "task", "body": "Configure the hub's gate.yaml."}, false,
			"writing hub-wide config",
		},
		{
			"ConfigSetCommandOnTheHubWarns", "", nil,
			map[string]any{"kind": "task", "body": "Run lym config set gate.scoper typescript on the hub."}, false,
			"writing hub-wide config",
		},
		{
			"HubSetUpUnderANameWarns", "", nil,
			map[string]any{"kind": "task", "body": "Set up a hub called ts from the repo lym-typescript."}, false,
			"cloning a hub",
		},
		{
			"FabricAddCommandOnASandboxHubWarns", "", nil,
			map[string]any{"kind": "task", "body": "Run `lym fabric add trial` in the sandbox hub."}, false,
			worktreeStep,
		},
		{
			"BodyEditAddingAStepWarns", "", map[string]any{"kind": "task", "body": "Fix the parser."},
			map[string]any{"body": "Fix the parser.\n\nThen file a task on another hub."}, false,
			"creating tasks on another hub",
		},
		{
			"RecipeMovedOffHardenerWarns", "", map[string]any{"kind": "task", "recipe": "hardener", "body": allSteps},
			map[string]any{"recipe": "darn"}, false, everyStep,
		},
		{"NotePromotedToATaskWarns", "", nil, map[string]any{"kind": "note", "body": allSteps}, true, everyStep},
		{"NoteIsSilent", "", nil, map[string]any{"kind": "note", "body": allSteps}, false, ""},
		{"HardenerTaskIsSilent", "", nil, map[string]any{"kind": "task", "recipe": "hardener", "body": allSteps}, false, ""},
		{"TaskRunningTheHardenerDefaultIsSilent", "hardener", nil, map[string]any{"kind": "task", "body": allSteps}, false, ""},
		{"BodyNamingNoStepIsSilent", "", nil, map[string]any{"kind": "task", "body": "Fix the parser's off-by-one."}, false, ""},
		{
			"WordsSplitAcrossParagraphsAreSilent", "", nil,
			map[string]any{"kind": "task", "body": "Clone the repository.\n\nThe hub runs its gate."}, false, "",
		},
		{
			"TitleEditOfATaskNamingStepsIsSilent", "", map[string]any{"kind": "task", "body": allSteps},
			map[string]any{"title": "Renamed"}, false, "",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			types := append([]boardengine.Label{{Name: boardengine.SketchType}}, testTypes...)
			b := boardengine.New(boardengine.Config{
				Path: t.TempDir(), Readme: "Home.md", DesignPrefix: "proposal-", DefaultRecipe: tt.defaultRecipe,
				Types: types, Labels: []boardengine.Label{{Name: "board"}}, SkipGit: true,
			})
			if tt.prior != nil {
				mustUpsertEntry(t, b, withEntryIdentity(tt.prior))
			}

			var got string
			if tt.promote {
				mustUpsertEntry(t, b, withEntryIdentity(tt.fields))
				result, err := b.PromoteTo("filed", "", "", nil)
				if err != nil {
					t.Fatalf("PromoteTo() error = %v; want nil", err)
				}
				got = result.StepsWarning
			} else {
				result, err := b.UpsertTaskReporting(withEntryIdentity(tt.fields))
				if err != nil {
					t.Fatalf("UpsertTaskReporting(%v) error = %v; want nil", tt.fields, err)
				}
				got = result.StepsWarning
			}

			want := ""
			if tt.wantSteps != "" {
				want = fmt.Sprintf("the body of task \"filed\" names %s, which a run's session is refused, "+
					"except that it may write the hub-wide config, bar creel.yaml, and create tasks of a hub its own hub lists in creel.sandbox_hubs; "+
					"if its run is meant to take a refused step, move it into the steps the operator or the hub orch takes before the run starts", tt.wantSteps)
			}
			if got != want {
				t.Errorf("StepsWarning = %q; want %q", got, want)
			}
		})
	}
}

func TestStepsWarningNamesAGateCallTheGateRefusesARun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	goHub := gateslot.Config{Scoper: "go", Languages: langtable.Shipped(), Tiers: map[string]gateslot.Tier{"tier2": {Command: "go test {test_targets} {args}", Tmux: true}}}
	const wholeTierBody = "Run `lym gate test --tier 2 --host farm ./...` three times and compare the package times."
	gateLine := func(call string) string {
		return "the body of task \"filed\" asks its run for `" + call + "`, which the hub's gate refuses a run's agents; " +
			"name the package or the one test whose run counts as the proof, or move the call into the steps the operator or the hub orch takes"
	}
	tests := []struct {
		name string
		// prior is upserted before the write under test when not nil.
		prior  map[string]any
		fields map[string]any
		want   string
	}{
		{"WholeTierCallWarns", nil, map[string]any{"kind": "task", "body": wholeTierBody}, gateLine("lym gate test --tier 2 --host farm ./...")},
		{
			"CallInProseWarns", nil,
			map[string]any{"kind": "task", "body": "Run lym gate test --tier 2 ./... three times."},
			gateLine("lym gate test --tier 2 ./..."),
		},
		{
			"ProseWordAfterABooleanFlagWarns", nil,
			map[string]any{"kind": "task", "body": "Run lym gate test --tier 2 --all before landing."},
			gateLine("lym gate test --tier 2 --all"),
		},
		{
			"ProseWordWithASlashAfterAPatternWarns", nil,
			map[string]any{"kind": "task", "body": "Run lym gate test --tier 2 ./... before/after the change."},
			gateLine("lym gate test --tier 2 ./..."),
		},
		{
			"FencedCallNamingItsPackageByAVariableIsSilent", nil,
			map[string]any{"kind": "task", "body": "```\nlym gate test --tier 2 $PKG\n```"}, "",
		},
		{
			"FencedCallWithACommentWarns", nil,
			map[string]any{"kind": "task", "body": "```\nlym gate test --tier 2 ./... # three times\n```"},
			gateLine("lym gate test --tier 2 ./..."),
		},
		{
			"CallNamingAPackageIsSilent", nil,
			map[string]any{"kind": "task", "body": "Run `lym gate test --tier 2 ./internal/reedengine -- -run TestAttach` once."}, "",
		},
		{
			"ContinuedCallNamingAPackageIsSilent", nil,
			map[string]any{"kind": "task", "body": "```\nlym gate test --tier 2 \\\n  ./internal/reedengine\n```"}, "",
		},
		{
			"QuotedNextestFiltersetInCodeIsSilent", nil,
			map[string]any{"kind": "task", "body": "Run `lym gate test --tier 3 --all -- -E 'package(=rig) & test(=scores::holds)'` once."}, "",
		},
		{
			"VSTestFilterInProseIsSilent", nil,
			map[string]any{"kind": "task", "body": "Run lym gate test --tier 3 --all -- --filter FullyQualifiedName=Rig.Scores.Holds once."}, "",
		},
		{"NoteIsSilent", nil, map[string]any{"kind": "note", "body": wholeTierBody}, ""},
		{
			"KindNewToAnUnchangedBodyWarns",
			map[string]any{"kind": "task", "recipe": "hardener", "body": "Clone a sandbox hub.\n\n" + wholeTierBody},
			map[string]any{"recipe": "darn"},
			"the body of task \"filed\" names cloning a hub, which a run's session is refused, " +
				"except that it may write the hub-wide config, bar creel.yaml, and create tasks of a hub its own hub lists in creel.sandbox_hubs; " +
				"if its run is meant to take a refused step, move it into the steps the operator or the hub orch takes before the run starts",
		},
	}
	// The rows named here are judged over a hub whose tier3 is not billed.
	slowTier3Hub := func(command, counter string) gateslot.Config {
		return gateslot.Config{Scoper: "none", Languages: langtable.Shipped(), Tiers: map[string]gateslot.Tier{"tier3": {Command: command, Counter: counter, Unbilled: true}}}
	}
	slowHubs := map[string]gateslot.Config{
		"QuotedNextestFiltersetInCodeIsSilent": slowTier3Hub("cargo nextest run {args}", "nextest"),
		"VSTestFilterInProseIsSilent":          slowTier3Hub("dotnet test All.sln {filter} {args}", "vstest"),
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			hub, slow := slowHubs[tt.name]
			if !slow {
				hub = goHub
			}
			b := boardengine.New(boardengine.Config{
				Path: t.TempDir(), Readme: "Home.md", DesignPrefix: "proposal-",
				Types: append([]boardengine.Label{{Name: boardengine.SketchType}}, testTypes...), Labels: []boardengine.Label{{Name: "board"}}, SkipGit: true,
				GateCallRefused: func(words []string) bool { return gatecli.RefusesRunAgentCall(hub, words) },
			})
			if tt.prior != nil {
				mustUpsertEntry(t, b, withEntryIdentity(tt.prior))
			}
			result, err := b.UpsertTaskReporting(withEntryIdentity(tt.fields))
			if err != nil {
				t.Fatalf("UpsertTaskReporting(%v) error = %v; want nil", tt.fields, err)
			}
			if result.StepsWarning != tt.want {
				t.Errorf("StepsWarning = %q; want %q", result.StepsWarning, tt.want)
			}
		})
	}
}

// withEntryIdentity returns fields with the slug, title and labels of the entry under test added.
func withEntryIdentity(fields map[string]any) map[string]any {
	entry := map[string]any{"slug": "filed", "title": "Filed", "labels": bugLabels}
	for key, value := range fields {
		entry[key] = value
	}
	return entry
}
