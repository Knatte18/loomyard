// render_test.go pins the values Go fills into Weaver's batch attempt prompt.
// It reads the shipped template from a seeded stencils directory and runs no subprocess.

package weaverengine_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/weaverengine"
)

// batchTestGate returns a gate config holding the `card` list a batch prompt renders.
func batchTestGate() gateslot.Config {
	return gateslot.Config{
		Tiers: map[string]gateslot.Tier{"tier0": {About: "unit"}, "tier1": {About: "integration"}},
		Gates: map[string]gateslot.GateKey{
			"card": {Tiers: []int{0}, Scope: "card"},
		},
	}
}

// batchTestCards returns the two cards of the batch the prompt tests render.
// Card 2 cites decision D2 and uses the target of card 4, which is in no batch the tests render.
func batchTestCards() []planparser.Card {
	return []planparser.Card{
		{Number: 1, Slug: "one", Summary: "add the parser", SourcePath: "_lym/plan/01-one.md", Text: "# Card 1 — one\n\n**Create:**\n- `internal/x/parse.go`\n", Targets: []string{"internal/x/parse.go"}},
		{Number: 2, Slug: "two", Summary: "wire the parser", SourcePath: "_lym/plan/02-two.md", Text: "# Card 2 — two\n\nPer D2.\n", Uses: []string{"internal/y/y.go", "internal/x/parse.go"}},
	}
}

// batchTestPlan returns the plan the batch's cards belong to.
func batchTestPlan() *planparser.Plan {
	cards := batchTestCards()
	return &planparser.Plan{
		SharedDecisions: "### Decision: envelope\n\n- **Decision:** reuse the envelope.",
		RenameMechanic:  "gopls rename, then grep.",
		Cards: append(cards,
			planparser.Card{Number: 3, Slug: "three", Summary: "unrelated", Targets: []string{"internal/z/z.go"}},
			planparser.Card{Number: 4, Slug: "four", Summary: "add y", Targets: []string{"internal/y/y.go"}},
		),
	}
}

