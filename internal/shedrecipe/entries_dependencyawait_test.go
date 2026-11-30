// entries_dependencyawait_test.go covers how dependencyAwaitEntry refuses a phase when built.
// It also covers the aligned-tip seam it wires, over a merge record that is no longer readable.
// It covers the re-align cap, landing-commit line, plan gate and re-align fixer seams the after-plan row reads.

package shedrecipe

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/planindex"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/shedfake"
	"github.com/Knatte18/loomyard/internal/testkit/stencilkit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"gopkg.in/yaml.v3"
)

// filledRealignSeams returns the re-align seams filled over env, with a snapshots directory and the told landing commits.
func filledRealignSeams(env Env, snapshotsDir string, landingCommits func(from, to string, slugs []string) (map[string][]string, error)) loomshed.DependencyAwaitDeps {
	deps := loomshed.DependencyAwaitDeps{SnapshotsDir: snapshotsDir, LandingCommits: landingCommits}
	fillRealignSeams("DependencyAwait", RowIdentity{Name: "Dependency-Await"}, Config{}, env, &deps)
	return deps
}

// TestDependencyAwaitEntry_RealignFixer covers the re-align fixer seam:
// the range starting at the merge record's task base, the findings and entries crossing between the two packages,
// and each refusal naming what it lacks.
func TestDependencyAwaitEntry_RealignFixer(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	noCommits := func(string, string, []string) (map[string][]string, error) { return nil, nil }
	request := loomshed.RealignRequest{
		Findings:     []loomshed.PlanGateFinding{{ID: "F1", Card: "01-first-card", Text: "glyph-not-found[blocking]: y"}},
		Dependencies: []string{"dep-a"},
		MergedTip:    "merged-tip",
	}

	t.Run("the fixer is told the range and the findings, and its entries come back", func(t *testing.T) {
		t.Parallel()
		env := dependencyAwaitTestEnv(t)
		if err := landingshed.WriteMergeRecord(env.Landing.MergeRecordPath, landingshed.MergeRecord{TaskBase: "task-base", MergedTip: "merged-tip"}); err != nil {
			t.Fatal(err)
		}
		var values map[string]string
		env.Landing.FixerSeats = &shedfake.SeatRunner{RunFn: func(table seatengine.Table) (seatengine.Result, error) {
			values = table.Values
			report := "entries:\n  - {title: T, decision: D, rationale: R, cards: [first-card], findings: [F1]}\n"
			err := os.WriteFile(table.Chair().Outputs[0], []byte(report), 0o644)
			return seatengine.Result{Chair: shuttleengine.Result{Outcome: shuttleengine.OutcomeDone}}, err
		}}
		env.Landing.RowEntry = func(string) (int, error) { return 1, nil }
		env.Landing.RecordsDir = t.TempDir()
		env.Landing.StencilsDir = t.TempDir()
		stencilkit.SeedInto(t, env.Landing.StencilsDir)
		env.Landing.DecisionRecordPath = "/x/decision-record.md"
		env.Landing.Slug = "slug"
		env.Landing.Config = landingshed.Config{Fixer: "claude:opus[effort=high]", FixerTimeoutMin: 9}
		env.Landing.Registry = modelspec.Registry{}
		var from, to string
		deps := filledRealignSeams(env, t.TempDir(), func(gotFrom, gotTo string, _ []string) (map[string][]string, error) {
			from, to = gotFrom, gotTo
			return map[string][]string{"dep-a": {"abc1234"}}, nil
		})

		proposal, err := deps.Realign(context.Background(), request)

		if err != nil || proposal.Failure != "" || proposal.Halt != "" {
			t.Fatalf("Realign() = %+v, %v; want a report", proposal, err)
		}
		if from != "task-base" || to != "merged-tip" || values["from_tip"] != "task-base" || values["landing_commits"] != "dep-a: abc1234" {
			t.Errorf("range %s..%s, prompt values from_tip %q, landing_commits %q; want task-base..merged-tip and dep-a: abc1234",
				from, to, values["from_tip"], values["landing_commits"])
		}
		wantEntries := []loomshed.RealignEntry{{Title: "T", Decision: "D", Rationale: "R", Cards: []string{"first-card"}, Findings: []string{"F1"}}}
		if !reflect.DeepEqual(proposal.Entries, wantEntries) {
			t.Errorf("entries = %+v; want %+v", proposal.Entries, wantEntries)
		}
		data, err := os.ReadFile(filepath.Join(env.Landing.ScratchDir, "Dependency-Await-ahead-align-findings.yaml"))
		var written struct {
			Findings []landingshed.RealignFinding `yaml:"findings"`
		}
		wantFindings := []landingshed.RealignFinding{{ID: "F1", Card: "01-first-card", Text: "glyph-not-found[blocking]: y"}}
		if err != nil || yaml.Unmarshal(data, &written) != nil || !reflect.DeepEqual(written.Findings, wantFindings) {
			t.Errorf("findings file = %q, %v; want %+v", data, err, wantFindings)
		}
	})

	for _, tt := range []struct {
		name string
		// record is the merge record to write; nil writes none.
		record         *landingshed.MergeRecord
		snapshotsDir   bool
		landingCommits func(from, to string, slugs []string) (map[string][]string, error)
		want           []string
	}{
		{name: "no merge record", snapshotsDir: true, landingCommits: noCommits, want: []string{"holds no task base", "way forward", "lym loom goto --to Plan-Write"}},
		{name: "a merge record with no task base", record: &landingshed.MergeRecord{MergedTip: "merged-tip"}, snapshotsDir: true, landingCommits: noCommits, want: []string{"holds no task base", "way forward"}},
		{name: "no snapshots directory", landingCommits: noCommits, want: []string{"Env.DependencyAwait.SnapshotsDir must not be empty"}},
		{name: "no landing commits seam", snapshotsDir: true, want: []string{"Env.DependencyAwait.LandingCommits must not be nil"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := dependencyAwaitTestEnv(t)
			if tt.record != nil {
				if err := landingshed.WriteMergeRecord(env.Landing.MergeRecordPath, *tt.record); err != nil {
					t.Fatal(err)
				}
				tt.want = append(slices.Clone(tt.want), env.Landing.MergeRecordPath)
			}
			snapshotsDir := ""
			if tt.snapshotsDir {
				snapshotsDir = t.TempDir()
			}

			_, err := filledRealignSeams(env, snapshotsDir, tt.landingCommits).Realign(context.Background(), request)

			for _, want := range tt.want {
				assertErrContains(t, err, want)
			}
		})
	}
}

