package shedrecipe

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/partsparser"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// gateCapableEntries lists every gate-capable Constructor with a Config that is otherwise valid, for the leftover-key rejection.
func gateCapableEntries() map[string]Constructor {
	return map[string]Constructor{
		"DiscussionWrite": discussionWriteEntry,
		"PlanWrite":       planWriteEntry,
		"PartsWrite":      partsWriteEntry,
		"PartsPlanWrite":  partsPlanWriteEntry,
		"Describe":        describeEntry,
		"DarnWrite":       darnWriteEntry,
		"Weaver":          weaverEntry,
	}
}

// gateSpecCase is one input of the gate vocabulary table: a gate configuration and Env, and what resolving them yields.
type gateSpecCase struct {
	name string
	cfg  Config
	// env builds the Env; nil is newTestEnv.
	env  func(t *testing.T) Env
	edit func(t *testing.T, env *Env)
	// entry, when set, is the Constructor built in place of a resolve.
	entry Constructor
	// engine, when set, resolves rowName as a row of that engine; rowName alone defaults to "Row".
	engine, rowName string
	// refusal lists what the error holds; a case with none resolves and is judged by check.
	refusal []string
	check   func(t *testing.T, env Env, spec shuttleengine.GateSpec)
}

// gateSpecResult runs the spec's first gate.
func gateSpecResult(t *testing.T, spec shuttleengine.GateSpec) shuttleengine.GateResult {
	t.Helper()
	result, err := spec[0].Gate()
	if err != nil {
		t.Fatalf("Gate() error = %v; want nil", err)
	}
	return result
}

// writeGateInput writes content to path, creating its directory.
func writeGateInput(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("MkdirAll(%q) error = %v", filepath.Dir(path), err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("WriteFile(%q) error = %v", path, err)
	}
}

// validGateCases is one accepted entry per vocabulary name.
func validGateCases() []gateSpecCase {
	var cases []gateSpecCase
	for _, name := range []string{"clean", "discussion", "plan", "parts", "description", "followup", "drift", "expectation", "judgement", "red-first"} {
		cases = append(cases, gateSpecCase{
			name: "valid " + name,
			cfg:  gatesCfg(name, 4),
			env:  reworkTestEnv,
			edit: func(t *testing.T, env *Env) {
				env.DescriptionPath = filepath.Join(t.TempDir(), "summary.md")
				env.Setting = partsMaxSetting(6)
			},
			check: func(t *testing.T, _ Env, spec shuttleengine.GateSpec) {
				if len(spec) != 1 || spec[0].Gate == nil || spec[0].Name != name || spec[0].Attempts != 4 || spec[0].PassOnCap {
					t.Fatalf("spec = %+v; want one entry with closure set, Name %q, Attempts 4, PassOnCap false", spec, name)
				}
				// Only the red-first gate holds the run on a refusal its writer may not lift, so only it carries a Final.
				isRedFirst := name == "red-first"
				if spec[0].MayHold != isRedFirst || (spec[0].Final != nil) != isRedFirst || (!isRedFirst && spec[0].Expired != nil) {
					t.Errorf("MayHold = %v, Final set = %v, Expired set = %v; want MayHold and Final %v", spec[0].MayHold, spec[0].Final != nil, spec[0].Expired != nil, isRedFirst)
				}
			},
		})
	}
	return cases
}

