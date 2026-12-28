// verdict_test.go covers ParseReview and ParseCurrentReview: the review files they accept and the ones they refuse.

package burlerengine

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestParseReview(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name         string
		content      string
		wantErr      bool
		errSubstr    string
		errAbsent    string
		wantVerdict  Verdict
		wantFindings []Finding
	}{
		{
			name: "happy approved no findings",
			content: `---
verdict: APPROVED
---

Nothing to report.
`,
			wantVerdict:  VerdictApproved,
			wantFindings: nil,
		},
		{
			name: "happy blocking with focus departures section",
			content: `---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    location: file.go:7
    summary: unchecked error
---

### [BLOCKING] unchecked error

**Location:** file.go:7

## Focus departures

- "only look at file.go": also read util.go because the error originates there.
`,
			wantVerdict: VerdictBlocking,
			wantFindings: []Finding{
				{ID: "F1", Severity: SeverityBlocking, Class: ClassDesign, Location: "file.go:7", Summary: "unchecked error"},
			},
		},
		{
			name: "happy approved nit only findings",
			content: `---
verdict: APPROVED
findings:
  - id: nit-1
    severity: NIT
    class: consistency
    location: file.go:10
    summary: prefer a shorter variable name
---

Polish only.
`,
			wantVerdict: VerdictApproved,
			wantFindings: []Finding{
				{ID: "nit-1", Severity: SeverityNit, Class: ClassConsistency, Location: "file.go:10", Summary: "prefer a shorter variable name"},
			},
		},
		{
			name: "happy blocking mixed severities",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    class: design
    location: file.go:5
    summary: missing nil check
  - id: m-1
    severity: MEDIUM
    class: scope
    location: file.go:20
    summary: unclear naming
---

Fix the nil check.
`,
			wantVerdict: VerdictBlocking,
			wantFindings: []Finding{
				{ID: "b-1", Severity: SeverityBlocking, Class: ClassDesign, Location: "file.go:5", Summary: "missing nil check"},
				{ID: "m-1", Severity: SeverityMedium, Class: ClassScope, Location: "file.go:20", Summary: "unclear naming"},
			},
		},
		{
			name: "every class value parses and is carried",
			content: `---
verdict: APPROVED
findings:
  - id: c-1
    severity: LOW
    class: design
    location: file.go:1
    summary: design finding
  - id: c-2
    severity: LOW
    class: scope
    location: file.go:2
    summary: scope finding
  - id: c-3
    severity: LOW
    class: decision
    location: file.go:3
    summary: decision finding
  - id: c-4
    severity: LOW
    class: consistency
    location: file.go:4
    summary: consistency finding
---
`,
			wantVerdict: VerdictApproved,
			wantFindings: []Finding{
				{ID: "c-1", Severity: SeverityLow, Class: ClassDesign, Location: "file.go:1", Summary: "design finding"},
				{ID: "c-2", Severity: SeverityLow, Class: ClassScope, Location: "file.go:2", Summary: "scope finding"},
				{ID: "c-3", Severity: SeverityLow, Class: ClassDecision, Location: "file.go:3", Summary: "decision finding"},
				{ID: "c-4", Severity: SeverityLow, Class: ClassConsistency, Location: "file.go:4", Summary: "consistency finding"},
			},
		},
		{
			// A cluster round's consolidated review tags each finding with an origin: key,
			// lens:<name> or handler.
			// ParseReview must carry it onto Finding.Origin without validating its content.
			name: "cluster findings carry origin",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    class: design
    location: file.go:5
    summary: missing nil check
    origin: lens:security
  - id: m-1
    severity: MEDIUM
    class: design
    location: file.go:20
    summary: unclear naming
    origin: handler
---

Fix the nil check.
`,
			wantVerdict: VerdictBlocking,
			wantFindings: []Finding{
				{ID: "b-1", Severity: SeverityBlocking, Class: ClassDesign, Location: "file.go:5", Summary: "missing nil check", Origin: "lens:security"},
				{ID: "m-1", Severity: SeverityMedium, Class: ClassDesign, Location: "file.go:20", Summary: "unclear naming", Origin: "handler"},
			},
		},
		{
			// Origin is optional: a review file without origin keys parses identically.
			name: "findings without origin parse identically",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    class: design
    location: file.go:5
    summary: missing nil check
---

Fix the nil check.
`,
			wantVerdict: VerdictBlocking,
			wantFindings: []Finding{
				{ID: "b-1", Severity: SeverityBlocking, Class: ClassDesign, Location: "file.go:5", Summary: "missing nil check"},
			},
		},
		{
			name:      "missing frontmatter",
			content:   "verdict: APPROVED\n",
			wantErr:   true,
			errSubstr: "must open with a \"---\"",
		},
		{
			name: "unclosed frontmatter",
			content: `---
verdict: APPROVED
`,
			wantErr:   true,
			errSubstr: "missing its closing",
		},
		{
			name: "bad yaml",
			content: `---
verdict: [APPROVED
---
`,
			wantErr:   true,
			errSubstr: "not valid YAML",
			errAbsent: "a value holding",
		},
		{
			// A summary that opens with a quoted fragment and carries unquoted trailing prose on the same line is invalid YAML.
			// ParseReview must append a targeted hint, because yaml.v3's raw parser error is hard to act on.
			name: "malformed quoted summary appends a targeted hint",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: LOW
    class: design
    location: file.go:1
    summary: "capital" is misspelled as "captial" (both occurrences on line 1)
---
`,
			wantErr:   true,
			errSubstr: "must be ONE double-quoted string covering the whole value",
		},
		{
			// An unquoted value holding a colon followed by a space reads to YAML as a nested mapping.
			name: "unquoted colon in a value appends the quoting hint",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    class: design
    location: file.go:1
    summary: the refusal prints a creel: warning: line
    fix: quote it
---
`,
			wantErr:   true,
			errSubstr: "a value holding \": \" must be ONE double-quoted string covering the whole value",
		},
		{
			// A valid, fully quoted summary must not pre-empt the colon hint for a later field.
			name: "fully quoted summary with an unquoted colon in fix gets the colon hint",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    class: design
    location: file.go:1
    summary: "\"capital\" is misspelled"
    fix: quote it: now
---
`,
			wantErr:   true,
			errSubstr: "a value holding",
		},
		{
			// A fully quoted summary with a trailing YAML comment is valid and must not pre-empt the colon hint.
			name: "fully quoted summary with a trailing comment and an unquoted colon in fix gets the colon hint",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    class: design
    location: file.go:1
    summary: "the gate fails" # note
    fix: quote it: now
---
`,
			wantErr:   true,
			errSubstr: "a value holding",
		},
		{
			// A quoted fragment followed by prose holding a colon and a space gets the fragment hint.
			name: "quoted summary fragment followed by prose holding a colon gets the fragment hint",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    class: design
    location: file.go:1
    summary: "capital" is misspelled: see line 1
    fix: quote it
---
`,
			wantErr:   true,
			errSubstr: "not a quoted fragment followed by trailing prose",
		},
		{
			name: "unknown verdict",
			content: `---
verdict: MAYBE
---
`,
			wantErr:   true,
			errSubstr: "verdict must be exactly",
		},
		{
			name: "lowercase approved",
			content: `---
verdict: approved
---
`,
			wantErr:   true,
			errSubstr: "verdict must be exactly",
		},
		{
			name: "missing finding id",
			content: `---
verdict: BLOCKING
findings:
  - severity: BLOCKING
    class: design
    location: file.go:5
    summary: missing nil check
---
`,
			wantErr:   true,
			errSubstr: "missing a non-empty id",
		},
		{
			name: "missing finding severity",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    class: design
    location: file.go:5
    summary: missing nil check
---
`,
			wantErr:   true,
			errSubstr: "missing a non-empty severity",
		},
		{
			name: "missing finding location",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    class: design
    summary: missing nil check
---
`,
			wantErr:   true,
			errSubstr: "missing a non-empty location",
		},
		{
			name: "missing finding summary",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    class: design
    location: file.go:5
---
`,
			wantErr:   true,
			errSubstr: "missing a non-empty summary",
		},
		{
			name: "unknown severity",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: CRITICAL
    class: design
    location: file.go:5
    summary: missing nil check
---
`,
			wantErr:   true,
			errSubstr: "unknown severity",
		},
		{
			name: "missing finding class",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    location: file.go:5
    summary: missing nil check
---
`,
			wantErr:   true,
			errSubstr: "finding \"b-1\" is missing a non-empty class",
		},
		{
			name: "empty finding class",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    class: "  "
    location: file.go:5
    summary: missing nil check
---
`,
			wantErr:   true,
			errSubstr: "finding \"b-1\" is missing a non-empty class",
		},
		{
			name: "unknown finding class wrong case",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    class: Design
    location: file.go:5
    summary: missing nil check
---
`,
			wantErr:   true,
			errSubstr: "unknown class \"Design\"",
		},
		{
			name: "unknown finding class nit",
			content: `---
verdict: BLOCKING
findings:
  - id: b-1
    severity: BLOCKING
    class: nit
    location: file.go:5
    summary: missing nil check
---
`,
			wantErr:   true,
			errSubstr: "unknown class \"nit\"",
		},
		{
			name: "duplicate ids",
			content: `---
verdict: BLOCKING
findings:
  - id: dup
    severity: BLOCKING
    class: design
    location: file.go:5
    summary: missing nil check
  - id: dup
    severity: LOW
    class: design
    location: file.go:9
    summary: also here
---
`,
			wantErr:   true,
			errSubstr: "duplicate finding id",
		},
		{
			name: "blocking without blocking finding",
			content: `---
verdict: BLOCKING
findings:
  - id: m-1
    severity: MEDIUM
    class: design
    location: file.go:5
    summary: not blocking
---
`,
			wantErr:   true,
			errSubstr: "zero BLOCKING-severity findings",
		},
		{
			name: "approved with blocking finding",
			content: `---
verdict: APPROVED
findings:
  - id: b-1
    severity: BLOCKING
    class: design
    location: file.go:5
    summary: this should not be approved
---
`,
			wantErr:   true,
			errSubstr: "self-contradictory review file",
		},
		{
			name: "unknown extra header key tolerated",
			content: `---
verdict: APPROVED
date: 2026-07-08
reviewer: agent-42
---

Extra metadata is harmless.
`,
			wantVerdict:  VerdictApproved,
			wantFindings: nil,
		},
		{
			name: "finding without fix still parses",
			content: `---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    location: file.go:7
    summary: unchecked error
---
`,
			wantVerdict: VerdictBlocking,
			wantFindings: []Finding{
				{ID: "F1", Severity: SeverityBlocking, Class: ClassDesign, Location: "file.go:7", Summary: "unchecked error"},
			},
		},
		{
			name: "fix decodes onto the finding",
			content: `---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    location: file.go:7
    summary: unchecked error
    fix: return the error at file.go:7
---
`,
			wantVerdict: VerdictBlocking,
			wantFindings: []Finding{
				{ID: "F1", Severity: SeverityBlocking, Class: ClassDesign, Location: "file.go:7", Summary: "unchecked error", Fix: "return the error at file.go:7"},
			},
		},
		{
			name: "parent ids decode onto the finding",
			content: `---
verdict: BLOCKING
findings:
  - id: F1
    severity: BLOCKING
    class: design
    location: file.go:7
    summary: unchecked error
    origin: parent
    parent_ids: [P1, P2]
---
`,
			wantVerdict: VerdictBlocking,
			wantFindings: []Finding{
				{ID: "F1", Severity: SeverityBlocking, Class: ClassDesign, Location: "file.go:7", Summary: "unchecked error", Origin: "parent", ParentIDs: []string{"P1", "P2"}},
			},
		},
		{
			name:        "crlf content",
			content:     "---\r\nverdict: APPROVED\r\n---\r\n\r\nAll clear.\r\n",
			wantVerdict: VerdictApproved,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			verdict, findings, err := ParseReview([]byte(tt.content))

			if tt.wantErr {
				if err == nil {
					t.Fatalf("ParseReview() = nil error; want error containing %q", tt.errSubstr)
				}
				if !strings.Contains(err.Error(), tt.errSubstr) {
					t.Errorf("ParseReview() error = %q; want substring %q", err.Error(), tt.errSubstr)
				}
				if tt.errAbsent != "" && strings.Contains(err.Error(), tt.errAbsent) {
					t.Errorf("ParseReview() error = %q; want no substring %q", err.Error(), tt.errAbsent)
				}
				if !strings.HasPrefix(err.Error(), "burler: ") {
					t.Errorf("ParseReview() error = %q; want burler: -prefixed message", err.Error())
				}
				return
			}

			if err != nil {
				t.Fatalf("ParseReview() = %v; want nil error", err)
			}
			if verdict != tt.wantVerdict {
				t.Errorf("ParseReview() verdict = %q; want %q", verdict, tt.wantVerdict)
			}
			if len(findings) != len(tt.wantFindings) {
				t.Fatalf("ParseReview() findings = %+v; want %+v", findings, tt.wantFindings)
			}
			for i := range findings {
				if !reflect.DeepEqual(findings[i], tt.wantFindings[i]) {
					t.Errorf("ParseReview() findings[%d] = %+v; want %+v", i, findings[i], tt.wantFindings[i])
				}
			}
		})
	}
}

func TestParseCurrentReview(t *testing.T) {
	tiergate.Require(t, 0)
	const finding = "  - id: F1\n    severity: MEDIUM\n    class: scope\n    location: file.go:7\n    summary: unchecked error\n    fix: return the error at file.go:7\n"
	tests := []struct {
		name         string
		content      string
		errSubstr    string
		wantFindings int
	}{
		{
			name:         "well formed with a rejected section of bullets",
			content:      "---\nverdict: APPROVED\nfindings:\n" + finding + "---\n### [MEDIUM] unchecked error\n**Location:** file.go:7\n**Issue:** dropped\n\n## Rejected\n\n- ### [LOW] is not a heading here\n- another item\n",
			wantFindings: 1,
		},
		{
			name:    "no findings and no prose blocks",
			content: "---\nverdict: APPROVED\n---\nNothing to report.\n",
		},
		{
			name:      "empty fix",
			content:   "---\nverdict: BLOCKING\nfindings:\n  - id: F1\n    severity: BLOCKING\n    class: design\n    location: a.go:1\n    summary: s\n    fix: \"\"\n---\n### [BLOCKING] s\n",
			errSubstr: `finding "F1" is missing a non-empty fix`,
		},
		{
			name:      "findings under a misspelled key",
			content:   "---\nverdict: APPROVED\nfinding:\n" + finding + "---\n",
			errSubstr: `top-level key "finding"`,
		},
		{
			name:      "prose block with no finding",
			content:   "---\nverdict: APPROVED\n---\n### [MEDIUM] stray\n",
			errSubstr: "1 `### [MEDIUM]` prose block(s) but 0 MEDIUM finding(s)",
		},
		{
			name:      "prose finding under a level-two heading",
			content:   "---\nverdict: APPROVED\nfindings: []\n---\n\n## [BLOCKING] data loss\n",
			errSubstr: `line 6 has the heading "## [BLOCKING] data loss"`,
		},
		{
			name:      "prose finding under a level-four heading",
			content:   "---\nverdict: APPROVED\nfindings: []\n---\n\n#### [BLOCKING (F1)] data loss\n",
			errSubstr: `line 6 has the heading "#### [BLOCKING (F1)] data loss"`,
		},
		{
			name:      "prose finding whose severity stands before a colon",
			content:   "---\nverdict: APPROVED\nfindings: []\n---\n\n### BLOCKING: data loss\n",
			errSubstr: `line 6 has the heading "### BLOCKING: data loss"`,
		},
		{
			name:      "prose finding with a lowercase severity",
			content:   "---\nverdict: APPROVED\nfindings: []\n---\n\n### [blocking] data loss\n",
			errSubstr: `line 6 has the heading "### [blocking] data loss"`,
		},
		{
			name:      "prose finding with a severity outside the four",
			content:   "---\nverdict: APPROVED\nfindings: []\n---\n\n### [HIGH] data loss\n",
			errSubstr: `line 6 has the heading "### [HIGH] data loss"`,
		},
		{
			name:    "a severity inside a code fence or a heading's own words is no finding",
			content: "---\nverdict: APPROVED\n---\n## Low-risk parts\n\n```sh\n# critical: keep the order\n```\n",
		},
		{
			name:         "prior and carries pass the shape checks",
			content:      "---\nverdict: APPROVED\nprior:\n  - id: E1\n    status: open\n    answer: still there\nfindings:\n" + finding + "    carries: E1\n---\n### [MEDIUM] unchecked error\n",
			wantFindings: 1,
		},
		{
			name:      "prose and frontmatter disagree on severity",
			content:   "---\nverdict: APPROVED\nfindings:\n" + finding + "---\n### [LOW] wrong severity\n",
			errSubstr: "0 `### [MEDIUM]` prose block(s) but 1 MEDIUM finding(s)",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, findings, err := ParseCurrentReview([]byte(tt.content))
			if tt.errSubstr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.errSubstr) {
					t.Fatalf("ParseCurrentReview() error = %v; want substring %q", err, tt.errSubstr)
				}
				if !strings.HasPrefix(err.Error(), "burler: ") {
					t.Errorf("ParseCurrentReview() error = %q; want burler: -prefixed message", err.Error())
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseCurrentReview() = %v; want nil error", err)
			}
			if len(findings) != tt.wantFindings {
				t.Errorf("ParseCurrentReview() findings = %+v; want %d", findings, tt.wantFindings)
			}
		})
	}
}
