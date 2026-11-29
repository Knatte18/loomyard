package discussionparser

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// allSectionsContent returns a decision record body with every heading in requiredDiscussionSections, in order.
// Each section has a one-line body.
func allSectionsContent() string {
	var b strings.Builder
	for _, h := range requiredDiscussionSections {
		b.WriteString(h)
		b.WriteString("\n\nbody text.\n\n")
	}
	return b.String()
}

// writeFixture writes decisionContent to decision-record.md and supportContent to support-log.md under dir.
// It creates both as regular files and returns their absolute paths.
func writeFixture(t *testing.T, dir, decisionContent, supportContent string) (string, string) {
	t.Helper()
	decisionPath := filepath.Join(dir, "decision-record.md")
	supportPath := filepath.Join(dir, "support-log.md")
	if err := os.WriteFile(decisionPath, []byte(decisionContent), 0o644); err != nil {
		t.Fatalf("write decision record: %v", err)
	}
	if err := os.WriteFile(supportPath, []byte(supportContent), 0o644); err != nil {
		t.Fatalf("write support log: %v", err)
	}
	return decisionPath, supportPath
}

// patternChangesSection returns a `## PATTERN changes` section holding the given lines, closed by a blank line.
func patternChangesSection(lines ...string) string {
	return patternChangesHeading + "\n\n" + strings.Join(lines, "\n") + "\n\n"
}

// TestValidate_PatternChanges asserts each defect of the `## PATTERN changes` section yields exactly one finding.
// The finding is pattern-change-malformed, sits at the decision record's path and names the line.
func TestValidate_PatternChanges(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		section string
		wantLn  string
	}{
		{"UnknownAction", patternChangesSection("- `PATTERN-a` — renames: x"), "unknown action"},
		{"AddsWithoutText", patternChangesSection("- `PATTERN-a` — adds"), "needs its new text"},
		{"ChangesWithoutText", patternChangesSection("- `PATTERN-a` — changes:"), "needs its new text"},
		{"RemovesWithText", patternChangesSection("- `PATTERN-a` — removes: x"), "takes no text"},
		{"StrayLine", patternChangesSection("some prose"), "not a bullet"},
		{"IDOutsideCharset", patternChangesSection("- `PATTERN-Foo_bar` — removes"), "not a bullet"},
		{"RepeatedID", patternChangesSection("- `PATTERN-a` — removes", "- `PATTERN-a` — adds: x"), "second bullet"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			decisionPath, supportPath := writeFixture(t, t.TempDir(), allSectionsContent()+tt.section, "log")

			findings, err := Validate(decisionPath, supportPath)
			if err != nil {
				t.Fatalf("Validate() error = %v; want nil", err)
			}
			if len(findings) != 1 {
				t.Fatalf("Validate() findings = %v; want exactly one", findings)
			}
			f := findings[0]
			if f.Check != checkPatternChangeMalformed {
				t.Errorf("Check = %q; want %q", f.Check, checkPatternChangeMalformed)
			}
			if f.Path != decisionPath {
				t.Errorf("Path = %q; want %q", f.Path, decisionPath)
			}
			if !strings.Contains(f.Detail, "line ") || !strings.Contains(f.Detail, tt.wantLn) {
				t.Errorf("Detail = %q; want it to name the line and contain %q", f.Detail, tt.wantLn)
			}
		})
	}
}

