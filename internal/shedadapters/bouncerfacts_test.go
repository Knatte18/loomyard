package shedadapters

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestComputeRoundFacts_CountsAndRecurringKeys(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	writeFactsReview(t, dir, 1,
		factsFinding{burlerengine.SeverityBlocking, "design"},
		factsFinding{burlerengine.SeverityMedium, "design"},
		factsFinding{burlerengine.SeverityLow, "scope"})
	writeFactsReview(t, dir, 2,
		factsFinding{burlerengine.SeverityMedium, "design"},
		factsFinding{burlerengine.SeverityNit, "consistency"})
	writeFactsReview(t, dir, 3,
		factsFinding{burlerengine.SeverityBlocking, "scope"})
	writeFactsReview(t, dir, 4)
	writeFactsLedger(t, dir, 1, "alpha:open:[1]", "beta:open:[1]")
	writeFactsLedger(t, dir, 2, "alpha:resolved:[1]", "beta:open:[1, 2]")
	writeFactsLedger(t, dir, 3, "alpha:open:[1, 3]", "beta:open:[1, 2, 3]", "gamma:open:[3]")

	facts := computeRoundFacts(dir, 4)

	if len(facts.Rows) != 4 {
		t.Fatalf("computeRoundFacts rows = %d; want 4", len(facts.Rows))
	}
	r1 := facts.Rows[0]
	if r1.Findings != 3 || r1.Severity[burlerengine.SeverityBlocking] != 1 || r1.Severity[burlerengine.SeverityMedium] != 1 ||
		r1.Severity[burlerengine.SeverityLow] != 1 || r1.Highest != burlerengine.SeverityBlocking ||
		r1.Class[burlerengine.ClassDesign] != 2 || r1.Class[burlerengine.ClassScope] != 1 || r1.Gating != 2 {
		t.Errorf("round 1 row = %+v; want 3 findings, one per severity but NIT, highest BLOCKING, design 2, scope 1, gating 2", r1)
	}
	r2 := facts.Rows[1]
	if r2.Findings != 2 || r2.Highest != burlerengine.SeverityMedium || r2.Class[burlerengine.ClassConsistency] != 1 || r2.Gating != 1 {
		t.Errorf("round 2 row = %+v; want 2 findings, highest MEDIUM, consistency 1, gating 1", r2)
	}
	r3 := facts.Rows[2]
	if r3.Findings != 1 || r3.Highest != burlerengine.SeverityBlocking || r3.Gating != 0 {
		t.Errorf("round 3 row = %+v; want 1 finding, highest BLOCKING, and a scope finding not gating", r3)
	}
	if r4 := facts.Rows[3]; r4.Findings != 0 || r4.Highest != "" || r4.Gating != 0 {
		t.Errorf("round 4 row = %+v; want no findings", r4)
	}

	if len(facts.Recurring) != 2 {
		t.Fatalf("recurring = %+v; want alpha and beta only", facts.Recurring)
	}
	alpha, beta := facts.Recurring[0], facts.Recurring[1]
	if alpha.Key != "alpha" || !alpha.Reopened || fmt.Sprint(alpha.Rounds) != "[1 3]" {
		t.Errorf("alpha = %+v; want reopened with rounds [1 3]", alpha)
	}
	if beta.Key != "beta" || beta.Reopened || fmt.Sprint(beta.Rounds) != "[1 2 3]" {
		t.Errorf("beta = %+v; want not reopened with rounds [1 2 3]", beta)
	}

	if len(facts.EarlierOpen) != 3 || len(facts.EarlierLedgerErrs) != 0 {
		t.Fatalf("earlier-open = %+v, ledger errors = %v; want alpha, beta and gamma with no errors", facts.EarlierOpen, facts.EarlierLedgerErrs)
	}
	for i, want := range []struct{ key, rounds string }{{"alpha", "[1 3]"}, {"beta", "[1 2 3]"}, {"gamma", "[3]"}} {
		if got := facts.EarlierOpen[i]; got.Key != want.key || fmt.Sprint(got.Rounds) != want.rounds {
			t.Errorf("earlier-open[%d] = %+v; want %s with rounds %s", i, got, want.key, want.rounds)
		}
	}

	out := string(renderRoundFacts(facts))
	recurringSection, earlierSection, found := strings.Cut(out, "## Keys open in an earlier round")
	if !found || !strings.Contains(earlierSection, "- `gamma`: rounds 3\n") {
		t.Errorf("render = %q; want the earlier-open section listing gamma", out)
	}
	if !strings.Contains(out, "- `alpha`: rounds 1, 3 (reopened)") || strings.Contains(recurringSection, "gamma") {
		t.Errorf("render = %q; want alpha listed as reopened and gamma absent from the recurring keys", out)
	}
}

