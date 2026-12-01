// validate_test.go covers validate-discussion and validate-plan's clean, findings, and I/O-fault cases:
// exit code, exactly-one-JSON-line output, and the decoded envelope's ok value and findings key presence.
// Both verbs are driven directly, never through clihelp.ExecuteIn or wire.
// They run the leaf command built by validateDiscussionCmd/validatePlanCmd on a hand-populated *loomCLI.
// Every case is tier 1: it spawns no subprocess, opens no real hub fixture, and sleeps on no real clock.

package loomcli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/planglyph"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shedrecipe"
	"github.com/Knatte18/loomyard/internal/testkit/envelope"
	"github.com/Knatte18/loomyard/internal/testkit/indexkit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestPlanFindingsHaveBlocking_UnrecognizedSeverityFailsClosed pins the fail-closed classification of severities.
// planglyph.Severity is an open string type.
// An unrecognized value, or the zero value a hand-built Finding carries, must fail closed.
//
//testtiming:keep pins loomcli's half of the fail-closed severity classification: the zero value and an unrecognized severity block, informational passes; the gate parity test compares verdicts over fixtures with recognized severities only
func TestPlanFindingsHaveBlocking_UnrecognizedSeverityFailsClosed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name     string
		severity planglyph.Severity
		want     bool
	}{
		{"blocking blocks", planglyph.SeverityBlocking, true},
		{"informational passes", planglyph.SeverityInformational, false},
		{"the zero value blocks", planglyph.Severity(""), true},
		{"an unrecognized severity blocks", planglyph.Severity("advisory"), true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := planFindingsHaveBlocking([]planglyph.Finding{{Check: "some-check", Severity: tt.severity}})
			if got != tt.want {
				t.Errorf("planFindingsHaveBlocking(severity %q) = %v; want %v", tt.severity, got, tt.want)
			}
		})
	}
}

// requiredDiscussionSectionsForTest lists every heading a decision record must carry.
// The discussion parser keeps its own list unexported, so this suite copies it.
// The copy lets a fixture build a decision record with every required heading.
var requiredDiscussionSectionsForTest = []string{
	"## Goal",
	"## Scope",
	"## Decisions",
	"## Constraints",
	"## Auto-mode assumptions",
	"## Open risks",
	"## Acceptance criteria",
}

// decisionRecordFixture writes decisionContent and supportContent under dir.
// It returns a *loomCLI wired only with the three discussion path fields that validateDiscussionCmd's RunE reads.
// RelevantPath is relevant.md under dir, left unwritten.
func decisionRecordFixture(t *testing.T, dir, decisionContent, supportContent string, writeSupport bool) *loomCLI {
	t.Helper()

	decisionPath := filepath.Join(dir, "decision-record.md")
	if err := os.WriteFile(decisionPath, []byte(decisionContent), 0o644); err != nil {
		t.Fatalf("write decision record: %v", err)
	}
	supportPath := filepath.Join(dir, "support-log.md")
	if writeSupport {
		if err := os.WriteFile(supportPath, []byte(supportContent), 0o644); err != nil {
			t.Fatalf("write support log: %v", err)
		}
	}

	return &loomCLI{env: shedrecipe.Env{
		DecisionRecordPath: decisionPath,
		SupportLogPath:     supportPath,
		RelevantPath:       filepath.Join(dir, "relevant.md"),
		DiscussionHistory:  func() ([][]byte, error) { return nil, nil },
		RecordEngine:       "DiscussionWrite",
	}}
}

// writeStrayRelevant writes a relevant list holding one paragraph line to path.
// `CheckRelevant` refuses such a line as a stray line.
func writeStrayRelevant(t *testing.T, path string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("a stray paragraph line\n"), 0o644); err != nil {
		t.Fatalf("write relevant list: %v", err)
	}
}

// allDiscussionSectionsContent returns a decision record body carrying every required heading, in order.
// Each heading gets a one-line body.
func allDiscussionSectionsContent() string {
	var b strings.Builder
	for _, h := range requiredDiscussionSectionsForTest {
		b.WriteString(h)
		b.WriteString("\n\nbody text.\n\n")
	}
	return b.String()
}

