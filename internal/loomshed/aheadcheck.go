// aheadcheck.go implements the Ahead-Check producer.
// It decides before any plan is written whether a run plans ahead of its unlanded dependencies or waits for them.
// It holds the plan-ahead record's one parser and the parser and gate of the check session's verdict file.

package loomshed

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"gopkg.in/yaml.v3"
)

// The two plan-ahead verdicts: the run plans ahead of its dependencies, or it waits for them to land.
const (
	AheadVerdictAhead = "ahead"
	AheadVerdictWait  = "wait"
)

// The reasons Go itself records for a dependency on a wait verdict it gives without a check session.
const (
	// AheadReasonNotPlanned is the reason of a dependency whose run no longer counts as planned.
	AheadReasonNotPlanned = "dependency no longer counts as planned"
	// AheadReasonNotApproved is the reason of a dependency whose snapshot plan stayed unapproved past the snapshot wait.
	AheadReasonNotApproved = "snapshot plan not approved"
	// aheadReasonUnparsed leads the reason of a dependency whose snapshot plan still failed to parse past that wait.
	aheadReasonUnparsed = "snapshot plan does not parse"
	// aheadReasonNotJudged is the reason of a dependency the verdict was not judged on, since another one decided it.
	aheadReasonNotJudged = "not judged: another dependency decided the wait"
)

// ErrAheadSnapshotUnreadable marks a dependency whose records branch tip cannot be read, locally or at origin.
// A snapshot seam returns an error wrapping it.
var ErrAheadSnapshotUnreadable = errors.New("loomshed: a dependency's records branch tip cannot be read")

// PlanAheadRecord is the plan-ahead record: whether the run plans ahead of its unlanded dependencies.
// Go writes it, and it is read and rewritten only through ReadPlanAhead and UpdatePlanAhead, which keep unknown keys.
// A record holding no verdict and only FirstYield is a check waiting on an unapproved snapshot plan.
type PlanAheadRecord struct {
	// Dependencies are the unlanded dependencies the verdict covers, each with its snapshot's source tip and reason.
	Dependencies []PlanAheadDependency `json:"dependencies,omitempty"`
	// Verdict is AheadVerdictAhead or AheadVerdictWait, empty before the verdict is taken.
	Verdict string `json:"verdict,omitempty"`
	// FirstYield is when the check first waited on an unapproved snapshot plan; zero when it never waited.
	FirstYield time.Time `json:"first_yield,omitzero"`
	// LastYield is when the check last waited on an unapproved snapshot plan.
	// Each such wait rewrites it, so the record's modification time shows the run is still being called.
	LastYield time.Time `json:"last_yield,omitzero"`
	// Parked is the park mark: the row a run parked at on a pending dependency, empty when it is not parked.
	Parked string `json:"parked,omitempty"`
	// MergedTip is the parent's tip the run merged once its dependencies landed.
	MergedTip string `json:"merged_tip,omitempty"`
	// Realigned marks the re-align step done: the entries proposed at or under the cap are recorded, or none was over it.
	Realigned bool `json:"realigned,omitempty"`
	// RealignedTitles are the titles of the entries the re-align step recorded, committed with those entries.
	RealignedTitles []string `json:"realigned_titles,omitempty"`
	// RealignOverCap is the Stuck reason of re-align entries over the cap.
	RealignOverCap string `json:"realign_over_cap,omitempty"`
	// RealignOverCapStuck is the number of Stucks the row's status history holds once it records the over-cap one.
	// It is zero until a pass first returns that Stuck.
	RealignOverCapStuck int `json:"realign_over_cap_stuck,omitempty"`
	// Merged marks the parent merged into the run's code branch.
	Merged bool `json:"merged,omitempty"`
	// Settled marks a record no later row acts on again.
	Settled bool `json:"settled,omitempty"`
}

// PlanAheadDependency is one unlanded dependency of a plan-ahead record.
type PlanAheadDependency struct {
	// Slug is the dependency's board entry slug.
	Slug string `json:"slug"`
	// SourceTip is the records branch commit its snapshot was read at, empty when none was taken.
	SourceTip string `json:"source_tip,omitempty"`
	// Reason is why the verdict holds for this dependency.
	Reason string `json:"reason,omitempty"`
}

// ReadPlanAhead reads the plan-ahead record at path under the lock at lockPath.
// found is false when no record exists; a key the type does not declare is accepted.
func ReadPlanAhead(path, lockPath string) (record PlanAheadRecord, found bool, err error) {
	return state.ReadJSON[PlanAheadRecord](path, lockPath)
}