// TestValidate_PatternChangeOverCap asserts that an `adds` or `changes` bullet over the cap yields one finding.
// The cap counts runes; the finding is pattern-change-over-cap and names the way forward.
// A text at the cap yields no finding, whatever the entry's name length and any trailing "(test)" or background link.
func TestValidate_PatternChangeOverCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// textFor returns a rule text of filler runes extra runes longer than the cap.
	textFor := func(filler string, extra int) string {
		return strings.Repeat(filler, patternEntryTextCap+extra)
	}
	const appended = " — added after Discussion (parent, 2026-10-24)"
	const tail = " (test) — [background](pattern/PATTERN-a.md)"
	over := fmt.Sprintf("%d characters", patternEntryTextCap+1)
	longID := "PATTERN-" + strings.Repeat("n", 60)

	tests := []struct {
		name       string
		bullet     string
		wantDetail []string
	}{
		{"AddsOverCap", "- `PATTERN-a` — adds: " + textFor("x", 1), []string{"`PATTERN-a` adds", over, fmt.Sprintf("%d cap", patternEntryTextCap), "background file"}},
		{"ChangesOverCap", "- `PATTERN-a` — changes: " + textFor("x", 1), []string{"`PATTERN-a` changes", over}},
		{"AppendedOverCap", "- `PATTERN-a` — changes: " + textFor("x", 1) + appended, []string{over, "`lym loom decision add`"}},
		{"MultiByteOverCap", "- `PATTERN-a` — adds: " + textFor("é", 1), []string{over}},
		{"OverCapBeforeTail", "- `PATTERN-a` — adds: " + textFor("x", 1) + tail, []string{over}},
		{"AtCap", "- `PATTERN-a` — adds: " + textFor("x", 0), nil},
		{"MultiByteAtCap", "- `PATTERN-a` — adds: " + textFor("é", 0), nil},
		{"AppendedAtCap", "- `PATTERN-a` — adds: " + textFor("x", 0) + appended, nil},
		{"AtCapWithLongNameAndTail", "- `" + longID + "` — adds: " + textFor("x", 0) + tail, nil},
		{"RemovesNeverMeasured", "- `PATTERN-" + strings.Repeat("a", patternEntryTextCap) + "` — removes", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			decisionPath, supportPath := writeFixture(t, t.TempDir(), allSectionsContent()+patternChangesSection(tt.bullet), "log")

			findings, err := Validate(decisionPath, supportPath)
			if err != nil {
				t.Fatalf("Validate() error = %v; want nil", err)
			}
			if tt.wantDetail == nil {
				if len(findings) != 0 {
					t.Errorf("Validate() findings = %v; want none", findings)
				}
				return
			}
			if len(findings) != 1 {
				t.Fatalf("Validate() findings = %v; want exactly one", findings)
			}
			f := findings[0]
			if f.Check != checkPatternChangeOverCap || f.Path != decisionPath {
				t.Errorf("finding = %+v; want check %q at %q", f, checkPatternChangeOverCap, decisionPath)
			}
			for _, want := range append(tt.wantDetail, "way forward:") {
				if !strings.Contains(f.Detail, want) {
					t.Errorf("Detail = %q; want it to contain %q", f.Detail, want)
				}
			}
		})
	}
}

// TestPatternEntryTextCap_EqualsThePatternCap asserts the cap and rule-text cut match the pattern package's.
// The discussion check and the plan gate thus refuse the same texts.
func TestPatternEntryTextCap_EqualsThePatternCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if patternEntryTextCap != pattern.MaxEntryTextChars {
		t.Errorf("patternEntryTextCap = %d; want pattern.MaxEntryTextChars = %d", patternEntryTextCap, pattern.MaxEntryTextChars)
	}
	for _, text := range []string{
		"When: the rule.",
		"When: the rule. (test)",
		"When: the rule. — [background](pattern/PATTERN-a.md)",
		"When: the rule. (test) — [background](pattern/PATTERN-a.md)",
		"A (test) mid-text stays.",
	} {
		if got, want := patternRuleText(text), pattern.EntryRuleText("- `PATTERN-a` — "+text); got != want {
			t.Errorf("patternRuleText(%q) = %q; want pattern.EntryRuleText's %q", text, got, want)
		}
	}
}