// addedDecisionEntryForTest is one `Added after Discussion` entry, the kind `lym loom decision add` appends.
const addedDecisionEntryForTest = "### Added after Discussion (parent, 2026-03-04): Keep the cache\n\nDecision: keep it.\n\nRationale: it is hot.\n\n"

// darnRecordFixture returns a *loomCLI over a Record-Write record, with the history seam returning versions.
// Its commit seam counts calls into commits.
func darnRecordFixture(t *testing.T, dir, record string, versions [][]byte, commits *int) *loomCLI {
	t.Helper()

	c := decisionRecordFixture(t, dir, record, "support log body", true)
	c.env.RecordEngine = "RecordWrite"
	c.env.DiscussionHistory = func() ([][]byte, error) { return versions, nil }
	c.env.CommitDiscussion = func() error {
		*commits++
		return nil
	}
	return c
}

//testtiming:keep pins validate-discussion's exit code, ok value and findings key and text over a clean record, an absent support log, a missing heading, an unreadable decision record, a malformed relevant list and an unreadable relevant list, and a Record-Write run's empty commit count, dropped added entry and disregard of a malformed relevant list; the parity test compares verdicts alone
func TestValidateDiscussionCmd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var commits int
	tests := []struct {
		name         string
		build        func(dir string) *loomCLI
		wantExit     int
		wantOK       bool
		wantFindings bool
		wantContains string
	}{
		{
			name: "Darn_CleanCommitsNothing",
			build: func(dir string) *loomCLI {
				record := allDiscussionSectionsContent() + addedDecisionEntryForTest
				return darnRecordFixture(t, dir, record, [][]byte{[]byte(record)}, &commits)
			},
			wantExit: 0,
			wantOK:   true,
		},
		{
			name: "Darn_DroppedEntryCommitsNothing",
			build: func(dir string) *loomCLI {
				held := allDiscussionSectionsContent() + addedDecisionEntryForTest
				return darnRecordFixture(t, dir, allDiscussionSectionsContent(), [][]byte{[]byte(held)}, &commits)
			},
			wantExit:     1,
			wantFindings: true,
			wantContains: "### Added after Discussion (parent, 2026-03-04): Keep the cache",
		},
		{
			name: "Clean",
			build: func(dir string) *loomCLI {
				return decisionRecordFixture(t, dir, allDiscussionSectionsContent(), "support log body", true)
			},
			wantExit:     0,
			wantOK:       true,
			wantFindings: false,
		},
		{
			name: "Findings_SupportLogAbsent",
			build: func(dir string) *loomCLI {
				return decisionRecordFixture(t, dir, allDiscussionSectionsContent(), "", false)
			},
			wantExit:     1,
			wantOK:       false,
			wantFindings: true,
			wantContains: "support log does not exist",
		},
		{
			name: "Findings_HeadingMissing",
			build: func(dir string) *loomCLI {
				var b strings.Builder
				for _, h := range requiredDiscussionSectionsForTest {
					if h == "## Constraints" {
						continue
					}
					b.WriteString(h)
					b.WriteString("\n\nbody text.\n\n")
				}
				return decisionRecordFixture(t, dir, b.String(), "support log body", true)
			},
			wantExit:     1,
			wantOK:       false,
			wantFindings: true,
			wantContains: "## Constraints",
		},
		{
			name: "Findings_RelevantMalformed",
			build: func(dir string) *loomCLI {
				c := decisionRecordFixture(t, dir, allDiscussionSectionsContent(), "support log body", true)
				writeStrayRelevant(t, c.env.RelevantPath)
				return c
			},
			wantExit:     1,
			wantFindings: true,
			wantContains: "relevant-stray-line",
		},
		{
			name: "Darn_MalformedRelevantIgnored",
			build: func(dir string) *loomCLI {
				record := allDiscussionSectionsContent() + addedDecisionEntryForTest
				c := darnRecordFixture(t, dir, record, [][]byte{[]byte(record)}, &commits)
				writeStrayRelevant(t, c.env.RelevantPath)
				return c
			},
			wantExit: 0,
			wantOK:   true,
		},
		{
			name: "IOFault_RelevantIsDirectory",
			build: func(dir string) *loomCLI {
				c := decisionRecordFixture(t, dir, allDiscussionSectionsContent(), "support log body", true)
				if err := os.Mkdir(c.env.RelevantPath, 0o755); err != nil {
					t.Fatalf("mkdir relevant list: %v", err)
				}
				return c
			},
			wantExit:     1,
			wantContains: "loom: validate discussion: ",
		},
		{
			name: "IOFault_DecisionRecordIsDirectory",
			build: func(dir string) *loomCLI {
				c := decisionRecordFixture(t, dir, allDiscussionSectionsContent(), "support log body", true)
				// Overwrite the decision record path with a directory, so os.ReadFile fails with a non-not-exist error.
				// The validator must not treat that error as a missing file.
				if err := os.Remove(c.env.DecisionRecordPath); err != nil {
					t.Fatalf("remove decision record: %v", err)
				}
				if err := os.Mkdir(c.env.DecisionRecordPath, 0o755); err != nil {
					t.Fatalf("mkdir decision record: %v", err)
				}
				return c
			},
			wantExit: 1,
			wantOK:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			commits = 0
			dir := t.TempDir()
			c := tt.build(dir)

			var out bytes.Buffer
			exitCode := clihelp.Execute(c.validateDiscussionCmd(), &out, nil)

			if exitCode != tt.wantExit {
				t.Errorf("exit code = %d; want %d (output: %q)", exitCode, tt.wantExit, out.String())
			}
			if commits != 0 {
				t.Errorf("commit seam calls = %d; want none", commits)
			}

			env := envelope.Decode(t, out.String())

			if env.OK != tt.wantOK {
				t.Errorf("envelope ok = %v; want %v", env.OK, tt.wantOK)
			}

			findings, hasFindings := env.Raw["findings"]
			if hasFindings != tt.wantFindings {
				t.Errorf("envelope findings key present = %v; want %v (envelope: %v)", hasFindings, tt.wantFindings, env)
			}
			if tt.wantContains != "" {
				if !envelopeContains(findings, tt.wantContains) && !strings.Contains(out.String(), tt.wantContains) {
					t.Errorf("envelope does not mention %q; got: %v", tt.wantContains, env)
				}
			}
		})
	}
}

