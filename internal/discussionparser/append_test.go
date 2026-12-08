package discussionparser

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// addedDecision returns a complete AddedDecision whose Date falls in a non-UTC zone.
// The zone puts the local day one behind the UTC day, so the test also pins that the heading date is the UTC day.
func addedDecision() AddedDecision {
	zone := time.FixedZone("late", -5*3600)
	return AddedDecision{
		By:        "parent",
		Title:     "Keep the cache",
		Decision:  "Keep the cache per run.",
		Rationale: "A shared cache races.",
		Date:      time.Date(2026, 3, 3, 22, 30, 0, 0, zone),
	}
}

const wantEntry = "\n### Added after Discussion (parent, 2026-03-04): Keep the cache\n\n" +
	"Decision: Keep the cache per run.\n\nRationale: A shared cache races.\n"

// wantBullet is the PATTERN changes bullet addedDecision's author and day produce for a `PATTERN-new` adds change.
const wantBullet = "- `PATTERN-new` — adds: New rule. — added after Discussion (parent, 2026-03-04)"

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(data)
}

// AppendDecision appends d alone, as AppendDecisions does for a batch of one.
func AppendDecision(decisionRecordPath, supportLogPath string, d AddedDecision) ([]Finding, error) {
	return AppendDecisions(decisionRecordPath, supportLogPath, []AddedDecision{d})
}