// TestDeclaredPatternChanges asserts a clean section renders its bullets.
// A missing path, file or section yields nil.
// A malformed section is refused with ErrPatternChangesInvalid, which names the validate verb.
func TestDeclaredPatternChanges(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	write := func(t *testing.T, content string) string {
		t.Helper()
		path, _ := writeFixture(t, t.TempDir(), content, "log")
		return path
	}

	t.Run("NothingDeclared", func(t *testing.T) {
		t.Parallel()
		for name, path := range map[string]string{
			"EmptyPath":     "",
			"AbsentFile":    filepath.Join(t.TempDir(), "missing.md"),
			"NoSection":     write(t, allSectionsContent()),
			"EmptySection":  write(t, allSectionsContent()+patternChangesSection()),
			"SectionInHere": write(t, "```\n"+patternChangesHeading+"\n- junk\n```\n"),
		} {
			got, err := DeclaredPatternChanges(path)
			if err != nil || got != nil {
				t.Errorf("%s: DeclaredPatternChanges() = %v, %v; want nil, nil", name, got, err)
			}
		}
	})

	t.Run("CleanSection", func(t *testing.T) {
		t.Parallel()
		path := write(t, allSectionsContent()+patternChangesSection(
			"- `PATTERN-a` — adds: New rule.",
			"- `PATTERN-b` — removes — added after Discussion (parent, 2026-10-16)",
		))
		got, err := DeclaredPatternChanges(path)
		if err != nil {
			t.Fatalf("DeclaredPatternChanges() error = %v; want nil", err)
		}
		want := []string{"- `PATTERN-a` — adds: New rule.", "- `PATTERN-b` — removes"}
		if !slices.Equal(got, want) {
			t.Errorf("DeclaredPatternChanges() = %q; want %q", got, want)
		}
	})

	t.Run("MalformedSection", func(t *testing.T) {
		t.Parallel()
		path := write(t, allSectionsContent()+patternChangesSection("- `PATTERN-a` — adds"))
		got, err := DeclaredPatternChanges(path)
		if !errors.Is(err, ErrPatternChangesInvalid) {
			t.Fatalf("DeclaredPatternChanges() error = %v; want it to wrap ErrPatternChangesInvalid", err)
		}
		if got != nil {
			t.Errorf("DeclaredPatternChanges() = %q; want nil alongside the error", got)
		}
		for _, want := range []string{path, patternChangesHeading, "lym loom validate-discussion"} {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("error %q; want it to contain %q", err, want)
			}
		}
	})
}

// sectionsWithout returns a decision record carrying every required heading except the given ones.
func sectionsWithout(skip ...string) string {
	var b strings.Builder
	for _, h := range requiredDiscussionSections {
		if slices.Contains(skip, h) {
			continue
		}
		b.WriteString(h)
		b.WriteString("\n\nbody text.\n\n")
	}
	return b.String()
}

// TestValidate_CleanRecords asserts a record with every required heading yields no finding.
// The record may hold trailing whitespace on a heading, headings in any order, or an extra heading.
// It may omit the optional notes section, and the support log may be a directory.
//
//testtiming:keep pins that a record with every required heading yields no finding across whitespace, order, extra-heading and support-directory variants, which its covering test does not assert
func TestValidate_CleanRecords(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	reversed := slices.Clone(requiredDiscussionSections)
	slices.Reverse(reversed)
	var outOfOrder strings.Builder
	for _, h := range reversed {
		outOfOrder.WriteString(h)
		outOfOrder.WriteString("\n\nbody text.\n\n")
	}

	var padded strings.Builder
	for _, h := range requiredDiscussionSections {
		padded.WriteString(h + "  \t \r")
		padded.WriteString("\n\nbody text.\n\n")
	}

	tests := []struct {
		name         string
		content      string
		supportIsDir bool
	}{
		{name: "all sections present", content: allSectionsContent()},
		{name: "heading with trailing whitespace still counts", content: padded.String()},
		{name: "headings out of order are not validated", content: outOfOrder.String()},
		{name: "extra unexpected heading", content: allSectionsContent() + "## Some Extra Heading\n\nextra body.\n"},
		{name: "PATTERN changes section of every action", content: allSectionsContent() + patternChangesSection(
			"- `PATTERN-cwd-resolution` — adds: Resolve a cwd only in `internal/lymcwd`.",
			"- `PATTERN-old-hub-rule` — changes: `-LYMHUB` is the sole suffix.",
			"- `PATTERN-old-rule` — removes",
			"- `PATTERN-late-rule` — changes: Reworded. — added after Discussion (parent, 2026-10-16)",
			"- `PATTERN-late-gone` — removes — added after Discussion (arbiter, 2026-10-16)",
		) + "## Notes for the plan writer\n\nhint.\n"},
		// os.Stat accepts a directory as "exists", so the support-log check is exhaustively "both files exist";
		// an is-regular-file test would be a new check.
		{name: "support log path is a directory", content: allSectionsContent(), supportIsDir: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			decisionPath, supportPath := writeFixture(t, dir, tt.content, "log")
			if tt.supportIsDir {
				supportPath = filepath.Join(dir, "support-dir")
				if err := os.Mkdir(supportPath, 0o755); err != nil {
					t.Fatalf("mkdir support log: %v", err)
				}
			}

			findings, err := Validate(decisionPath, supportPath)
			if err != nil {
				t.Fatalf("Validate() error = %v; want nil", err)
			}
			if len(findings) != 0 {
				t.Errorf("Validate() findings = %v; want none", findings)
			}
		})
	}
}