// gateEnvCases covers what each gate's closure is handed from the Env.
func gateEnvCases() []gateSpecCase {
	var cases []gateSpecCase

	// The plan gate checks a symbol Rename against the env's rename tools, so a site passing a zero PlanContext fails here.
	for _, tt := range []struct {
		name  string
		tools []string
		want  bool
	}{
		{"no rename tool", nil, true},
		{"a rename tool", []string{"gopls rename"}, false},
	} {
		cases = append(cases, gateSpecCase{
			name: "plan with " + tt.name,
			cfg:  gatesCfg("plan", 4),
			env:  reworkTestEnv,
			edit: func(t *testing.T, env *Env) {
				env.PlanIndex = noFindingsPlanIndex{}
				env.RenameTools = tt.tools
				plankit.Write(t, planparser.PlanDir(env.AnchorPath), symbolRenamePlan())
			},
			check: func(t *testing.T, _ Env, spec shuttleengine.GateSpec) {
				result := gateSpecResult(t, spec)
				if got := strings.Contains(result.Findings, "rename-tool-missing"); got != tt.want {
					t.Errorf("Gate() = %+v; want rename-tool-missing: %v", result, tt.want)
				}
			},
		})
	}

	// The parts gate judges each part by the language of its own files, and refuses a member of a Go file.
	const record = "# Decision record\n\n## Goal\n\nGoal.\n\n## Scope\n\nScope.\n\n## Decisions\n\n### D1 — first\n\nText.\n\n" +
		"## Constraints\n\nConstraints.\n\n## Auto-mode assumptions\n\nAssumptions.\n\n## Open risks\n\nRisks.\n\n## Acceptance criteria\n\nCriteria.\n"
	const parts = "# Parts: Add widget\n\n## Split note\n\nThe task splits in two.\n\n" +
		"## Part: core\n\n- Decisions: D1\n- Takes in: the request\n- Delivers: the type\n- Exports:\n  - `plan:internal/x/x.ts#Thing`\n- Area:\n  - `internal/x`\n\n" +
		"## Part: wiring\n\n- Decisions: D1\n- Takes in: the type\n- Delivers: the wiring\n- Depends on: core\n- Area:\n  - `internal/y`\n"
	for _, tt := range []struct {
		unit       string
		wantPassed bool
	}{
		{"x.ts", true},
		{"x.go", false},
	} {
		cases = append(cases, gateSpecCase{
			name: "parts exporting a member of " + tt.unit,
			cfg:  gatesCfg("parts", 4),
			env:  reworkTestEnv,
			edit: func(t *testing.T, env *Env) {
				env.Setting = partsMaxSetting(6)
				writeGateInput(t, env.DecisionRecordPath, record)
				writeGateInput(t, partsparser.File(env.AnchorPath), strings.Replace(parts, "x.ts", tt.unit, 1))
			},
			check: func(t *testing.T, _ Env, spec shuttleengine.GateSpec) {
				if result := gateSpecResult(t, spec); result.Passed != tt.wantPassed {
					t.Errorf("Gate() = %+v; want Passed %v", result, tt.wantPassed)
				}
			},
		})
	}

	// The "verify" gate reads the call of the row's own gate key: its name in lower case, else the "gate_key" the row names.
	for _, tt := range []struct {
		name    string
		gateKey string
		want    string
	}{
		{"verify of a row named for its key", "", "code-burler-fix"},
		{"verify of a row naming its key", "custom", "custom"},
	} {
		var asked []string
		cfg := gatesCfg("verify", 3)
		if tt.gateKey != "" {
			cfg["gate_key"] = tt.gateKey
		}
		cases = append(cases, gateSpecCase{
			name:    tt.name,
			cfg:     cfg,
			engine:  "BurlerFix",
			rowName: "Code-Burler-Fix",
			edit: func(_ *testing.T, env *Env) {
				env.VerifyCommand = func(gateKey string) (string, error) {
					asked = append(asked, gateKey)
					return "", nil
				}
			},
			check: func(t *testing.T, _ Env, spec shuttleengine.GateSpec) {
				gateSpecResult(t, spec)
				if len(asked) != 1 || asked[0] != tt.want {
					t.Errorf("VerifyCommand asked for %q; want one ask for %q", asked, tt.want)
				}
			},
		})
	}

	// The followup gate asks for the unfilled note at each arrival, and passes once none waits.
	unfilled := "study-decisions"
	cases = append(cases, gateSpecCase{
		name: "followup until the run has written its note",
		cfg:  gatesCfg("followup", 3),
		edit: func(_ *testing.T, env *Env) { env.UnfilledFollowup = func() (string, error) { return unfilled, nil } },
		check: func(t *testing.T, _ Env, spec shuttleengine.GateSpec) {
			result := gateSpecResult(t, spec)
			if result.Passed || !strings.Contains(result.Findings, `"study-decisions"`) || !strings.Contains(result.Findings, "way forward: write the note's body") {
				t.Errorf("Gate() with an unfilled note = %+v; want a finding that names it and the way forward", result)
			}
			unfilled = ""
			if result := gateSpecResult(t, spec); !result.Passed {
				t.Errorf("Gate() with no unfilled note = %+v; want a pass", result)
			}
		},
	})

	var redFirstAsked []string
	const dropped = "\n### Added after Discussion (parent, 2026-03-04): Keep the cache\n\nDecision: d.\n\nRationale: r.\n"
	const stored = "## Goal\n\ng\n\n## Scope\n\ns\n\n## Decisions\n\nd\n\n## Constraints\n\nc\n\n## Auto-mode assumptions\n\na\n\n## Open risks\n\no\n\n## Acceptance criteria\n\nac\n"
	var history [][]byte

	return append(cases,
		gateSpecCase{
			name:    "red-first renders the call of the row's own gate key",
			cfg:     gatesCfg("red-first", 3),
			engine:  "DarnWrite",
			rowName: "Darn-Write",
			edit: func(_ *testing.T, env *Env) {
				env.RedFirstCommand = func(gateKey string) string {
					redFirstAsked = append(redFirstAsked, gateKey)
					return "exit 0"
				}
			},
			check: func(t *testing.T, _ Env, _ shuttleengine.GateSpec) {
				if len(redFirstAsked) != 1 || redFirstAsked[0] != "darn-write" {
					t.Errorf("RedFirstCommand asked for %q; want one ask for %q", redFirstAsked, "darn-write")
				}
			},
		},
		// The description gate refuses a line the env's forbidden terms match, so a site passing no pattern fails here.
		gateSpecCase{
			name: "description with a forbidden term",
			cfg:  gatesCfg("description", 4),
			env:  reworkTestEnv,
			edit: func(t *testing.T, env *Env) {
				env.DescriptionPath = filepath.Join(t.TempDir(), "summary.md")
				env.DescriptionTerms = func() ([]*regexp.Regexp, error) {
					return []*regexp.Regexp{regexp.MustCompile(`\blym\b`)}, nil
				}
				writeGateInput(t, env.DescriptionPath, "# Title\n\nRun lym.\n\n## Merge danger\n\n**Door:** two-way\n**Blast radius:** loom\n")
			},
			check: func(t *testing.T, _ Env, spec shuttleengine.GateSpec) {
				result := gateSpecResult(t, spec)
				if result.Passed || !strings.Contains(result.Findings, `forbidden-term: line 3 names "lym"`) {
					t.Errorf("Gate() = %+v; want a forbidden-term finding on line 3", result)
				}
			},
		},
		gateSpecCase{
			name: "description whose forbidden terms cannot be read",
			cfg:  gatesCfg("description", 4),
			env:  reworkTestEnv,
			edit: func(t *testing.T, env *Env) {
				env.DescriptionPath = filepath.Join(t.TempDir(), "summary.md")
				env.DescriptionTerms = func() ([]*regexp.Regexp, error) { return nil, errors.New("bad yaml") }
			},
			refusal: []string{"element 0", "bad yaml"},
		},
		// A RecordWrite record row builds the "discussion" gate without the citation checks:
		// it needs neither the index, the worktree root nor the relevant path, and still fails on an entry the record dropped.
		gateSpecCase{
			name: "discussion of a RecordWrite record",
			cfg:  gatesCfg("discussion", 4),
			edit: func(t *testing.T, env *Env) {
				writeGateInput(t, env.DecisionRecordPath, stored)
				writeGateInput(t, env.SupportLogPath, "support log")
				env.PlanIndex = nil
				env.WorktreeRoot = ""
				env.RelevantPath = ""
				env.RecordEngine = "RecordWrite"
				env.DiscussionHistory = func() ([][]byte, error) { return history, nil }
			},
			check: func(t *testing.T, _ Env, spec shuttleengine.GateSpec) {
				history = [][]byte{[]byte(stored + dropped)}
				if result := gateSpecResult(t, spec); result.Passed || !strings.Contains(result.Findings, "### Added after Discussion (parent, 2026-03-04): Keep the cache") {
					t.Errorf("Gate() with a dropped entry = %+v; want a failure naming the heading", result)
				}
				history = nil
				if result := gateSpecResult(t, spec); !result.Passed {
					t.Errorf("Gate() with an empty history = %+v; want a pass", result)
				}
			},
		},
		// The DiscussionWrite form of the "discussion" gate checks the relevant list, so a missing path fails at resolve time.
		gateSpecCase{
			name:    "discussion without a relevant path",
			cfg:     gatesCfg("discussion", 4),
			edit:    func(_ *testing.T, env *Env) { env.RelevantPath = "" },
			refusal: []string{"RelevantPath"},
		},
	)
}