// TestAppendDecision_AppendsAtEndOfDecisionsSection asserts the entry follows the Decisions body's last non-blank line.
// A heading inside a fence is ignored, and the support log and the rest of the record stay byte-identical.
// A PATTERN change replaces the section's bullet for its ID in place and is appended when the section holds none.
func TestAppendDecision_AppendsAtEndOfDecisionsSection(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	middleBefore := "# Record\n\n## Goal\n\nbody.\n\n## Scope\n\nbody.\n\n## Decisions\n\n### First\n\nDecision: a.\n\n"
	middleAfter := "## Constraints\n\nbody.\n\n## Auto-mode assumptions\n\nbody.\n\n## Open risks\n\nbody.\n\n## Acceptance criteria\n\nbody.\n"

	var decisionsLast strings.Builder
	for _, h := range requiredDiscussionSections {
		if h == "## Decisions" {
			continue
		}
		decisionsLast.WriteString(h + "\n\nbody.\n\n")
	}
	decisionsLast.WriteString("## Decisions\n\n### First\n\nDecision: a.\n")

	withoutDecisions := strings.Replace(allSectionsContent(), "## Decisions\n\nbody text.\n\n", "", 1)
	unterminated := withoutDecisions + "## Decisions\n\nlast line"
	fenced := strings.Replace(allSectionsContent(), "## Decisions\n\nbody text.\n",
		"## Decisions\n\n```\n## Not a heading\n```\n", 1)

	inGoal := func(body string) string {
		return strings.Replace(allSectionsContent(), "## Goal\n\nbody text.\n", "## Goal\n\n"+body, 1)
	}
	outerFence := inGoal("````\n`inline` code\n## Decisions\n```js\ncode\n```\n````\n")
	indentedFence := inGoal("   ```\n## Decisions\n   ```\n")
	unclosedInnerFence := inGoal("````\n```js\n## Decisions\n````\n")

	// withEntry returns record with wantEntry placed after its Decisions section's body, where AppendDecision puts it.
	withEntry := func(record string) string {
		return strings.Replace(record, "## Decisions\n\nbody text.\n", "## Decisions\n\nbody text.\n"+wantEntry, 1)
	}
	someDecision := strings.Replace(allSectionsContent(), "## Decisions\n\nbody text.\n", "## Decisions\n\n### Some decision\n\nbody text.\n", 1)
	pattern := &PatternChange{ID: "PATTERN-new", Action: "adds", Text: "New rule."}
	notes := "## Notes for the plan writer\n\nhint.\n"
	withSection := allSectionsContent() + "## PATTERN changes\n\n- `PATTERN-old` — removes\n\n" + notes
	entryHeading := "\n### Added after Discussion (parent, 2026-03-04): Keep the cache\n\n"
	// afterBody returns the fixture record with entry placed after its Decisions section's body.
	afterBody := func(entry string) string {
		return strings.Replace(allSectionsContent(), "## Decisions\n\nbody text.\n", "## Decisions\n\nbody text.\n"+entry, 1)
	}

	tests := []struct {
		name          string
		prior         string
		relevant      string
		patternChange *PatternChange
		decision      string
		rationale     string
		want          string
	}{
		{
			name:      "multi-line decision opening with a fence and rationale opening with a list start below their labels",
			prior:     allSectionsContent(),
			decision:  "```text\n## Constraints\n```",
			rationale: "- A shared cache races.\n- A run owns its cache.",
			want: afterBody(entryHeading +
				"Decision:\n\n```text\n## Constraints\n```\n\nRationale:\n\n- A shared cache races.\n- A run owns its cache.\n"),
		},
		{
			name:      "multi-line decision opening with an indented code block keeps its indent",
			prior:     allSectionsContent(),
			decision:  "\n  \n    go build\n    go vet\n",
			rationale: "Plain.",
			want:      afterBody(entryHeading + "Decision:\n\n    go build\n    go vet\n\nRationale: Plain.\n"),
		},
		{
			name:      "one-line decision and rationale opening with a fence run stay on their labels' lines",
			prior:     allSectionsContent(),
			decision:  "```text",
			rationale: "~~~ tildes",
			want:      afterBody(entryHeading + "Decision: ```text\n\nRationale: ~~~ tildes\n"),
		},
		{
			name:          "PATTERN change without the section goes before the notes",
			prior:         allSectionsContent() + notes,
			patternChange: pattern,
			want:          withEntry(allSectionsContent()) + "## PATTERN changes\n\n" + wantBullet + "\n\n" + notes,
		},
		{
			name:          "PATTERN change without the section or the notes goes at the end",
			prior:         allSectionsContent(),
			patternChange: pattern,
			want:          withEntry(allSectionsContent()) + "## PATTERN changes\n\n" + wantBullet + "\n",
		},
		{
			name:          "PATTERN change with the section and no bullet for its ID goes after its last bullet",
			prior:         withSection,
			patternChange: pattern,
			want:          withEntry(strings.Replace(withSection, "removes\n", "removes\n"+wantBullet+"\n", 1)),
		},
		{
			name:          "PATTERN change replaces the Discussion's bullet for its ID in place",
			prior:         strings.Replace(withSection, "- `PATTERN-old`", "- `PATTERN-new` — adds: Too long a rule.\n- `PATTERN-old`", 1),
			patternChange: pattern,
			want:          withEntry(strings.Replace(withSection, "- `PATTERN-old`", wantBullet+"\n- `PATTERN-old`", 1)),
		},
		{
			name:          "PATTERN change replaces an earlier appended bullet for its ID",
			prior:         strings.Replace(withSection, "removes\n", "removes\n- `PATTERN-new` — changes: Old. — added after Discussion (operator, 2026-03-01)\n", 1),
			patternChange: pattern,
			want:          withEntry(strings.Replace(withSection, "removes\n", "removes\n"+wantBullet+"\n", 1)),
		},
		{
			// The entry follows the section's last non-blank line; the blank line before the next H2 stays.
			name:  "followed by further sections",
			prior: middleBefore + middleAfter,
			want:  strings.TrimSuffix(middleBefore, "\n") + wantEntry + "\n" + middleAfter,
		},
		{
			name:     "a malformed relevant list beside the record is ignored",
			prior:    middleBefore + middleAfter,
			relevant: "a stray paragraph line\n",
			want:     strings.TrimSuffix(middleBefore, "\n") + wantEntry + "\n" + middleAfter,
		},
		{
			name:  "a decision heading without an id is not refused",
			prior: someDecision,
			want:  strings.Replace(someDecision, "### Some decision\n\nbody text.\n", "### Some decision\n\nbody text.\n"+wantEntry, 1),
		},
		{name: "decisions is the last section", prior: decisionsLast.String(), want: decisionsLast.String() + wantEntry},
		{name: "last line has no trailing newline", prior: unterminated, want: unterminated + "\n" + wantEntry},
		{
			name:  "heading inside a fence is ignored",
			prior: fenced,
			want:  strings.Replace(fenced, "```\n\n## Constraints", "```\n"+wantEntry+"\n## Constraints", 1),
		},
		{name: "four-backtick fence around a Decisions line and an inner block", prior: outerFence, want: withEntry(outerFence)},
		{name: "fence indented three spaces around a Decisions line", prior: indentedFence, want: withEntry(indentedFence)},
		{name: "inner fence never closed inside a longer outer fence", prior: unclosedInnerFence, want: withEntry(unclosedInnerFence)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			decisionPath, supportPath := writeFixture(t, dir, tt.prior, "log")
			if tt.relevant != "" {
				if err := os.WriteFile(filepath.Join(dir, "relevant.md"), []byte(tt.relevant), 0o644); err != nil {
					t.Fatalf("write relevant list: %v", err)
				}
			}

			d := addedDecision()
			d.PatternChange = tt.patternChange
			if tt.decision != "" {
				d.Decision, d.Rationale = tt.decision, tt.rationale
			}
			findings, err := AppendDecision(decisionPath, supportPath, d)
			if err != nil || len(findings) != 0 {
				t.Fatalf("AppendDecision() = %v, %v; want no findings and nil error", findings, err)
			}
			if got := readFile(t, decisionPath); got != tt.want {
				t.Errorf("record =\n%q\nwant\n%q", got, tt.want)
			}
			if got := readFile(t, supportPath); got != "log" {
				t.Errorf("support log = %q; want it unchanged", got)
			}
			added, err := ParseAddedDecisions([]byte(readFile(t, decisionPath)))
			if err != nil || len(added) != 1 || added[0].By != "parent" || added[0].Title != "Keep the cache" || !added[0].Date.Equal(time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)) {
				t.Errorf("ParseAddedDecisions() = %+v, %v; want the appended entry's author, date and title", added, err)
			}
			if tt.patternChange != nil {
				changes, problems := ParsePatternChanges([]byte(readFile(t, decisionPath)))
				var written []PatternChange
				for _, c := range changes {
					if c.ID == "PATTERN-new" {
						written = append(written, c)
					}
				}
				if len(problems) != 0 || len(written) != 1 || written[0].By != "parent" || !written[0].Date.Equal(time.Date(2026, 3, 4, 0, 0, 0, 0, time.UTC)) {
					t.Errorf("ParsePatternChanges() = %+v, %v; want one `PATTERN-new` bullet with the call's author and date", changes, problems)
				}
			}
		})
	}
}