// TestValidate_MissingHeadings asserts one section-missing finding per absent required heading.
// Each finding sits at the decision record's path and names its heading, in heading order.
//
//testtiming:keep pins the section-missing finding per absent heading with its path and detail, which its covering test does not assert
func TestValidate_MissingHeadings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	fenced := requiredDiscussionSections[0]
	midSentence := requiredDiscussionSections[1]
	var hidden strings.Builder
	for _, h := range requiredDiscussionSections {
		switch h {
		case fenced:
			// A heading indented by two spaces, as a fenced example block would quote it, must not count as present:
			// missingSections right-trims but never left-trims, so this line is not an exact match for h.
			hidden.WriteString("```\n  " + h + "\n```\n\n")
		case midSentence:
			hidden.WriteString("See " + h + " above for details.\n\n")
		default:
			hidden.WriteString(h + "\n\nbody text.\n\n")
		}
	}

	several := []string{requiredDiscussionSections[0], requiredDiscussionSections[2], requiredDiscussionSections[5]}
	const goal, decisions, openRisks = "## Goal", "## Decisions", "## Open risks"
	var afterGoal strings.Builder
	var afterGoalHeadings []string
	for _, h := range requiredDiscussionSections[1:] {
		afterGoal.WriteString(h + "\n\nbody text.\n\n")
		afterGoalHeadings = append(afterGoalHeadings, h)
	}
	tests := []struct {
		name        string
		content     string
		wantMissing []string
	}{
		{name: "several at once", content: sectionsWithout(several...), wantMissing: several},
		{name: "in a fence or mid-sentence", content: hidden.String(), wantMissing: []string{fenced, midSentence}},
		{
			name:        "only Open risks line sits inside a fence",
			content:     sectionsWithout(openRisks) + "```\n" + openRisks + "\n```\n",
			wantMissing: []string{openRisks},
		},
		{
			name:    "an info-string run inside an open fence is body text",
			content: goal + "\n\n````\n```js\n" + decisions + "\n````\n\n" + allSectionsContent(),
		},
		{
			name:        "an unclosed fence hides every later section",
			content:     goal + "\n\n```\n" + afterGoal.String(),
			wantMissing: afterGoalHeadings,
		},
		{
			name:    "a line indented four spaces opens no fence",
			content: "    ```\n" + allSectionsContent(),
		},
		{
			name:    "a backtick run whose info string holds a backtick opens no fence",
			content: sectionsWithout(decisions) + "```a`b\n" + decisions + "\n\nbody text.\n",
		},
		{
			name:        "a run of the other character does not close a fence",
			content:     sectionsWithout(decisions) + "```\n~~~\n" + decisions + "\n```\n",
			wantMissing: []string{decisions},
		},
	}
	for _, missing := range requiredDiscussionSections {
		tests = append(tests, struct {
			name        string
			content     string
			wantMissing []string
		}{name: "only " + missing, content: sectionsWithout(missing), wantMissing: []string{missing}})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			decisionPath, supportPath := writeFixture(t, t.TempDir(), tt.content, "log")

			findings, err := Validate(decisionPath, supportPath)
			if err != nil {
				t.Fatalf("Validate() error = %v; want nil", err)
			}
			if len(findings) != len(tt.wantMissing) {
				t.Fatalf("Validate() findings = %v; want %d, one per missing heading", findings, len(tt.wantMissing))
			}
			for i, f := range findings {
				if f.Check != checkSectionMissing {
					t.Errorf("findings[%d].Check = %q; want %q", i, f.Check, checkSectionMissing)
				}
				if f.Path != decisionPath {
					t.Errorf("findings[%d].Path = %q; want %q", i, f.Path, decisionPath)
				}
				if !strings.Contains(f.Detail, tt.wantMissing[i]) {
					t.Errorf("findings[%d].Detail = %q; want it to name %q", i, f.Detail, tt.wantMissing[i])
				}
			}
		})
	}
}