// formatChecksPlanIndex is a planindex.Index whose ValidateFormat answers the plan-format checks, each blocking.
// It runs no resolve pass, so a language-none plan gets the findings a code index would give it;
// any other method panics.
type formatChecksPlanIndex struct{ planindex.Index }

func (formatChecksPlanIndex) ValidateFormat(plan *planparser.Plan, worktreeRoot string, _ []planparser.Card) ([]planindex.Finding, error) {
	var findings []planindex.Finding
	for _, v := range planparser.ValidateFormat(plan, worktreeRoot) {
		findings = append(findings, planindex.Finding{Check: v.Check, Card: v.Card, Detail: v.Detail, Severity: planindex.SeverityBlocking, Ref: v.Ref})
	}
	return findings, nil
}

// TestDependencyAwaitEntry_PlanGate covers the plan gate seam: the snapshot exemption set aside, and a nil index refused.
func TestDependencyAwaitEntry_PlanGate(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	t.Run("a file only a dependency's snapshot plan creates is found missing", func(t *testing.T) {
		t.Parallel()
		env := dependencyAwaitTestEnv(t)
		env.PlanIndex = formatChecksPlanIndex{}
		env.VerifyMergeBase = nil
		const created = "internal/dep/new.go"
		plan := func(label string) plankit.Plan {
			return plankit.Plan{Language: "none", Framing: "Framing.", Cards: []plankit.Card{{
				Number: 1, Slug: "only", Summary: "the only card", Intent: "the only card.",
				Groups: []plankit.Group{{Label: label, Targets: []string{created}}},
			}}}
		}
		plankit.Write(t, planparser.PlanDir(env.AnchorPath), plan("Edit"))
		plankit.Write(t, loomengine.AheadSnapshotPlanDir(loomengine.AheadSnapshotDir(loomengine.AheadSnapshotsAt(env.AnchorPath), "dep")), plan("Create"))
		err := loomshed.UpdatePlanAhead(loomengine.PlanAheadRecordAt(env.AnchorPath), loomengine.PlanAheadRecordLockAt(env.AnchorPath), func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) {
			return loomshed.PlanAheadRecord{Verdict: loomshed.AheadVerdictAhead, Dependencies: []loomshed.PlanAheadDependency{{Slug: "dep"}}}, nil
		})
		if err != nil {
			t.Fatalf("write the plan-ahead record: %v", err)
		}

		findings, err := filledRealignSeams(env, "", nil).PlanGate()

		missing := slices.ContainsFunc(findings, func(f loomshed.PlanGateFinding) bool {
			return strings.HasPrefix(f.Text, "path-missing") && strings.Contains(f.Text, created)
		})
		if err != nil || !missing {
			t.Errorf("PlanGate() = %+v, %v; want path-missing for %s", findings, err, created)
		}
	})

	t.Run("a nil plan index", func(t *testing.T) {
		t.Parallel()
		env := dependencyAwaitTestEnv(t)
		env.PlanIndex = nil

		_, err := filledRealignSeams(env, "", nil).PlanGate()

		assertErrContains(t, err, "Env.PlanIndex must not be nil")
	})
}

// dependencyAwaitTestEnv returns a filled Env with a landing env.
func dependencyAwaitTestEnv(t *testing.T) Env {
	t.Helper()
	env := newTestEnv(t)
	env.Landing = validLandingDeps(t)
	return env
}

