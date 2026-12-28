// validate_test.go covers the validate-discussion, validate-plan and validate-description verbs on a hand-populated *loomCLI:
// exit code, exactly-one-JSON-line output and the decoded envelope.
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

// requiredDiscussionSectionsForTest lists every heading a decision record must carry, copied from an unexported list.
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

// writeStrayRelevant writes to path a relevant list holding one stray paragraph line.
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
				// A directory makes os.ReadFile fail with an error other than not-exist,
				// which the validator must not treat as a missing file.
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

//testtiming:keep pins a quarry-unavailable failure surfacing as an error envelope naming quarry rather than the plan, which no other case reaches, and the --rework verb printing the rework-first-card finding when first_card differs from the committed plan's next card number
func TestValidatePlanCmd(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	requireApproved := []string{"--require-approved"}
	approvedPlan := func(t *testing.T, anchorPath string) *loomCLI { return planFixture(t, anchorPath, t.TempDir(), true) }
	unapprovedPlan := func(t *testing.T, anchorPath string) *loomCLI { return planFixture(t, anchorPath, t.TempDir(), false) }
	wiredIndexPlan := func(t *testing.T, anchorPath string) *loomCLI {
		c := planFixture(t, anchorPath, t.TempDir(), true)
		c.env.PlanIndex = indexkit.ValidateStub{Index: c.env.PlanIndex, Finding: planglyph.Finding{Check: "wired-index", Severity: planglyph.SeverityBlocking}}
		return c
	}
	noPlan := func(t *testing.T, anchorPath string) *loomCLI {
		return &loomCLI{location: hubLocationAt(t, anchorPath, ""), env: shedrecipe.Env{
			PlanIndex:    planglyph.NewSlottedIndex(fabricengine.NewReferenceRule(), nil, "", nil),
			AnchorPath:   anchorPath,
			WorktreeRoot: t.TempDir(),
		}}
	}
	untieredTestPlan := func(t *testing.T, anchorPath string) *loomCLI {
		c := testTierPlanFixture(t, anchorPath, t.TempDir())
		c.location = hubLocationAt(t, anchorPath, "")
		writeConfigFile(t, boardConfigFile(c.location.HubPath, "gate"), gateConfigWithTwoTiers())
		return c
	}
	// awkPlanIn returns a build of a plan over the files of a small awk project, which names no language.
	// The project's hub holds gateConfig.
	awkPlanIn := func(gateConfig string) func(t *testing.T, anchorPath string) *loomCLI {
		return func(t *testing.T, anchorPath string) *loomCLI {
			plankit.Write(t, planparser.PlanDir(anchorPath), plankit.Plan{
				Approved: true,
				Cards: []plankit.Card{{
					Number:  1,
					Slug:    "count-words",
					Summary: "count words",
					Groups: []plankit.Group{
						{Label: "Edit", Targets: []string{"src/count.awk", "src/Makefile"}},
						{Label: "Create", Targets: []string{"tests/words"}},
					},
					Intent:        "count the words of each line.",
					ImpactSummary: "no other file reads the script.",
				}},
			})
			c := noPlan(t, anchorPath)
			c.env.WorktreeRoot = plankit.Repo(t, map[string]string{"src/count.awk": "END { print NR }\n", "src/Makefile": "test:\n\ttests/lines\n"})
			writeConfigFile(t, boardConfigFile(c.location.HubPath, "gate"), gateConfig)
			return c
		}
	}
	const hubWithNoLanguage = "slots: 2\n"
	tests := []struct {
		name     string
		build    func(t *testing.T, anchorPath string) *loomCLI
		args     []string
		wantExit int
		// checkEnvelope asserts the envelope's ok value, and a findings key only when wantFindings names some.
		checkEnvelope bool
		wantOK        bool
		// wantFindings are substrings the envelope's findings carry.
		wantFindings []string
		// wantErr are substrings the error envelope carries.
		wantErr []string
		// wantOut and notWantOut are substrings the output does and does not carry.
		wantOut, notWantOut []string
	}{
		{name: "Clean", build: approvedPlan, checkEnvelope: true, wantOK: true},
		{name: "CleanRequireApproved", build: approvedPlan, args: requireApproved, checkEnvelope: true, wantOK: true},
		// Only --require-approved reports the plan-unapproved finding.
		// The finding carries its rendered severity.
		{name: "Unapproved", build: unapprovedPlan, checkEnvelope: true, wantOK: true},
		{
			name: "UnapprovedRequireApproved", build: unapprovedPlan, args: requireApproved,
			wantExit: 1, checkEnvelope: true, wantFindings: []string{"plan-unapproved[blocking]"},
		},
		// --require-approved validates through the wired index.
		{name: "WiredIndex", build: wiredIndexPlan, checkEnvelope: true, wantOK: true},
		{
			name: "RequireApprovedValidatesThroughTheWiredIndex", build: wiredIndexPlan, args: requireApproved,
			wantExit: 1, checkEnvelope: true, wantFindings: []string{"wired-index[blocking]"},
		},
		// A plan that names no language is checked as a go plan only in a hub that lists languages.
		{name: "NoLanguageInAHubThatListsNone", build: awkPlanIn(hubWithNoLanguage), checkEnvelope: true, wantOK: true},
		{name: "NoLanguageInAHubThatListsNoneRequireApproved", build: awkPlanIn(hubWithNoLanguage), args: requireApproved, checkEnvelope: true, wantOK: true},
		{
			name: "NoLanguageInAHubThatListsOne", build: awkPlanIn(hubWithNoLanguage + "languages: {python: {}}\n"),
			wantExit: 1, checkEnvelope: true, wantFindings: []string{"directory-target"},
		},
		{name: "ParseFault_NoPlanDirectory", build: noPlan, wantExit: 1, checkEnvelope: true},
		{name: "ParseFault_NoPlanDirectoryRequireApproved", build: noPlan, args: requireApproved, wantExit: 1, checkEnvelope: true},
		{
			// Severity alone decides the verdict, so an informational finding passes and surfaces under the findings key.
			name: "InformationalFindingsSurfaceOnSuccess",
			build: func(t *testing.T, anchorPath string) *loomCLI {
				worktreeRoot := plankit.Repo(t, map[string]string{"sub/a.go": "package sub\n\nfunc Foo() {}\n"})
				return glyphPlanFixture(t, anchorPath, worktreeRoot, "newpkg#Bar")
			},
			checkEnvelope: true, wantOK: true, wantFindings: []string{"create-new-unit"},
		},
		{
			// An operator reading the envelope is never told the plan is invalid when quarry could not answer.
			name: "QuarryUnavailableNamesQuarry",
			build: func(t *testing.T, anchorPath string) *loomCLI {
				return glyphPlanFixture(t, anchorPath, filepath.Join(t.TempDir(), "does-not-exist"), "sub#Foo")
			},
			wantExit: 1, wantErr: []string{"quarry"},
		},
		{name: "ReworkWithRequireApproved", build: approvedPlan, args: []string{"--rework", "--require-approved"}, wantExit: 1, wantErr: []string{"mutually exclusive"}},
		{name: "LensReviewWithRework", build: approvedPlan, args: []string{"--lens-review", "--rework"}, wantExit: 1, wantErr: []string{"--lens-review and --rework are mutually exclusive", "way forward: run --lens-review alone"}},
		{name: "LensReviewWithRequireApproved", build: approvedPlan, args: []string{"--lens-review", "--require-approved"}, wantExit: 1, wantErr: []string{"--lens-review and --require-approved are mutually exclusive", "way forward: run --lens-review alone"}},
		{name: "PartWithRequireApproved", build: approvedPlan, args: []string{"--part", "core", "--require-approved"}, wantExit: 1, wantErr: []string{"--part and --require-approved are mutually exclusive", "way forward: run --part alone"}},
		{name: "PartWithRework", build: approvedPlan, args: []string{"--part", "core", "--rework"}, wantExit: 1, wantErr: []string{"--part and --rework are mutually exclusive", "way forward: run --part alone"}},
		{name: "PartWithLensReview", build: approvedPlan, args: []string{"--part", "core", "--lens-review"}, wantExit: 1, wantErr: []string{"--part and --lens-review are mutually exclusive", "way forward: run --part alone"}},
		{name: "PartWithOverlay", build: approvedPlan, args: []string{"--part", "core", "--overlay"}, wantExit: 1, wantErr: []string{"--part and --overlay are mutually exclusive", "way forward: run --part alone"}},
		{
			name: "UnusableLanguageConfigIsRefusedNamingTheWayForward",
			build: func(t *testing.T, anchorPath string) *loomCLI {
				c := planFixture(t, anchorPath, t.TempDir(), true)
				c.location = hubLocationAt(t, anchorPath, "rename_tools: [\"\"]\n")
				return c
			},
			wantExit: 1, wantErr: []string{"lym config language"},
		},
		{
			name: "UnparsableGateConfigIsRefusedNamingTheWayForward",
			build: func(t *testing.T, anchorPath string) *loomCLI {
				c := planFixture(t, anchorPath, t.TempDir(), true)
				writeConfigFile(t, configengine.ConfigFile(fabriclayout.BoardDir(c.location.HubPath), "gate"), "tiers: [unterminated\n")
				return c
			},
			wantExit: 1, wantErr: []string{"lym config gate"},
		},
		{
			name: "NoGateConfigRunsTheVerbAndReportsNoRawCommand",
			build: func(t *testing.T, anchorPath string) *loomCLI {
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
				return noPlan(t, anchorPath)
			},
			notWantOut: []string{"verify-raw-command"},
		},
		// test-tier-unstated comes from a context check, which --require-approved does not run.
		{name: "CreatedTestFileWithNoTierFlagAbsent", build: untieredTestPlan, wantExit: 1, wantOut: []string{"test-tier-unstated"}},
		{name: "CreatedTestFileWithNoTierRequireApproved", build: untieredTestPlan, args: requireApproved, notWantOut: []string{"test-tier-unstated"}},
		{
			name: "LensReviewReportsASymbolRenameWithNoRenameTool",
			build: func(t *testing.T, anchorPath string) *loomCLI {
				c := symbolRenamePlanFixture(t, anchorPath, t.TempDir())
				c.location = hubLocationAt(t, anchorPath, "")
				return c
			},
			args: []string{"--lens-review"}, wantExit: 1, wantOut: []string{"rename-tool-missing"},
		},
		{
			// The rework-first-card finding fires when first_card differs from the number one past the plan committed at HEAD.
			name: "ReworkReportsFindingsForFirstCardMismatch",
			build: func(t *testing.T, anchorPath string) *loomCLI {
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
				writeConfigFile(t, boardConfigFile(c.location.HubPath, "gate"), gateConfigWithTwoTiers())
				return c
			},
			args: []string{"--rework"}, wantExit: 1, wantFindings: []string{"rework-first-card", "test-tier-unstated"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			c := tt.build(t, t.TempDir())

			var out bytes.Buffer
			if exitCode := clihelp.Execute(c.validatePlanCmd(), &out, tt.args); exitCode != tt.wantExit {
				t.Fatalf("exit code = %d; want %d (output: %q)", exitCode, tt.wantExit, out.String())
			}
			for _, want := range tt.wantErr {
				envelope.RequireErr(t, out.String(), want)
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output = %q; want it to carry %q", out.String(), want)
				}
			}
			for _, notWant := range tt.notWantOut {
				if strings.Contains(out.String(), notWant) {
					t.Errorf("output = %q; want no %q", out.String(), notWant)
				}
			}
			if !tt.checkEnvelope && len(tt.wantFindings) == 0 {
				return
			}
			env := envelope.Decode(t, out.String())
			if tt.checkEnvelope && env.OK != tt.wantOK {
				t.Errorf("envelope ok = %v; want %v", env.OK, tt.wantOK)
			}
			findings, hasFindings := env.Raw["findings"]
			if wantKey := len(tt.wantFindings) > 0; hasFindings != wantKey {
				t.Errorf("envelope findings key present = %v; want %v (envelope: %v)", hasFindings, wantKey, env)
			}
			for _, want := range tt.wantFindings {
				if !envelopeContains(findings, want) {
					t.Errorf("envelope findings does not mention %q; got: %v", want, env)
				}
			}
		})
	}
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
// It returns a *loomCLI wired only with DescriptionPath, naming that file.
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
	const termed = "# Title\n\nRun lym.\n\n## Merge danger\n\n**Door:** two-way\n**Blast radius:** loom\n"
	tests := []struct {
		name    string
		content string
		// forbidLym makes the forbidden-terms read answer the term lym and termsErr.
		forbidLym bool
		termsErr  error
		wantExit  int
		// wantOut are substrings the output carries.
		wantOut []string
		// checkEnvelope asserts the envelope's ok value,
		// and the description path on success or a findings key on failure.
		checkEnvelope bool
	}{
		{name: "Clean", content: "# Title\n\nbody\n\n## Merge danger\n\n**Door:** two-way\n**Blast radius:** loom\n", checkEnvelope: true},
		{name: "Findings_ForbiddenTerm", content: termed, forbidLym: true, wantExit: 1, wantOut: []string{"forbidden-term: line 3"}},
		{
			name: "UnreadableForbiddenTerms", content: termed, forbidLym: true, termsErr: errors.New("bad yaml"), wantExit: 1,
			wantOut: []string{"loom: read the landing config: bad yaml", "way forward: fix landing.yaml with lym config landing from the prime, then run lym loom validate-description again"},
		},
		{name: "Findings_CoAuthoredBy", content: "# Title\n\nbody\n\nCo-Authored-By: X <x@y>\n", wantExit: 1, wantOut: []string{"Co-Authored-By"}, checkEnvelope: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := descriptionFixture(t, t.TempDir(), tt.content)
			if tt.forbidLym {
				c.env.DescriptionTerms = func() ([]*regexp.Regexp, error) {
					return []*regexp.Regexp{regexp.MustCompile(`\blym\b`)}, tt.termsErr
				}
			}

			var out bytes.Buffer
			if exitCode := clihelp.Execute(c.validateDescriptionCmd(), &out, nil); exitCode != tt.wantExit {
				t.Errorf("exit code = %d; want %d (output: %q)", exitCode, tt.wantExit, out.String())
			}
			for _, want := range tt.wantOut {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output = %q; want it to carry %q", out.String(), want)
				}
			}
			if !tt.checkEnvelope {
				return
			}
			env := envelope.Decode(t, out.String())
			if wantOK := tt.wantExit == 0; env.OK != wantOK {
				t.Errorf("envelope ok = %v; want %v", env.OK, wantOK)
			}
			if tt.wantExit == 0 {
				if got, _ := env.Raw["description"].(string); got != c.env.DescriptionPath {
					t.Errorf("envelope description = %q; want %q", got, c.env.DescriptionPath)
				}
			} else if _, has := env.Raw["findings"]; !has {
				t.Errorf("envelope has no findings key: %v", env)
			}
		})
	}
}