func TestRenderBatchPrompt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	stencilsDir := stencilkit.Seed(t)
	recordsDir := t.TempDir()
	recordPath := filepath.Join(recordsDir, "decision-record.md")
	record := "## Decisions\n\n### D1 — uncited\n\nnot for this batch.\n\n### D2 — cited\n\nthe parser returns rows.\n\n" +
		"### Added after Discussion (orch, 2026-11-29): narrower scope\n\ndrop the flag.\n\n## Constraints\n\nnone.\n"
	journalPath := filepath.Join(recordsDir, "journal.md")
	journal := "## Batch 03-three, attempt 1\n\nkept the helper\n\nReads:\n- `internal/z/z.go` lines 1-9: the entry point\n"
	blankJournalPath := filepath.Join(recordsDir, "blank-journal.md")
	for path, content := range map[string]string{recordPath: record, journalPath: journal, blankJournalPath: "\n"} {
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	tests := []struct {
		name string
		edit func(in *weaverengine.BatchPromptInputs)
		want []string
		deny []string
	}{
		{
			name: "FirstAttemptNamesTheBatchAndCarriesItsCards",
			edit: func(in *weaverengine.BatchPromptInputs) {},
			want: []string{
				"- `_lym/plan/01-one.md`:\n  - `lym gate test --gate card --card 1-one`\n\nCard Index entry: `1 — one — add the parser`\n\n" +
					"````markdown\n# Card 1 — one\n\n**Create:**\n- `internal/x/parse.go`\n````",
				"- `_lym/plan/02-two.md`:\n  - `lym gate test --gate card --card 2-two`",
				"## The batch gate — once, after the last card\n\n- `lym gate test --gate card --card 1-one --card 2-two`\n",
				"### The run journal\n\nnone\n",
				"### Decisions your cards cite\n\nnone\n",
				"`/run/decision.md`",
				"`/run/reports/01-one-a1.yaml`",
				"## Why this attempt exists\n\nnone\n",
				"## What the worktree holds\n\nnone\n",
			},
			deny: []string{"--main-packages", "--gate batch", "lym webster", "lym weaver"},
		},
		{
			name: "CarriesTheSliceOfThePlanAndRecordsItsCardsNeed",
			edit: func(in *weaverengine.BatchPromptInputs) {
				in.DecisionRecordPath = recordPath
				in.JournalPath = journalPath
			},
			want: []string{
				"### The run journal\n\n````markdown\n" + strings.TrimRight(journal, "\n") + "\n````\n",
				"### Shared Decisions\n\n### Decision: envelope\n\n- **Decision:** reuse the envelope.\n",
				"### Rename mechanic\n\ngopls rename, then grep.\n",
				"### The cards your cards use\n\n- `4 — four — add y`\n",
				"### Decisions your cards cite\n\n### D2 — cited\n\nthe parser returns rows.\n\n" +
					"### Added after Discussion (orch, 2026-11-29): narrower scope\n\ndrop the flag.\n",
			},
			deny: []string{"### D1 — uncited", "3 — three — unrelated", "- `1 — one — add the parser`"},
		},
		{
			name: "CitedDecisionsRenderOnceInFirstCitedOrderAndSkipUnknownIDs",
			edit: func(in *weaverengine.BatchPromptInputs) {
				in.DecisionRecordPath = recordPath
				in.Cards[0].Text = "# Card 1 — one\n\nPer D2 and D7.\n"
				in.Cards[1].Text = "# Card 2 — two\n\nPer D2, then D1.\n"
			},
			want: []string{
				"### Decisions your cards cite\n\n### D2 — cited\n\nthe parser returns rows.\n\n" +
					"### D1 — uncited\n\nnot for this batch.\n\n" +
					"### Added after Discussion (orch, 2026-11-29): narrower scope\n\ndrop the flag.\n",
			},
		},
		{
			name: "BlankJournalRendersNone",
			edit: func(in *weaverengine.BatchPromptInputs) { in.JournalPath = blankJournalPath },
			want: []string{"### The run journal\n\nnone\n"},
		},
		{
			name: "RetryCarriesTheDigestAndTheUncommittedPaths",
			edit: func(in *weaverengine.BatchPromptInputs) {
				in.FailureDigest = "- the gate failed on TestX"
				in.UncommittedPaths = "internal/x/x.go"
			},
			want: []string{
				"## Why this attempt exists\n\n- the gate failed on TestX\n",
				"## What the worktree holds\n\ninternal/x/x.go\n",
			},
		},
		{
			name: "CodexLaunchCarriesTheCodexEditDirective",
			edit: func(in *weaverengine.BatchPromptInputs) { in.Engine = "codex" },
			want: []string{"`/run/decision.md`"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			promptsDir := t.TempDir()
			in := weaverengine.BatchPromptInputs{
				StencilsDir:        stencilsDir,
				Engine:             "claude",
				PromptsDir:         promptsDir,
				Label:              "01-one",
				Attempt:            1,
				Plan:               batchTestPlan(),
				Cards:              batchTestCards(),
				PlanDirDisplay:     "_lym/plan",
				Gate:               batchTestGate(),
				RepoRoot:           t.TempDir(),
				DecisionRecordPath: "/run/decision.md",
				JournalPath:        "/run/journal.md",
				ReportPath:         "/run/reports/01-one-a1.yaml",
			}
			tt.edit(&in)

			got, err := weaverengine.RenderBatchPrompt(in)
			if err != nil {
				t.Fatalf("RenderBatchPrompt() error = %v; want nil", err)
			}
			text := string(got)
			otherEngine := "codex"
			if in.Engine == "codex" {
				otherEngine = "claude"
			}
			stencilkit.RequireEditDirectiveOf(t, stencilsDir, text, in.Engine, otherEngine)
			for _, want := range tt.want {
				if !strings.Contains(text, want) {
					t.Errorf("RenderBatchPrompt() lacks %q", want)
				}
			}
			for _, deny := range tt.deny {
				if strings.Contains(text, deny) {
					t.Errorf("RenderBatchPrompt() holds %q; want it absent", deny)
				}
			}

			written, err := os.ReadFile(filepath.Join(promptsDir, "01-one-a1.md"))
			if err != nil {
				t.Fatalf("read the written prompt: %v", err)
			}
			if !bytes.Equal(written, got) {
				t.Errorf("the prompt file differs from the returned bytes")
			}
		})
	}

	t.Run("GateConfigWithoutCardListRefuses", func(t *testing.T) {
		t.Parallel()

		gate := batchTestGate()
		delete(gate.Gates, "card")
		_, err := weaverengine.RenderBatchPrompt(weaverengine.BatchPromptInputs{
			StencilsDir: stencilsDir, Engine: "claude", PromptsDir: t.TempDir(), Label: "01-one", Attempt: 1,
			Plan: batchTestPlan(), Cards: batchTestCards(), PlanDirDisplay: "_lym/plan", Gate: gate, RepoRoot: t.TempDir(),
		})
		if err == nil || !strings.Contains(err.Error(), `gates holds no key "card"`) {
			t.Errorf("RenderBatchPrompt() error = %v; want one naming the missing card key", err)
		}
	})
}