func TestWriteRoundFacts_HardenSection(t *testing.T) {
	tiergate.Require(t, 0)
	dir := t.TempDir()
	writeFactsReview(t, dir, 1, factsFinding{burlerengine.SeverityLow, "scope"})

	if err := writeRoundFacts("gate", dir, 1, false, "", nil); err != nil {
		t.Fatalf("writeRoundFacts(nil section) = %v; want nil", err)
	}
	raw, err := os.ReadFile(factsPath(dir, 1))
	if err != nil || strings.Contains(string(raw), "## Campaign facts") {
		t.Errorf("facts file without a section = %q, %v; want no campaign heading", raw, err)
	}

	var gotRound int
	section := func(round int) (string, error) {
		gotRound = round
		return "Reviewer model: opus\n", nil
	}
	if err := writeRoundFacts("gate", dir, 1, false, "", section); err != nil {
		t.Fatalf("writeRoundFacts(section) = %v; want nil", err)
	}
	raw, err = os.ReadFile(factsPath(dir, 1))
	if err != nil || !strings.HasSuffix(string(raw), "\n## Campaign facts\n\nReviewer model: opus\n") || gotRound != 1 {
		t.Errorf("facts file with a section = %q, %v (section asked for round %d); want it rendered last under its heading", raw, err, gotRound)
	}

	failing := func(int) (string, error) { return "", errors.New("campaign state unreadable") }
	if err := writeRoundFacts("gate", dir, 1, false, "", failing); err == nil || !strings.Contains(err.Error(), "campaign state unreadable") {
		t.Errorf("writeRoundFacts(failing section) = %v; want an error carrying the section's", err)
	}
}