// planFixture writes a minimal valid format-4 plan under <anchorPath>/_lym/plan/.
// It materializes every path the card names under worktreeRoot.
// It returns a *loomCLI wired only with the two plan path fields that validatePlanCmd's RunE reads.
// approved sets the overview frontmatter's approved: value.
// A caller passes false to trip plan-unapproved without touching anything else.
// The sole card is a format-4 Create card carrying a pinned Commit: value.
func planFixture(t *testing.T, anchorPath, worktreeRoot string, approved bool) *loomCLI {
	t.Helper()

	plankit.Write(t, filepath.Join(anchorPath, "_lym", "plan"), plankit.Plan{
		Approved: approved,
		Language: "none",
		Cards: []plankit.Card{{
			Number:  1,
			Slug:    "validate-fixture",
			Summary: "a minimal fixture card",
			Groups:  []plankit.Group{{Label: "Create", Targets: []string{"fixture-output.txt"}}},
			Intent:  "minimal fixture card for validate-plan tests.",
			Commit:  "1: validate-fixture",
		}},
	})

	return &loomCLI{location: hubLocationAt(t, anchorPath, ""), env: shedrecipe.Env{
		PlanIndex:    planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil),
		AnchorPath:   anchorPath,
		WorktreeRoot: worktreeRoot,
	}}
}