// UpdatePlanAhead rewrites the plan-ahead record at path under the lock at lockPath through mutate.
// mutate gets the current record and whether one exists, and every key the type does not declare survives the rewrite.
func UpdatePlanAhead(path, lockPath string, mutate func(record PlanAheadRecord, found bool) (PlanAheadRecord, error)) error {
	return state.UpdateJSON(path, lockPath, mutate)
}

// AheadVerdict is the verdict file the check session writes, in YAML.
type AheadVerdict struct {
	// Verdict is AheadVerdictAhead or AheadVerdictWait.
	Verdict string `yaml:"verdict"`
	// Reasons maps each snapshotted dependency's slug to the session's reason for it.
	Reasons map[string]string `yaml:"reasons"`
}

// ParseAheadVerdict parses a verdict file and checks it against the snapshotted slugs.
// The error lists every problem and names its way forward.
func ParseAheadVerdict(data []byte, slugs []string) (AheadVerdict, error) {
	var verdict AheadVerdict
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(&verdict); err != nil {
		return AheadVerdict{}, fmt.Errorf("the verdict file does not parse: %v; way forward: write it as the mapping the prompt shows, with the keys verdict and reasons only", err)
	}
	var problems []string
	if verdict.Verdict != AheadVerdictAhead && verdict.Verdict != AheadVerdictWait {
		problems = append(problems, fmt.Sprintf("verdict is %q, not %q or %q", verdict.Verdict, AheadVerdictAhead, AheadVerdictWait))
	}
	for _, slug := range slugs {
		if strings.TrimSpace(verdict.Reasons[slug]) == "" {
			problems = append(problems, fmt.Sprintf("dependency %q has no reason", slug))
		}
	}
	for _, slug := range slices.Sorted(maps.Keys(verdict.Reasons)) {
		if !slices.Contains(slugs, slug) {
			problems = append(problems, fmt.Sprintf("dependency %q has no snapshot", slug))
		}
	}
	if len(problems) > 0 {
		return AheadVerdict{}, fmt.Errorf("the verdict file is invalid: %s; way forward: give the verdict %s or %s and one reason for each of %s",
			strings.Join(problems, "; "), AheadVerdictAhead, AheadVerdictWait, strings.Join(slugs, ", "))
	}
	return verdict, nil
}

// snapshotSlugs returns the slugs of the dependency snapshots under snapshotsDir, sorted; an absent directory holds none.
func snapshotSlugs(snapshotsDir string) ([]string, error) {
	entries, err := os.ReadDir(snapshotsDir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("list the snapshots in %s: %w", snapshotsDir, err)
	}
	var slugs []string
	for _, entry := range entries {
		if entry.IsDir() {
			slugs = append(slugs, entry.Name())
		}
	}
	sort.Strings(slugs)
	return slugs, nil
}

// readAheadVerdict reads and parses the verdict file at verdictPath against the snapshots under snapshotsDir.
func readAheadVerdict(verdictPath, snapshotsDir string) (AheadVerdict, error) {
	slugs, err := snapshotSlugs(snapshotsDir)
	if err != nil {
		return AheadVerdict{}, err
	}
	data, err := os.ReadFile(verdictPath)
	if err != nil {
		return AheadVerdict{}, fmt.Errorf("read the verdict file %s: %w", verdictPath, err)
	}
	return ParseAheadVerdict(data, slugs)
}

// NewAheadVerdictGate returns the gate of the check session.
// It passes once the verdict file parses against the snapshots.
// A missing or invalid file fails the gate with the problems as its findings.
func NewAheadVerdictGate(verdictPath, snapshotsDir string) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		slugs, err := snapshotSlugs(snapshotsDir)
		if err != nil {
			return shuttleengine.GateResult{}, err
		}
		data, err := os.ReadFile(verdictPath)
		if errors.Is(err, fs.ErrNotExist) {
			return shuttleengine.GateResult{Findings: fmt.Sprintf("no verdict file is written at %s; way forward: write it as the prompt shows", verdictPath)}, nil
		}
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("read the verdict file %s: %w", verdictPath, err)
		}
		if _, err := ParseAheadVerdict(data, slugs); err != nil {
			return shuttleengine.GateResult{Findings: err.Error()}, nil
		}
		return shuttleengine.GateResult{Passed: true}, nil
	}
}