func TestWriteRoundFacts_LensSection(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const review = `---
verdict: APPROVED
findings:
  - id: F1
    severity: MEDIUM
    class: design
    location: a.go
    summary: one
    origin: lens:alpha
  - id: F2
    severity: LOW
    class: scope
    location: a.go
    summary: two
    origin: lens:alpha
  - id: F3
    severity: NIT
    class: consistency
    location: a.go
    summary: three
    origin: handler
  - id: F4
    severity: NIT
    class: consistency
    location: a.go
    summary: four
---
prose
`
	writeFacts := func(t *testing.T, dir string) string {
		t.Helper()
		if err := writeRoundFacts("gate", dir, 2, true, "", nil); err != nil {
			t.Fatalf("writeRoundFacts = %v; want nil", err)
		}
		raw, err := os.ReadFile(factsPath(dir, 2))
		if err != nil {
			t.Fatalf("ReadFile facts = %v; want nil", err)
		}
		return string(raw)
	}
	writeReview := func(t *testing.T, dir, content string) {
		t.Helper()
		if err := os.WriteFile(roundReviewPath(dir, 2), []byte(content), 0o644); err != nil {
			t.Fatalf("WriteFile review = %v; want nil", err)
		}
	}
	writeUsage := func(t *testing.T, dir string, round int, usage roundUsage) {
		t.Helper()
		if err := writeRoundUsage(dir, round, usage); err != nil {
			t.Fatalf("writeRoundUsage %d = %v; want nil", round, err)
		}
	}
	fanned := func(lenses ...string) roundUsage {
		return roundUsage{Fan: "fanX", FansRecorded: true, Lenses: lenses, Review: &halfUsage{}}
	}

	t.Run("lens rows, handler row, no-origin row and excluded lenses", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeReview(t, dir, review)
		writeUsage(t, dir, 1, fanned("alpha", "beta", "gamma"))
		const warning = `fork "beta.jsonl" never returned a final report`
		usage := fanned("alpha", "beta")
		usage.ReviewWarnings = []string{warning}
		writeUsage(t, dir, 2, usage)
		writeFocusFile(t, dir, 2, focusFile{Round: 2, ExcludeLenses: []string{"gamma"}})

		out := writeFacts(t, dir)
		_, lenses, found := strings.Cut(out, "## Lenses")
		if !found {
			t.Fatalf("facts file = %q; want a Lenses section", out)
		}
		for _, want := range []string{
			"Fan: `fanX`\n",
			"Lenses run: alpha, beta\n",
			"Lenses already excluded for the next round: gamma\n",
			"| `(no origin)` | 1 | 0 | 0 | 0 | 1 | 0 | 0 | 0 | 1 |\n",
			"| `handler` | 1 | 0 | 0 | 0 | 1 | 0 | 0 | 0 | 1 |\n",
			"| `lens:alpha` | 2 | 0 | 1 | 1 | 0 | 1 | 1 | 0 | 0 |\n",
			"| `lens:beta` | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 | 0 |\n",
			warning,
		} {
			if !strings.Contains(lenses, want) {
				t.Errorf("lens section = %q; want it to contain %q", lenses, want)
			}
		}

		if err := writeRoundFacts("gate", dir, 2, false, "", nil); err != nil {
			t.Fatalf("writeRoundFacts(no lens exclusions) = %v; want nil", err)
		}
		if raw, err := os.ReadFile(factsPath(dir, 2)); err != nil || !strings.Contains(string(raw), warning) {
			t.Errorf("facts file with no lens exclusions = %q, %v; want it to contain %q", raw, err, warning)
		}
	})

	t.Run("unparseable review renders a line saying so in place of the table", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		writeReview(t, dir, "no frontmatter here\n")
		writeUsage(t, dir, 2, fanned("alpha"))

		out := writeFacts(t, dir)
		_, lenses, found := strings.Cut(out, "## Lenses")
		if !found || !strings.Contains(lenses, "\nReview unparseable, so findings per origin are unknown: ") || strings.Contains(lenses, "| Origin |") {
			t.Errorf("facts file = %q; want the unparseable-review line and no per-origin table", out)
		}
	})

	t.Run("a record with a seed entry and no review half reads as missing", func(t *testing.T) {
		t.Parallel()
		seedOnly := roundUsage{Seed: []halfUsage{{Model: "seed-model"}}}

		unreadable := t.TempDir()
		writeReview(t, unreadable, review)
		writeUsage(t, unreadable, 2, seedOnly)
		if out := writeFacts(t, unreadable); !strings.Contains(out, "Usage record unreadable, so the fan and lenses run are unknown: ") || !strings.Contains(out, "| `handler` | 1 |") {
			t.Errorf("facts file = %q; want the unreadable-record line and the per-origin table still counted", out)
		}

		dropped := t.TempDir()
		writeReview(t, dropped, review)
		writeUsage(t, dropped, 1, seedOnly)
		writeUsage(t, dropped, 2, fanned("alpha"))
		writeFocusFile(t, dropped, 2, focusFile{Round: 2, ExcludeLenses: []string{"gamma"}})
		if out := writeFacts(t, dropped); !strings.Contains(out, "Lenses already excluded for the next round: none\n") {
			t.Errorf("facts file = %q; want the exclusion dropped over a previous round with no review half", out)
		}
	})
}
