// entries_dependencyawait.go implements dependencyAwaitEntry, the Constructor for the "DependencyAwait" registry row.
// It also fills the after-plan phase's re-align seams from the drift, landing and plan gate wiring of Env.

package shedrecipe

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/driftengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// The Config keys of a DependencyAwait row.
const (
	// dependencyAwaitPhaseKey names the phase the row runs in.
	dependencyAwaitPhaseKey = "phase"
	// realignCapSettingKey names the setting holding the re-align cap in cards, read by the after-plan phase.
	realignCapSettingKey = "realign_cap_setting"
)

// dependencyAwaitEntry is the Constructor for the "DependencyAwait" registry row.
// Its required "phase" key is loomshed.DependencyAwaitBeforePlan or loomshed.DependencyAwaitAfterPlan.
// Its "realign_cap_setting" key names a module.key setting.
// The after-plan phase reads its re-align cap from that setting at call time.
// The record and its lock must be absolute.
// The Pending, CommittedRecord, CommitRecord and SetAheadOf seams of Env.DependencyAwait must be non-nil.
// The row merges the parent through landingshed.MergeParent over Env.Landing, with the row's name as the producer.
// It sets the aligned tip in Env.Landing's merge record, writing that record anew when it is absent or does not decode.
// The after-plan phase's seams are filled here and check what they read when called:
// The re-capture runs driftengine.Recapture over Env.Drift.
// The plan gate runs over Env.AnchorPath, Env.WorktreeRoot and Env.PlanIndex with the snapshot exemption set aside.
// The re-align fixer runs landingshed.RunAheadAlign over Env.Landing.
// It returns loomshed.NewDependencyAwait over those deps.
func dependencyAwaitEntry(row RowIdentity, cfg Config, env Env) (shedengine.ShedProducer, error) {
	const entry = "DependencyAwait"
	if err := configRejectUnknown(cfg, dependencyAwaitPhaseKey, realignCapSettingKey); err != nil {
		return nil, err
	}
	phase, err := configString(cfg, dependencyAwaitPhaseKey, true)
	if err != nil {
		return nil, fmt.Errorf("shedrecipe: %s: row %q: %w", entry, row.Name, err)
	}
	if phase != loomshed.DependencyAwaitBeforePlan && phase != loomshed.DependencyAwaitAfterPlan {
		return nil, fmt.Errorf("shedrecipe: %s: row %q: config key %q is %q; way forward: set it to %q or %q",
			entry, row.Name, dependencyAwaitPhaseKey, phase, loomshed.DependencyAwaitBeforePlan, loomshed.DependencyAwaitAfterPlan)
	}
	if _, _, err := settingRef(entry, row, cfg, realignCapSettingKey, env); err != nil {
		return nil, err
	}
	deps := env.DependencyAwait
	for _, path := range []struct{ field, value string }{
		{"DependencyAwait.RecordPath", deps.RecordPath},
		{"DependencyAwait.RecordLockPath", deps.RecordLockPath},
		{"Landing.MergeRecordPath", env.Landing.MergeRecordPath},
	} {
		if err := requireAbsRoot(entry, path.field, path.value); err != nil {
			return nil, err
		}
	}
	for _, seam := range []struct {
		field string
		value any
	}{
		{"DependencyAwait.Pending", deps.Pending},
		{"DependencyAwait.CommittedRecord", deps.CommittedRecord},
		{"DependencyAwait.CommitRecord", deps.CommitRecord},
		{"DependencyAwait.SetAheadOf", deps.SetAheadOf},
	} {
		if err := requireSeam(entry, seam.field, seam.value); err != nil {
			return nil, err
		}
	}

	landing := env.Landing
	deps.MergeParent = func(ctx context.Context) (string, string, error) {
		return landingshed.MergeParent(ctx, landing, row.Name)
	}
	deps.AlignTip = func(tip string) error {
		// The merged-tip mark is committed and the merge record is not, so the record can be lost under the mark.
		// A record that does not decode is replaced as a lost one is, since no later pass could read it either.
		// Any other read error is returned: the record may be sound, and replacing it would drop its task base.
		_, found, err := landingshed.ReadMergeRecord(landing.MergeRecordPath)
		if err != nil && !errors.Is(err, landingshed.ErrMergeRecordUndecodable) {
			return err
		}
		if err != nil || !found {
			return landingshed.WriteMergeRecord(landing.MergeRecordPath, landingshed.MergeRecord{ParentBranch: landing.ParentBranch, MergedTip: tip, AlignedTip: tip})
		}
		return landingshed.SetAlignedTip(landing.MergeRecordPath, tip)
	}
	if phase == loomshed.DependencyAwaitAfterPlan {
		fillRealignSeams(entry, row, cfg, env, &deps)
	}
	return loomshed.NewDependencyAwait(row.Name, phase, deps), nil
}