// gateListCases covers the list as a whole: absence, order, the optional keys and an off entry.
func gateListCases() []gateSpecCase {
	return []gateSpecCase{
		{
			name: "absent key is ungated",
			cfg:  Config{},
			check: func(t *testing.T, _ Env, spec shuttleengine.GateSpec) {
				if len(spec) != 0 {
					t.Errorf("spec = %+v; want the empty GateSpec", spec)
				}
			},
		},
		{
			name: "list order and pass-on-cap",
			cfg: Config{"gates": []any{
				map[string]any{"name": "plan", "attempts": 2},
				map[string]any{"name": "discussion", "attempts": 1, "pass_on_cap": true},
			}},
			check: func(t *testing.T, _ Env, spec shuttleengine.GateSpec) {
				if len(spec) != 2 || spec[0].Name != "plan" || spec[1].Name != "discussion" || spec[0].PassOnCap || !spec[1].PassOnCap {
					t.Errorf("spec = %+v; want plan then discussion, PassOnCap false then true", spec)
				}
			},
		},
		{
			name: "zero attempts still resolves",
			cfg:  gatesCfg("plan", 0),
			check: func(t *testing.T, _ Env, spec shuttleengine.GateSpec) {
				if len(spec) != 1 || spec[0].Attempts != 0 || spec[0].Gate == nil {
					t.Errorf("spec = %+v; want one off entry with its closure resolved", spec)
				}
			},
		},
		// An off gate still checks its Env requirements, so a typo fails.
		{
			name:    "zero attempts still checks the Env",
			cfg:     gatesCfg("plan", 0),
			edit:    func(_ *testing.T, env *Env) { env.AnchorPath = "" },
			refusal: []string{"AnchorPath"},
		},
		// newTestEnv tells no VerifyMergeBase, so this also pins that the seam is optional.
		{
			name: "verify without a merge base",
			cfg:  gatesCfg("verify", 3),
			check: func(t *testing.T, _ Env, spec shuttleengine.GateSpec) {
				if len(spec) != 1 || spec[0].Name != "verify" || spec[0].Attempts != 3 || spec[0].Gate == nil || spec[0].PassOnCap {
					t.Errorf("spec = %+v; want one must-pass verify entry with 3 attempts", spec)
				}
			},
		},
	}
}

