// sections_test.go covers the plan-level body sections extracted from 00-overview.md.
// The shared decisions, rename mechanic and verify sections are exposed verbatim from the format-4 golden fixture.
// Each of those is empty when its heading is absent from the overview.
// The `## PATTERN changes` section parses into entries.

package planparser_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

//testtiming:keep pins the three plan-level section bodies verbatim, which the golden fixture zero-findings test does not assert
func TestParsePlan_PlanLevelSections(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("golden fixture exposes them verbatim", func(t *testing.T) {
		t.Parallel()

		plan, err := planparser.ParsePlan(langtable.HubWithLanguages, goodPlanDir())
		if err != nil {
			t.Fatalf("ParsePlan(%q) error = %v; want nil", goodPlanDir(), err)
		}

		wantSharedDecisions := "### Decision: json-envelope-reuse\n\n" +
			"- **Decision:** `--json` marshals each row through the existing `internal/output.Ok` envelope —\n" +
			"  no new envelope type is introduced.\n" +
			"- **Rationale:** one JSON emission path for the whole CLI; a second envelope shape would fork\n" +
			"  behavior for no gain.\n" +
			"- **Applies to:** all cards"
		if plan.SharedDecisions != wantSharedDecisions {
			t.Errorf("plan.SharedDecisions = %q; want %q", plan.SharedDecisions, wantSharedDecisions)
		}

		wantRenameMechanic := "1. Run `mv <old> <new>` and then `git add -- <old> <new>` FIRST, before any other change to the moved file.\n" +
			"2. Then make ONLY surgical edits (package declaration, imports, identifier\n" +
			"   retargeting) — no unrelated rewrites.\n" +
			"3. A genuinely new file with no predecessor belongs in a separate `Create` card, never folded\n" +
			"   into the `Rename` pair.\n" +
			"4. Never write the relocated file from scratch and delete the original — that loses\n" +
			"   git history exactly as an unstructured create+delete pair would."
		if plan.RenameMechanic != wantRenameMechanic {
			t.Errorf("plan.RenameMechanic = %q; want %q", plan.RenameMechanic, wantRenameMechanic)
		}

		wantVerify := "go test ./internal/boardcli/... ./internal/boardengine/... ./cmd/lym/..."
		if plan.Verify != wantVerify {
			t.Errorf("plan.Verify = %q; want %q", plan.Verify, wantVerify)
		}
	})

	t.Run("absent headings leave them empty", func(t *testing.T) {
		t.Parallel()

		dir := t.TempDir()
		overview := "---\nformat: 5\napproved: true\n---\n\n# Plan\n\nFraming.\n\n## Card Index\n\n1 — only — a card\n"
		card := "# Card 1 — only\n\n**Edit:**\n- `a.go`\n**Intent:** placeholder.\n"
		if err := os.WriteFile(filepath.Join(dir, "00-overview.md"), []byte(overview), 0o644); err != nil {
			t.Fatalf("write overview fixture: %v", err)
		}
		if err := os.WriteFile(filepath.Join(dir, "01-only.md"), []byte(card), 0o644); err != nil {
			t.Fatalf("write card fixture: %v", err)
		}

		plan, err := planparser.ParsePlan(langtable.HubWithLanguages, dir)
		if err != nil {
			t.Fatalf("ParsePlan(%q) error = %v; want nil", dir, err)
		}
		if plan.SharedDecisions != "" {
			t.Errorf("plan.SharedDecisions = %q; want empty (section absent)", plan.SharedDecisions)
		}
		if plan.RenameMechanic != "" {
			t.Errorf("plan.RenameMechanic = %q; want empty (section absent)", plan.RenameMechanic)
		}
		if plan.Verify != "" {
			t.Errorf("plan.Verify = %q; want empty (section absent)", plan.Verify)
		}
		if plan.PatternChanges != nil {
			t.Errorf("plan.PatternChanges = %v; want nil (section absent)", plan.PatternChanges)
		}
	})

	patternChangesTests := []struct {
		name    string
		section string
		want    []planparser.PatternChange
	}{
		{
			"adds, changes and removes bullets parse in order",
			"- `PATTERN-a` — adds: the new entry text\n- `PATTERN-b` — changes: the reworded text\n- `PATTERN-c` — removes\n",
			[]planparser.PatternChange{
				{ID: "PATTERN-a", Action: "adds", Text: "the new entry text"},
				{ID: "PATTERN-b", Action: "changes", Text: "the reworded text"},
				{ID: "PATTERN-c", Action: "removes"},
			},
		},
		{
			"a line fitting no bullet shape keeps its text with an empty ID",
			"- `PATTERN-a` — adds: text\nnot a bullet at all\n",
			[]planparser.PatternChange{
				{ID: "PATTERN-a", Action: "adds", Text: "text"},
				{Text: "not a bullet at all"},
			},
		},
		{
			"bullets inside a fenced block yield no entry for the fence lines",
			"```markdown\n- `PATTERN-a` — adds: text\n```\n",
			[]planparser.PatternChange{{ID: "PATTERN-a", Action: "adds", Text: "text"}},
		},
		{"a section with no bullet leaves nil", "\n\n", nil},
	}
	for _, tt := range patternChangesTests {
		t.Run("PATTERN changes: "+tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			overview := "---\nformat: 5\napproved: true\n---\n\n# Plan\n\nFraming.\n\n## Card Index\n\n1 — only — a card\n\n## PATTERN changes\n\n" + tt.section
			card := "# Card 1 — only\n\n**Edit:**\n- `a.go`\n**Intent:** placeholder.\n"
			if err := os.WriteFile(filepath.Join(dir, "00-overview.md"), []byte(overview), 0o644); err != nil {
				t.Fatalf("write overview fixture: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, "01-only.md"), []byte(card), 0o644); err != nil {
				t.Fatalf("write card fixture: %v", err)
			}

			plan, err := planparser.ParsePlan(langtable.HubWithLanguages, dir)
			if err != nil {
				t.Fatalf("ParsePlan(%q) error = %v; want nil", dir, err)
			}
			if !slices.Equal(plan.PatternChanges, tt.want) {
				t.Errorf("plan.PatternChanges = %v; want %v", plan.PatternChanges, tt.want)
			}
		})
	}
}