// glyphPlanFixture writes a syntactically complete one-card plan under <anchorPath>/_lym/plan/, with language go.
// The sole card's Create group targets createTarget.
// It returns a *loomCLI wired with anchorPath and worktreeRoot.
func glyphPlanFixture(t *testing.T, anchorPath, worktreeRoot, createTarget string) *loomCLI {
	t.Helper()

	plankit.Write(t, filepath.Join(anchorPath, "_lym", "plan"), plankit.Plan{
		Approved: true,
		Language: "go",
		Cards: []plankit.Card{{
			Number:  1,
			Slug:    "validate-fixture",
			Summary: "a minimal fixture card",
			Groups:  []plankit.Group{{Label: "Create", Targets: []string{createTarget}}},
			Intent:  "minimal fixture card for validate-plan tests.",
			Commit:  "1: validate-fixture",
		}},
	})

	return &loomCLI{location: hubLocationAt(t, anchorPath, ""), env: shedrecipe.Env{
		PlanIndex:    planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil),
		AnchorPath:   anchorPath,
		WorktreeRoot: worktreeRoot,
	}}
}

// TestValidatePlanCmd_InformationalFindingsSurfaceOnSuccess asserts that a plan with only informational findings passes.
// The envelope carries the findings under their own key rather than dropping them.
// Severity alone decides the verdict, so an informational finding does not fail the command.
func TestValidatePlanCmd_InformationalFindingsSurfaceOnSuccess(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	anchorPath := t.TempDir()
	worktreeRoot := plankit.Repo(t, map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"})
	c := glyphPlanFixture(t, anchorPath, worktreeRoot, "newpkg#Bar")

	var out bytes.Buffer
	exitCode := clihelp.Execute(c.validatePlanCmd(), &out, nil)
	if exitCode != 0 {
		t.Fatalf("exit code = %d; want 0 (output: %q)", exitCode, out.String())
	}

	env := envelope.RequireOK(t, out.String())
	findings, hasFindings := env.Raw["findings"]
	if !hasFindings {
		t.Fatalf("envelope findings key absent; want the informational finding surfaced on the pass path (envelope: %v)", env)
	}
	if !envelopeContains(findings, "create-new-unit") {
		t.Errorf("envelope findings does not mention %q; got: %v", "create-new-unit", env)
	}
}

// TestValidatePlanCmd_QuarryUnavailableNamesQuarry asserts that a quarry-unavailable error maps to output.Err.
// The message names quarry rather than the plan,
// so an operator reading the envelope is never told the plan is invalid when quarry simply could not answer.
//
//testtiming:keep pins a quarry-unavailable failure surfacing as an error envelope naming quarry rather than the plan; no other case makes quarry unavailable
func TestValidatePlanCmd_QuarryUnavailableNamesQuarry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	anchorPath := t.TempDir()
	worktreeRoot := filepath.Join(t.TempDir(), "does-not-exist")
	c := glyphPlanFixture(t, anchorPath, worktreeRoot, "sub#Foo")

	var out bytes.Buffer
	exitCode := clihelp.Execute(c.validatePlanCmd(), &out, nil)
	if exitCode != 1 {
		t.Fatalf("exit code = %d; want 1 (output: %q)", exitCode, out.String())
	}

	envelope.RequireErr(t, out.String(), "quarry")
}

// TestValidatePlanCmd_ModeFlagsAreExclusive asserts that mode flags which cannot combine are refused.
// The refusal is an error envelope, never a silent win for one flag.
func TestValidatePlanCmd_ModeFlagsAreExclusive(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	c := planFixture(t, t.TempDir(), t.TempDir(), true)

	for _, tt := range []struct {
		name string
		args []string
		want []string
	}{
		{"ReworkWithRequireApproved", []string{"--rework", "--require-approved"}, []string{"mutually exclusive"}},
		{"LensReviewWithRework", []string{"--lens-review", "--rework"}, []string{"--lens-review and --rework are mutually exclusive", "way forward: run --lens-review alone"}},
		{"LensReviewWithRequireApproved", []string{"--lens-review", "--require-approved"}, []string{"--lens-review and --require-approved are mutually exclusive", "way forward: run --lens-review alone"}},
		{"PartWithRequireApproved", []string{"--part", "core", "--require-approved"}, []string{"--part and --require-approved are mutually exclusive", "way forward: run --part alone"}},
		{"PartWithRework", []string{"--part", "core", "--rework"}, []string{"--part and --rework are mutually exclusive", "way forward: run --part alone"}},
		{"PartWithLensReview", []string{"--part", "core", "--lens-review"}, []string{"--part and --lens-review are mutually exclusive", "way forward: run --part alone"}},
		{"PartWithOverlay", []string{"--part", "core", "--overlay"}, []string{"--part and --overlay are mutually exclusive", "way forward: run --part alone"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			exitCode := clihelp.Execute(c.validatePlanCmd(), &out, tt.args)
			if exitCode != 1 {
				t.Fatalf("exit code = %d; want 1 (output: %q)", exitCode, out.String())
			}
			for _, want := range tt.want {
				envelope.RequireErr(t, out.String(), want)
			}
		})
	}
}