// TestAppendDecision_WithdrawnPatternStrikesBullet asserts a withdrawal strikes its entry's bullet.
// The strike lands in the write that adds the entry, on the Discussion's bullet or an appended one.
// The record then counts as keeping its history.
// A withdrawal of an ID the section holds no bullet for is an error that writes nothing.
func TestAppendDecision_WithdrawnPatternStrikesBullet(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		discussionBullet = "- `PATTERN-old` — removes\n"
		appendedBullet   = "- `PATTERN-new` — adds: Rule. — added after Discussion (operator, 2026-03-01)\n"
		notes            = "\n## Notes for the plan writer\n\nhint.\n"
	)
	section := func(bullets string) string {
		return allSectionsContent() + "## PATTERN changes\n\n" + bullets + notes
	}
	// withEntry returns record with the entry withdrawing id placed after its Decisions section's body.
	withEntry := func(record, id string) string {
		return strings.Replace(record, "## Decisions\n\nbody text.\n", "## Decisions\n\nbody text.\n"+wantEntry+"\nWithdraws: `"+id+"`\n", 1)
	}

	// beforeDecisions returns the record with its PATTERN changes section, holding bullets, placed ahead of `## Decisions`.
	beforeDecisions := func(bullets string) string {
		return strings.Replace(allSectionsContent(), "## Decisions\n", "## PATTERN changes\n\n"+bullets+"\n## Decisions\n", 1)
	}
	unterminated := allSectionsContent() + "## PATTERN changes\n\n" + strings.TrimSuffix(appendedBullet, "\n")

	tests := []struct {
		name  string
		prior string
		id    string
		want  string
	}{
		{"SectionBeforeDecisions", beforeDecisions(appendedBullet), "PATTERN-new", withEntry(beforeDecisions(""), "PATTERN-new")},
		{"BulletOnTheLastLineWithoutANewline", unterminated, "PATTERN-new", withEntry(allSectionsContent()+"## PATTERN changes\n\n", "PATTERN-new")},
		{"DiscussionBullet", section(discussionBullet + appendedBullet), "PATTERN-old", withEntry(section(appendedBullet), "PATTERN-old")},
		{"AppendedBullet", section(discussionBullet + appendedBullet), "PATTERN-new", withEntry(section(discussionBullet), "PATTERN-new")},
		{"LastBulletKeepsTheHeading", section(appendedBullet), "PATTERN-new", withEntry(section(""), "PATTERN-new")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			decisionPath, supportPath := writeFixture(t, t.TempDir(), tt.prior, "log")
			d := addedDecision()
			d.WithdrawnPattern = tt.id

			findings, err := AppendDecision(decisionPath, supportPath, d)
			if err != nil || len(findings) != 0 {
				t.Fatalf("AppendDecision() = %v, %v; want no findings and nil error", findings, err)
			}
			got := readFile(t, decisionPath)
			if got != tt.want {
				t.Errorf("record =\n%q\nwant\n%q", got, tt.want)
			}
			if dropped := CheckAddedDecisionsKept([]byte(got), [][]byte{[]byte(tt.prior)}); len(dropped) != 0 {
				t.Errorf("CheckAddedDecisionsKept() = %+v; want no finding for a withdrawn bullet", dropped)
			}
		})
	}

	absent := []struct {
		name  string
		prior string
	}{
		{"NoSection", allSectionsContent()},
		{"NoBulletForTheID", section(discussionBullet)},
	}
	for _, tt := range absent {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			decisionPath, supportPath := writeFixture(t, t.TempDir(), tt.prior, "log")
			d := addedDecision()
			d.WithdrawnPattern = "PATTERN-new"

			if _, err := AppendDecision(decisionPath, supportPath, d); !errors.Is(err, ErrPatternBulletAbsent) {
				t.Errorf("AppendDecision() error = %v; want one wrapping ErrPatternBulletAbsent", err)
			}
			if got := readFile(t, decisionPath); got != tt.prior {
				t.Errorf("record changed:\n%q", got)
			}
		})
	}
}