// TestParsePlan_VerifySection_ChainsEveryLine pins that a multi-line "## verify:" section is carried whole.
// The section holds one or more commands, one per line, and a truncated section would drop the rest.
// The lines are chained with " && " into one command.
// Code-fence lines and full-line "#" comments are skipped rather than chained.
//
//testtiming:keep pins how a multi-line verify section chains into one command, which its covering tests do not assert
func TestParsePlan_VerifySection_ChainsEveryLine(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		section string
		want    string
	}{
		{"SingleLine", "go test ./...\n", "go test ./..."},
		{"TwoLines", "go vet ./...\ngo test ./...\n", "go vet ./... && go test ./..."},
		{"BlankLinesBetween", "\ngo vet ./...\n\n  go test -race ./...  \n\n", "go vet ./... && go test -race ./..."},
		{"AlreadyChained", "go vet ./... && go test ./...\n", "go vet ./... && go test ./..."},
		{"EntirelyBlank", "\n\n", ""},
		{"FenceWithInfoString", "```bash\ngo vet ./...\ngo test ./...\n```\n", "go vet ./... && go test ./..."},
		{"PlainBacktickFence", "```\ngo vet ./...\ngo test ./...\n```\n", "go vet ./... && go test ./..."},
		{"TildeFence", "~~~\ngo vet ./...\ngo test ./...\n~~~\n", "go vet ./... && go test ./..."},
		{"TildeFenceWithInfoString", "~~~sh\ngo vet ./...\ngo test ./...\n~~~\n", "go vet ./... && go test ./..."},
		{"LongerFence", "````\ngo vet ./...\ngo test ./...\n````\n", "go vet ./... && go test ./..."},
		{"IndentedFence", "  ```bash\n  go vet ./...\n  go test ./...\n  ```\n", "go vet ./... && go test ./..."},
		{"FenceOnly", "```bash\n```\n", ""},
		{"CommentLines", "# build\n```bash\n# compile\ngo build ./...\n```\ngo test ./...\n", "go build ./... && go test ./..."},
		{"HeadingInFence", "```bash\n## compile\ngo build ./...\n```\ngo test ./...\n", "go build ./... && go test ./..."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			dir := t.TempDir()
			// The fenced heading in the framing is an example, never the section itself.
			overview := "---\nformat: 5\napproved: true\n---\n\n# Plan\n\nFraming.\n\n```\n## verify:\nexample\n```\n\n## Card Index\n\n1 — only — a card\n\n## verify:\n" + tt.section
			card := "# Card 1 — only\n\n**Edit:**\n- `a.go`\n**Intent:** placeholder.\n"
			if err := os.WriteFile(filepath.Join(dir, "00-overview.md"), []byte(overview), 0o644); err != nil {
				t.Fatalf("write overview fixture: %v", err)
			}
			if err := os.WriteFile(filepath.Join(dir, "01-only.md"), []byte(card), 0o644); err != nil {
				t.Fatalf("write card fixture: %v", err)
			}

			plan, err := planparser.ParsePlan(langtable.HubWithLanguages, dir)
			if err != nil {
				t.Fatalf("ParsePlan(%q) error = %v; want nil", dir, err)
			}
			if plan.Verify != tt.want {
				t.Errorf("plan.Verify = %q; want %q", plan.Verify, tt.want)
			}
		})
	}
}