// TestValidatePlanCmd_ReworkReportsFindingsForFirstCardMismatch asserts that --rework reports the finding.
// The rework-first-card finding fires when first_card differs from the number one past the plan committed at HEAD.
//
//testtiming:keep pins the --rework verb printing the rework-first-card finding when first_card differs from the committed plan's next card number
func TestValidatePlanCmd_ReworkReportsFindingsForFirstCardMismatch(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	anchorPath := t.TempDir()
	worktreeRoot := t.TempDir()
	plankit.WriteTree(t, worktreeRoot, map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"})
	c := reworkParityFixture(t, anchorPath, worktreeRoot, 1, "", "", "", true)
	// The fresh generation's card creates a test file and states no tier for it.
	plankit.Write(t, planparser.PlanDir(anchorPath), plankit.Plan{
		Approved: true,
		Language: "go",
		Framing:  "Framing.",
		Cards: []plankit.Card{{
			Number:  1,
			Slug:    "new-card",
			Summary: "placeholder card 1",
			Groups:  []plankit.Group{{Label: "Create", Targets: []string{"sub/new_test.go"}}},
			Intent:  "new generation card.",
		}},
	})
	writeHubGateConfig(t, c.location.HubPath, gateConfigWithTwoTiers())

	var out bytes.Buffer
	if exitCode := clihelp.Execute(c.validatePlanCmd(), &out, []string{"--rework"}); exitCode != 1 {
		t.Fatalf("exit code = %d; want 1 (output: %q)", exitCode, out.String())
	}
	env := envelope.Decode(t, out.String())
	if _, ok := env.Raw["findings"]; !ok {
		t.Fatalf("envelope = %v; want a findings key", env)
	}
	for _, want := range []string{"rework-first-card", "test-tier-unstated"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("envelope = %q; want it to carry %s", out.String(), want)
		}
	}
}