// refusedGateCases covers each refusal of a gate list or of the Env its gate reads.
func refusedGateCases() []gateSpecCase {
	partsSetting := func(edit func(*Env)) func(*testing.T, *Env) {
		return func(_ *testing.T, env *Env) {
			env.Setting = partsMaxSetting(6)
			edit(env)
		}
	}
	envEdit := func(edit func(*Env)) func(*testing.T, *Env) {
		return func(_ *testing.T, env *Env) { edit(env) }
	}
	cases := []gateSpecCase{
		{name: "EmptyList", cfg: Config{"gates": []any{}}, refusal: []string{"gates"}},
		{name: "NotAList", cfg: Config{"gates": "plan"}, refusal: []string{"gates"}},
		{name: "ElementNotAMap", cfg: Config{"gates": []any{"plan"}}, refusal: []string{"element 0"}},
		{name: "DuplicateName", cfg: Config{"gates": []any{
			map[string]any{"name": "plan", "attempts": 1},
			map[string]any{"name": "plan", "attempts": 2},
		}}, refusal: []string{"element 1", `"plan"`}},
		{name: "NegativeAttempts", cfg: gatesCfg("plan", -1), refusal: []string{"attempts", "-1"}},
		{name: "MissingName", cfg: Config{"gates": []any{map[string]any{"attempts": 1}}}, refusal: []string{"name"}},
		{name: "MissingAttempts", cfg: Config{"gates": []any{map[string]any{"name": "plan"}}}, refusal: []string{"attempts"}},
		{name: "UnknownElementKey", cfg: Config{"gates": []any{map[string]any{"name": "plan", "attempts": 1, "bogus": true}}}, refusal: []string{"bogus"}},
		{name: "UnknownNameNamesElement", cfg: Config{"gates": []any{
			map[string]any{"name": "plan", "attempts": 1},
			map[string]any{"name": "bogus", "attempts": 1},
		}}, refusal: []string{`"gates" element 1`}},
		{name: "BadPassOnCap", cfg: Config{"gates": []any{map[string]any{"name": "plan", "attempts": 1, "pass_on_cap": "yes"}}}, refusal: []string{"pass_on_cap"}},
		{name: "GateKeyNotAString", cfg: Config{"gates": []any{map[string]any{"name": "verify", "attempts": 1}}, "gate_key": 3}, refusal: []string{"gate_key", "gate.gates"}},
		{name: "DiscussionNilHistory", cfg: gatesCfg("discussion", 1), edit: envEdit(func(e *Env) { e.DiscussionHistory = nil }), refusal: []string{"DiscussionHistory"}},
		{name: "LoomDiscussionNilPlanIndex", cfg: gatesCfg("discussion", 1), edit: envEdit(func(e *Env) { e.PlanIndex = nil }), refusal: []string{"PlanIndex"}},
		{name: "LoomDiscussionRelativeWorktreeRoot", cfg: gatesCfg("discussion", 1), edit: envEdit(func(e *Env) { e.WorktreeRoot = "relative/worktree" }), refusal: []string{"WorktreeRoot"}},
		{name: "PlanNilPlanIndex", cfg: gatesCfg("plan", 1), env: reworkTestEnv, edit: envEdit(func(e *Env) { e.PlanIndex = nil }), refusal: []string{"PlanIndex"}},
		{name: "PartsEmptyAnchorPath", cfg: gatesCfg("parts", 1), edit: partsSetting(func(e *Env) { e.AnchorPath = "" }), refusal: []string{"AnchorPath"}},
		{name: "PartsEmptyDecisionRecordPath", cfg: gatesCfg("parts", 1), edit: partsSetting(func(e *Env) { e.DecisionRecordPath = "" }), refusal: []string{"DecisionRecordPath"}},
		{name: "PartsRelativeWorktreeRoot", cfg: gatesCfg("parts", 1), edit: partsSetting(func(e *Env) { e.WorktreeRoot = "relative/worktree" }), refusal: []string{"WorktreeRoot"}},
		{name: "PartsNilSetting", cfg: gatesCfg("parts", 1), refusal: []string{"Setting"}},
		{name: "PartsMaxBelowOne", cfg: gatesCfg("parts", 1), edit: envEdit(func(e *Env) { e.Setting = partsMaxSetting(0) }), refusal: []string{"arras.parts.max"}},
		{name: "DriftNilCaptureCurrent", cfg: gatesCfg("drift", 1), edit: envEdit(func(e *Env) { e.Drift.CaptureCurrent = nil }), refusal: []string{"Drift.CaptureCurrent"}},
		{name: "DriftNilHead", cfg: gatesCfg("drift", 1), edit: envEdit(func(e *Env) { e.Drift.Head = nil }), refusal: []string{"Drift.Head"}},
		{name: "FollowupNilUnfilledFollowup", cfg: gatesCfg("followup", 1), edit: envEdit(func(e *Env) { e.UnfilledFollowup = nil }), refusal: []string{"UnfilledFollowup"}},
		{name: "FixerOnARowThatReadsNone", cfg: Config{"gates": []any{map[string]any{"name": "plan", "attempts": 1, "fixer": "arras.plan.gate_fixer"}}}, refusal: []string{"fixer"}},
	}

	// The rework-plan and parent-review names are unknown names like any other.
	for _, unknown := range []string{"bogus", "rework-plan", "parent-review"} {
		cases = append(cases, gateSpecCase{
			name:    "unknown name " + unknown,
			cfg:     gatesCfg(unknown, 1),
			refusal: []string{unknown, "clean", "discussion", "plan", "parts", "raddle", "description", "followup", "verify", "drift", "expectation", "judgement", "red-first"},
		})
	}
	for i := range cases {
		cases[i].rowName = "TheRow"
		cases[i].refusal = append(cases[i].refusal, "TheRow")
	}

	for _, tt := range []struct {
		field string
		edit  func(*Env)
	}{
		{"WorktreeRoot", func(e *Env) { e.WorktreeRoot = "relative/worktree" }},
		{"VerifyDir", func(e *Env) { e.VerifyDir = "" }},
		{"DecisionRecordPath", func(e *Env) { e.DecisionRecordPath = "relative/decision-record.md" }},
		{"EntryLabels", func(e *Env) { e.EntryLabels = nil }},
		{"RedFirstCommand", func(e *Env) { e.RedFirstCommand = nil }},
	} {
		cases = append(cases, gateSpecCase{name: "red-first requires " + tt.field, cfg: gatesCfg("red-first", 3), edit: envEdit(tt.edit), refusal: []string{tt.field}})
	}
	for _, root := range []string{"", "relative/worktree"} {
		cases = append(cases, gateSpecCase{name: "clean requires an absolute root, not " + root, cfg: gatesCfg("clean", 3), edit: envEdit(func(e *Env) { e.WorktreeRoot = root }), refusal: []string{"WorktreeRoot"}})
	}
	for _, tt := range []struct {
		field string
		edit  func(*Env)
	}{
		{"VerifyCommand", func(e *Env) { e.VerifyCommand = nil }},
		{"WorktreeRoot", func(e *Env) { e.WorktreeRoot = "relative/worktree" }},
		{"VerifyDir", func(e *Env) { e.VerifyDir = "" }},
	} {
		cases = append(cases, gateSpecCase{name: "verify requires " + tt.field, cfg: gatesCfg("verify", 3), edit: envEdit(tt.edit), refusal: []string{tt.field}})
	}

	for _, key := range []string{"gate", "gate_attempts"} {
		for name, entry := range gateCapableEntries() {
			cases = append(cases, gateSpecCase{name: name + " leftover key " + key, cfg: Config{key: "plan"}, env: reworkTestEnv, entry: entry, refusal: []string{key}})
		}
		cfg := minimalFixConfig()
		cfg[key] = "plan"
		cases = append(cases, gateSpecCase{name: "BurlerFix leftover key " + key, cfg: cfg, entry: burlerFixEntry, refusal: []string{key}})
	}
	return cases
}

func TestResolveGateSpec(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	var cases []gateSpecCase
	for _, group := range [][]gateSpecCase{validGateCases(), gateEnvCases(), gateListCases(), refusedGateCases()} {
		cases = append(cases, group...)
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			build := tt.env
			if build == nil {
				build = newTestEnv
			}
			env := build(t)
			if tt.edit != nil {
				tt.edit(t, &env)
			}
			rowName := tt.rowName
			if rowName == "" {
				rowName = "Row"
			}

			var spec shuttleengine.GateSpec
			var err error
			switch {
			case tt.entry != nil:
				_, err = tt.entry(reviewRow(rowName), tt.cfg, env)
			case tt.engine != "":
				spec, err = resolveRowGateSpec(tt.engine, rowName, tt.cfg, env)
			default:
				spec, err = resolveGateSpec(rowName, tt.cfg, env)
			}

			if tt.refusal != nil {
				for _, want := range tt.refusal {
					assertErrContains(t, err, want)
				}
				return
			}
			if err != nil {
				t.Fatalf("resolve error = %v; want nil", err)
			}
			tt.check(t, env, spec)
		})
	}
}