// TestAppendDecision_RefusedFieldWritesNothing asserts a refused field is an error that leaves the record unchanged.
// An empty field is refused.
// So is a multi-line decision or rationale that leaves a code fence open or holds a heading line.
// Those errors name the fence or the heading, since the record's checks would only report its later sections missing.
func TestAppendDecision_RefusedFieldWritesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name      string
		mutate    func(*AddedDecision)
		wantError string
		wantIs    error
	}{
		{"EmptyBy", func(d *AddedDecision) { d.By = "  " }, "decision by is empty", nil},
		{"EmptyTitle", func(d *AddedDecision) { d.Title = "" }, "decision title is empty", nil},
		{"EmptyDecision", func(d *AddedDecision) { d.Decision = "\n" }, "decision decision is empty", nil},
		{"EmptyRationale", func(d *AddedDecision) { d.Rationale = "" }, "decision rationale is empty", nil},
		{"DecisionOpensAFence", func(d *AddedDecision) { d.Decision = "```text\nnever closed" }, "decision decision opens a code fence it never closes", ErrDecisionTextBreaksRecord},
		{"RationaleOpensAFence", func(d *AddedDecision) { d.Rationale = "Plain.\n~~~\n```" }, "decision rationale opens a code fence it never closes", ErrDecisionTextBreaksRecord},
		{"DecisionHoldsAHeading", func(d *AddedDecision) { d.Decision = "## Foo\nmore" }, "decision decision holds the heading line \"## Foo\"", ErrDecisionTextBreaksRecord},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			decisionPath, supportPath := writeFixture(t, t.TempDir(), allSectionsContent(), "log")
			d := addedDecision()
			tt.mutate(&d)

			_, err := AppendDecision(decisionPath, supportPath, d)
			if err == nil || !strings.HasPrefix(err.Error(), tt.wantError) {
				t.Fatalf("AppendDecision() error = %v; want one starting %q", err, tt.wantError)
			}
			if tt.wantIs != nil && !errors.Is(err, tt.wantIs) {
				t.Errorf("AppendDecision() error = %v; want one wrapping %v", err, tt.wantIs)
			}
			if got := readFile(t, decisionPath); got != allSectionsContent() {
				t.Errorf("record changed:\n%q", got)
			}
		})
	}
}

func TestAppendDecision_MissingDecisionsHeadingWritesNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	prior := strings.Replace(allSectionsContent(), "## Decisions", "## Choices", 1)
	decisionPath, supportPath := writeFixture(t, t.TempDir(), prior, "log")

	if _, err := AppendDecision(decisionPath, supportPath, addedDecision()); err == nil {
		t.Fatal("AppendDecision() error = nil; want an error")
	}
	if got := readFile(t, decisionPath); got != prior {
		t.Errorf("record changed:\n%q", got)
	}
}