func TestValidatePlanCmd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name             string
		build            func(anchorPath, worktreeRoot string) *loomCLI
		wantExitAbsent   int
		wantOKAbsent     bool
		wantFindAbsent   bool
		wantExitRequire  int
		wantOKRequire    bool
		wantFindRequire  bool
		wantFindingsName string
	}{
		{
			name: "Clean",
			build: func(anchorPath, worktreeRoot string) *loomCLI {
				return planFixture(t, anchorPath, worktreeRoot, true)
			},
			wantExitAbsent:  0,
			wantOKAbsent:    true,
			wantFindAbsent:  false,
			wantExitRequire: 0,
			wantOKRequire:   true,
			wantFindRequire: false,
		},
		{
			// Unapproved is the load-bearing case.
			// The default mode, without the flag, succeeds because planglyph.ValidateFormat never runs the plan-unapproved check.
			// --require-approved still reports the plan-unapproved finding, the one check no gate runs.
			// This flag is the sole way to reach that finding.
			// The findings substring also pins the rendered severity, "[blocking]".
			// The severity must appear in the error envelope, not just the check name.
			name: "Unapproved",
			build: func(anchorPath, worktreeRoot string) *loomCLI {
				return planFixture(t, anchorPath, worktreeRoot, false)
			},
			wantExitAbsent:   0,
			wantOKAbsent:     true,
			wantFindAbsent:   false,
			wantExitRequire:  1,
			wantOKRequire:    false,
			wantFindRequire:  true,
			wantFindingsName: "plan-unapproved[blocking]",
		},
		{
			// --require-approved validates through the wired index, whose type load a hub slots.
			name: "RequireApprovedValidatesThroughTheWiredIndex",
			build: func(anchorPath, worktreeRoot string) *loomCLI {
				c := planFixture(t, anchorPath, worktreeRoot, true)
				c.env.PlanIndex = indexkit.ValidateStub{Index: c.env.PlanIndex, Finding: planglyph.Finding{Check: "wired-index", Severity: planglyph.SeverityBlocking}}
				return c
			},
			wantExitAbsent:   0,
			wantOKAbsent:     true,
			wantFindAbsent:   false,
			wantExitRequire:  1,
			wantOKRequire:    false,
			wantFindRequire:  true,
			wantFindingsName: "wired-index[blocking]",
		},
		{
			name: "ParseFault_NoPlanDirectory",
			build: func(anchorPath, worktreeRoot string) *loomCLI {
				return &loomCLI{location: hubLocationAt(t, anchorPath, ""), env: shedrecipe.Env{
					PlanIndex:    planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil),
					AnchorPath:   anchorPath,
					WorktreeRoot: worktreeRoot,
				}}
			},
			wantExitAbsent:  1,
			wantOKAbsent:    false,
			wantFindAbsent:  false,
			wantExitRequire: 1,
			wantOKRequire:   false,
			wantFindRequire: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name+"/FlagAbsent", func(t *testing.T) {
			anchorPath := t.TempDir()
			worktreeRoot := t.TempDir()
			c := tt.build(anchorPath, worktreeRoot)

			var out bytes.Buffer
			exitCode := clihelp.Execute(c.validatePlanCmd(), &out, nil)

			if exitCode != tt.wantExitAbsent {
				t.Errorf("exit code = %d; want %d (output: %q)", exitCode, tt.wantExitAbsent, out.String())
			}

			env := envelope.Decode(t, out.String())

			if env.OK != tt.wantOKAbsent {
				t.Errorf("envelope ok = %v; want %v", env.OK, tt.wantOKAbsent)
			}

			_, hasFindings := env.Raw["findings"]
			if hasFindings != tt.wantFindAbsent {
				t.Errorf("envelope findings key present = %v; want %v (envelope: %v)", hasFindings, tt.wantFindAbsent, env)
			}
		})

		t.Run(tt.name+"/RequireApproved", func(t *testing.T) {
			anchorPath := t.TempDir()
			worktreeRoot := t.TempDir()
			c := tt.build(anchorPath, worktreeRoot)

			var out bytes.Buffer
			exitCode := clihelp.Execute(c.validatePlanCmd(), &out, []string{"--require-approved"})

			if exitCode != tt.wantExitRequire {
				t.Errorf("exit code = %d; want %d (output: %q)", exitCode, tt.wantExitRequire, out.String())
			}

			env := envelope.Decode(t, out.String())

			if env.OK != tt.wantOKRequire {
				t.Errorf("envelope ok = %v; want %v", env.OK, tt.wantOKRequire)
			}

			findings, hasFindings := env.Raw["findings"]
			if hasFindings != tt.wantFindRequire {
				t.Errorf("envelope findings key present = %v; want %v (envelope: %v)", hasFindings, tt.wantFindRequire, env)
			}
			if tt.wantFindingsName != "" && !envelopeContains(findings, tt.wantFindingsName) {
				t.Errorf("envelope findings does not mention %q; got: %v", tt.wantFindingsName, env)
			}
		})
	}

	t.Run("UnusableLanguageConfigIsRefusedNamingTheWayForward", func(t *testing.T) {
		anchorPath := t.TempDir()
		c := planFixture(t, anchorPath, t.TempDir(), true)
		c.location = hubLocationAt(t, anchorPath, "rename_tools: [\"\"]\n")

		var out bytes.Buffer
		if exitCode := clihelp.Execute(c.validatePlanCmd(), &out, nil); exitCode != 1 {
			t.Fatalf("exit code = %d; want 1 (output: %q)", exitCode, out.String())
		}
		envelope.RequireErr(t, out.String(), "lym config language")
	})

	t.Run("UnparsableGateConfigIsRefusedNamingTheWayForward", func(t *testing.T) {
		anchorPath := t.TempDir()
		c := planFixture(t, anchorPath, t.TempDir(), true)
		gatePath := configengine.ConfigFile(fabriclayout.BoardDir(c.location.HubPath), "gate")
		if err := os.MkdirAll(filepath.Dir(gatePath), 0o755); err != nil {
			t.Fatalf("MkdirAll(%q) = %v; want nil", filepath.Dir(gatePath), err)
		}
		if err := os.WriteFile(gatePath, []byte("tiers: [unterminated\n"), 0o644); err != nil {
			t.Fatalf("WriteFile(%q) = %v; want nil", gatePath, err)
		}

		var out bytes.Buffer
		if exitCode := clihelp.Execute(c.validatePlanCmd(), &out, nil); exitCode != 1 {
			t.Fatalf("exit code = %d; want 1 (output: %q)", exitCode, out.String())
		}
		envelope.RequireErr(t, out.String(), "lym config gate")
	})

	t.Run("NoGateConfigRunsTheVerbAndReportsNoRawCommand", func(t *testing.T) {
		anchorPath := t.TempDir()
		plankit.Write(t, filepath.Join(anchorPath, "_lym", "plan"), plankit.Plan{
			Approved: true,
			Language: "none",
			Cards: []plankit.Card{{
				Number:  1,
				Slug:    "validate-fixture",
				Summary: "a minimal fixture card",
				Groups:  []plankit.Group{{Label: "Create", Targets: []string{"fixture-output.txt"}}},
				Intent:  "minimal fixture card for validate-plan tests.",
				Commit:  "1: validate-fixture",
				Verify:  "go test",
			}},
		})
		c := &loomCLI{location: hubLocationAt(t, anchorPath, ""), env: shedrecipe.Env{
			PlanIndex:    planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil),
			AnchorPath:   anchorPath,
			WorktreeRoot: t.TempDir(),
		}}

		var out bytes.Buffer
		if exitCode := clihelp.Execute(c.validatePlanCmd(), &out, nil); exitCode != 0 {
			t.Fatalf("exit code = %d; want 0 (output: %q)", exitCode, out.String())
		}
		if strings.Contains(out.String(), "verify-raw-command") {
			t.Errorf("output = %q; want no verify-raw-command finding without a gate.yaml", out.String())
		}
	})

	// The same plan reports test-tier-unstated in the default mode.
	// Under --require-approved it reports nothing, because that mode runs no context check.
	for _, tt := range []struct {
		name     string
		args     []string
		wantExit int
		want     bool
	}{
		{"CreatedTestFileWithNoTierFlagAbsent", nil, 1, true},
		{"CreatedTestFileWithNoTierRequireApproved", []string{"--require-approved"}, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			anchorPath := t.TempDir()
			c := testTierPlanFixture(t, anchorPath, t.TempDir())
			c.location = hubLocationAt(t, anchorPath, "")
			writeHubGateConfig(t, c.location.HubPath, gateConfigWithTwoTiers())

			var out bytes.Buffer
			if exitCode := clihelp.Execute(c.validatePlanCmd(), &out, tt.args); exitCode != tt.wantExit {
				t.Fatalf("exit code = %d; want %d (output: %q)", exitCode, tt.wantExit, out.String())
			}
			if got := strings.Contains(out.String(), "test-tier-unstated"); got != tt.want {
				t.Errorf("output = %q; want test-tier-unstated: %v", out.String(), tt.want)
			}
		})
	}

	t.Run("LensReviewReportsASymbolRenameWithNoRenameTool", func(t *testing.T) {
		anchorPath := t.TempDir()
		c := symbolRenamePlanFixture(t, anchorPath, t.TempDir())
		c.location = hubLocationAt(t, anchorPath, "")

		var out bytes.Buffer
		if exitCode := clihelp.Execute(c.validatePlanCmd(), &out, []string{"--lens-review"}); exitCode != 1 {
			t.Fatalf("exit code = %d; want 1 (output: %q)", exitCode, out.String())
		}
		if !strings.Contains(out.String(), "rename-tool-missing") {
			t.Errorf("output = %q; want it to report rename-tool-missing", out.String())
		}
	})
}