// TestCheckRecordSections asserts the bytes-only check reports each defect of a decision record with an empty Path.
// Missing required sections come first, in required order, then the `## PATTERN changes` findings.
func TestCheckRecordSections(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	skipped := []string{requiredDiscussionSections[1], requiredDiscussionSections[4]}
	// The bullet sits after the heading and a blank line, below every required section of four lines each.
	bulletLine := 4*len(requiredDiscussionSections) + 3

	tests := []struct {
		name   string
		record string
		want   []Finding
	}{
		{name: "EverySectionPresent", record: allSectionsContent()},
		{
			name:   "TwoSectionsMissing",
			record: sectionsWithout(skipped...),
			want: []Finding{
				{Check: checkSectionMissing, Detail: "decision record is missing required section " + skipped[0]},
				{Check: checkSectionMissing, Detail: "decision record is missing required section " + skipped[1]},
			},
		},
		{
			name:   "MalformedPatternChangeBullet",
			record: allSectionsContent() + patternChangesSection("- `PATTERN-a` — renames: x"),
			want: []Finding{{
				Check:  checkPatternChangeMalformed,
				Detail: fmt.Sprintf("line %d: `PATTERN-a` has unknown action \"renames\"; want adds, changes or removes", bulletLine),
			}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := CheckRecordSections([]byte(tt.record)); !slices.Equal(got, tt.want) {
				t.Errorf("CheckRecordSections() = %+v; want %+v", got, tt.want)
			}
		})
	}
}

func TestValidate_DecisionRecordAbsent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	decisionPath := filepath.Join(dir, "decision-record.md")
	supportPath := filepath.Join(dir, "support-log.md")
	if err := os.WriteFile(supportPath, []byte("log"), 0o644); err != nil {
		t.Fatalf("write support log: %v", err)
	}

	findings, err := Validate(decisionPath, supportPath)
	if err != nil {
		t.Fatalf("Validate() error = %v; want nil", err)
	}
	if len(findings) != 1 {
		t.Fatalf("Validate() findings = %v; want exactly one finding", findings)
	}
	if findings[0].Check != checkFileMissing {
		t.Errorf("findings[0].Check = %q; want %q", findings[0].Check, checkFileMissing)
	}
	if findings[0].Path != decisionPath {
		t.Errorf("findings[0].Path = %q; want %q", findings[0].Path, decisionPath)
	}
}

func TestValidate_SupportLogAbsent(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	supportPath := filepath.Join(dir, "support-log.md")
	// decisionPath is a directory, not a file.
	// If Validate read it despite the absent support log, os.ReadFile would return a non-not-exist error.
	// The test below asserts a finding with a nil error instead:
	// the decision record is never read once the absent support log short-circuits Validate.
	decisionPath := filepath.Join(dir, "decision-record.md")
	if err := os.Mkdir(decisionPath, 0o755); err != nil {
		t.Fatalf("mkdir decision record: %v", err)
	}

	findings, err := Validate(decisionPath, supportPath)
	if err != nil {
		t.Fatalf("Validate() error = %v; want nil (decision record must never be read)", err)
	}
	if len(findings) != 1 {
		t.Fatalf("Validate() findings = %v; want exactly one finding", findings)
	}
	if findings[0].Check != checkFileMissing {
		t.Errorf("findings[0].Check = %q; want %q", findings[0].Check, checkFileMissing)
	}
	if findings[0].Path != supportPath {
		t.Errorf("findings[0].Path = %q; want %q", findings[0].Path, supportPath)
	}
}