func TestAppendDecision_MissingRecordIsNotExist(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir := t.TempDir()
	_, err := AppendDecision(filepath.Join(dir, "absent.md"), filepath.Join(dir, "log.md"), addedDecision())
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("AppendDecision() error = %v; want one satisfying errors.Is(err, os.ErrNotExist)", err)
	}
}

func TestAppendDecision_FindingRestoresRecord(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name          string
		prior         string
		patternChange *PatternChange
		wantCheck     string
	}{
		{"MissingSection", strings.Replace(allSectionsContent(), "## Goal", "## Aim", 1), nil, checkSectionMissing},
		{"UnknownPatternAction", allSectionsContent(), &PatternChange{ID: "PATTERN-new", Action: "renames", Text: "x"}, checkPatternChangeMalformed},
		{"PatternTextOverCap", allSectionsContent(), &PatternChange{ID: "PATTERN-new", Action: "changes", Text: strings.Repeat("x", patternEntryTextCap+1)}, checkPatternChangeOverCap},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			decisionPath, supportPath := writeFixture(t, t.TempDir(), tt.prior, "log")
			d := addedDecision()
			d.PatternChange = tt.patternChange

			findings, err := AppendDecision(decisionPath, supportPath, d)
			if err != nil {
				t.Fatalf("AppendDecision() error = %v; want nil", err)
			}
			if len(findings) != 1 || findings[0].Check != tt.wantCheck {
				t.Errorf("findings = %v; want one %s finding", findings, tt.wantCheck)
			}
			if got := readFile(t, decisionPath); got != tt.prior {
				t.Errorf("record not restored:\n%q", got)
			}
		})
	}
}

// TestAppendDecisions_WritesBatchWholeOrNothing asserts a batch lands its entries in input order.
// Each PATTERN bullet lands with its entry.
// An empty batch, an empty field in a later entry or a finding over the result also leaves the record unchanged.
func TestAppendDecisions_WritesBatchWholeOrNothing(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	second := addedDecision()
	second.Title = "Drop the flag"
	second.PatternChange = &PatternChange{ID: "PATTERN-new", Action: "adds", Text: "New rule."}
	secondEntry := strings.Replace(wantEntry, "Keep the cache\n", "Drop the flag\n", 1)
	empty := addedDecision()
	empty.Rationale = " "
	bad := addedDecision()
	bad.PatternChange = &PatternChange{ID: "PATTERN-new", Action: "renames", Text: "x"}

	tests := []struct {
		name         string
		batch        []AddedDecision
		want         string
		wantErr      bool
		wantFindings int
	}{
		{
			name:  "Batch",
			batch: []AddedDecision{addedDecision(), second},
			want: strings.Replace(allSectionsContent(), "## Decisions\n\nbody text.\n", "## Decisions\n\nbody text.\n"+wantEntry+secondEntry, 1) +
				"## PATTERN changes\n\n" + wantBullet + "\n",
		},
		{name: "Empty", batch: nil, want: allSectionsContent(), wantErr: true},
		{name: "LaterEntryEmptyField", batch: []AddedDecision{addedDecision(), empty}, want: allSectionsContent(), wantErr: true},
		{name: "LaterEntryFinding", batch: []AddedDecision{addedDecision(), bad}, want: allSectionsContent(), wantFindings: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			decisionPath, supportPath := writeFixture(t, t.TempDir(), allSectionsContent(), "log")
			findings, err := AppendDecisions(decisionPath, supportPath, tt.batch)
			if (err != nil) != tt.wantErr || len(findings) != tt.wantFindings {
				t.Fatalf("AppendDecisions() = %v, %v; want %d findings and error %v", findings, err, tt.wantFindings, tt.wantErr)
			}
			if got := readFile(t, decisionPath); got != tt.want {
				t.Errorf("record =\n%q\nwant\n%q", got, tt.want)
			}
		})
	}
}