// AheadDependency is one dependency of the run's board entry as the check reads it.
type AheadDependency struct {
	// Slug is the dependency's board entry slug.
	Slug string
	// Landed reports that the dependency no longer holds the run back: it is done or gone from the board.
	Landed bool
	// Planned reports that the dependency's run stands past its plan's approval and plans ahead of nothing itself.
	Planned bool
}

// AheadSnapshot is a dependency's decision record and plan as its records branch holds them at one tip.
type AheadSnapshot struct {
	// Tip is the records branch commit the files were read at.
	Tip string
	// Record is the decision record's bytes, nil when the branch holds none.
	Record []byte
	// Plan maps each top-level plan file's name to its bytes.
	Plan map[string][]byte
	// Approval is the bytes of the plan's approval record, nil when the branch holds none.
	Approval []byte
	// Settled reports that the run keeps its files as this build does.
	// The run of an earlier build marks its approved plan in the plan itself.
	Settled bool
}

// AheadCheckDeps are the told paths and seams of the Ahead-Check producer.
type AheadCheckDeps struct {
	// RecordPath and RecordLockPath are the plan-ahead record and its lock.
	RecordPath     string
	RecordLockPath string
	// SnapshotsDir is the directory the snapshots are written under, one directory per dependency.
	SnapshotsDir string
	// VerdictPath is the check session's verdict file.
	VerdictPath string
	// Dependencies returns the run's board entry's dependencies.
	Dependencies func() ([]AheadDependency, error)
	// Snapshot reads a dependency's records branch; an unreadable tip is an error wrapping ErrAheadSnapshotUnreadable.
	Snapshot func(slug string) (AheadSnapshot, error)
	// SetAheadOf writes the run's board entry's plan-ahead mark, the slugs it plans or parks ahead of; nil clears it.
	SetAheadOf func(slugs []string) error
	// SnapshotWait returns how long the check waits on an unapproved snapshot plan before it gives the verdict wait.
	SnapshotWait func() (time.Duration, error)
	// Now is the clock; nil takes time.Now.
	Now func() time.Time
}

// aheadCheck is the Ahead-Check producer.
type aheadCheck struct {
	name    string
	session shedengine.ShedProducer
	deps    AheadCheckDeps
}

// NewAheadCheck returns the producer of the Ahead-Check row, identified as name.
// Over a plan-ahead record that holds a verdict, a call clears the plan-ahead mark
// and removes the record, the snapshots and the verdict file.
// A record holding only the first yield's time is kept.
// With every dependency landed it writes no record and is Done.
// A dependency that no longer counts as planned gives the verdict wait at once, with no session.
// A records branch tip it cannot read is Stuck, with the way forward in the reason.
// A snapshot plan that is not approved yields until the snapshot wait has passed since the first yield.
// The verdict is then wait, with the reason snapshot plan not approved,
// or, for a snapshot plan that does not parse, a reason holding the parse error.
// Otherwise session, the check session, judges each unlanded dependency's decision record and plan
// and writes the verdict file.
// Each verdict is written to the record with the snapshots' tips and reasons,
// and the plan-ahead mark is set to the unlanded dependencies.
func NewAheadCheck(name string, session shedengine.ShedProducer, deps AheadCheckDeps) shedengine.ShedProducer {
	return &aheadCheck{name: name, session: session, deps: deps}
}

// Call runs one pass of the check.
func (p *aheadCheck) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	record, err := p.startOver()
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	dependencies, err := p.deps.Dependencies()
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: read the dependencies: %w", p.name, err)
	}
	var unlanded []AheadDependency
	for _, dependency := range dependencies {
		if !dependency.Landed {
			unlanded = append(unlanded, dependency)
		}
	}
	if len(unlanded) == 0 {
		if err := p.removeRecord(); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		return shedengine.Done, shedengine.OutputPointer{}, nil
	}

	if slices.ContainsFunc(unlanded, func(d AheadDependency) bool { return !d.Planned }) {
		reasons := make(map[string]string, len(unlanded))
		for _, dependency := range unlanded {
			reasons[dependency.Slug] = aheadReasonNotJudged
			if !dependency.Planned {
				reasons[dependency.Slug] = AheadReasonNotPlanned
			}
		}
		return p.writeVerdict(AheadVerdictWait, unlanded, nil, reasons)
	}

	tips, unapproved, outcome, pointer, err := p.takeSnapshots(ctx, unlanded)
	if err != nil || outcome != "" {
		return outcome, pointer, err
	}

	if len(unapproved) > 0 {
		return p.awaitApproval(record, unlanded, tips, unapproved)
	}

	outcome, pointer, err = p.session.Call(ctx)
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if outcome != shedengine.Done {
		if err := cancelErr(ctx, p.name); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		return outcome, pointer, nil
	}
	verdict, err := readAheadVerdict(p.deps.VerdictPath, p.deps.SnapshotsDir)
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: %w", p.name, err)
	}
	return p.writeVerdict(verdict.Verdict, unlanded, tips, verdict.Reasons)
}