func TestValidate_DecisionRecordPathIsDirectory(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	decisionPath := filepath.Join(dir, "decision-record.md")
	if err := os.Mkdir(decisionPath, 0o755); err != nil {
		t.Fatalf("mkdir decision record: %v", err)
	}
	supportPath := filepath.Join(dir, "support-log.md")
	if err := os.WriteFile(supportPath, []byte("log"), 0o644); err != nil {
		t.Fatalf("write support log: %v", err)
	}

	findings, err := Validate(decisionPath, supportPath)
	if err == nil {
		t.Fatal("Validate() error = nil; want a returned error (decision record path is a directory)")
	}
	if len(findings) != 0 {
		t.Errorf("Validate() findings = %v; want an empty slice alongside the error", findings)
	}
}

// TestMissingSections_ASingleHugeLineDoesNotHideEveryHeadingBelowIt pins one regression.
// A line over 64 KB must not hide the headings below it.
// A bufio.Scanner stops at a line over bufio.MaxScanTokenSize and reports it only through scanner.Err().
// missingSections must check that error, or every heading below the line reports as missing.
//
//testtiming:keep pins the R6-28 regression that a line over 64 KB does not hide the headings below it, which its covering test does not assert
func TestMissingSections_ASingleHugeLineDoesNotHideEveryHeadingBelowIt(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	required := []string{"## First", "## Second"}
	huge := strings.Repeat("A", 128*1024)
	content := "## First\n" + huge + "\n## Second\n"

	if got := missingSections(content, required); len(got) != 0 {
		t.Errorf("missingSections(...) = %v; want none — every required heading is present, one just sits below a 128 KB line", got)
	}
}

func TestCheckDecisionIDs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// record returns a decision record with the given Decisions and Acceptance criteria bodies.
	// A nil acceptance leaves the section out.
	record := func(decisions string, acceptance *string) string {
		var b strings.Builder
		for _, h := range requiredDiscussionSections {
			switch {
			case h == "## Decisions":
				b.WriteString(h + "\n\n" + decisions + "\n")
			case h == "## Acceptance criteria":
				if acceptance != nil {
					b.WriteString(h + "\n\n" + *acceptance + "\n")
				}
			default:
				b.WriteString(h + "\n\nbody.\n\n")
			}
		}
		return b.String()
	}
	accept := func(s string) *string { return &s }
	const twoDecisions = "### D1 — x\n\nDecision: a.\n\n### D2 — y\n\nDecision: b.\n"
	const bothNamed = "- D1 holds.\n- D2 holds.\n"

	type want struct {
		check    string
		contains []string
	}
	tests := []struct {
		name   string
		record string
		want   []want
	}{
		{name: "Clean", record: record(twoDecisions, accept(bothNamed))},
		{
			name:   "MalformedHeading",
			record: record("### Some decision\n\nDecision: a.\n", accept(bothNamed)),
			want:   []want{{"decision-heading-malformed", []string{"### Some decision", "line ", "way forward: rewrite the heading as `### D<n> — <title>` when it is a decision, or demote it to H4 or plain text when it is not"}}},
		},
		{
			name:   "EmptyTitleIsMalformed",
			record: record("### D1 — \n\nDecision: a.\n", accept("- D1 holds.\n")),
			want:   []want{{"decision-heading-malformed", []string{"### D1 —"}}},
		},
		{
			name:   "AddedAfterDiscussionEntryCarriesNoID",
			record: record(twoDecisions+"\n### Added after Discussion (orch, 2026-10-28): t\n\nDecision: c.\n", accept(bothNamed)),
		},
		{
			name:   "RepeatedID",
			record: record(twoDecisions+"\n### D1 — z\n\nDecision: c.\n", accept(bothNamed)),
			want:   []want{{"decision-id-duplicate", []string{"D1", "way forward: renumber one of the decisions and every mention of its id"}}},
		},
		{
			name:   "IDNamedInNoBullet",
			record: record(twoDecisions+"\n### D3 — z\n\nDecision: c.\n", accept(bothNamed)),
			want:   []want{{"decision-not-in-acceptance", []string{"D3", "way forward: name it in the criterion that covers it, or add one"}}},
		},
		{
			name:   "IDOnlyAsLongerID",
			record: record("### D1 — x\n\nDecision: a.\n", accept("- D10 holds.\n")),
			want:   []want{{"decision-not-in-acceptance", []string{"D1 "}}},
		},
		{
			name:   "RangeCoversOnlyTheIDsItSpells",
			record: record(twoDecisions+"\n### D3 — z\n\nDecision: c.\n\n### D4 — w\n\nDecision: d.\n", accept("- D1 to D4 hold.\n")),
			want: []want{
				{"decision-not-in-acceptance", []string{"D2"}},
				{"decision-not-in-acceptance", []string{"D3"}},
			},
		},
		{
			name:   "IDOnUnindentedContinuationLineIsCovered",
			record: record(twoDecisions, accept("- D1 holds,\nand so does D2.\n")),
		},
		{
			name:   "IDInsideNonBulletProseIsNotCovered",
			record: record("### D1 — x\n\nDecision: a.\n", accept("D1 is prose, not a bullet.\n")),
			want:   []want{{"decision-not-in-acceptance", []string{"D1 "}}},
		},
		{
			name:   "FencedHeadingIsNotRead",
			record: record("### D1 — x\n\n```\n### D9 — x\n### Some decision\n```\n", accept("- D1 holds.\n")),
		},
		{
			name:   "NoAcceptanceSectionNoCoverageFinding",
			record: record(twoDecisions, nil),
		},
		{name: "NoDecisionsSection", record: "# Record\n\n## Goal\n\nbody.\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := CheckDecisionIDs([]byte(tt.record))
			if len(got) != len(tt.want) {
				t.Fatalf("CheckDecisionIDs() = %v; want %d findings", got, len(tt.want))
			}
			for i, w := range tt.want {
				if got[i].Check != w.check || got[i].Path != "" {
					t.Errorf("finding %d = %+v; want Check %q and an empty Path", i, got[i], w.check)
				}
				for _, part := range w.contains {
					if !strings.Contains(got[i].Detail, part) {
						t.Errorf("finding %d Detail = %q; want it to contain %q", i, got[i].Detail, part)
					}
				}
			}
		})
	}
}