//testtiming:keep pins the exact parsed author, date and title of each entry in record order, which its covering test does not assert
func TestParseAddedDecisions(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	day := func(d int) time.Time { return time.Date(2026, 3, d, 0, 0, 0, 0, time.UTC) }
	entry := func(by, date, title string) string {
		return "\n### Added after Discussion (" + by + ", " + date + "): " + title + "\n\nDecision: d.\n\nRationale: r.\n"
	}

	tests := []struct {
		name    string
		record  string
		want    []AddedDecision
		wantErr string
	}{
		{
			name:   "entries in order",
			record: "## Decisions\n" + entry("alice", "2026-03-01", "one") + entry("alice", "2026-03-02", "two") + entry("bob", "2026-03-03", "three"),
			want: []AddedDecision{
				{By: "alice", Date: day(1), Title: "one"},
				{By: "alice", Date: day(2), Title: "two"},
				{By: "bob", Date: day(3), Title: "three"},
			},
		},
		{
			name:   "heading inside a fence is skipped",
			record: "## Decisions\n\n```\n### Added after Discussion (alice, 2026-03-01): fenced\n```\n" + entry("bob", "2026-03-03", "real"),
			want:   []AddedDecision{{By: "bob", Date: day(3), Title: "real"}},
		},
		{
			name:    "heading without a date names its line",
			record:  "## Decisions\n\n### Added after Discussion (alice): t\n",
			wantErr: "line 3",
		},
		{name: "no entries", record: "## Decisions\n\n### First\n", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ParseAddedDecisions([]byte(tt.record))
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Fatalf("ParseAddedDecisions() error = %v; want one naming %q", err, tt.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseAddedDecisions() error = %v; want nil", err)
			}
			if len(got) != len(tt.want) {
				t.Fatalf("ParseAddedDecisions() = %+v; want %+v", got, tt.want)
			}
			for i := range got {
				if !reflect.DeepEqual(got[i], tt.want[i]) {
					t.Errorf("entry %d = %+v; want %+v", i, got[i], tt.want[i])
				}
			}
		})
	}
}

// TestAppendDecision_DroppedCreates asserts each dropped target renders as its own line after the Rationale paragraph.
// A target is trimmed, and an empty one or one holding a backtick or a newline is an error that writes nothing.
func TestAppendDecision_DroppedCreates(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		name    string
		targets []string
		// want is the entry's text after the Decisions body; empty means the call must fail.
		want string
	}{
		{"OneTarget", []string{"internal/x/a.go"}, wantEntry + "\nDrops Create: `internal/x/a.go`\n"},
		{"TwoTargetsTrimmed", []string{" a.go ", "b.go\t"}, wantEntry + "\nDrops Create: `a.go`\nDrops Create: `b.go`\n"},
		{"EmptyTarget", []string{"a.go", "  "}, ""},
		{"BacktickInTarget", []string{"a`b.go"}, ""},
		{"NewlineInTarget", []string{"a\nb.go"}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			decisionPath, supportPath := writeFixture(t, t.TempDir(), allSectionsContent(), "log")
			d := addedDecision()
			d.DroppedCreates = tt.targets

			findings, err := AppendDecision(decisionPath, supportPath, d)
			got := readFile(t, decisionPath)
			if tt.want == "" {
				if err == nil {
					t.Fatal("AppendDecision() error = nil; want an error")
				}
				if got != allSectionsContent() {
					t.Errorf("record changed:\n%q", got)
				}
				return
			}
			if err != nil || len(findings) != 0 {
				t.Fatalf("AppendDecision() = %v, %v; want no findings and nil error", findings, err)
			}
			want := strings.Replace(allSectionsContent(), "## Decisions\n\nbody text.\n", "## Decisions\n\nbody text.\n"+tt.want, 1)
			if got != want {
				t.Errorf("record =\n%q\nwant\n%q", got, want)
			}
		})
	}
}

// TestDroppedCreates asserts the targets of two added entries come back with their entries' titles.
// A later entry's title replaces an earlier one's for the same target, a fenced line is ignored,
// and a missing record and an empty path read as none.
func TestDroppedCreates(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	record := "# Record\n\n## Decisions\n\n### Discussion call\n\nDrops Create: `ignored.go`\n\n" +
		"### Added after Discussion (parent, 2026-03-01): First\n\nDecision: a.\n\nRationale: b.\n\n" +
		"Drops Create: `a.go`\nDrops Create: `shared.go`\n\n" +
		"```\nDrops Create: `fenced.go`\n```\n\n" +
		"### Added after Discussion (parent, 2026-03-02): Second\n\nDecision: a.\n\nRationale: b.\n\n" +
		"Drops Create: `shared.go`\n\n## Constraints\n\nDrops Create: `outside.go`\n"

	dir := t.TempDir()
	path := filepath.Join(dir, "decision-record.md")
	if err := os.WriteFile(path, []byte(record), 0o644); err != nil {
		t.Fatalf("write record: %v", err)
	}

	got, err := DroppedCreates(path)
	if err != nil {
		t.Fatalf("DroppedCreates() error = %v; want nil", err)
	}
	want := map[string]string{"a.go": "First", "shared.go": "Second"}
	if !maps.Equal(got, want) {
		t.Errorf("DroppedCreates() = %v; want %v", got, want)
	}
	for _, p := range []string{filepath.Join(dir, "missing.md"), ""} {
		if got, err := DroppedCreates(p); got != nil || err != nil {
			t.Errorf("DroppedCreates(%q) = %v, %v; want nil, nil", p, got, err)
		}
	}
}