// TestDependencyAwaitEntry covers the refusal of an unknown and of a missing phase.
func TestDependencyAwaitEntry(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name string
		cfg  Config
		want []string
	}{
		{"UnknownPhase", Config{"phase": "during-plan"}, []string{"way forward: set it to", `"before-plan"`, `"after-plan"`}},
		{"MissingPhase", Config{}, []string{`config key "phase" is required`}},
		{"MalformedCapSetting", Config{"phase": "after-plan", realignCapSettingKey: "realign_cap"}, []string{`config key "realign_cap_setting" value "realign_cap" is not a module.key setting reference`}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := dependencyAwaitEntry(RowIdentity{Name: "Dependency-Await"}, tt.cfg, dependencyAwaitTestEnv(t))
			for _, want := range tt.want {
				assertErrContains(t, err, want)
			}
		})
	}
}

// TestDependencyAwaitEntry_RealignCap covers the re-align cap the after-plan row reads at call time:
// the setting's value, a row naming no setting, and a value below 1, each refusal naming its way forward.
func TestDependencyAwaitEntry_RealignCap(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const setting = "tapestry.plan_ahead.realign_cap"
	for _, tt := range []struct {
		name    string
		cfg     Config
		value   any
		want    int
		wantErr []string
	}{
		{name: "TheSettingsValue", cfg: Config{realignCapSettingKey: setting}, value: 8, want: 8},
		{name: "NoSettingNamed", cfg: Config{}, wantErr: []string{`config key "realign_cap_setting" names no setting`, "way forward"}},
		{name: "Zero", cfg: Config{realignCapSettingKey: setting}, value: 0, wantErr: []string{"tapestry.plan_ahead.realign_cap holds 0", `"lym config tapestry --set plan_ahead.realign_cap=<cards>"`}},
		{name: "NotANumber", cfg: Config{realignCapSettingKey: setting}, value: "many", wantErr: []string{"holds many, want a whole number of cards"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := dependencyAwaitTestEnv(t)
			env.Setting = func(module, key string) (any, error) {
				if module+"."+key != setting {
					return nil, fmt.Errorf("no setting %s.%s", module, key)
				}
				return tt.value, nil
			}

			cap, key, err := realignCap("DependencyAwait", RowIdentity{Name: "Dependency-Await"}, tt.cfg, env)

			if tt.wantErr != nil {
				for _, want := range tt.wantErr {
					assertErrContains(t, err, want)
				}
				return
			}
			if err != nil || cap != tt.want || key != setting {
				t.Errorf("realignCap() = %d, %q, %v; want %d, %q", cap, key, err, tt.want, setting)
			}
		})
	}
}

// TestRenderLandingCommits covers the line the fixer reads: each dependency in slug order, one with none named so.
func TestRenderLandingCommits(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	got := renderLandingCommits([]string{"dep-b", "dep-a"}, map[string][]string{"dep-a": {"abc1234", "def5678"}})
	if want := "dep-a: abc1234, def5678; dep-b: none in the range"; got != want {
		t.Errorf("renderLandingCommits() = %q; want %q", got, want)
	}
}

// TestDependencyAwaitEntry_WritesTheMergeRecordAnew covers a row re-entered after its merged-tip mark.
// A merge record that is gone or does not decode is written anew, and the row settles.
func TestDependencyAwaitEntry_WritesTheMergeRecordAnew(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	for _, tt := range []struct {
		name string
		// damaged is the content of the merge record, which is absent when empty.
		damaged string
	}{
		{name: "AbsentRecord"},
		{name: "UndecodableRecord", damaged: "merged_tip: ["},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := dependencyAwaitTestEnv(t)
			if tt.damaged != "" {
				if err := os.WriteFile(env.Landing.MergeRecordPath, []byte(tt.damaged), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			err := loomshed.UpdatePlanAhead(env.DependencyAwait.RecordPath, env.DependencyAwait.RecordLockPath, func(loomshed.PlanAheadRecord, bool) (loomshed.PlanAheadRecord, error) {
				return loomshed.PlanAheadRecord{Verdict: loomshed.AheadVerdictWait, MergedTip: "tip"}, nil
			})
			if err != nil {
				t.Fatalf("seed the plan-ahead record: %v", err)
			}
			producer, err := dependencyAwaitEntry(RowIdentity{Name: "Ahead-Await"}, Config{"phase": "before-plan"}, env)
			if err != nil {
				t.Fatalf("dependencyAwaitEntry() error = %v", err)
			}

			outcome, _, err := producer.Call(context.Background())

			if err != nil || outcome != shedengine.Done {
				t.Fatalf("Call() = %v, %v; want Done", outcome, err)
			}
			got, found, err := landingshed.ReadMergeRecord(env.Landing.MergeRecordPath)
			want := landingshed.MergeRecord{ParentBranch: "fixture-parent", MergedTip: "tip", AlignedTip: "tip"}
			if err != nil || !found || !reflect.DeepEqual(got, want) {
				t.Errorf("ReadMergeRecord() = %+v, %v, %v; want %+v", got, found, err, want)
			}
		})
	}
}