func TestDecisionTexts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		record string
		want   map[string]string
	}{
		{
			"EachDecisionRunsToTheNextH3",
			"## Decisions\n\n### D1 — a\n\nx.\n\n#### Detail\n\ny.\n\n### D2 — b\n\nz.\n\n## Constraints\n\nc.\n",
			map[string]string{"D1": "### D1 — a\n\nx.\n\n#### Detail\n\ny.", "D2": "### D2 — b\n\nz."},
		},
		{
			"AddedEntryAndMalformedHeadingEndTheDecisionBeforeThem",
			"## Decisions\n\n### D1 — a\n\nx.\n\n### Added after Discussion (orch, 2026-10-28): t\n\nadded.\n\n### D2 — b\n\ny.\n\n### Some decision\n\nloose.\n",
			map[string]string{"D1": "### D1 — a\n\nx.", "D2": "### D2 — b\n\ny."},
		},
		{
			"FencedHeadingStaysInTheDecision",
			"## Decisions\n\n### D1 — a\n\n```\n### D9 — x\n```\n",
			map[string]string{"D1": "### D1 — a\n\n```\n### D9 — x\n```"},
		},
		{"RepeatedIDKeepsItsFirstText", "## Decisions\n\n### D1 — a\n\nfirst.\n\n### D1 — b\n\nsecond.\n", map[string]string{"D1": "### D1 — a\n\nfirst."}},
		{"NoDecisionsSection", "# Record\n\n## Goal\n\nbody.\n", nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := filepath.Join(t.TempDir(), "decision-record.md")
			if err := os.WriteFile(path, []byte(tt.record), 0o644); err != nil {
				t.Fatalf("write record: %v", err)
			}
			got, err := DecisionTexts(path)
			if err != nil {
				t.Fatalf("DecisionTexts() error = %v; want nil", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("DecisionTexts() = %q; want %q", got, tt.want)
			}
		})
	}

	t.Run("MissingRecord", func(t *testing.T) {
		t.Parallel()
		got, err := DecisionTexts(filepath.Join(t.TempDir(), "absent.md"))
		if got != nil || err != nil {
			t.Errorf("DecisionTexts(absent) = %v, %v; want nil, nil", got, err)
		}
	})

	t.Run("EmptyRecordPath", func(t *testing.T) {
		t.Parallel()
		got, err := DecisionTexts("")
		if got != nil || err != nil {
			t.Errorf("DecisionTexts(\"\") = %v, %v; want nil, nil", got, err)
		}
	})
}