// envelopeContains reports whether v contains a string carrying substr.
// v is expected to be a []any of strings, as JSON decodes the "findings" key's value.
func envelopeContains(v any, substr string) bool {
	items, ok := v.([]any)
	if !ok {
		return false
	}
	for _, item := range items {
		s, ok := item.(string)
		if ok && strings.Contains(s, substr) {
			return true
		}
	}
	return false
}

// descriptionFixture writes content as summary.md under dir.
// It returns a *loomCLI wired only with the DescriptionPath that validateDescriptionCmd's RunE reads.
func descriptionFixture(t *testing.T, dir, content string) *loomCLI {
	t.Helper()

	path := filepath.Join(dir, "summary.md")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write description: %v", err)
	}
	return &loomCLI{env: shedrecipe.Env{DescriptionPath: path}}
}

//testtiming:keep pins validate-description's envelope: the description path on success and the Co-Authored-By finding with a non-zero exit; the parity test compares verdicts alone
func TestValidateDescriptionCmd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	t.Run("Clean", func(t *testing.T) {
		c := descriptionFixture(t, t.TempDir(), "# Title\n\nbody\n\n## Merge danger\n\n**Door:** two-way\n**Blast radius:** loom\n")

		var out bytes.Buffer
		exitCode := clihelp.Execute(c.validateDescriptionCmd(), &out, nil)
		if exitCode != 0 {
			t.Errorf("exit code = %d; want 0 (output: %q)", exitCode, out.String())
		}
		env := envelope.Decode(t, out.String())
		if !env.OK {
			t.Errorf("envelope ok = %v; want true", env.OK)
		}
		if got, _ := env.Raw["description"].(string); got != c.env.DescriptionPath {
			t.Errorf("envelope description = %q; want %q", got, c.env.DescriptionPath)
		}
	})

	for _, tt := range []struct {
		name     string
		termsErr error
		want     []string
	}{
		{"Findings_ForbiddenTerm", nil, []string{"forbidden-term: line 3"}},
		{"UnreadableForbiddenTerms", errors.New("bad yaml"), []string{"loom: read the landing config: bad yaml", "way forward: fix landing.yaml with lym config landing from the prime, then run lym loom validate-description again"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			c := descriptionFixture(t, t.TempDir(), "# Title\n\nRun lym.\n\n## Merge danger\n\n**Door:** two-way\n**Blast radius:** loom\n")
			c.env.DescriptionTerms = func() ([]*regexp.Regexp, error) {
				return []*regexp.Regexp{regexp.MustCompile(`\blym\b`)}, tt.termsErr
			}

			var out bytes.Buffer
			if exitCode := clihelp.Execute(c.validateDescriptionCmd(), &out, nil); exitCode != 1 {
				t.Errorf("exit code = %d; want 1 (output: %q)", exitCode, out.String())
			}
			for _, want := range tt.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output = %q; want it to carry %q", out.String(), want)
				}
			}
		})
	}

	t.Run("Findings_CoAuthoredBy", func(t *testing.T) {
		c := descriptionFixture(t, t.TempDir(), "# Title\n\nbody\n\nCo-Authored-By: X <x@y>\n")

		var out bytes.Buffer
		exitCode := clihelp.Execute(c.validateDescriptionCmd(), &out, nil)
		if exitCode != 1 {
			t.Errorf("exit code = %d; want 1 (output: %q)", exitCode, out.String())
		}
		env := envelope.Decode(t, out.String())
		if env.OK {
			t.Errorf("envelope ok = true; want false")
		}
		findings, has := env.Raw["findings"]
		if !has {
			t.Fatalf("envelope has no findings key: %v", env)
		}
		if !envelopeContains(findings, "Co-Authored-By") && !strings.Contains(out.String(), "Co-Authored-By") {
			t.Errorf("envelope does not mention Co-Authored-By: %v", env)
		}
	})
}