// TestAddedDecisionTexts asserts each added entry comes back whole, in record order.
// An entry runs from its heading to the next heading, and a fenced heading starts no entry.
// A record with no entry, a missing record and an empty path all read as none.
func TestAddedDecisionTexts(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	first := "### Added after Discussion (parent, 2026-03-01): Keep the cache\n\nDecision: keep it.\n\nRationale: it is warm."
	second := "### Added after Discussion (arbiter, 2026-03-02): Drop the flag\n\nDecision: drop it.\n\n```\n### Added after Discussion (x, 2026-03-03): fenced\n```\n\nRationale: unused."

	tests := []struct {
		name   string
		record string
		// path, when set, replaces the written record's path.
		path string
		want []string
	}{
		{
			name:   "entries in order, each up to the next heading",
			record: "# Record\n\n## Decisions\n\n### Discussion call\n\nDecision: a.\n\n" + first + "\n\n" + second + "\n\n## Constraints\n\n- none\n",
			want:   []string{first, second},
		},
		{name: "a record with no entry", record: "## Decisions\n\n### Discussion call\n\nDecision: a.\n", want: nil},
		{name: "a missing record", path: "missing.md", want: nil},
		{name: "an empty path", path: "-", want: nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			path := filepath.Join(dir, "decision-record.md")
			if err := os.WriteFile(path, []byte(tt.record), 0o644); err != nil {
				t.Fatalf("write record: %v", err)
			}
			switch tt.path {
			case "":
			case "-":
				path = ""
			default:
				path = filepath.Join(dir, tt.path)
			}

			got, err := AddedDecisionTexts(path)
			if err != nil {
				t.Fatalf("AddedDecisionTexts() error = %v; want nil", err)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("AddedDecisionTexts() = %q; want %q", got, tt.want)
			}
		})
	}
}