// startOver clears the mark and then removes a plan-ahead record that holds a verdict.
// The snapshots and the verdict file go with the record.
// The mark goes first, so a failed clear leaves the record for the next call to retry both.
// It returns the record that stands after it: a kept record holding no verdict, or the zero record.
func (p *aheadCheck) startOver() (PlanAheadRecord, error) {
	record, found, err := ReadPlanAhead(p.deps.RecordPath, p.deps.RecordLockPath)
	if err != nil {
		return PlanAheadRecord{}, fmt.Errorf("loomshed: %s: read the plan-ahead record: %w", p.name, err)
	}
	if !found || record.Verdict == "" {
		return record, nil
	}
	if err := p.deps.SetAheadOf(nil); err != nil {
		return PlanAheadRecord{}, fmt.Errorf("loomshed: %s: clear the plan-ahead mark: %w", p.name, err)
	}
	if err := p.removeRecord(); err != nil {
		return PlanAheadRecord{}, err
	}
	return PlanAheadRecord{}, nil
}

// removeRecord removes the plan-ahead record, the snapshots and the verdict file; an absent one is no error.
func (p *aheadCheck) removeRecord() error {
	for _, path := range []string{p.deps.RecordPath, p.deps.VerdictPath} {
		if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("loomshed: %s: remove %s: %w", p.name, path, err)
		}
	}
	if err := os.RemoveAll(p.deps.SnapshotsDir); err != nil {
		return fmt.Errorf("loomshed: %s: remove the snapshots in %s: %w", p.name, p.deps.SnapshotsDir, err)
	}
	return nil
}

// takeSnapshots writes a fresh snapshot of every dependency under the snapshots directory.
// It returns each snapshot's tip by slug, and each slug whose snapshot plan is not approved.
// Such a slug maps to its plan's parse error, nil for a plan that is absent or merely unapproved.
// An unreadable tip comes back as the Stuck outcome and its pointer, with no error.
func (p *aheadCheck) takeSnapshots(ctx context.Context, dependencies []AheadDependency) (tips map[string]string, unapproved map[string]error, outcome shedengine.Outcome, pointer shedengine.OutputPointer, err error) {
	if err := os.RemoveAll(p.deps.SnapshotsDir); err != nil {
		return nil, nil, "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: clear the snapshots in %s: %w", p.name, p.deps.SnapshotsDir, err)
	}
	tips = make(map[string]string, len(dependencies))
	unapproved = map[string]error{}
	for _, dependency := range dependencies {
		snapshot, err := p.deps.Snapshot(dependency.Slug)
		if errors.Is(err, ErrAheadSnapshotUnreadable) {
			if err := cancelErr(ctx, p.name); err != nil {
				return nil, nil, "", shedengine.OutputPointer{}, err
			}
			reason := fmt.Sprintf("the records branch of the dependency %q cannot be read, locally or at origin: %v; "+
				"way forward: run \"lym fabric pull\" in the hub's prime worktree, then \"lym loom resume\"", dependency.Slug, err)
			return nil, nil, shedengine.Stuck, shedengine.OutputPointer{Reason: reason}, nil
		}
		if err != nil {
			return nil, nil, "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: snapshot the dependency %q: %w", p.name, dependency.Slug, err)
		}
		approved, parseErr, err := writeSnapshot(loomengine.AheadSnapshotDir(p.deps.SnapshotsDir, dependency.Slug), snapshot)
		if err != nil {
			return nil, nil, "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: write the snapshot of %q: %w", p.name, dependency.Slug, err)
		}
		tips[dependency.Slug] = snapshot.Tip
		if !approved {
			unapproved[dependency.Slug] = parseErr
		}
	}
	return tips, unapproved, "", shedengine.OutputPointer{}, nil
}