func TestDecisionIDs(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name   string
		record string
		want   []string
	}{
		{"SeveralDecisionsInOrder", "## Decisions\n\n### D2 — a\n\nx.\n\n### D1 — b\n\ny.\n\n### D10 — c\n", []string{"D2", "D1", "D10"}},
		{
			"AddedDecisionAndMalformedHeadingAreSkipped",
			"## Decisions\n\n### D1 — a\n\n### Added after Discussion (orch, 2026-10-28): t\n\n### Some decision\n\n### D2 —\n\n### D3 — c\n",
			[]string{"D1", "D3"},
		},
		{"FencedHeadingIsSkipped", "## Decisions\n\n### D1 — a\n\n```\n### D9 — x\n```\n", []string{"D1"}},
		{"RepeatedIDIsListedOnce", "## Decisions\n\n### D1 — a\n\n### D1 — b\n\n### D2 — c\n", []string{"D1", "D2"}},
		{"HeadingAfterTheSectionIsSkipped", "## Decisions\n\n### D1 — a\n\n## Notes\n\n### D5 — z\n", []string{"D1"}},
		{"NoDecisionsSection", "# Record\n\n## Goal\n\nbody.\n", []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := DecisionIDs([]byte(tt.record)); !slices.Equal(got, tt.want) {
				t.Errorf("DecisionIDs() = %v; want %v", got, tt.want)
			}
		})
	}
}

func TestCitations(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const bulletSuffix = " — added after Discussion (parent, 2026-03-04)"
	tests := []struct {
		name   string
		record string
		want   []Citation
	}{
		{"TokenAndLine", "intro\nSee `a/b.go` here.\n", []Citation{{Token: "a/b.go", Line: 2}}},
		{
			"NewAndRemovedMarksAreMarkedOldIsNot",
			"`a` (new), `b` (removed), `c` (old), `d`(new)\n",
			[]Citation{{"a", 1, true}, {"b", 1, true}, {"c", 1, false}, {"d", 1, false}},
		},
		{"TwoSpansOnOneLineInOrder", "`x` and `y`\n", []Citation{{"x", 1, false}, {"y", 1, false}}},
		{"EmptySpanIsAbsent", "`` and `z`\n", []Citation{{"z", 1, false}}},
		{"UnclosedSpanIsAbsent", "`open only\n", nil},
		{"FencedBlockIsSkipped", "```\n`fenced`\n```\n`after`\n", []Citation{{"after", 4, false}}},
		{"HeadingIsReadLikeAnyLine", "## `Decisions`\n", []Citation{{"Decisions", 1, false}}},
		{
			"AddedAfterDiscussionEntryIsSkipped",
			"## Decisions\n\n### D1 — `kept`\n\n### Added after Discussion (orch, 2026-10-28): t\n\nDecision: `skipped`.\n\n## Constraints\n\n`after`\n",
			[]Citation{{"kept", 3, false}, {"after", 11, false}},
		},
		{
			"PatternChangesBulletWithSuffixIsSkippedAndWithoutIsRead",
			"## PATTERN changes\n\n- `PATTERN-a` — adds: rule `x`." + bulletSuffix + "\n- `PATTERN-b` — adds: rule `y`.\n\n## Notes\n\n- `PATTERN-c` — adds: rule `z`." + bulletSuffix + "\n",
			[]Citation{{"PATTERN-b", 4, false}, {"y", 4, false}, {"PATTERN-c", 8, false}, {"z", 8, false}},
		},
		{
			"CarryOverBlockIsSkippedUnclosedRunsToTheEnd",
			"`a`\n<!-- lym:carry-over loom -->\n`b`\n<!-- /lym:carry-over loom -->\n`c`\n<!-- lym:carry-over loom -->\n`d`\n",
			[]Citation{{"a", 1, false}, {"c", 5, false}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := Citations([]byte(tt.record)); !slices.Equal(got, tt.want) {
				t.Errorf("Citations() = %+v; want %+v", got, tt.want)
			}
		})
	}
}