// TestCheckAddedDecisionsKept asserts a record is held to every added entry its history held.
// Each dropped entry is one finding naming its heading.
// An entry with the same title on another date is distinct.
// An unparseable heading in the record is a finding, and one in a history version contributes nothing.
// An appended PATTERN bullet counts as kept while the record holds an appended bullet for its ID.
func TestCheckAddedDecisionsKept(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	entry := func(date, title string) string {
		return "\n### Added after Discussion (alice, " + date + "): " + title + "\n\nDecision: d.\n\nRationale: r.\n"
	}
	record := func(entries ...string) []byte {
		return []byte("## Decisions\n" + strings.Join(entries, ""))
	}
	heading := func(date, title string) string {
		return "### Added after Discussion (alice, " + date + "): " + title
	}

	appended := "- `PATTERN-a` — removes — added after Discussion (alice, 2026-03-01)"
	withSection := func(lines ...string) []byte {
		return []byte("## Decisions\n\n## PATTERN changes\n\n" + strings.Join(lines, "\n") + "\n")
	}

	tests := []struct {
		name         string
		record       []byte
		versions     [][]byte
		wantHeadings []string
		wantBullets  []string
		wantParseErr bool
	}{
		{
			name:        "a record dropping an appended bullet a version held",
			record:      record(),
			versions:    [][]byte{withSection(appended)},
			wantBullets: []string{"PATTERN-a"},
		},
		{
			name:     "a record keeping the appended bullet",
			record:   withSection(appended),
			versions: [][]byte{withSection(appended)},
		},
		{
			name:     "an appended bullet a later call replaced for the same ID",
			record:   withSection("- `PATTERN-a` — adds: Shorter. — added after Discussion (bob, 2026-03-05)"),
			versions: [][]byte{withSection(appended)},
		},
		{
			name:     "an appended bullet a later call withdrew",
			record:   []byte("## Decisions\n\n### Added after Discussion (bob, 2026-03-05): Drop it\n\nDecision: d.\n\nRationale: r.\n\nWithdraws: `PATTERN-a`\n"),
			versions: [][]byte{withSection(appended)},
		},
		{
			name:        "a withdrawal line inside a fenced block of an added entry withdraws nothing",
			record:      []byte("## Decisions\n\n### Added after Discussion (bob, 2026-03-05): Drop it\n\nDecision: d.\n\nRationale: r.\n\n```\nWithdraws: `PATTERN-a`\n```\n"),
			versions:    [][]byte{withSection(appended)},
			wantBullets: []string{"PATTERN-a"},
		},
		{
			name:        "a withdrawal line outside an added entry withdraws nothing",
			record:      []byte("## Decisions\n\nWithdraws: `PATTERN-a`\n"),
			versions:    [][]byte{withSection(appended)},
			wantBullets: []string{"PATTERN-a"},
		},
		{
			name:        "a record holding the ID only as a bullet without the suffix",
			record:      withSection("- `PATTERN-a` — removes"),
			versions:    [][]byte{withSection(appended)},
			wantBullets: []string{"PATTERN-a"},
		},
		{
			name:     "a bullet without the suffix is the writer's to drop",
			record:   record(),
			versions: [][]byte{withSection("- `PATTERN-a` — removes")},
		},
		{
			name:     "a version whose section holds a malformed bullet contributes no bullet",
			record:   record(),
			versions: [][]byte{withSection(appended, "stray line")},
		},
		{
			name:     "a record whose own section is malformed yields no bullet finding",
			record:   withSection("stray line"),
			versions: [][]byte{withSection(appended)},
		},
		{name: "no versions", record: record(entry("2026-03-01", "one"))},
		{
			name:     "a version whose entry the record keeps",
			record:   record(entry("2026-03-01", "one")),
			versions: [][]byte{record(entry("2026-03-01", "one"))},
		},
		{
			name:         "two entries in history and the record dropping one",
			record:       record(entry("2026-03-01", "one")),
			versions:     [][]byte{record(entry("2026-03-01", "one"), entry("2026-03-02", "two"))},
			wantHeadings: []string{heading("2026-03-02", "two")},
		},
		{
			name:         "the same title on another date is a distinct entry",
			record:       record(entry("2026-03-02", "one")),
			versions:     [][]byte{record(entry("2026-03-01", "one"))},
			wantHeadings: []string{heading("2026-03-01", "one")},
		},
		{
			name:         "dropped entries come in order of first appearance across versions",
			record:       record(),
			versions:     [][]byte{record(entry("2026-03-02", "two")), record(entry("2026-03-01", "one"), entry("2026-03-02", "two"))},
			wantHeadings: []string{heading("2026-03-02", "two"), heading("2026-03-01", "one")},
		},
		{
			name:         "an unparseable heading in the record is a finding",
			record:       []byte("## Decisions\n\n### Added after Discussion (alice): t\n"),
			versions:     [][]byte{record(entry("2026-03-01", "one"))},
			wantParseErr: true,
		},
		{
			name:     "an unparseable heading in a version contributes nothing",
			record:   record(),
			versions: [][]byte{[]byte("## Decisions\n\n### Added after Discussion (alice): t\n")},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := CheckAddedDecisionsKept(tt.record, tt.versions)
			if tt.wantParseErr {
				if len(got) != 1 || got[0].Check != checkAddedDecisionDropped || !strings.Contains(got[0].Detail, "line 3") {
					t.Fatalf("CheckAddedDecisionsKept() = %+v; want one finding carrying the parse error naming line 3", got)
				}
				return
			}
			if len(got) != len(tt.wantHeadings)+len(tt.wantBullets) {
				t.Fatalf("CheckAddedDecisionsKept() = %+v; want %d findings", got, len(tt.wantHeadings)+len(tt.wantBullets))
			}
			for i, want := range tt.wantHeadings {
				if got[i].Check != checkAddedDecisionDropped || !strings.Contains(got[i].Detail, want) {
					t.Errorf("finding %d = %+v; want check %q naming %q", i, got[i], checkAddedDecisionDropped, want)
				}
			}
			for i, want := range tt.wantBullets {
				f := got[len(tt.wantHeadings)+i]
				if f.Check != checkPatternChangeDropped || !strings.Contains(f.Detail, want) {
					t.Errorf("finding %d = %+v; want check %q naming %q", len(tt.wantHeadings)+i, f, checkPatternChangeDropped, want)
				}
			}
		})
	}
}