// fillRealignSeams fills the re-capture, plan gate, re-align fixer and re-align cap seams of an after-plan row.
// Each seam checks the Env fields it reads when called, so a row that never re-aligns needs none of them.
func fillRealignSeams(entry string, row RowIdentity, cfg Config, env Env, deps *loomshed.DependencyAwaitDeps) {
	landing := env.Landing
	landingCommits := deps.LandingCommits
	snapshotsDir := deps.SnapshotsDir
	deps.Recapture = func(ctx context.Context, tip string) (string, error) {
		return driftengine.Recapture(ctx, row.Name, driftDepsFrom(env), tip)
	}
	deps.PlanGate = func() ([]loomshed.PlanGateFinding, error) {
		for _, path := range []struct{ field, value string }{{"AnchorPath", env.AnchorPath}, {"WorktreeRoot", env.WorktreeRoot}} {
			if err := requireAbsRoot(entry, path.field, path.value); err != nil {
				return nil, err
			}
		}
		if err := requireSeam(entry, "PlanIndex", env.PlanIndex); err != nil {
			return nil, err
		}
		pc := planContextOf(env)
		pc.SkipAheadSnapshots = true
		return loomshed.PlanGateFindings(env.AnchorPath, env.WorktreeRoot, env.PlanIndex, pc)
	}
	deps.RealignCap = func() (int, string, error) { return realignCap(entry, row, cfg, env) }
	deps.Realign = func(ctx context.Context, request loomshed.RealignRequest) (loomshed.RealignProposal, error) {
		if err := requireAbsRoot(entry, "DependencyAwait.SnapshotsDir", snapshotsDir); err != nil {
			return loomshed.RealignProposal{}, err
		}
		if err := requireSeam(entry, "DependencyAwait.LandingCommits", landingCommits); err != nil {
			return loomshed.RealignProposal{}, err
		}
		merge, found, err := landingshed.ReadMergeRecord(landing.MergeRecordPath)
		if err != nil {
			return loomshed.RealignProposal{}, err
		}
		if !found || merge.TaskBase == "" {
			return loomshed.RealignProposal{}, fmt.Errorf("shedrecipe: %s: row %q: the merge record %s holds no task base, so the range of what the dependencies landed has no start; "+
				"way forward: \"lym loom goto --to %s\", then \"lym loom resume\", which writes the plan anew against the merged tree",
				entry, row.Name, landing.MergeRecordPath, loomshed.NamePlanWrite)
		}
		from := merge.TaskBase
		commits, err := landingCommits(from, request.MergedTip, request.Dependencies)
		if err != nil {
			return loomshed.RealignProposal{}, fmt.Errorf("shedrecipe: %s: row %q: read the dependencies' landing commits: %w", entry, row.Name, err)
		}
		findings := make([]landingshed.RealignFinding, len(request.Findings))
		for i, finding := range request.Findings {
			findings[i] = landingshed.RealignFinding{ID: finding.ID, Card: finding.Card, Text: finding.Text}
		}
		outcome, err := landingshed.RunAheadAlign(ctx, landing, landingshed.AheadAlignInputs{
			Row:            row.Name,
			SnapshotsDir:   snapshotsDir,
			FromTip:        from,
			MergedTip:      request.MergedTip,
			LandingCommits: renderLandingCommits(request.Dependencies, commits),
			Findings:       findings,
		})
		if err != nil {
			return loomshed.RealignProposal{}, err
		}
		proposal := loomshed.RealignProposal{ReportPath: outcome.ReportPath, Failure: outcome.Failure, Halt: outcome.Halt}
		for _, entry := range outcome.Report.Entries {
			proposal.Entries = append(proposal.Entries, loomshed.RealignEntry{
				Title: entry.Title, Decision: entry.Decision, Rationale: entry.Rationale, Cards: entry.Cards, Findings: entry.Findings,
			})
		}
		return proposal, nil
	}
}

// renderLandingCommits names each dependency's landing commits in slug order, as one line for the fixer's prompt.
// A dependency with none in the range says so.
func renderLandingCommits(slugs []string, commits map[string][]string) string {
	if len(slugs) == 0 {
		return "no dependency is recorded"
	}
	sorted := slices.Sorted(slices.Values(slugs))
	parts := make([]string, len(sorted))
	for i, slug := range sorted {
		shas := commits[slug]
		if len(shas) == 0 {
			parts[i] = slug + ": none in the range"
			continue
		}
		parts[i] = slug + ": " + strings.Join(shas, ", ")
	}
	return strings.Join(parts, "; ")
}

// realignCap returns the re-align cap the row's realign_cap_setting names, and that setting's full name.
// A row that names no setting is refused.
// So are a value that is not a whole number and one below 1.
// Each refusal names its way forward.
func realignCap(entry string, row RowIdentity, cfg Config, env Env) (int, string, error) {
	value, ref, named, err := readSetting(entry, row, cfg, realignCapSettingKey, env)
	if err != nil {
		return 0, "", err
	}
	if !named {
		return 0, "", fmt.Errorf("shedrecipe: %s: row %q: config key %q names no setting; way forward: set %s to a module.key setting reference in the recipe", entry, row.Name, realignCapSettingKey, realignCapSettingKey)
	}
	name := configengine.KeyName(ref.Module, ref.Key)
	cards, whole := 0, false
	switch v := value.(type) {
	case int:
		cards, whole = v, true
	case int64:
		cards, whole = int(v), true
	case float64:
		cards, whole = int(v), v == math.Trunc(v)
	}
	if !whole || cards < 1 {
		return 0, "", fmt.Errorf("shedrecipe: %s: row %q: setting %s holds %v, want a whole number of cards of 1 or more; way forward: run \"lym config %s --set %s=<cards>\" with 1 or more, then \"lym loom resume\"",
			entry, row.Name, name, value, ref.Module, ref.Key)
	}
	return cards, name, nil
}