// writeSnapshot writes snapshot's decision record, plan and approval into dir and reports whether its plan is approved.
// A plan that is absent or does not parse is not approved; parseErr is what a plan that does not parse failed on.
func writeSnapshot(dir string, snapshot AheadSnapshot) (approved bool, parseErr, err error) {
	planDir := loomengine.AheadSnapshotPlanDir(dir)
	if err := os.MkdirAll(planDir, 0o755); err != nil {
		return false, nil, err
	}
	if snapshot.Record != nil {
		if err := os.WriteFile(loomengine.AheadSnapshotRecord(dir), snapshot.Record, 0o644); err != nil {
			return false, nil, err
		}
	}
	for name, data := range snapshot.Plan {
		if err := os.WriteFile(filepath.Join(planDir, name), data, 0o644); err != nil {
			return false, nil, err
		}
	}
	if len(snapshot.Plan) == 0 {
		return false, nil, nil
	}
	if snapshot.Approval != nil {
		if err := os.WriteFile(planparser.ApprovalPath(planDir), snapshot.Approval, 0o644); err != nil {
			return false, nil, err
		}
	}
	if !snapshot.Settled {
		if err := planparser.CarryFlag(planDir); err != nil {
			return false, nil, err
		}
	}
	// Only the approval is read, which no plan language changes.
	plan, parseErr := planparser.ParsePlan(langtable.HubWithLanguages, planDir)
	if parseErr != nil {
		return false, parseErr, nil
	}
	return plan.Approved, nil, nil
}

// awaitApproval yields on unapproved snapshot plans until the snapshot wait has passed since the first yield.
// The record keeps that yield's time, and each yield rewrites the record with its own time.
// Once the wait has passed, it gives the verdict wait.
func (p *aheadCheck) awaitApproval(record PlanAheadRecord, dependencies []AheadDependency, tips map[string]string, unapproved map[string]error) (shedengine.Outcome, shedengine.OutputPointer, error) {
	now := p.now()
	if !record.FirstYield.IsZero() {
		wait, err := p.deps.SnapshotWait()
		if err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		if now.Sub(record.FirstYield) >= wait {
			return p.notApproved(dependencies, tips, unapproved)
		}
	}
	err := UpdatePlanAhead(p.deps.RecordPath, p.deps.RecordLockPath, func(current PlanAheadRecord, _ bool) (PlanAheadRecord, error) {
		if current.FirstYield.IsZero() {
			current.FirstYield = now
		}
		current.LastYield = now
		return current, nil
	})
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: record the yield: %w", p.name, err)
	}
	return shedengine.Yield, shedengine.OutputPointer{}, nil
}

// notApproved gives the verdict wait once the snapshot wait has passed on unapproved snapshot plans.
// Each unapproved dependency's reason says its plan is not approved, or does not parse; any other is not judged.
func (p *aheadCheck) notApproved(dependencies []AheadDependency, tips map[string]string, unapproved map[string]error) (shedengine.Outcome, shedengine.OutputPointer, error) {
	reasons := make(map[string]string, len(dependencies))
	for _, dependency := range dependencies {
		reasons[dependency.Slug] = aheadReasonNotJudged
		if parseErr, found := unapproved[dependency.Slug]; found {
			reasons[dependency.Slug] = AheadReasonNotApproved
			if parseErr != nil {
				reasons[dependency.Slug] = fmt.Sprintf("%s: %v", aheadReasonUnparsed, parseErr)
			}
		}
	}
	return p.writeVerdict(AheadVerdictWait, dependencies, tips, reasons)
}

// writeVerdict writes verdict to the plan-ahead record with each dependency's tip and reason.
// It then sets the plan-ahead mark to the dependencies and is Done.
func (p *aheadCheck) writeVerdict(verdict string, dependencies []AheadDependency, tips, reasons map[string]string) (shedengine.Outcome, shedengine.OutputPointer, error) {
	entries := make([]PlanAheadDependency, len(dependencies))
	slugs := make([]string, len(dependencies))
	for i, dependency := range dependencies {
		entries[i] = PlanAheadDependency{Slug: dependency.Slug, SourceTip: tips[dependency.Slug], Reason: reasons[dependency.Slug]}
		slugs[i] = dependency.Slug
	}
	err := UpdatePlanAhead(p.deps.RecordPath, p.deps.RecordLockPath, func(current PlanAheadRecord, _ bool) (PlanAheadRecord, error) {
		current.Dependencies = entries
		current.Verdict = verdict
		return current, nil
	})
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: write the plan-ahead record: %w", p.name, err)
	}
	if err := p.deps.SetAheadOf(slugs); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("loomshed: %s: set the plan-ahead mark: %w", p.name, err)
	}
	return shedengine.Done, shedengine.OutputPointer{Path: p.deps.RecordPath}, nil
}

// now returns the producer's clock reading.
func (p *aheadCheck) now() time.Time {
	if p.deps.Now == nil {
		return time.Now()
	}
	return p.deps.Now()
}
