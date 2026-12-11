// bouncer.go implements Bouncer, the generic review-gate producer.
// It is parametrized only by a rubric stencil name and a report-name convention.
// It never depends on which round producer sits opposite it in a segment.

package shedadapters

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/beamsetting"
	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/reviewbudget"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// bouncerEngineLabel is the short engine label this producer's log lines and error text carry.
const bouncerEngineLabel = "bouncer"

// autonomyCellsKeyName is the full name of the autonomy cell overrides' config key, as the texts name it.
var autonomyCellsKeyName = configengine.KeyName(beamsetting.Module, beamsetting.AutonomyCellsKey)

// autonomyLevelKeyName is the full name of the autonomy level's config key, as the texts name it.
var autonomyLevelKeyName = configengine.KeyName(beamsetting.Module, beamsetting.AutonomyKey)

// amendAllowanceModule is the config module that holds the run-wide amendment allowance.
const amendAllowanceModule = "loom"

// amendAllowanceKeyName is the full name of the amendment allowance's config key, as the escalation texts name it.
var amendAllowanceKeyName = configengine.KeyName(amendAllowanceModule, reviewbudget.RunAmendKey)

// acceptOrContinueOffer closes a cause detail that offers both circling verbs.
// A round only the operator settles has it removed.
const acceptOrContinueOffer = ": accept them, or continue for another round"

// bouncerJudgeRole is the base of the shuttleengine.Spec.Role every judge pass carries.
// It is a constant so the judge spawn and the entry-time probe for a live judge describe the same run.
// It keeps a logged attach attributable to the pass that started it.
// Attach matches on OutputFiles; the role only identifies the pass.
// The judge's specs name the review segment.
const bouncerJudgeRole = "bouncer-judge"

// bouncerSeedRole is the base of the shuttleengine.Spec.Role every seed pass carries.
// It is a constant so the seed spawn and the re-bounce branch's probe for a live seed describe the same run.
// Attach matches on the round and OutputFiles.
// A literal in one place and a constant in the other is how the two silently stop matching.
// The seed's specs name the review segment.
const bouncerSeedRole = "bouncer-seed"

// BouncerModels holds the already-resolved model pair of each pass a Bouncer spawns.
// An empty pair defers to the provider default.
type BouncerModels struct {
	Seed  shuttleengine.ModelChoice
	Judge shuttleengine.ModelChoice
}

// BouncerConfig configures one Bouncer instance.
type BouncerConfig struct {
	// Name is the name of the row the Bouncer runs for.
	// It is a log-field and error-text identity, and the kind of session each spawned session records.
	// It is never compared, parsed, or used for control flow.
	Name string
	// RunDir is the absolute directory the gated round producer writes its reports into.
	// This Bouncer writes its own verdict, ledger and focus files there too.
	RunDir string
	// ArtifactPaths is the subject under review, the thing the rubric is applied to.
	// It is distinct from RunDir/ReportName, which name the round producer's report, a document about the subject.
	// Every entry must be an absolute path.
	// Only the seed pass reads it.
	// The judge reads the round facts, the latest review and the previous ledger, never the artifacts.
	ArtifactPaths []string
	// ReportName renders the round producer's report filename for a given round, resolved
	// relative to RunDir.
	ReportName func(round int) string
	// StencilsDir is the absolute stencils directory this Bouncer reads its prompt templates from.
	// The rubric is read from there too.
	StencilsDir string
	// WorktreeRoot is the absolute repository worktree root holding PATTERN.md, read for the judge's PATTERN directive.
	// Empty means no directive.
	WorktreeRoot string
	// PatternRecordPath is the decision record whose declared PATTERN changes the judge's PATTERN directive renders.
	// Empty renders none.
	PatternRecordPath string
	// SpecsDir is the absolute deployed-specs directory.
	// The rubric's {{.specs_dir}} marker is filled from it.
	SpecsDir string
	// WebsterRecord returns the note the rubric's webster_record marker is filled from.
	// It is called each time the seed or judge reads the rubric; nil renders `none`.
	WebsterRecord func() string
	// ReviewBase returns the commit the rubric's review_base marker is filled from.
	// Nil, an error and an empty answer render `none`, which the Code-Review rubric reads as an undetermined review range.
	ReviewBase func() (string, error)
	// RubricStencil is the stencilstore name of the rubric this Bouncer's judge applies.
	RubricStencil string
	// SeedStencil is the stencilstore name of the seed pass's prompt template; empty takes the shared seed template.
	SeedStencil string
	// SeedBrief returns the value of the seed template's seed_brief marker, which only a recipe's own seed template carries.
	// An error fails the seed prompt with it.
	// Nil is the absent value and fills no seed_brief marker.
	SeedBrief func() (string, error)
	// Models holds the already-resolved seed and judge pairs, threaded verbatim into the shuttleengine.Spec of each pass.
	// They are resolved at the caller's own config-load time.
	Models BouncerModels
	// Shuttle is the seam this Bouncer drives its seed and judge calls through.
	Shuttle Shuttle
	// Approve is the injected closure the loop owner calls to mark the reviewed artifacts approved.
	// It runs on the approved branch of settle, before Commit.
	// Nil is the absent value and means approve nothing.
	// A segment with no seam configured therefore changes nothing.
	Approve func() error
	// Commit is the injected closure the loop owner calls to commit the reviewed artifacts.
	// It runs on the approved branch of settle, before Done is returned.
	// Nil is the absent value and means commit nothing.
	// A segment with no seam configured therefore changes nothing.
	Commit func() error
	// Now is the injected clock.
	// It resolves only the same-second collision suffix of the archive filename.
	Now func() time.Time
	// ClusterExcludes is true exactly when the Burler review row this Bouncer's OnStuck names runs a cluster fan.
	// Only then does the judge prompt ask for exclude_lenses, which can trim that fan.
	// The seed prompt never asks for it.
	// The zero value asks the judge for focus alone.
	ClusterExcludes bool
	// ClusterFans is the partner Burler review row's per-round fan list; nil leaves ClusterExcludes in charge.
	// When non-nil it replaces ClusterExcludes: the judge of round N asks for exclude_lenses,
	// and the facts file carries its lens section only when round N ran a fan and round N+1 resolves to the same fan.
	ClusterFans []string
	// Skip is the optional seam a caller provides to say the artifact under review may need no review at all.
	// True settles the segment as approved without a seed or judge spawn; false reviews as usual.
	// An error warns and reviews as usual, since the seam is an optimisation.
	// A guard that does not protect correctness warns rather than halts.
	// Nil is the absent value and reviews as usual.
	// The seam can only approve what its caller already classified: it cannot reject, re-route, or touch the run directory.
	Skip func() (bool, error)
	// Slug is the task slug the escalation Awaiting Reason addresses the `lym loom circling` verbs with.
	// Empty means no slug argument, and the escalation brief, which names the task by it, degrades.
	Slug string
	// ParentName is the name of the session this Bouncer's spawned roles escalate to.
	// The seed, judge and verify prompts render it through parentdirective.HandBack; empty renders its no-parent variant.
	ParentName string
	// Parent is the segment's parent seat.
	// A seat that asks before the judge has each round's judge call ask the run's parent orch to review the round.
	// The ask goes out once the round's review and fixer report exist, and the judge is told to wait for the answer.
	// The Bouncer settles that ask once the judge has ruled.
	// Nil, or a seat that asks at round start, asks nothing here.
	Parent *ParentReviewSeat
	// DecisionRecordPath is the absolute decision record path the escalation brief names.
	// Empty is legal and only degrades the brief render.
	DecisionRecordPath string
	// Bounces is the optional seam reporting this segment's spent bounce count and its budget.
	// The budget is reached when ok is true, err is nil and count >= budget.
	// A CONTINUE or CIRCLING verdict at a reached budget opens the soft-cap rule's window.
	// Nil is the absent value, ok false means unknown, and an error warns; each means the budget is not reached.
	Bounces func() (count, budget int, ok bool, err error)
	// HardCap is the perch's hard cap as a round number, counted from 1 in the segment's current generation.
	// A round numbered HardCap or higher is never continued: a recorded continue is moved aside.
	// Such a round re-escalates with cause hard-cap; 0 means no hard cap.
	// Every escalation there offers only accept, or no verb at all for a round only the operator settles.
	HardCap int
	// AutoAccept lets a spent budget settle as an accept, where the soft-cap rule would otherwise run.
	// It accepts only a CONTINUE or CIRCLING verdict this call's judge just wrote at the soft cap;
	// it needs a round with no decision or escalation record, and an escalated round returns its record.
	AutoAccept bool
	// BlockingEscalates escalates a round in the soft-cap window with cause budget.
	// It does so when the round's ledger holds an open BLOCKING entry or cannot be read.
	// Neither the auto-accept nor the soft-cap rule's accept then passes the round:
	// a recorded decision on the escalation accepts it or orders another round.
	// A round that EscalateDecisions would escalate with cause decision is escalated the same way.
	// The exception is a round whose open BLOCKING entries are all of class decision, which the arbiter may rule on.
	// Before escalating the round, a verifier pass on the judge's model checks the fix commits.
	// It checks the open BLOCKING entries whose findings the round's fixer reported fixed.
	// Each entry it confirms fixed is resolved in the ledger, so only the entries left open are escalated.
	BlockingEscalates bool
	// SpentBudgetEscalates reports, at each settle, whether a spent budget escalates to the run's parent; nil reads false.
	// While it answers true the Bouncer settles as with BlockingEscalates set.
	SpentBudgetEscalates func() bool
	// HardCapOperatorAlone reports whether a hard-cap round no accept passes is the operator's alone; nil reads false.
	HardCapOperatorAlone func() bool
	// EscalateDecisions makes a judged round escalate with cause decision, whatever the judge ruled.
	// It does so when its accepted review holds a finding of class decision; false, the default, changes nothing.
	// The arbiter settles it where the board entry and the decision record answer it; otherwise the run's parent does.
	// A parent's recorded accept passes over those findings and carries them forward; a continue runs another round.
	EscalateDecisions bool
	// ScopeClosed marks a segment that runs after the task's scope closed.
	// Only a bug entry's no-test-seam or no-bug-fixed entry still enters the record there.
	// Its decision escalation names two routes in place of recording each other answer as a decision:
	// ruling a finding in scope through the continue verb's --in-scope, and recording every other call as a ruling.
	ScopeClosed bool
	// CirclingCheckpoint is the first round a CIRCLING verdict is legal in.
	// The judge prompt offers CIRCLING only from this round on,
	// and an earlier CIRCLING is read as CONTINUE.
	// It must be positive.
	CirclingCheckpoint int
	// FirstRaisedGates makes a gating finding hold convergence in every round.
	// That includes a key first raised in the latest round.
	// False lets such a key converge from round 2 on, carried into the decision record's `## Open risks`.
	// A hardener campaign sets it, since a fix its closing round made is behaviour no round has driven.
	FirstRaisedGates bool
	// StalemateRounds is how many unchanged-target rounds in a row escalate with cause stalemate.
	// 0, which is also the zero value, turns the check off.
	StalemateRounds int
	// Snapshot names the review target by an id, so each judged round records the target as its fix left it.
	// Nil records none, so every round counts as changed and the stalemate check never escalates.
	Snapshot *TargetSnapshot
	// Segment is the review segment's name the carry-over entry is filed under, for example Discussion-Review.
	// It is distinct from the log identity.
	// It must be non-empty when CarryOver is set.
	Segment string
	// AnchorPath is the absolute anchor the carry-over entry's review and fixer-report paths are made relative to.
	// It must be absolute when CarryOver is set.
	AnchorPath string
	// CarryOver writes and commits the round's carry-over entry into the decision record.
	// It is called with CarryOverConverged before Approve on a CONVERGED settle.
	// It is called with CarryOverAccepted before the settle write of a pending circling accept.
	// The entry has no findings when the round left none, which asks the seam to remove the segment's entry.
	// An error blocks the settle: neither Approve nor Commit runs.
	// The skip seam never calls it, since no round ran.
	// Nil is the absent value and leaves every row behaving exactly as before.
	CarryOver func(discussionparser.CarryOver) error
	// ColorSegment is the segment the seed and judge sessions, and the probes that attach to them, are colored by.
	// The zero value keeps segmentcolor.Review.
	ColorSegment segmentcolor.Segment
	// RolePrefix leads the seed and judge sessions' roles, as `<RolePrefix>-bouncer-seed` and `<RolePrefix>-bouncer-judge`.
	// The zero value keeps the roles unprefixed.
	RolePrefix string
	// GateTiers is the hub's rendered tier and gate-list lines, which fill the rubric's gate_tiers marker in the seed and judge prompts.
	// The zero value renders `none`.
	GateTiers string
	// Subject reads the identity of what this segment judges now.
	// It answers ok false when the segment has no subject, as a standalone run's code segment has none.
	// While it answers ok, every approved settle writes the segment's settle record,
	// and every seed and judge spawn writes its generation record.
	// A re-entry over a settled verdict compares the live subject with the recorded one.
	// An error is returned by the call that reads it.
	// Nil is the absent value: no record is written, and a re-entry over a settled verdict clears and re-seeds.
	Subject func() (Subject, bool, error)
	// MergeInOnly reports whether the history since the commit since holds only merge-ins.
	// It is the check for a code segment whose merge base moved.
	// Nil reads a moved merge base as a changed subject.
	MergeInOnly func(since string) (bool, error)
	// SettledBase reads a document segment's amendment base, the record head the settled artifacts stand at.
	// It is read once the settle commit has returned.
	// It replaces the base written with the settle record.
	// An error is returned by the call that reads it.
	// Nil keeps the base the settle record was written with.
	SettledBase func() (string, error)
	// AmendAllowance is the run-wide loom.review.amend_max_bounces.
	// It is the bounces an amendment generation may spend before the soft-cap rule's window opens.
	// An amendment with an allowance of 0 settles without a review.
	// It never applies to a FullGeneration.
	AmendAllowance int
	// FullGeneration makes a changed subject start a full generation with the perch's own budget and hard cap, instead of an amendment.
	// It is true for a segment whose changed subject is a new subject rather than an amended one.
	FullGeneration bool
	// ReviewInputs reports every file a re-entry is told to review besides the subject's change.
	// An input written after the settle re-opens an unchanged subject.
	// A non-full input re-opens it as an amendment generation, and the amendment note names it.
	// An input marked Full re-opens it as a full generation, whatever FullGeneration says.
	// Each kept input's path is recorded in the new generation's record.
	// An error is returned by the call that reads it, before the run directory is archived.
	// Nil is the absent value: no input is recorded and an unchanged subject always re-settles.
	ReviewInputs func() ([]ReviewInput, error)
	// RoundFacts returns a section the facts file renders under its own heading, after the reviews and ledgers.
	// An error fails the judge prompt with it.
	// Nil is the absent value and renders no section.
	RoundFacts func(round int) (string, error)
	// LiveRed reports whether round's live gate is red.
	// For a round it answers true for, or errors on, a spent budget never settles as an accept:
	// the auto-accept and the soft-cap rule's accept escalate with cause budget instead, the detail naming the cause.
	// Nil is the absent value and gates nothing.
	LiveRed func(round int) (bool, error)
	// OnHalt is called before a new escalation record with cause circling, budget or hard-cap is written.
	// An error warns and the escalation goes on, its detail naming the way forward.
	// Nil is the absent value and calls nothing.
	OnHalt func() error
}

// Bouncer is the generic review-gate producer.
// It composes its own prompts from a rubric stencil the caller names.
// It drives a shuttle seam through a seed pass and repeated judge passes.
// It maps the recorded verdict onto the shedengine.ShedProducer contract.
type Bouncer struct {
	cfg BouncerConfig
}

// NewBouncer returns a Bouncer built from cfg.
// It validates every field before returning, and it probes cfg.RubricStencil and a named cfg.SeedStencil eagerly,
// so a wiring typo fails at construction rather than mid-run.
//
// Budget rule: a Bouncer whose segment MaxBounces is N gets N judged rounds,
// and the Nth blocks the run if it comes back CONTINUE.
// The seed call's unconditional Stuck permanently consumes one unit of that budget.
// The count restarts only when a seed Stuck marked GenerationStart opens a new generation.
// A segment re-entered after settling over a changed subject starts one, and a goto or a resume restarts nothing.
// An amendment generation spends cfg.AmendAllowance instead of the perch's budget, clamped to it.
// Its hard cap is the allowance plus one.
// A full generation keeps the perch's budget and hard cap.
// The count here is the segment's whole budget on judged rounds in the current generation.
// The round producer hands back every completed or unjudged round as BudgetExempt.
// Only the Stuck returns of this producer are counted.
// Every degrade exit is counted here.
// These are the seed and re-bounce Stuck, a CONTINUE with no decision, and a circling-cause continue.
// A continue past the soft cap is exempt whoever recorded it.
// It means a continue with cause budget, or one recorded with the budget reached.
// An escalation returns Awaiting, which is never counted.
// No round at or past cfg.HardCap is ever continued.
// The soft-cap rule's automatic continue is exempt as well.
// With cfg.AutoAccept set, a spent budget turns a freshly judged CONTINUE or CIRCLING round into an automatic accept.
// Such a round returns Done instead of running the soft-cap rule.
// Either cfg.BlockingEscalates or cfg.SpentBudgetEscalates answering true changes that over an open BLOCKING entry.
// A spent budget then escalates with cause budget instead, unless a verifier pass confirms the round's fix closed it.
// A judge that never recovers halts within MaxBounces counted Stucks.
// A continue past the soft cap buys exactly one judged round.
//
// Wiring obligation: this producer is its segment's entry point.
// Its OnStuck names the round producer for both the seed call and a rejection.
// Its OnDone is set explicitly to whatever follows the segment.
// An empty OnDone is load-bearing and silent: it ends the whole run rather than advancing the pipeline.
func NewBouncer(cfg BouncerConfig) (*Bouncer, error) {
	if cfg.Name == "" {
		return nil, fmt.Errorf("shedadapters: NewBouncer: Name must not be empty")
	}
	if cfg.RunDir == "" {
		return nil, fmt.Errorf("shedadapters: NewBouncer: RunDir must not be empty")
	}
	if !filepath.IsAbs(cfg.RunDir) {
		return nil, fmt.Errorf("shedadapters: NewBouncer: RunDir %q is not absolute", cfg.RunDir)
	}
	if len(cfg.ArtifactPaths) == 0 {
		return nil, fmt.Errorf("shedadapters: NewBouncer: ArtifactPaths must not be empty")
	}
	// Nothing stats an ArtifactPaths entry: an artifact that does not exist yet is legitimate,
	// since the segment may be gated behind a producer that writes it.
	for _, path := range cfg.ArtifactPaths {
		if path == "" {
			return nil, fmt.Errorf("shedadapters: NewBouncer: ArtifactPaths contains an empty entry")
		}
		if !filepath.IsAbs(path) {
			return nil, fmt.Errorf("shedadapters: NewBouncer: ArtifactPaths entry %q is not absolute", path)
		}
	}
	if cfg.ReportName == nil {
		return nil, fmt.Errorf("shedadapters: NewBouncer: ReportName must not be nil")
	}
	if cfg.StencilsDir == "" {
		return nil, fmt.Errorf("shedadapters: NewBouncer: StencilsDir must not be empty")
	}
	if !filepath.IsAbs(cfg.StencilsDir) {
		return nil, fmt.Errorf("shedadapters: NewBouncer: StencilsDir %q is not absolute", cfg.StencilsDir)
	}
	if cfg.RubricStencil == "" {
		return nil, fmt.Errorf("shedadapters: NewBouncer: RubricStencil must not be empty")
	}
	if cfg.Shuttle == nil {
		return nil, fmt.Errorf("shedadapters: NewBouncer: Shuttle must not be nil")
	}
	if cfg.CirclingCheckpoint < 1 {
		return nil, fmt.Errorf("shedadapters: NewBouncer: CirclingCheckpoint must be positive, got %d", cfg.CirclingCheckpoint)
	}
	if cfg.HardCap < 0 {
		return nil, fmt.Errorf("shedadapters: NewBouncer: HardCap must not be negative, got %d", cfg.HardCap)
	}
	if cfg.CarryOver != nil {
		if cfg.Segment == "" {
			return nil, fmt.Errorf("shedadapters: NewBouncer: Segment must not be empty when CarryOver is set")
		}
		if !filepath.IsAbs(cfg.AnchorPath) {
			return nil, fmt.Errorf("shedadapters: NewBouncer: AnchorPath %q is not absolute when CarryOver is set", cfg.AnchorPath)
		}
	}
	// Each pair's Model, Effort, and Version are accepted empty and defer to the provider default.
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	// This probe is deliberate I/O in a constructor.
	// stencilstore.Read never falls back to a shipped default.
	// The once-per-process seed pass only seeds registry-registered names.
	// So an unregistered or mistyped rubric name would degrade every judge call to Stuck.
	// The whole segment's bounce budget is then spent on those Stucks.
	// Probing the rubric and a named seed template is enough.
	// The two generic templates are registry-guaranteed and covered by contracts/stencils/registry_test.go,
	// so the caller-supplied names are the only ones that can be wrong.
	// This stays a bare stencilstore.Read rather than a ReadRubric call.
	// It is a construction-time readability check that discards the bytes, so it needs no fill.
	// Converting it would make construction fail on an empty SpecsDir for a rubric with no marker at all.
	// That would be a new failure mode rather than a tightening.
	if _, err := stencilstore.Read(cfg.StencilsDir, cfg.RubricStencil); err != nil {
		return nil, fmt.Errorf("shedadapters: NewBouncer: RubricStencil %q: %w", cfg.RubricStencil, err)
	}
	if cfg.SeedStencil != "" {
		if _, err := stencilstore.Read(cfg.StencilsDir, cfg.SeedStencil); err != nil {
			return nil, fmt.Errorf("shedadapters: NewBouncer: SeedStencil %q: %w", cfg.SeedStencil, err)
		}
	}

	return &Bouncer{cfg: cfg}, nil
}

var _ shedengine.ShedProducer = (*Bouncer)(nil)

// Call runs one Bouncer iteration and maps its result onto shedengine's contract.
// It checks the context, honors the skip seam, and handles re-entry over a settled verdict.
// It then resolves the round to act on and branches into one of four modes: seed, re-bounce, judge, or replay.
//
// A recorded verdict needs two files and the judge spawn declares three, so the writing judge may still be live.
// The probe runs before the clear or the replay acts on the verdict.
// An attached judge's judgment is harvested by this call and settles the segment, never clearing it.
// With no live judge, both modes act on the state as it always was.
//
// A judged round whose verdict is CONVERGED was settled by an earlier call,
// and so was a round whose recorded decision is a settled accept, whatever its verdict.
// A Bouncer told a Subject seam keeps a settle record and a generation record in the run directory,
// and re-entry tells four cases apart:
// 1. A live settle record whose subject equals the live subject, checked at entry at any round, including 0:
// the settle is re-run without a seed, judge or review, so it spends no budget.
// 2. A live settle record whose subject changed: a new generation starts.
// 3. No settle record, a generation record, and a live subject equal to the generation record's judge subject:
// the verdict is settled as a harvest, which writes the settle record first, and nothing is cleared or spawned.
// With a live subject that differs from the judge subject, a new generation starts as in case 2.
// 4. No settle record and no generation record, which is every Bouncer told no Subject seam: the clear.
// A settle record that is not live takes the round-by-round path:
// a settled verdict is settled again and never cleared.
//
// The clear archives the run directory aside and recreates it empty.
// The old verdict must not gate an artifact that was written again.
// The round is re-resolved to 0, and the same call falls through into the seed branch below,
// and it seeds because the empty directory holds no round 1 focus.
// The clear does not fire on an undecided escalated round,
// so a segment re-entered after `lym loom goto` to an earlier row halts Awaiting again on that round,
// and a `continue` then sends the rewritten artifact to a fresh review round.
//
// An accept lets exactly one escalated round pass without a converged judgment.
// It skips no seam, and its record stays in the committed run directory.
// Done is reachable only from a judged round whose review exists.
//
// OutputPointer.Path names a file this producer has verified exists, or it is empty.
// shedengine.Done is reachable only through harvest or a pending accept on a replay.
// A CONTINUE shedengine.Stuck or an escalated shedengine.Awaiting is reachable through harvest or a replay.
// A CONVERGED replay never reaches the branch, since the clear intercepts it first.
// Every other outcome reports an empty pointer:
// the seed call, the re-bounce, the clear itself, every degraded path, and every error return.
func (b *Bouncer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, b.cfg.Name, bouncerEngineLabel); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	if b.cfg.Skip != nil {
		skip, err := b.cfg.Skip()
		switch {
		case err != nil:
			logger.Warn("shedadapters: bouncer skip seam failed; reviewing as usual", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "cause", err)
		case skip:
			logger.Info("shedadapters: bouncer skip seam approved the artifact without a review", "producer", b.cfg.Name, "engine", bouncerEngineLabel)
			return b.approveWithoutReview()
		}
	}

	if outcome, ptr, handled, err := b.reenterUnchanged(ctx); handled {
		return outcome, ptr, err
	}

	n, err := ResolveRound(b.cfg.RunDir, b.cfg.ReportName)
	if err != nil {
		// An unreadable run dir is a hard error, not a degradation: no later round can repair it.
		// cancelErr is still consulted first, as on every other non-success exit path.
		if cerr := cancelErr(ctx, b.cfg.Name, bouncerEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): resolve round: %w", b.cfg.Name, bouncerEngineLabel, err)
	}

	if n > 0 && b.judged(n) {
		// A verdict and ledger on disk show the judge wrote two of its three declared outputs, not that it finished.
		// A driver crash between the ledger write and the focus write leaves a live judge still holding all three paths.
		// Both branches below would then act destructively over that judge:
		// the clear archives the run directory out from under it,
		// and the replay writes a synthetic focus file at a path the judge declared as an output.
		// Neither respawn could later attach to that judge.
		// Attaching matches on the OutputFiles set alone; the seed and Burler specs name sets that differ.
		//
		// So the probe runs first, on the judge spec's own OutputFiles: attach to a live judge, else respawn, never both.
		// The seed and judge passes already follow that rule,
		// and this probe applies it to the two paths that reach a verdict without spawning.
		attachedResult, attached, err := b.awaitLiveJudge(n)
		if err != nil {
			return b.degrade(ctx, "shedadapters: bouncer entry-time judge attach probe failed", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n, "cause", err)
		}
		if attached {
			b.recordPass(n, false, attachedResult)
			// Re-checked after the wait, against what the attached judge has now written.
			// A judgment that landed inside this call is harvested here, so this call settles it.
			// It is never the clear below, which presumes a verdict an earlier call already settled.
			if verdict, ledger, ok := recordedVerdict(b.cfg.RunDir, n); ok {
				return b.settleUnlessRefused(ctx, n, verdict, ledger, true)
			}
		}
		// Falling through covers both remaining cases without special-casing.
		// Either nothing was live, and the clear and replay branches act on unchanged state.
		// Or the attached judge left no verdict and ledger that parse:
		// judged(n) is false, and judgeCall re-judges the round with a fresh spawn.
	}

	if n > 0 {
		if b.settledGeneration(n) {
			action, settled, base, err := b.settledEntry()
			if err != nil {
				return "", shedengine.OutputPointer{}, err
			}
			switch action {
			case entryNewGeneration:
				return b.startNextGeneration(ctx, settled, base)
			case entryHarvest:
				// Case 3: the judge that wrote this verdict judged the live subject, and the driver died before settling it.
				verdict, ledger, _ := recordedVerdict(b.cfg.RunDir, n)
				return b.settleUnlessRefused(ctx, n, verdict, ledger, true)
			case entryClear:
				// A CONVERGED verdict already on disk at Call entry records that an earlier Call settled this segment.
				// Continuing instead of clearing would replay that stale verdict.
				//
				// Logged before the archive, and at Warn rather than Info, because the clear is costly:
				// it discards a settled generation and re-seeds from round 1, which costs a fresh judge spawn and a fresh round.
				// Without this log, a second generation leaves no trace in the driver log, the status file or the run directory.
				// A commit-seam failure followed by a resume takes this path.
				logger.Warn("shedadapters: bouncer clearing an already-approved run directory and re-seeding from round 1", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "approvedRound", n, "runDir", b.cfg.RunDir)
				if err := archiveRunDir(b.cfg.RunDir, b.cfg.Now); err != nil {
					return b.degrade(ctx, "shedadapters: bouncer failed to clear an already-approved run directory", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n, "cause", err)
				}
				n = 0
			}
		}
	}

	if n == 0 {
		if b.round1FocusSeeded() {
			// Re-bounce: the segment was already seeded, and the round producer returned without producing round 1's report.
			// Spawn nothing, touch nothing.
			//
			// The probe runs first, as in every other mode:
			// a parsing focus file shows the seed agent wrote its one declared output, not that it finished.
			// shuttle's Wait polls for bare existence at that path.
			// A driver killed before the agent exits lands here with a live seed still holding round-1-focus.md.
			// Handing back Stuck without waiting would abandon that seed in its pane,
			// and the round producer would read a focus file the seed may still be rewriting.
			// Waiting costs nothing when nothing is live, since Attach reports not-found at once,
			// and the branch then acts on the state it always did.
			attachedResult, attached, err := b.awaitLiveSeed()
			if err != nil {
				return b.degrade(ctx, "shedadapters: bouncer re-bounce seed attach probe failed", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", 1, "cause", err)
			}
			if attached {
				b.recordPass(1, true, attachedResult)
			}
			logger.Warn("shedadapters: bouncer segment already seeded; no round 1 report is on disk", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", 1)
			if cerr := cancelErr(ctx, b.cfg.Name, bouncerEngineLabel); cerr != nil {
				return "", shedengine.OutputPointer{}, cerr
			}
			return shedengine.Stuck, shedengine.OutputPointer{Reason: "bouncer segment already seeded; no round 1 report is on disk"}, nil
		}
		return b.seedCall(ctx)
	}

	if verdict, ledger, ok := recordedVerdict(b.cfg.RunDir, n); ok {
		if b.standsAsRecorded(n) {
			return b.settle(ctx, n, false)
		}
		return b.settleUnlessRefused(ctx, n, verdict, ledger, false)
	}
	return b.judgeCall(ctx, n)
}

// approveWithoutReview settles a skipped segment as approved, with no review.
// When the Subject seam answers a subject, it writes the generation record when the run directory holds none;
// then it writes the round-0 settle record.
// It then calls Approve and Commit, then marks the settle record settled when one was written;
// it returns Done with an empty pointer, because no ledger exists to point at.
func (b *Bouncer) approveWithoutReview() (shedengine.Outcome, shedengine.OutputPointer, error) {
	subject, recorded, err := b.liveSubject()
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if recorded {
		if err := b.startGeneration(); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		if err := b.recordSettle(0, subject); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
	}
	if err := b.approveAndCommit(); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if err := b.finishSettle(recorded); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	return shedengine.Done, shedengine.OutputPointer{}, nil
}

// approveAndCommit calls the Approve seam and then the Commit seam, each when non-nil.
// It returns the first failure, so a failing Approve skips Commit.
func (b *Bouncer) approveAndCommit() error {
	if b.cfg.Approve != nil {
		if err := b.cfg.Approve(); err != nil {
			return fmt.Errorf("shedadapters: %s (%s): approve reviewed artifacts: %w", b.cfg.Name, bouncerEngineLabel, err)
		}
	}
	if b.cfg.Commit != nil {
		if err := b.cfg.Commit(); err != nil {
			return fmt.Errorf("shedadapters: %s (%s): commit approved artifacts: %w", b.cfg.Name, bouncerEngineLabel, err)
		}
	}
	return nil
}

// liveSubject reads the live subject through the Subject seam.
// It reports false when the seam is nil or answers that the segment has no subject;
// a seam error comes back wrapped with the bouncer's name and engine label.
func (b *Bouncer) liveSubject() (Subject, bool, error) {
	if b.cfg.Subject == nil {
		return Subject{}, false, nil
	}
	subject, ok, err := b.cfg.Subject()
	if err != nil {
		return Subject{}, false, fmt.Errorf("shedadapters: %s (%s): read the live subject: %w", b.cfg.Name, bouncerEngineLabel, err)
	}
	return subject, ok, nil
}

// recordFailure wraps a failed record write, naming the way forward.
func (b *Bouncer) recordFailure(what string, err error) error {
	return fmt.Errorf("shedadapters: %s (%s): write the %s: %w; way forward: make the named path writable, then run `lym loom start` to re-run the row", b.cfg.Name, bouncerEngineLabel, what, err)
}

// startGeneration writes generation 1's record when the run directory holds none.
func (b *Bouncer) startGeneration() error {
	_, found, err := readGenerationRecord(b.cfg.RunDir)
	if err != nil {
		return b.recordFailure("generation record", err)
	}
	if found {
		return nil
	}
	if err := writeGenerationRecord(b.cfg.RunDir, generationRecord{Number: 1}); err != nil {
		return b.recordFailure("generation record", err)
	}
	return nil
}

// recordSettle writes the settle record for round over subject.
// It stamps the record with the run directory's current generation and the time now.
// When the round's usage record holds a review start, the record keeps it as the round's review start.
// Settled is false, and for a code subject the full diff is written beside the record.
// The record stays unsettled until the settle completes,
// so a settle that dies before Commit returns is told apart from a finished one.
func (b *Bouncer) recordSettle(round int, subject Subject) error {
	generation, found, err := readGenerationRecord(b.cfg.RunDir)
	if err != nil {
		return b.recordFailure("settle record", err)
	}
	number := 1
	if found && generation.Number > 1 {
		number = generation.Number
	}
	record := settleRecord{
		Subject:    subject,
		Base:       subject.Base,
		Generation: number,
		Round:      round,
		SettledAt:  b.cfg.Now().UTC().Format(time.RFC3339),
	}
	if start := roundReviewStart(b.cfg.RunDir, round); !start.IsZero() {
		record.RoundStartedAt = start.UTC().Truncate(time.Second).Format(time.RFC3339)
	}
	if err := writeSettleRecord(b.cfg.RunDir, record, subject.Patch); err != nil {
		return b.recordFailure("settle record", err)
	}
	return nil
}

// markSettled sets Settled on the run directory's settle record, keeping its settle time.
// When the SettledBase seam is set, the base it returns replaces the one the record was written with.
func (b *Bouncer) markSettled() error {
	record, found, err := readSettleRecord(b.cfg.RunDir)
	if err != nil {
		return b.recordFailure("settle record", err)
	}
	if !found {
		return b.recordFailure("settle record", errors.New("the record to mark settled is absent"))
	}
	record.Settled = true
	if b.cfg.SettledBase != nil {
		base, err := b.cfg.SettledBase()
		if err != nil {
			return fmt.Errorf("shedadapters: %s (%s): read the settled base: %w", b.cfg.Name, bouncerEngineLabel, err)
		}
		record.Base = base
	}
	if err := writeSettleRecord(b.cfg.RunDir, record, nil); err != nil {
		return b.recordFailure("settle record", err)
	}
	return nil
}

// beginSettle writes the settle record for round when the Subject seam answers, and reports whether it did.
func (b *Bouncer) beginSettle(round int) (bool, error) {
	subject, ok, err := b.liveSubject()
	if err != nil || !ok {
		return false, err
	}
	return true, b.recordSettle(round, subject)
}

// finishSettle marks the settle record settled when recorded reports that one was written.
func (b *Bouncer) finishSettle(recorded bool) error {
	if !recorded {
		return nil
	}
	return b.markSettled()
}

// recordJudgeSubject writes the live subject, its base and the spawn time into the generation record, as the judge's subject, before a judge spawn.
// It writes nothing when the Subject seam is nil or answers no subject.
func (b *Bouncer) recordJudgeSubject() error {
	subject, ok, err := b.liveSubject()
	if err != nil || !ok {
		return err
	}
	generation, found, err := readGenerationRecord(b.cfg.RunDir)
	if err != nil {
		return b.recordFailure("generation record", err)
	}
	if !found || generation.Number < 1 {
		generation.Number = 1
	}
	generation.JudgeSubject = subject
	generation.JudgeBase = subject.Base
	generation.JudgeAt = b.cfg.Now().UTC().Format(time.RFC3339)
	if err := writeGenerationRecord(b.cfg.RunDir, generation); err != nil {
		return b.recordFailure("generation record", err)
	}
	return nil
}

// Actions a Call takes over a settled verdict that the entry check did not settle again.
const (
	entryClear = iota
	entryHarvest
	entryReplay
	entryNewGeneration
)

// reenterUnchanged settles a live settle record again without a review when its subject is unchanged against the live one.
// It reports handled false, reading nothing from disk, when the Subject seam is nil;
// it also does so when there is no live record, when the seam answers no subject, or when the subject changed.
// An input written after the record's settle time also yields handled false, unless FullGeneration is set;
// the Call then starts an amendment generation over it.
func (b *Bouncer) reenterUnchanged(ctx context.Context) (outcome shedengine.Outcome, ptr shedengine.OutputPointer, handled bool, err error) {
	if b.cfg.Subject == nil {
		return "", shedengine.OutputPointer{}, false, nil
	}
	record, live, err := liveSettleRecord(b.cfg.RunDir)
	if err != nil {
		return "", shedengine.OutputPointer{}, true, fmt.Errorf("shedadapters: %s (%s): read the settle record: %w", b.cfg.Name, bouncerEngineLabel, err)
	}
	if !live {
		return "", shedengine.OutputPointer{}, false, nil
	}
	subject, ok, err := b.liveSubject()
	if err != nil {
		return "", shedengine.OutputPointer{}, true, err
	}
	if !ok {
		return "", shedengine.OutputPointer{}, false, nil
	}
	unchanged, err := subject.Unchanged(record.Subject, b.cfg.MergeInOnly)
	if err != nil {
		return "", shedengine.OutputPointer{}, true, fmt.Errorf("shedadapters: %s (%s): compare the live subject with the settled one: %w", b.cfg.Name, bouncerEngineLabel, err)
	}
	if !unchanged {
		return "", shedengine.OutputPointer{}, false, nil
	}
	kept, err := b.keptReviewInput(record.SettledAt)
	if err != nil {
		return "", shedengine.OutputPointer{}, true, err
	}
	if len(kept) > 0 && !b.cfg.FullGeneration {
		return "", shedengine.OutputPointer{}, false, nil
	}
	outcome, ptr, err = b.resettle(record)
	return outcome, ptr, true, err
}

// resettle settles record's round again without a review.
// It re-runs the carry-over for the settled round;
// then it calls Approve and Commit and marks the record settled, keeping its settle time.
// The closing is accepted when the round's decision is an accept, which is first settled when still pending;
// otherwise it is converged.
// A round-0 record, which the skip seam writes and whose settle never carried over, skips the carry-over.
// It returns Done with the settled round's ledger as the pointer when the ledger exists,
// and it spawns nothing, so it spends no budget.
func (b *Bouncer) resettle(record settleRecord) (shedengine.Outcome, shedengine.OutputPointer, error) {
	var ptr shedengine.OutputPointer
	if record.Round >= 1 {
		closing := discussionparser.CarryOverConverged
		decision, _, settled, exists, err := readCirclingDecision(b.cfg.RunDir, record.Round)
		if err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): read circling decision of round %d: %w", b.cfg.Name, bouncerEngineLabel, record.Round, err)
		}
		if exists && decision == CirclingAccept {
			closing = discussionparser.CarryOverAccepted
			if !settled {
				if err := settleCirclingAccept(b.cfg.RunDir, record.Round); err != nil {
					return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): settle circling accept: %w", b.cfg.Name, bouncerEngineLabel, err)
				}
			}
		}
		if err := b.writeCarryOver(record.Round, closing); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		if _, err := os.Stat(ledgerPath(b.cfg.RunDir, record.Round)); err == nil {
			ptr.Path = ledgerPath(b.cfg.RunDir, record.Round)
		}
	}
	if err := b.approveAndCommit(); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if err := b.markSettled(); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	return shedengine.Done, ptr, nil
}

// settledEntry decides what a call does over a settled verdict that the entry check did not re-settle:
// entryClear, entryHarvest, entryReplay or entryNewGeneration.
// A Bouncer with no Subject always clears.
// A live settle record starts a new generation from that record.
// A settle record that is not live replays through the round-by-round path.
// With no settle record, a generation record whose judge subject equals the live subject harvests.
// One whose judge subject differs starts a new generation from the record's judge base and judge time.
// Anything else clears, including a Subject that yields no live subject.
// settled and base are set only for entryNewGeneration; they are zero for the other actions.
func (b *Bouncer) settledEntry() (action int, settled settleRecord, base string, err error) {
	if b.cfg.Subject == nil {
		return entryClear, settleRecord{}, "", nil
	}
	record, found, err := readSettleRecord(b.cfg.RunDir)
	if err != nil {
		return 0, settleRecord{}, "", fmt.Errorf("shedadapters: %s (%s): read the settle record: %w", b.cfg.Name, bouncerEngineLabel, err)
	}
	if found {
		_, live, err := liveSettleRecord(b.cfg.RunDir)
		if err != nil {
			return 0, settleRecord{}, "", fmt.Errorf("shedadapters: %s (%s): read the settle record: %w", b.cfg.Name, bouncerEngineLabel, err)
		}
		if live {
			return entryNewGeneration, record, record.Base, nil
		}
		return entryReplay, settleRecord{}, "", nil
	}
	generation, found, err := readGenerationRecord(b.cfg.RunDir)
	if err != nil {
		return 0, settleRecord{}, "", fmt.Errorf("shedadapters: %s (%s): read the generation record: %w", b.cfg.Name, bouncerEngineLabel, err)
	}
	if !found || generation.JudgeSubject.Kind == "" {
		return entryClear, settleRecord{}, "", nil
	}
	subject, ok, err := b.liveSubject()
	if err != nil {
		return 0, settleRecord{}, "", err
	}
	if !ok {
		return entryClear, settleRecord{}, "", nil
	}
	unchanged, err := subject.Unchanged(generation.JudgeSubject, b.cfg.MergeInOnly)
	if err != nil {
		return 0, settleRecord{}, "", fmt.Errorf("shedadapters: %s (%s): compare the live subject with the judged one: %w", b.cfg.Name, bouncerEngineLabel, err)
	}
	if unchanged {
		return entryHarvest, settleRecord{}, "", nil
	}
	number := max(generation.Number, 1)
	return entryNewGeneration, settleRecord{Generation: number, SettledAt: generation.JudgeAt}, generation.JudgeBase, nil
}

// round1FocusSeeded reports whether round 1's focus file exists and parses.
// That tells a seed call from a re-bounce.
// Parsing is required, not mere presence.
// A present but unparseable focus file with no report on disk is still a seed call.
func (b *Bouncer) round1FocusSeeded() bool {
	content, err := os.ReadFile(FocusPath(b.cfg.RunDir, 1))
	if err != nil {
		return false
	}
	_, err = parseFocus(content)
	return err == nil
}

// judged reports whether round's verdict and ledger files both exist and parse under this Bouncer's run directory.
// It reports only whether a judgment happened, for callers that do not act on which way it went.
func (b *Bouncer) judged(round int) bool {
	_, _, ok := recordedVerdict(b.cfg.RunDir, round)
	return ok
}

// settledGeneration reports whether round's verdict on disk is the durable record of an earlier settlement.
// That holds for a CONVERGED verdict, or for any verdict whose decision is a settled accept.
// A round whose decision escalation no settled accept has closed is not settled, even over a CONVERGED verdict.
// A decision file that fails to parse is not a settled accept.
//
// What a Bouncer does over such a verdict depends on the records it keeps beside the verdict, when it has a Subject:
// 1. A live settle record over an unchanged subject re-settles with no spawn;
// the check runs at call entry, before any round is resolved.
// 2. A live settle record over a changed subject starts a new generation.
// 3. With no settle record, a generation record settles the verdict as a harvest
// when the live subject equals its judge subject;
// when the live subject differs, it starts a new generation.
// 4. With neither record, the run directory is cleared and re-seeded.
// A settle record that is not live settles the verdict on the round-by-round path and never clears.
func (b *Bouncer) settledGeneration(round int) bool {
	verdict, _, ok := recordedVerdict(b.cfg.RunDir, round)
	if !ok {
		return false
	}
	if b.decisionEscalationOpen(round) {
		return false
	}
	if verdict == verdictConverged {
		return true
	}
	decision, _, settled, exists, err := readCirclingDecision(b.cfg.RunDir, round)
	return err == nil && exists && settled && decision == CirclingAccept
}

// colorSegment returns the segment the Bouncer's sessions are colored by.
// It is the configured ColorSegment, or the review segment when none is set.
func (b *Bouncer) colorSegment() segmentcolor.Segment {
	if b.cfg.ColorSegment == "" {
		return segmentcolor.Review
	}
	return b.cfg.ColorSegment
}

// role returns base led by the configured RolePrefix, or base alone when there is none.
// Every spawn and probe spec names its role through it, so a spawn and its probe always carry the same role.
func (b *Bouncer) role(base string) string {
	if b.cfg.RolePrefix == "" {
		return base
	}
	return b.cfg.RolePrefix + "-" + base
}

// awaitLiveJudge probes for a still-live judge run for round.
// When it finds one, it waits on that run and returns its result with true.
// A probe that finds no run returns false.
// An attach error is returned, not swallowed.
// A probe that could not determine liveness must never read as nothing running.
//
// The result is for the caller's usage record only.
// The verdict is what the judge wrote to disk, never what the run reported.
// Each caller therefore re-reads the files afterwards instead of branching on an outcome value.
//
// The probe spec carries the OutputFiles the attach matches a persisted run.json against, plus Role and Round.
// Role and Round are identity fields the attach never matches on; they are filled so a logged attach is attributable.
// Building the full judge spec here would mean filling the whole judge prompt for a probe that never spawns anything.
func (b *Bouncer) awaitLiveJudge(round int) (shuttleengine.Result, bool, error) {
	spec := shuttleengine.Spec{
		OutputFiles: judgeOutputs(b.cfg.RunDir, round),
		Role:        b.role(bouncerJudgeRole),
		Segment:     b.colorSegment(),
		Round:       strconv.Itoa(round),
	}

	result, attached, err := b.cfg.Shuttle.AttachIfLive(spec)
	if err != nil {
		return shuttleengine.Result{}, false, err
	}
	if !attached {
		return shuttleengine.Result{}, false, nil
	}
	logger.Info("shedadapters: attached to a live bouncer judge run instead of acting on its unfinished verdict", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "sessionID", result.SessionID, "strandGUID", result.StrandGUID)
	return result, true, nil
}

// awaitLiveSeed probes for a still-live seed run for round 1.
// When it finds one, it waits on that run and returns its result with true.
// A probe that finds no run returns false.
// An attach error is returned, not swallowed.
// A probe that could not determine liveness must never read as nothing running.
//
// The probe spec carries the seed pass's OutputFiles, which the attach matches on, plus Role and Round for attribution.
// It must stay byte-identical to the seed pass's spawn spec in those three fields;
// otherwise a logged attach could become unattributable.
func (b *Bouncer) awaitLiveSeed() (shuttleengine.Result, bool, error) {
	spec := shuttleengine.Spec{
		OutputFiles: []string{FocusPath(b.cfg.RunDir, 1)},
		Role:        b.role(bouncerSeedRole),
		Segment:     b.colorSegment(),
		Round:       "1",
	}

	result, attached, err := b.cfg.Shuttle.AttachIfLive(spec)
	if err != nil {
		return shuttleengine.Result{}, false, err
	}
	if !attached {
		return shuttleengine.Result{}, false, nil
	}
	logger.Info("shedadapters: attached to a live bouncer seed run instead of abandoning it on the re-bounce", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", 1, "sessionID", result.SessionID, "strandGUID", result.StrandGUID)
	return result, true, nil
}

// recordPass appends one seed or judge pass to the usage record of the round it ran in.
// A seed pass lands in round 1's seed list with the seed model;
// a judge pass lands in the round's judge list with the judge model.
// A failed write logs a warning and never changes the outcome of the call that recorded it.
func (b *Bouncer) recordPass(round int, seed bool, result shuttleengine.Result) {
	model, usageRound := b.cfg.Models.Judge, round
	if seed {
		model, usageRound = b.cfg.Models.Seed, 1
	}
	entry := newPassUsage(model, result)
	err := mergeRoundUsage(b.cfg.RunDir, usageRound, b.cfg.Now, func(u *roundUsage) {
		if seed {
			u.Seed = append(u.Seed, entry)
			return
		}
		u.Judge = append(u.Judge, entry)
	})
	if err != nil {
		logger.Warn("shedadapters: bouncer pass's usage record was not written", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", usageRound, "seed", seed, "error", err)
	}
}

// judgeDiedError is the error of producer's judge run result, which died with no verdict written.
// It wraps shuttleengine.ErrNotStarted for a judge that never came up.
// The driver re-steps that error as a transient agent start.
// It wraps shuttleengine.ErrAgentDied for a judge that died after it started.
func judgeDiedError(producer string, result shuttleengine.Result) error {
	switch {
	case result.NotStarted && result.StartError != "":
		return fmt.Errorf("shedadapters: %s (%s): judge run outcome %s: %w: %s", producer, bouncerEngineLabel, result.Outcome, result.NotStartedCause(), result.StartError)
	case result.NotStarted:
		return fmt.Errorf("shedadapters: %s (%s): judge run outcome %s: %w", producer, bouncerEngineLabel, result.Outcome, result.NotStartedCause())
	}
	return fmt.Errorf("shedadapters: %s (%s): judge run outcome %s: %w", producer, bouncerEngineLabel, result.Outcome, shuttleengine.ErrAgentDied)
}

// degrade is the single exit for every judge-call failure that degrades the round rather than failing the call.
// It first returns a cancellation error for ctx, if there is one, with an empty outcome and pointer.
// Otherwise it logs args via logger.Warn and returns shedengine.Stuck with the Reason set to msg and a nil error.
// It never returns shedengine.Done.
func (b *Bouncer) degrade(ctx context.Context, msg string, args ...any) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if cerr := cancelErr(ctx, b.cfg.Name, bouncerEngineLabel); cerr != nil {
		return "", shedengine.OutputPointer{}, cerr
	}
	logger.Warn(msg, args...)
	return shedengine.Stuck, shedengine.OutputPointer{Reason: msg}, nil
}

// ensureFocus guarantees round's focus file exists and parses by the time it returns.
// When the file is absent, or present but rejected by parseFocus, it archives whatever is there.
// It then writes a synthetic focusFile{Round: round} with both lists empty.
// The file is archived rather than overwritten.
// A focus file the judge wrote but the parser rejected is evidence of the malformed output.
// Overwriting it with two empty lists would erase the only record.
// A present, parsing file is left byte-identical.
//
// ensureFocus returns nothing: a failure to archive or write is logged via logger.Warn and swallowed.
// A failure to write the next round's targeting hint must not retract a verdict already decided,
// so it never reaches the caller.
func (b *Bouncer) ensureFocus(round int) {
	path := FocusPath(b.cfg.RunDir, round)
	content, err := os.ReadFile(path)
	if err == nil {
		if _, perr := parseFocus(content); perr == nil {
			return
		}
	}

	if err := archiveStaleOutputs([]string{path}, b.cfg.Now); err != nil {
		logger.Warn("shedadapters: bouncer failed to archive a stale focus file", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "path", path, "cause", err)
	}

	synthetic := focusFile{Round: round, ExcludeLenses: []string{}, Focus: []string{}}
	if err := writeFocus(path, synthetic); err != nil {
		logger.Warn("shedadapters: bouncer failed to write a synthetic focus file", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "path", path, "cause", err)
		return
	}
	logger.Warn("shedadapters: bouncer synthesized an empty focus file", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "path", path)
}

// settleUnlessRefused settles round's judgment unless the judgment is refused, in which case the round is re-judged.
// It first records the round's post-fix target id, so a round that routing decisions take records it too.
// It then settles the parent-review ask the round holds before its judge.
// A judge that ruled leaves that ask done or timed out.
// A round that routing decisions take is settled there instead, ahead of the refusal check.
// The refusal covers the parent's findings as well as the judgment's own ledger and review,
// so a judgment found on disk by a restarted call is refused as a fresh harvest is.
// verdict and ledger are round's judgment as the verdict reader parsed them.
func (b *Bouncer) settleUnlessRefused(ctx context.Context, round int, verdict bouncerVerdict, ledger ledgerFile, spawned bool) (shedengine.Outcome, shedengine.OutputPointer, error) {
	b.recordPostFixTargetID(round)
	asker := b.parentAsker()
	parentAsk := asker.heldBeforeJudgeAsk(round)
	asker.settle(round, parentAsk, filepath.Join(b.cfg.RunDir, b.cfg.ReportName(round)))
	if outcome, ptr, err, handled := b.routeDecisions(ctx, round, verdict, ledger, spawned); handled {
		return outcome, ptr, err
	}
	cause := b.judgmentRefusal(round, verdict, ledger)
	if cause == "" {
		cause = b.parentFindingsRefusal(verdict, parentAsk)
	}
	if cause != "" {
		return b.rejudge(ctx, round, verdict, cause)
	}
	return b.settle(ctx, round, spawned)
}

// standsAsRecorded reports whether round has been handed to the parent or decided by it:
// an escalation record or a circling decision file is on disk.
// Such a round's judgment is what the parent's decision settles over, so a replay never refuses it.
// A round whose decision escalation is open, with no settled accept closing it, no longer stands as recorded,
// so a replay routes it again.
func (b *Bouncer) standsAsRecorded(round int) bool {
	if b.decisionEscalationOpen(round) {
		return false
	}
	_, _, escalated, _ := readEscalation(b.cfg.RunDir, round)
	_, _, _, decided, _ := readCirclingDecision(b.cfg.RunDir, round)
	return escalated || decided
}

// judgmentRefusal returns why the judge's verdict and ledger for round do not stand, or "" when they do.
// A CONVERGED verdict is refused over an open BLOCKING ledger entry.
// It is also refused when the review does not parse or carries a BLOCKING finding.
// Any verdict of round 2 or later is refused when its ledger drops a key of the previous round's ledger.
// Only keys are compared; a previous ledger that cannot be read or parsed is warned about and skips that check.
// It reads only on-disk state under the run directory, so a harvest and a later replay of the same round agree.
func (b *Bouncer) judgmentRefusal(round int, verdict bouncerVerdict, ledger ledgerFile) string {
	return b.refusalLeavingOut(round, verdict, ledger, "")
}

// refusalLeavingOut returns why round's judgment does not stand, or "" when it does.
// It leaves out the findings and open ledger entries of class leftOut from the BLOCKING checks.
// An empty leftOut counts every class, and an open BLOCKING entry with no class is always counted.
func (b *Bouncer) refusalLeavingOut(round int, verdict bouncerVerdict, ledger ledgerFile, leftOut burlerengine.Class) string {
	if verdict == verdictConverged {
		for _, entry := range ledger.Entries {
			if entry.Status == "open" && entry.Severity == burlerengine.SeverityBlocking && (leftOut == "" || entry.Class != leftOut) {
				return fmt.Sprintf("ledger key %q is open at severity BLOCKING", entry.Key)
			}
		}
		reviewRaw, err := os.ReadFile(filepath.Join(b.cfg.RunDir, b.cfg.ReportName(round)))
		if err != nil {
			return fmt.Sprintf("the review is unreadable: %v", err)
		}
		_, findings, err := burlerengine.ParseReview(reviewRaw)
		if err != nil {
			return fmt.Sprintf("the review does not parse: %v", err)
		}
		for _, finding := range findings {
			if finding.Severity == burlerengine.SeverityBlocking && (leftOut == "" || finding.Class != leftOut) {
				return fmt.Sprintf("review finding %q is BLOCKING", finding.ID)
			}
		}
	}
	return b.droppedKeyRefusal(round, ledger)
}

// parentFindingsRefusal returns why a verdict of the round whose parent-review ask is numbered number does not stand.
// It returns "" when the verdict stands.
// A CONVERGED verdict is refused while the parent's report holds findings.
// Any other verdict, a round with no ask, and an ask that is not done stand.
// A record or report that cannot be read is warned about and lets the verdict stand.
// The parent seat never fails the round.
func (b *Bouncer) parentFindingsRefusal(verdict bouncerVerdict, number int) string {
	if verdict != verdictConverged || number == 0 {
		return ""
	}
	record, _, err := burlerengine.ReadParentAsks(b.cfg.Parent.Files)
	if err != nil {
		logger.Warn("shedadapters: bouncer could not read the parent-review ask record; the verdict stands", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "ask", number, "cause", err)
		return ""
	}
	ask, found := record.Ask(number)
	if !found || ask.State != burlerengine.ParentAskDone {
		return ""
	}
	report, err := burlerengine.ReadParentReport(ask.Report)
	if err != nil {
		logger.Warn("shedadapters: bouncer could not read the parent's report; the verdict stands", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "ask", number, "cause", err)
		return ""
	}
	if len(report.Findings) == 0 {
		return ""
	}
	return fmt.Sprintf("the parent's report %s holds findings, which rule out CONVERGED", ask.Report)
}

// droppedKeyRefusalPrefix is the text every dropped-key refusal reason starts with.
const droppedKeyRefusalPrefix = "the ledger drops key "

// droppedKeyRefusal returns why round's ledger does not stand when it drops a key of the previous round's ledger.
// It returns "" when the ledger keeps every key.
// Only keys are compared; a previous ledger that cannot be read or parsed is warned about and skips the check.
func (b *Bouncer) droppedKeyRefusal(round int, ledger ledgerFile) string {
	if round < 2 {
		return ""
	}
	previousRaw, err := os.ReadFile(ledgerPath(b.cfg.RunDir, round-1))
	var previous ledgerFile
	if err == nil {
		previous, err = parseLedger(previousRaw)
	}
	if err != nil {
		logger.Warn("shedadapters: bouncer previous ledger unusable, skipping the dropped-key check", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
		return ""
	}
	kept := make(map[string]bool, len(ledger.Entries))
	for _, entry := range ledger.Entries {
		kept[entry.Key] = true
	}
	for _, entry := range previous.Entries {
		if !kept[entry.Key] {
			return fmt.Sprintf("%s%q of round %d's ledger", droppedKeyRefusalPrefix, entry.Key, round-1)
		}
	}
	return ""
}

// rejudge retires a refused judgment: it archives the round's three judge outputs, so the round reads as unjudged.
// It archives the round's fix verification too, since that ruled on the retired ledger's keys.
// It then degrades with a Reason naming the verdict and the cause, and the next call re-judges the round.
// rejudge itself writes none of those files.
// The Stuck spends one counted bounce unit, is never BudgetExempt and never escalates,
// so a segment at its budget halts on it.
// A failed archive degrades naming that failure instead.
func (b *Bouncer) rejudge(ctx context.Context, round int, verdict bouncerVerdict, cause string) (shedengine.Outcome, shedengine.OutputPointer, error) {
	retired := append(judgeOutputs(b.cfg.RunDir, round), verificationPath(b.cfg.RunDir, round))
	if err := archiveStaleOutputs(retired, b.cfg.Now); err != nil {
		return b.degrade(ctx, "shedadapters: bouncer failed to archive a refused judgment's outputs", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
	}
	return b.degrade(ctx, fmt.Sprintf("shedadapters: bouncer refused round %d's %s judgment: %s; way forward: the round is re-judged", round, verdict, cause), "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "verdict", verdict)
}

// settle reads round's verdict file and maps its verdict onto shedengine's contract.
// judged(round) has already proved the file parses.
//
// On verdictConverged, settle first calls b.cfg.CarryOver when non-nil, with the round's open findings;
// a failure of that seam is returned as settle's own error, before Approve and Commit.
// It then calls b.cfg.Approve when non-nil, then b.cfg.Commit when non-nil,
// and returns shedengine.Done with the round's ledger as the pointer.
// A non-nil error from either seam is returned as settle's own error, never routed through degrade:
// degrade only ever returns shedengine.Stuck, and no caller of it returns shedengine.Done,
// so a seam failure sent through it would silently turn an approval into a rejection.
// Approve runs before Commit, and a failing Approve skips Commit.
//
// On verdictContinue and verdictCircling, settle acts on the recorded decision for the round.
// It then acts on the bounce budget (see settleUnconverged).
// A CONTINUE that reaches neither calls ensureFocus(round + 1);
// it returns shedengine.Stuck with the same ledger pointer.
// It commits nothing: an unapproved artifact must not be committed,
// and a blocked run has already escalated to a human, who is the right party to judge the partial fixes.
// An undecided round is settled by the soft-cap rule, not a budget escalation.
// An escalation spawns nothing, and a re-call over the same on-disk state returns the same Awaiting.
//
// All three returns survive cancellation: a parsed verdict is the one case cancelErr never applies to.
// That rule says a parsed verdict is never retracted because the context was cancelled.
// It does not mean the branch performs no side effects:
// the approved branch's approve and commit attempts are made even under an already-cancelled context.
func (b *Bouncer) settle(ctx context.Context, round int, spawned bool) (shedengine.Outcome, shedengine.OutputPointer, error) {
	content, err := os.ReadFile(verdictPath(b.cfg.RunDir, round))
	if err != nil {
		// judged(round) already proved this file reads and parses.
		// Reaching here means the file vanished between that check and this read.
		// This producer's one-call-at-a-time contract never causes that on its own.
		return b.degrade(ctx, "shedadapters: bouncer verdict file vanished between judged and settle", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
	}
	verdict, _, err := parseVerdict(content)
	if err != nil {
		return b.degrade(ctx, "shedadapters: bouncer verdict file failed to parse in settle despite judged", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
	}

	ptr := shedengine.OutputPointer{Path: ledgerPath(b.cfg.RunDir, round)}

	if verdict == verdictCircling {
		if reason := b.unearnedCircling(round); reason != "" {
			logger.Warn("shedadapters: bouncer read an unearned CIRCLING verdict as CONTINUE", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "reason", reason)
			verdict = verdictContinue
		}
	}

	switch verdict {
	case verdictConverged:
		recorded, err := b.beginSettle(round)
		if err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		if err := b.writeCarryOver(round, discussionparser.CarryOverConverged); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		if err := b.approveAndCommit(); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		if err := b.finishSettle(recorded); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		return shedengine.Done, ptr, nil
	case verdictContinue, verdictCircling:
		return b.settleUnconverged(ctx, round, verdict, spawned, ptr)
	default:
		// Unreachable: parseVerdict only ever returns one of the three verdict constants.
		return b.degrade(ctx, "shedadapters: bouncer verdict file carries an unrecognized verdict", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "verdict", verdict)
	}
}

// unearnedCircling returns why a CIRCLING verdict for round does not stand, or "" when it does.
// It narrows CIRCLING to CONTINUE and nothing else.
// A round that already has a decision file stands as recorded.
// An unreadable decision file is left for settleUnconverged to degrade on.
// Otherwise the verdict stands only from CirclingCheckpoint on.
// It also needs a gating key open in this round and an earlier one.
// It reads only on-disk state, so a harvest and a later replay of the same round agree.
func (b *Bouncer) unearnedCircling(round int) string {
	_, _, _, exists, err := readCirclingDecision(b.cfg.RunDir, round)
	if err != nil || exists {
		return ""
	}
	if round < b.cfg.CirclingCheckpoint {
		return fmt.Sprintf("round %d is below the circling checkpoint %d", round, b.cfg.CirclingCheckpoint)
	}
	if len(circlingEvidence(b.cfg.RunDir, round)) == 0 {
		return "no gating finding is open in this round and an earlier one"
	}
	return ""
}

// settleUnconverged maps a CONTINUE or CIRCLING round onto the recorded decision, then onto the bounce budget.
// A decision file for the round is acted on first, whatever the budget.
// A continue below the hard cap returns Stuck.
// It is marked BudgetExempt when the decision's cause is budget or the budget is reached.
// A continue at or past the hard cap is moved aside (retireContinue), and the round re-escalates with cause hard-cap.
// A pending accept calls the CarryOver seam, settles its record, then approves and commits through approveAndCommit.
// A failed carry-over leaves the accept pending, so its re-call retries the write.
// A failed settle write is returned before Approve runs, so an accept never passes without its settled record.
// A settled accept is reachable here only through the entry-time attach branch.
// It degrades rather than settling twice.
// A malformed decision file degrades with the read error as the Reason.
// With no decision, the round takes the undecided path.
// That is the soft-cap rule, not a budget escalation (see settleUndecided).
// Below its window a CIRCLING verdict escalates with cause circling, and a CONTINUE returns Stuck.
func (b *Bouncer) settleUnconverged(ctx context.Context, round int, verdict bouncerVerdict, spawned bool, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	decision, cause, settled, exists, err := readCirclingDecision(b.cfg.RunDir, round)
	if err != nil {
		return b.degrade(ctx, fmt.Sprintf("shedadapters: bouncer circling decision for round %d is unreadable: %v; way forward: fix or delete %s, then run `lym loom start` to resume the round", round, err, circlingDecisionPath(b.cfg.RunDir, round)), "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
	}
	switch {
	case !exists:
		return b.settleUndecided(round, verdict, spawned, ptr)
	case decision == CirclingContinue:
		if b.atHardCap(round) {
			if err := b.retireContinue(round); err != nil {
				return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): retire the continue decision of round %d at the hard cap: %w; way forward: make the named path writable, then run `lym loom start`, which re-escalates the round", b.cfg.Name, bouncerEngineLabel, round, err)
			}
			return b.escalate(round, EscalationHardCap, ptr)
		}
		b.ensureFocus(round + 1)
		ptr.BudgetExempt = cause == EscalationBudget || b.budgetReached(round)
		return shedengine.Stuck, ptr, nil
	case settled:
		return b.degrade(ctx, fmt.Sprintf("shedadapters: bouncer circling accept for round %d is already settled; way forward: run `lym loom start`, which re-enters the segment and archives the settled round", round), "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round)
	}

	return b.acceptRound(round, ptr)
}

// retireContinue moves round's escalation record, parent notice and decision file aside, in that order.
// Each goes through archiveStaleOutputs to the timestamped sibling it names, which no reader opens.
// Absent files are skipped.
// A crash between the moves leaves a state the next call finishes.
// The decision file is still there, so the continue is retired again.
// A replay after the moves, before the fresh record, finds no decision file and no record.
// It settles as an undecided round.
func (b *Bouncer) retireContinue(round int) error {
	return archiveStaleOutputs([]string{
		escalationPath(b.cfg.RunDir, round),
		parentNoticePath(b.cfg.RunDir, round),
		circlingDecisionPath(b.cfg.RunDir, round),
	}, b.cfg.Now)
}

// atHardCap reports whether round is at or past the hard cap, raised by one when the segment holds a hard-cap grant.
// It reads the round number alone, never Shed's count.
// A new generation resets that count, while round numbers carry on.
// In an amendment the cap is AmendAllowance + 1, clamped to HardCap when HardCap is set.
// The soft-cap rule thus runs at the allowance's last round, and a CONTINUE one round later escalates.
func (b *Bouncer) atHardCap(round int) bool {
	hardCap := b.cfg.HardCap
	if _, amendment := b.amendment(); amendment {
		hardCap = b.cfg.AmendAllowance + 1
		if b.cfg.HardCap > 0 {
			hardCap = min(hardCap, b.cfg.HardCap)
		}
	}
	return hardCap > 0 && round >= hardCap+grantedRounds(b.cfg.RunDir)
}

// acceptRound passes round on a recorded accept decision, a parent's or an automatic one.
// It calls the CarryOver seam with CarryOverAccepted and settles the decision record.
// It then approves and commits through approveAndCommit, and returns Done with ptr.
// A failed carry-over leaves the accept pending, so its re-call retries the write;
// a failed settle write is returned before Approve runs.
func (b *Bouncer) acceptRound(round int, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	recorded, err := b.beginSettle(round)
	if err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if err := b.writeCarryOver(round, discussionparser.CarryOverAccepted); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if err := settleCirclingAccept(b.cfg.RunDir, round); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): settle circling accept: %w", b.cfg.Name, bouncerEngineLabel, err)
	}
	if err := b.approveAndCommit(); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if err := b.finishSettle(recorded); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	return shedengine.Done, ptr, nil
}

// settleUndecided settles a CONTINUE or CIRCLING round that has no decision file.
// It maps the round onto an accept, an escalation, a rule-made continue or a plain Stuck.
// The soft-cap window is open when the budget is reached by Shed's count.
// It is also open when the round is at or past the hard cap by its number,
// so a round past a new generation that reset Shed's count is still settled by the rule.
// In order:
// first, in an open window, BlockingEscalates applies.
// A round escalates with cause budget when its ledger cannot be read.
// It does so too when the ledger holds an open BLOCKING entry that the fix verification leaves open.
// The detail names the open keys, and an escalation already recorded for the round is returned as recorded.
// Second, AutoAccept applies with the soft cap reached, a harvest (spawned) and no escalation record.
// The round then records an automatic accept and passes through acceptRound.
// Third, a stalemate escalates with cause stalemate, which the round's own stalemate record always answers again.
// In an open window a stalemate yields to softCapRule when its ledger holds no design-wrong entry.
// Outside the window, a fixer may defer a carried finding again in a round with no escalation record.
// Such a round escalates with cause stalemate too.
// The detail names each such finding and the fixer's reason.
// Fourth, an open window or a CIRCLING verdict over a round whose escalation record exists or cannot be read escalates:
// the escalation returns the recorded Awaiting, or the unreadable-record Stuck.
// Fifth, an open window runs softCapRule.
// Sixth, a CIRCLING verdict escalates with cause circling,
// and a CONTINUE calls ensureFocus(round + 1) and returns Stuck.
// A round whose live gate is red, or whose live state cannot be read, skips the automatic accept at the second step.
// It escalates with cause budget instead.
//
// Bound: the rule accepts fixes no reviewer saw only when no open BLOCKING or MEDIUM entry is tagged design-wrong.
// It buys rounds past the soft cap one at a time and never at or past the hard cap.
func (b *Bouncer) settleUndecided(round int, verdict bouncerVerdict, spawned bool, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	softCapReached := b.budgetReached(round)
	windowOpen := softCapReached || b.atHardCap(round)
	_, _, escalated, readErr := readEscalation(b.cfg.RunDir, round)

	if windowOpen {
		if detail, unreadable := b.blockingEscalationDetail(round, ""); detail != "" {
			return b.escalateWith(round, EscalationBudget, detail, unreadable, ptr)
		}
	}
	if softCapReached && b.cfg.AutoAccept && spawned && readErr == nil && !escalated {
		if detail, state := b.liveRedDetail(round); detail != "" {
			return b.escalateRecording(round, EscalationBudget, detail, func() escalationState { return state }, ptr)
		}
		if err := recordAutoAccept(b.cfg.RunDir, round); err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): record automatic accept: %w", b.cfg.Name, bouncerEngineLabel, err)
		}
		return b.acceptRound(round, ptr)
	}
	if b.stalemated(round, windowOpen) {
		return b.escalate(round, EscalationStalemate, ptr)
	}
	if !windowOpen && !escalated && readErr == nil {
		if detail := redeferredCarriedDetail(b.cfg.RunDir, round); detail != "" {
			return b.escalateWith(round, EscalationStalemate, detail, false, ptr)
		}
	}
	if (windowOpen || verdict == verdictCircling) && (escalated || readErr != nil) {
		return b.escalate(round, EscalationBudget, ptr)
	}
	if windowOpen {
		return b.softCapRule(round, verdict, ptr)
	}
	if verdict == verdictCircling {
		return b.escalate(round, EscalationCircling, ptr)
	}
	b.ensureFocus(round + 1)
	if !spawned {
		// A CONTINUE replay means the round producer handed control back without producing a new report.
		logger.Warn("shedadapters: bouncer replayed a CONTINUE verdict with no new spawn", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round)
	}
	return shedengine.Stuck, ptr, nil
}

// softCapRule settles a round in the soft-cap window from the judge's fix tags, in order:
// first, a review that does not parse or a ledger that cannot be read escalates with cause budget:
// every caller reaches this rule through a verdict that already parsed the ledger, so this is a fail-loud guard;
// second, a ledger with no design-wrong entry records an automatic accept and passes through acceptRound;
// acceptRound carries the open findings into `## Open risks`, where the recipe sets carry_over.
// It writes no escalation record or parent notice.
// a round whose live gate is red, or whose live state cannot be read, escalates with cause budget instead of accepting;
// third, a round at or past the hard cap escalates with cause hard-cap;
// fourth, a CIRCLING verdict escalates with cause circling, as does a design-wrong key open in both ledgers:
// this round's and the previous round's, when that round's decision is a recorded continue;
// an unreadable previous decision or ledger escalates with cause budget;
// fifth, an automatic continue is recorded, round + 1 gets its focus file, and the round returns a budget-exempt Stuck.
// Only the immediately previous round is consulted, so a key that was LOW, NIT or mechanical there does not return.
// It reads only files in the run directory, so a harvest and a replay settle alike.
//
// Bound: the rule accepts fixes no reviewer saw only when no open BLOCKING or MEDIUM entry is tagged design-wrong.
// A finding the judge mis-tags as mechanical lets an unreviewed design change through.
// The soft-cap window bounds that, and so does the carry-over into `## Open risks`, which the recipe sets.
// The decision file's automatic flag bounds it too.
func (b *Bouncer) softCapRule(round int, verdict bouncerVerdict, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if row := reviewFactsRow(b.cfg.RunDir, round, b.cfg.ReportName); row.Err != "" {
		logger.Warn("shedadapters: soft-cap rule could not read the round's review, escalating", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", row.Err)
		return b.escalate(round, EscalationBudget, ptr)
	}
	ledger, err := readLedger(b.cfg.RunDir, round)
	if err != nil {
		logger.Warn("shedadapters: soft-cap rule could not read the round's ledger, escalating", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
		return b.escalate(round, EscalationBudget, ptr)
	}
	current := designWrongKeys(ledger)
	if len(current) == 0 {
		if detail, state := b.liveRedDetail(round); detail != "" {
			return b.escalateRecording(round, EscalationBudget, detail, func() escalationState { return state }, ptr)
		}
		if err := recordAutoAccept(b.cfg.RunDir, round); err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): record automatic accept: %w", b.cfg.Name, bouncerEngineLabel, err)
		}
		return b.acceptRound(round, ptr)
	}
	if b.atHardCap(round) {
		return b.escalate(round, EscalationHardCap, ptr)
	}
	if verdict == verdictCircling {
		return b.escalate(round, EscalationCircling, ptr)
	}
	if round >= 2 {
		previousDecision, _, _, previousExists, err := readCirclingDecision(b.cfg.RunDir, round-1)
		if err != nil {
			logger.Warn("shedadapters: soft-cap rule could not read the previous round's decision, escalating", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
			return b.escalate(round, EscalationBudget, ptr)
		}
		if previousExists && previousDecision == CirclingContinue {
			previousLedger, err := readLedger(b.cfg.RunDir, round-1)
			if err != nil {
				logger.Warn("shedadapters: soft-cap rule could not read the previous round's ledger, escalating", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
				return b.escalate(round, EscalationBudget, ptr)
			}
			previous := designWrongKeys(previousLedger)
			for key := range current {
				if previous[key] {
					return b.escalate(round, EscalationCircling, ptr)
				}
			}
		}
	}
	if err := recordAutoContinue(b.cfg.RunDir, round); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): record automatic continue: %w", b.cfg.Name, bouncerEngineLabel, err)
	}
	b.ensureFocus(round + 1)
	ptr.BudgetExempt = true
	return shedengine.Stuck, ptr, nil
}

// blockingEscalationDetail returns the budget escalation detail of a round that BlockingEscalates escalates.
// That is a round whose ledger cannot be read.
// It is also a round whose ledger holds an open BLOCKING entry that the fix verification leaves open.
// The detail names each such key.
// The verification first closes each entry whose finding the fixer reported fixed and a verifier pass confirms.
// An entry of class leftOut is not counted.
// An empty leftOut counts every class, and an entry with no class always counts.
// It returns "" when neither BlockingEscalates nor SpentBudgetEscalates applies, or no counted entry stays open.
// unreadable reports that the detail is the ledger's read failure.
func (b *Bouncer) blockingEscalationDetail(round int, leftOut burlerengine.Class) (detail string, unreadable bool) {
	if !b.blockingEscalates() {
		return "", false
	}
	keys, err := b.openBlockingKeys(round, leftOut)
	if err != nil {
		return fmt.Sprintf("the round's ledger could not be read, so the spent budget cannot settle as an accept: %v", err), true
	}
	if len(keys) == 0 {
		return "", false
	}
	keys, note := b.closeVerifiedBlocking(round, keys)
	if len(keys) == 0 {
		return "", false
	}
	detail = fmt.Sprintf("the spent budget leaves BLOCKING findings open (%s), which no automatic accept passes%s", strings.Join(keys, ", "), acceptOrContinueOffer)
	if note != "" {
		detail += "; " + note
	}
	return detail, false
}

// blockingEscalates reports whether a spent budget over an open BLOCKING entry escalates:
// BlockingEscalates is set, or SpentBudgetEscalates answers true.
func (b *Bouncer) blockingEscalates() bool {
	return b.cfg.BlockingEscalates || (b.cfg.SpentBudgetEscalates != nil && b.cfg.SpentBudgetEscalates())
}

// openBlockingKeys returns the keys of round's ledger entries that are open at severity BLOCKING, in ledger order.
// It leaves out the entries of class leftOut; an empty leftOut counts every class.
// A ledger that cannot be read or parsed is an error.
func (b *Bouncer) openBlockingKeys(round int, leftOut burlerengine.Class) ([]string, error) {
	ledger, err := readLedger(b.cfg.RunDir, round)
	if err != nil {
		return nil, err
	}
	return openBlockingKeysOf(ledger, leftOut), nil
}

// openBlockingKeysOf returns the keys of ledger's entries that are open at severity BLOCKING, in ledger order.
// It leaves out the entries of class leftOut; an empty leftOut counts every class.
func openBlockingKeysOf(ledger ledgerFile, leftOut burlerengine.Class) []string {
	var keys []string
	for _, entry := range ledger.Entries {
		if entry.Status == "open" && entry.Severity == burlerengine.SeverityBlocking && (leftOut == "" || entry.Class != leftOut) {
			keys = append(keys, entry.Key)
		}
	}
	return keys
}

// liveRedDetail returns the escalation detail of a round whose live gate is red or whose live state cannot be read,
// and the state that same read gives the round's escalation record.
// The detail is "" when LiveRed is unset or answers false, the one case a spent budget may settle as an accept.
func (b *Bouncer) liveRedDetail(round int) (string, escalationState) {
	if b.cfg.LiveRed == nil {
		return "", escalationState{}
	}
	red, err := b.cfg.LiveRed(round)
	if err != nil {
		return fmt.Sprintf("the round's live report could not be read, so the spent budget cannot settle as an accept: %v", err), escalationState{unreadable: true}
	}
	if red {
		return "the round's live report is red, so the spent budget cannot settle as an accept", escalationState{liveRed: true}
	}
	return "", escalationState{}
}

// softCapWindowOpen reports whether round is in the soft-cap window:
// the budget is reached by Shed's count, or the round is at or past the hard cap by its number.
func (b *Bouncer) softCapWindowOpen(round int) bool {
	return b.budgetReached(round) || b.atHardCap(round)
}

// budgetReached reports whether the segment's bounce budget is spent.
// The comparison is count >= budget, the same one Shed applies to the history it read before appending.
// In an amendment the budget is AmendAllowance, clamped to the seam's own budget.
// An unwired seam, an unknown count and an errored read each report false,
// so a CONTINUE then takes Shed's generic budget block, which applies the perch's budget.
func (b *Bouncer) budgetReached(round int) bool {
	if b.cfg.Bounces == nil {
		return false
	}
	count, budget, ok, err := b.cfg.Bounces()
	if err != nil {
		logger.Warn("shedadapters: bouncer bounce-budget seam failed; treating the budget as not reached", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
		return false
	}
	if _, amendment := b.amendment(); amendment {
		budget = min(budget, b.cfg.AmendAllowance)
	}
	return ok && count >= budget
}

// escalate hands round to the run's parent with no cause detail and returns the outcome of that hand-off.
// A budget escalation with no detail is raised only over an input that could not be read, so its record says so.
func (b *Bouncer) escalate(round int, cause EscalationCause, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return b.escalateWith(round, cause, "", cause == EscalationBudget, ptr)
}

// escalateWith escalates round as escalateRecording does, reading the record's state when the record is written.
// unreadable marks an escalation raised over an input that could not be read.
func (b *Bouncer) escalateWith(round int, cause EscalationCause, detail string, unreadable bool, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	return b.escalateRecording(round, cause, detail, func() escalationState { return b.escalationState(round, unreadable) }, ptr)
}

// escalateRecording hands round to the run's parent and returns Awaiting with the ledger pointer and the parent notice.
// A round that already carries an escalation record rewrites nothing;
// it returns the same Awaiting, built from the record's cause, notice and operator-alone mark.
// Otherwise it renders the brief and the one-line notice, and writes the record through writeEscalation.
// The record carries the marks state returns, called only for a new record, and the hard-cap and operator-alone marks.
// The brief carries the detail in its cause_detail marker.
// For a round that awaits the operator, the brief, notice and Reason name the operator's ways forward, not an accept.
// A new record with cause circling, budget or hard-cap first calls the OnHalt seam, so a campaign reaps as it halts.
// A failing OnHalt warns and adds its way forward to the detail, and the escalation goes on.
// A failed render warns and degrades to the plain Reason with no notice, while the record frontmatter is still written.
// It calls ensureFocus(round + 1) so a continue resumes into a prepared round.
func (b *Bouncer) escalateRecording(round int, cause EscalationCause, detail string, state func() escalationState, ptr shedengine.OutputPointer) (shedengine.Outcome, shedengine.OutputPointer, error) {
	unreadableRecord := func(err error) (shedengine.Outcome, shedengine.OutputPointer, error) {
		return shedengine.Stuck, shedengine.OutputPointer{Reason: fmt.Sprintf("shedadapters: bouncer escalation record for round %d is unreadable: %v; way forward: fix or delete the file the error names, then run `lym loom start`, which re-escalates the round", round, err)}, nil
	}
	recordedCause, notice, exists, err := readEscalation(b.cfg.RunDir, round)
	if err != nil {
		return unreadableRecord(err)
	}

	briefPath := ""
	awaitsOperator := false
	if exists {
		header, _, err := readEscalationHeader(b.cfg.RunDir, round)
		if err != nil {
			return unreadableRecord(err)
		}
		cause, awaitsOperator = recordedCause, header.AwaitsOperator
		briefPath = escalationPath(b.cfg.RunDir, round)
	} else {
		if b.cfg.OnHalt != nil && (cause == EscalationCircling || cause == EscalationBudget || cause == EscalationHardCap) {
			if err := b.cfg.OnHalt(); err != nil {
				logger.Warn("shedadapters: bouncer halt seam failed; escalating anyway", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
				haltNote := fmt.Sprintf("the sandbox reap at the halt failed: %v; way forward: run `lym harden sandbox clear` in the task worktree", err)
				detail = strings.TrimSpace(detail + " " + haltNote)
			}
		}
		recorded := state()
		recorded.atHardCap = b.atHardCap(round)
		recorded.awaitsOperator = b.awaitsOperator(round, recorded)
		awaitsOperator = recorded.awaitsOperator
		if awaitsOperator {
			detail = strings.Replace(detail, acceptOrContinueOffer, "", 1)
			detail = strings.TrimSpace(detail + " " + b.operatorSettles("This round", "`") + ".")
		}
		brief, renderedNotice, rerr := b.renderEscalation(round, cause, detail, awaitsOperator)
		if rerr != nil {
			logger.Warn("shedadapters: bouncer escalation render failed; escalating with the plain Reason", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", rerr)
		}
		if err := writeEscalation(b.cfg.RunDir, round, cause, brief, renderedNotice, recorded); err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): %w; way forward: make the named path writable, then run `lym loom start`, which re-escalates the round", b.cfg.Name, bouncerEngineLabel, err)
		}
		notice = renderedNotice
		if rerr == nil {
			briefPath = escalationPath(b.cfg.RunDir, round)
		}
	}

	b.ensureFocus(round + 1)
	return shedengine.Awaiting, shedengine.OutputPointer{Path: ptr.Path, Reason: b.escalationReason(round, cause, briefPath, awaitsOperator), ParentNotice: notice}, nil
}

// awaitsOperator reports whether round's new escalation, whose record carries recorded, is the operator's alone.
// No continue runs at or past the hard cap, and no accept passes there either while two conditions hold.
// The first is that HardCapOperatorAlone answers true.
// The second is an open BLOCKING ledger entry, an unreadable ledger, a red live gate or an unread input in the round.
// An unreadable review or earlier circling decision is such an input.
// Such a round therefore awaits the operator, who can change either condition.
func (b *Bouncer) awaitsOperator(round int, recorded escalationState) bool {
	if !b.atHardCap(round) || b.cfg.HardCapOperatorAlone == nil || !b.cfg.HardCapOperatorAlone() {
		return false
	}
	if recorded.unreadable || recorded.liveRed {
		return true
	}
	// The accept refusal also counts these two reads as inputs of the round.
	if _, err := deferredBlockingFindings(b.cfg.RunDir, round); err != nil {
		return true
	}
	if _, err := budgetContinueSpent(b.cfg.RunDir, round); err != nil {
		return true
	}
	keys, err := b.openBlockingKeys(round, "")
	return err != nil || len(keys) > 0
}

// operatorSettles renders why a round that awaits the operator does so, with subject naming the round,
// and the operator's two ways to settle it, each verb enclosed in quote.
func (b *Bouncer) operatorSettles(subject, quote string) string {
	verbSuffix := ""
	if b.cfg.Slug != "" {
		verbSuffix = " " + b.cfg.Slug
	}
	return fmt.Sprintf("%s is at or past the perch's hard cap and holds what no accept passes while the settlement table's `accept-held` cell for the run reads held, so only the operator settles it: "+
		"change what sets that cell, the `accept-held` override in %s, a beam.yaml that does not read or a %s value that does not read, as `lym beam autonomy` shows, and run %slym loom circling accept%s%s, "+
		"or raise %s and run %slym loom circling continue%s%s",
		subject, autonomyCellsKeyName, autonomyLevelKeyName, quote, verbSuffix, quote, b.bindingCapName(), quote, verbSuffix, quote)
}

// bindingCapName names what the operator raises to let a round past the hard cap run.
// In an amendment the allowance binds when it holds the cap below the perch's own, and both bind where they are equal.
func (b *Bouncer) bindingCapName() string {
	const perchCap = "the perch's hard cap"
	if _, amendment := b.amendment(); !amendment {
		return perchCap
	}
	allowanceCap := b.cfg.AmendAllowance + 1
	switch {
	case b.cfg.HardCap == 0 || allowanceCap < b.cfg.HardCap:
		return amendAllowanceKeyName
	case allowanceCap == b.cfg.HardCap:
		return "both " + perchCap + " and " + amendAllowanceKeyName
	}
	return perchCap
}

// escalationState reads what a new escalation record of round carries:
// unreadable, or a LiveRed seam that errs, marks it unreadable, and a seam that answers red marks the live gate red.
func (b *Bouncer) escalationState(round int, unreadable bool) escalationState {
	state := escalationState{unreadable: unreadable}
	if b.cfg.LiveRed == nil {
		return state
	}
	red, err := b.cfg.LiveRed(round)
	if err != nil {
		state.unreadable = true
		return state
	}
	state.liveRed = red
	return state
}

// renderEscalation renders round's escalation brief and parent notice stencils.
// The brief's decide step is the operator fragment when awaitsOperator is set.
// Otherwise it is the capped fragment at or past the hard cap and the open one below it.
// The brief's cause_detail marker carries detail and renders as nothing when detail is empty.
// The notice interpolates the slug and the brief path, then ends with the cause's way forward on the same line,
// or the operator's when awaitsOperator is set.
func (b *Bouncer) renderEscalation(round int, cause EscalationCause, detail string, awaitsOperator bool) (brief, notice string, err error) {
	briefTemplate, err := stencilstore.Read(b.cfg.StencilsDir, "bouncer-template-escalation")
	if err != nil {
		return "", "", fmt.Errorf("read escalation brief stencil: %w", err)
	}
	fragmentName := "bouncer-fragment-decide-open"
	switch {
	case awaitsOperator:
		fragmentName = "bouncer-fragment-decide-operator"
	case b.atHardCap(round):
		fragmentName = "bouncer-fragment-decide-capped"
	}
	fragmentTemplate, err := stencilstore.Read(b.cfg.StencilsDir, fragmentName)
	if err != nil {
		return "", "", fmt.Errorf("read escalation decide fragment: %w", err)
	}
	decideBytes, err := stencil.Fill(fragmentTemplate, map[string]string{"slug": b.cfg.Slug})
	if err != nil {
		return "", "", fmt.Errorf("fill escalation decide fragment: %w", err)
	}
	noticeTemplate, err := stencilstore.Read(b.cfg.StencilsDir, "bouncer-template-parent-notice")
	if err != nil {
		return "", "", fmt.Errorf("read parent notice stencil: %w", err)
	}
	briefBytes, err := stencil.FillOptional(briefTemplate, map[string]string{
		"segment":              b.cfg.Name,
		"slug":                 b.cfg.Slug,
		"round":                strconv.Itoa(round),
		"cause":                string(cause),
		"cause_detail":         detail,
		"review_path":          filepath.Join(b.cfg.RunDir, b.cfg.ReportName(round)),
		"ledger_path":          ledgerPath(b.cfg.RunDir, round),
		"verdict_path":         verdictPath(b.cfg.RunDir, round),
		"decision_record_path": b.cfg.DecisionRecordPath,
		"worktree":             b.cfg.WorktreeRoot,
		"decide_options":       strings.TrimSpace(string(decideBytes)),
		"judge_stencil_path":   stencilstore.Path(b.cfg.StencilsDir, "bouncer-template-judge"),
	}, []string{"cause_detail"})
	if err != nil {
		return "", "", fmt.Errorf("fill escalation brief stencil: %w", err)
	}
	noticeBytes, err := stencil.Fill(noticeTemplate, map[string]string{
		"slug":       b.cfg.Slug,
		"brief_path": escalationPath(b.cfg.RunDir, round),
	})
	if err != nil {
		return "", "", fmt.Errorf("fill parent notice stencil: %w", err)
	}
	return string(briefBytes), strings.TrimSpace(string(noticeBytes)) + " " + b.noticeWayForward(round, cause, awaitsOperator), nil
}

// noticeWayForward returns the clause of the parent notice that names how to settle round's escalation of cause.
// A round that awaits the operator names the operator's two ways forward, whatever the cause.
// For cause decision on an open scope, it opens with recording each answer through `lym loom decision add`.
// On a segment whose scope is closed, it opens with the bug-entry titles the record still takes.
// It then names ruling findings in scope, recording other calls as rulings and filing outside work as notes.
// Every cause then names the accept and continue verbs, and at or past the hard cap the accept verb alone.
func (b *Bouncer) noticeWayForward(round int, cause EscalationCause, awaitsOperator bool) string {
	if awaitsOperator {
		return "Way forward: " + b.operatorSettles("the round", `"`) + "."
	}
	decide := fmt.Sprintf(`"lym loom circling accept %s" or "lym loom circling continue %s"`, b.cfg.Slug, b.cfg.Slug)
	if b.atHardCap(round) {
		decide = fmt.Sprintf(`"lym loom circling accept %s"`, b.cfg.Slug)
	}
	closedScope := fmt.Sprintf(`the task's scope is closed, so only a bug entry's "%s" or "%s" entry is still recorded, with "lym loom decision add %s --by parent"`, gateslot.NoTestSeamTitle, gateslot.NoBugFixedTitle, b.cfg.Slug)
	switch {
	case cause == EscalationDecision && b.cfg.ScopeClosed && !b.atHardCap(round):
		return fmt.Sprintf(`Way forward: %s: rule each finding the record already asks for in scope with "lym loom circling continue %s --in-scope <finding-id>", which hands it to the next round's fixer, record every other call on the run with "lym loom decision rule %s --by parent", file only work the run does not do as a board note in the task's project, and decide with %s.`, closedScope, b.cfg.Slug, b.cfg.Slug, decide)
	case cause == EscalationDecision && b.cfg.ScopeClosed:
		return fmt.Sprintf(`Way forward: %s: record every other call on the run with "lym loom decision rule %s --by parent", file only work the run does not do as a board note in the task's project, then decide with %s.`, closedScope, b.cfg.Slug, decide)
	case cause == EscalationDecision:
		return fmt.Sprintf(`Way forward: record each answer with "lym loom decision add %s --by parent", one entry per answered finding, then decide with %s.`, b.cfg.Slug, decide)
	}
	return fmt.Sprintf("Way forward: decide with %s.", decide)
}

// escalationReason is the Awaiting Reason of an escalated round.
// It names the segment, the round, the cause and, when one was rendered, the brief path.
// It also names the verbs that record the decision and the resume command.
// The circling verbs take the slug, while the resume command addresses the cwd worktree's own run.
// At or past the hard cap, whatever the cause, the decide clause names accept alone.
// For a round that awaits the operator, it names the operator's two ways forward instead.
// For cause decision the decide clause opens with recording the answer through `lym loom decision add`.
// On a segment whose scope is closed, it opens with recording a bug entry's finding through that verb.
// It then names recording each other call as a ruling and filing only outside work as a board note.
func (b *Bouncer) escalationReason(round int, cause EscalationCause, briefPath string, awaitsOperator bool) string {
	verbSuffix := ""
	if b.cfg.Slug != "" {
		verbSuffix = " " + b.cfg.Slug
	}
	reason := fmt.Sprintf("bouncer %s: round %d escalated to the parent (cause: %s)", b.cfg.Name, round, cause)
	if briefPath != "" {
		reason += fmt.Sprintf("; brief at %s", briefPath)
	}
	recordAnswer := ""
	switch {
	case cause == EscalationDecision && b.cfg.ScopeClosed:
		recordAnswer = fmt.Sprintf("record a finding that asks only for a bug entry's `%s` or `%s` entry with `lym loom decision add%s --by parent`, "+
			"since the task's scope is closed, record every other call on the run with \"lym loom decision rule%s --by parent\", file only work the run does not do as a board note in the task's project, then ",
			gateslot.NoTestSeamTitle, gateslot.NoBugFixedTitle, verbSuffix, verbSuffix)
	case cause == EscalationDecision:
		recordAnswer = fmt.Sprintf("record the answer with `lym loom decision add%s`, then ", verbSuffix)
	}
	if awaitsOperator {
		return reason + fmt.Sprintf("; %s; %srun `lym loom resume` in the task worktree to resume", b.operatorSettles("the round", "`"), recordAnswer)
	}
	if b.atHardCap(round) {
		return reason + fmt.Sprintf("; the round is at or past the perch's hard cap, so it can only be accepted: %sdecide with `lym loom circling accept%s`, then run `lym loom resume` in the task worktree to resume", recordAnswer, verbSuffix)
	}
	return reason + fmt.Sprintf("; %sdecide with `lym loom circling accept%s` or `lym loom circling continue%s`, then run `lym loom resume` in the task worktree to resume", recordAnswer, verbSuffix, verbSuffix)
}

// seedCall runs the Bouncer's seed pass for round 1.
// It archives round 1's stale focus file and attempts the seed spawn.
// Each of the spawn's steps degrades no further than logging on failure.
// It then calls ensureFocus(1) regardless of what the spawn attempt reported.
// It returns shedengine.Stuck with an empty path.
// It consults cancelErr first, since a seed Stuck is not a verdict.
// When the generation record names a generation past 1, the Stuck is marked GenerationStart.
// That mark restarts the row's bounce count.
// A degraded seed returns before that point and never carries the mark.
func (b *Bouncer) seedCall(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	path := FocusPath(b.cfg.RunDir, 1)

	// A Bouncer told a Subject seam that answers keeps a generation record from its first seed on, generation 1 included.
	generationStart := false
	if _, ok, err := b.liveSubject(); err != nil {
		return "", shedengine.OutputPointer{}, err
	} else if ok {
		if err := b.startGeneration(); err != nil {
			return "", shedengine.OutputPointer{}, err
		}
		generation, _, err := readGenerationRecord(b.cfg.RunDir)
		if err != nil {
			return "", shedengine.OutputPointer{}, b.recordFailure("generation record", err)
		}
		generationStart = generation.Number > 1
	}

	if err := b.runSeedSpawn(path); err != nil {
		return b.degrade(ctx, "shedadapters: bouncer failed to archive a stale round-1 focus file", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", 1, "cause", err)
	}

	// ensureFocus keys on the focus file's state rather than on the spawn's outcome.
	// So a spawn that wrote real targeting and then hit a run error keeps its file.
	// The file is not replaced with two empty lists.
	b.ensureFocus(1)

	if cerr := cancelErr(ctx, b.cfg.Name, bouncerEngineLabel); cerr != nil {
		return "", shedengine.OutputPointer{}, cerr
	}
	return shedengine.Stuck, shedengine.OutputPointer{GenerationStart: generationStart}, nil
}

// rubricNotes gathers the notes that fill the rubric's markers.
// Each note is blank when no function is configured for it.
func (b *Bouncer) rubricNotes() RubricNotes {
	notes := RubricNotes{GateTiers: b.cfg.GateTiers, Amendment: AmendmentNote(b.cfg.RunDir), ReviewInput: ReviewInputNote(b.cfg.RunDir)}
	if b.cfg.WebsterRecord != nil {
		notes.WebsterRecord = b.cfg.WebsterRecord()
	}
	if b.cfg.ReviewBase != nil {
		base, err := b.cfg.ReviewBase()
		if err != nil {
			logger.Warn("shedadapters: Bouncer: read the review base", "bouncer", b.cfg.Name, "error", err)
		}
		notes.ReviewBase = base
	}
	return notes
}

// runSeedSpawn attempts one seed pass writing focusPath.
// It probes for a still-live seed run and waits on that when one is found.
// Otherwise it archives the stale focus file and spawns a fresh seed.
// Each step logs a logger.Warn and returns without further action on failure.
// That leaves whatever ensureFocus(1) later finds on disk, or does not find, as the caller's only signal.
//
// The one exception is the archive step: its failure is returned, so the caller can degrade.
// A failed archive leaves a stale focus file at the spawn's declared output path.
// Shuttle's own spec validation then rejects that spawn.
// Continuing would spend the segment's budget on a spawn that cannot start.
//
// The probe runs before the archive.
// Archiving renames the very file a live seed agent is about to write.
// Shuttle's Wait polls for bare existence at that path.
// Archiving first would therefore make an attached seed unable to ever classify done.
func (b *Bouncer) runSeedSpawn(focusPathValue string) error {
	engine := b.cfg.Shuttle.EngineName(b.cfg.Models.Seed)
	prompt, err := b.RenderSeedPrompt(engine, focusPathValue)
	if err != nil {
		logger.Warn(renderFailureReason(err), "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", 1, "cause", renderFailureCause(err))
		return nil
	}

	spec := shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		OutputFiles:  []string{focusPathValue},
		ModelChoice:  b.cfg.Models.Seed,
		Role:         b.role(bouncerSeedRole),
		RowName:      b.cfg.Name,
		Segment:      b.colorSegment(),
		Round:        "1",
		ConfigRole:   agentconfig.RoleBouncerSeed,
	}

	result, attached, err := b.cfg.Shuttle.Attach(spec)
	if err != nil {
		logger.Warn("shedadapters: bouncer seed attach probe failed", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", 1, "cause", err)
		return nil
	}
	if attached {
		logger.Info("shedadapters: attached to a live bouncer seed run instead of respawning", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", 1, "sessionID", result.SessionID, "strandGUID", result.StrandGUID)
	} else {
		if err := archiveStaleOutputs([]string{focusPathValue}, b.cfg.Now); err != nil {
			return err
		}
		result, err = b.cfg.Shuttle.Run(spec)
		if err != nil {
			logger.Warn("shedadapters: bouncer seed shuttle run failed", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", 1, "cause", err)
			return nil
		}
	}

	b.recordPass(1, true, result)
	if result.Outcome != shuttleengine.OutcomeDone {
		logger.Warn("shedadapters: bouncer seed run did not complete", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", 1, "outcome", result.Outcome)
	}
	return nil
}

// promptRenderError is a prompt render failure carrying the degrade reason its caller logs.
type promptRenderError struct {
	reason string
	err    error
}

func (e *promptRenderError) Error() string { return e.reason + ": " + e.err.Error() }

func (e *promptRenderError) Unwrap() error { return e.err }

// renderFailureReason returns the degrade reason of a prompt render error, or its text when it carries none.
func renderFailureReason(err error) string {
	var failure *promptRenderError
	if errors.As(err, &failure) {
		return failure.reason
	}
	return err.Error()
}

// renderFailureCause returns the underlying error of a prompt render error, or err itself when it carries none.
func renderFailureCause(err error) error {
	var failure *promptRenderError
	if errors.As(err, &failure) {
		return failure.err
	}
	return err
}

// defaultSeedStencil is the seed template of a Bouncer told no SeedStencil.
const defaultSeedStencil = "bouncer-template-seed"

// seedBriefMarker is the marker a recipe's own seed template carries the told SeedBrief in.
const seedBriefMarker = "seed_brief"

// RenderSeedPrompt fills the seed pass's prompt for the named engine, from SeedStencil or the shared seed template.
// The prompt names focusPath as the file the seed writes and carries the rubric, the artifacts and the directives,
// and the seed brief when SeedBrief is set.
// The edit directive is the engine's own copy.
// It fails when the template, rubric, seed brief or a directive cannot be read or filled.
func (b *Bouncer) RenderSeedPrompt(engine, focusPath string) (string, error) {
	seedStencil := b.cfg.SeedStencil
	if seedStencil == "" {
		seedStencil = defaultSeedStencil
	}
	seedTemplate, err := stencilstore.Read(b.cfg.StencilsDir, seedStencil)
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer seed template unreadable", err}
	}

	rubric, err := ReadRubric(b.cfg.StencilsDir, b.cfg.RubricStencil, b.cfg.SpecsDir, b.rubricNotes())
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer rubric unreadable", err}
	}

	parentDirective, err := parentdirective.HandBack(b.cfg.StencilsDir, b.cfg.ParentName)
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer parent directive unreadable", err}
	}

	editDirective, err := editdirective.Directive(b.cfg.StencilsDir, engine)
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer edit directive unreadable", err}
	}

	seedValues := map[string]string{
		"rubric":                   rubric,
		"artifacts":                strings.Join(b.cfg.ArtifactPaths, "\n"),
		"round":                    "1",
		"focus_path":               focusPath,
		parentdirective.MarkerName: parentDirective,
		editdirective.MarkerName:   editDirective,
	}
	if b.cfg.SeedBrief != nil {
		brief, err := b.cfg.SeedBrief()
		if err != nil {
			return "", &promptRenderError{"shedadapters: bouncer seed brief unreadable", err}
		}
		seedValues[seedBriefMarker] = brief
	}
	// The seed judges no round, so there is nothing settled for it to exclude;
	// only the judge call is asked for exclude_lenses.
	maps.Copy(seedValues, focusSchemaMarkers(false))
	prompt, err := stencil.Fill(seedTemplate, seedValues)
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer seed prompt fill failed", err}
	}
	return string(prompt), nil
}

// excludesLenses reports whether round's judge asks for exclude_lenses.
// It also returns a note naming why the usage record could not answer, empty when it could.
// A Bouncer told no ClusterFans answers with ClusterExcludes.
// Otherwise the answer is true exactly when round ran a fan and round+1 resolves to that same fan.
// A record that is missing, does not decode, or lacks fans_recorded counts as a round that ran no fan.
// Such a record never fails the judge.
func (b *Bouncer) excludesLenses(round int) (bool, string) {
	if b.cfg.ClusterFans == nil {
		return b.cfg.ClusterExcludes, ""
	}
	fan, _, err := readRecordedFans(b.cfg.RunDir, round)
	if err != nil {
		return false, err.Error()
	}
	return fan != "" && fan == roundFan(b.cfg.ClusterFans, round+1), ""
}

// RenderJudgePrompt fills the judge pass's prompt for round for the named engine.
// The prompt carries the rubric, the round's facts file, the previous ledger when it parses, and the directives.
// The edit directive is the engine's own copy.
// It writes the round's facts file, which the prompt names, and so fails when that file cannot be written.
// It also fails when the template, rubric, a directive or the declared PATTERN changes cannot be read or filled.
func (b *Bouncer) RenderJudgePrompt(engine string, round int) (string, error) {
	reportPath := filepath.Join(b.cfg.RunDir, b.cfg.ReportName(round))

	// Use the literal "(none)", not an empty string: stencil.Fill errors on any marker resolving to empty.
	// A malformed previous ledger degrades to running the judge with no prior ledger rather than to Stuck.
	previousLedger := "(none)"
	if round >= 2 {
		prevPath := ledgerPath(b.cfg.RunDir, round-1)
		prevRaw, err := os.ReadFile(prevPath)
		switch {
		case err != nil:
			logger.Warn("shedadapters: bouncer previous ledger unreadable, falling back to (none)", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", err)
		default:
			if _, perr := parseLedger(prevRaw); perr != nil {
				logger.Warn("shedadapters: bouncer previous ledger unparseable, falling back to (none)", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", round, "cause", perr)
			} else {
				previousLedger = prevPath
			}
		}
	}

	judgeTemplate, err := stencilstore.Read(b.cfg.StencilsDir, "bouncer-template-judge")
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer judge template unreadable", err}
	}
	rubric, err := ReadRubric(b.cfg.StencilsDir, b.cfg.RubricStencil, b.cfg.SpecsDir, b.rubricNotes())
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer rubric unreadable", err}
	}
	declaredChanges, err := discussionparser.DeclaredPatternChanges(b.cfg.PatternRecordPath)
	if err != nil {
		return "", &promptRenderError{fmt.Sprintf("shedadapters: bouncer declared PATTERN changes unreadable: %v run `lym loom start` to re-step the row", err), err}
	}
	patternDirective, err := pattern.Directive(b.cfg.WorktreeRoot, b.cfg.StencilsDir, pattern.RoleJudge, declaredChanges)
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer pattern directive unreadable", err}
	}

	parentDirective, err := parentdirective.HandBack(b.cfg.StencilsDir, b.cfg.ParentName)
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer parent directive unreadable", err}
	}

	editDirective, err := editdirective.Directive(b.cfg.StencilsDir, engine)
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer edit directive unreadable", err}
	}

	outputs := judgeOutputs(b.cfg.RunDir, round)

	// The facts file is regenerated on every judge call, even one that attaches to a live judge.
	// The render is deterministic, so regenerating it on an attached call is harmless.
	// A write failure fails like an unreadable template, because the prompt would name a file that does not exist.
	excludesLenses, usageNote := b.excludesLenses(round)
	if err := writeRoundFacts(b.cfg.Name, b.cfg.RunDir, round, b.cfg.ReportName, excludesLenses, usageNote, b.cfg.RoundFacts); err != nil {
		return "", &promptRenderError{"shedadapters: bouncer facts file unwritable", err}
	}

	judgeValues := map[string]string{
		"rubric":          rubric,
		"facts_path":      factsPath(b.cfg.RunDir, round),
		"round":           strconv.Itoa(round),
		"next_round":      strconv.Itoa(round + 1),
		"decision_rule":   decisionRuleMarker(round, b.cfg.CirclingCheckpoint, b.cfg.FirstRaisedGates),
		"report_path":     reportPath,
		"previous_ledger": previousLedger,
		"verdict_path":    outputs[0],
		"ledger_path":     outputs[1],
		"focus_path":      outputs[2],

		parentdirective.MarkerName: parentDirective,
		editdirective.MarkerName:   editDirective,
	}
	if patternDirective != "" {
		judgeValues["pattern_directive"] = patternDirective
	}
	maps.Copy(judgeValues, focusSchemaMarkers(excludesLenses))
	prompt, err := stencil.FillOptional(judgeTemplate, judgeValues, []string{"pattern_directive"})
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer judge prompt fill failed", err}
	}
	return string(prompt), nil
}

// parentAsker returns the asker of the Bouncer's parent seat, which asks nothing for a Bouncer with none.
func (b *Bouncer) parentAsker() *parentAsker {
	return newParentAsker(b.cfg.Parent, b.cfg.Name, bouncerEngineLabel, b.cfg.RunDir, b.cfg.Now)
}

// renderParentReviewBlock returns the section of the judge's prompt that tells the judge to await the parent's review.
// It fails when the parent-review fragment cannot be read or filled.
func (b *Bouncer) renderParentReviewBlock() (string, error) {
	fragment, err := stencilstore.Read(b.cfg.StencilsDir, "bouncer-fragment-parent-review")
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer parent-review fragment unreadable", err}
	}
	block, err := stencil.Fill(fragment, map[string]string{})
	if err != nil {
		return "", &promptRenderError{"shedadapters: bouncer parent-review fragment fill failed", err}
	}
	return strings.TrimSpace(string(block)), nil
}

// judgeCall runs the Bouncer's per-round judge pass for round n.
// It reads the round's report and resolves the previous-ledger marker.
// When its seat asks before the judge, it sends the round's ask to the parent.
// The judge's prompt then tells the judge to wait for the answer.
// It then runs the judge spawn and harvests whatever the spawn produced.
// A judgment that provably happened after the run returns is acted on whatever the run reported.
// Without such a judgment, a judge run that died fails the call with the error judgeDiedError builds,
// so a judge that never gave a verdict spends no bounce budget.
// A run error without such a judgment fails the call the same way, with an error wrapping it.
// The call degrades on any other non-done outcome.
// It also degrades on an unreadable or unparseable verdict or ledger.
func (b *Bouncer) judgeCall(ctx context.Context, n int) (shedengine.Outcome, shedengine.OutputPointer, error) {
	reportPath := filepath.Join(b.cfg.RunDir, b.cfg.ReportName(n))
	reportRaw, err := os.ReadFile(reportPath)
	if err != nil {
		// Reading the report is what makes a truncated or empty write visible.
		// ResolveRound proved only that os.Stat succeeded,
		// so a report written by a round producer that died mid-write is still reachable here.
		return b.degrade(ctx, "shedadapters: bouncer report file unreadable", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n, "cause", err)
	}
	if strings.TrimSpace(string(reportRaw)) == "" {
		return b.degrade(ctx, "shedadapters: bouncer report file is empty", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n, "path", reportPath)
	}

	parentAsk := b.parentAsker().beforeJudgeAsk(n)

	engine := b.cfg.Shuttle.EngineName(b.cfg.Models.Judge)
	prompt, err := b.RenderJudgePrompt(engine, n)
	if err != nil {
		return b.degrade(ctx, renderFailureReason(err), "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n, "cause", renderFailureCause(err))
	}
	if parentAsk != 0 {
		block, err := b.renderParentReviewBlock()
		if err != nil {
			return b.degrade(ctx, renderFailureReason(err), "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n, "cause", renderFailureCause(err))
		}
		prompt += "\n\n" + block + "\n"
	}

	// The output list is never conditional on the verdict:
	// shuttleengine classifies a run complete only when every declared output file exists,
	// so a third entry written only on CONTINUE would make every approval classify non-complete and degrade.
	// That leaves shedengine.Done unreachable.
	outputs := judgeOutputs(b.cfg.RunDir, n)

	spec := shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		OutputFiles:  outputs,
		ModelChoice:  b.cfg.Models.Judge,
		Role:         b.role(bouncerJudgeRole),
		RowName:      b.cfg.Name,
		Segment:      b.colorSegment(),
		Round:        strconv.Itoa(n),
		ConfigRole:   agentconfig.RoleBouncerJudge,
	}

	if err := b.recordJudgeSubject(); err != nil {
		return "", shedengine.OutputPointer{}, err
	}

	// Probe for a still-live judge run before archiving anything.
	// A driver crash mid-judge leaves current_producer naming this row,
	// so the next Call lands here while a live agent is still writing these three files.
	// Respawning over it would start two judges racing to write one verdict.
	// Archiving first would rename those files out from under the surviving one.
	result, attached, attachErr := b.cfg.Shuttle.Attach(spec)
	if attachErr != nil && !attached {
		return b.degrade(ctx, "shedadapters: bouncer judge attach probe failed", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n, "cause", attachErr)
	}

	// An error beside an attached run is that run's own, from the wait on it.
	runErr := attachErr
	if attached {
		logger.Info("shedadapters: attached to a live bouncer judge run instead of respawning", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n, "sessionID", result.SessionID, "strandGUID", result.StrandGUID)
	} else {
		// Archiving over all three paths clears any debris from an unfinished earlier judge call.
		// So shuttleengine's own spec validation does not reject a pre-existing output file.
		// It runs only on this branch: the probe above has proved no live agent owns those paths.
		if err := archiveStaleOutputs(outputs, b.cfg.Now); err != nil {
			return b.degrade(ctx, "shedadapters: bouncer failed to archive stale judge outputs", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n, "cause", err)
		}
		result, runErr = b.cfg.Shuttle.Run(spec)
	}

	// A pass whose Run errored has no result to record.
	// Recording precedes the harvest, so a judgment the guard refuses still shows.
	if runErr == nil {
		b.recordPass(n, false, result)
	}

	// Harvest: evaluate judged(n) against what is now on disk before classifying the run's own outcome.
	// When it holds, act on a judgment that provably happened regardless of what the run reported.
	if verdict, ledger, ok := recordedVerdict(b.cfg.RunDir, n); ok {
		return b.settleUnlessRefused(ctx, n, verdict, ledger, true)
	}

	if runErr != nil {
		if cerr := cancelErr(ctx, b.cfg.Name, bouncerEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		logger.Warn("shedadapters: bouncer judge shuttle run failed", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n, "cause", runErr)
		// Wrapped so the driver can still class the start failure, such as a spawn the host refused for now.
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): judge run: %w", b.cfg.Name, bouncerEngineLabel, runErr)
	}
	if result.Outcome == shuttleengine.OutcomeDied {
		// A judge that died before its verdict judged nothing, so its round is no bounce:
		// the call fails as an infrastructure failure, which spends none of the row's bounce budget.
		if cerr := cancelErr(ctx, b.cfg.Name, bouncerEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		logger.Warn("shedadapters: bouncer judge run died before giving a verdict", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n, "notStarted", result.NotStarted)
		return "", shedengine.OutputPointer{}, judgeDiedError(b.cfg.Name, result)
	}
	if result.Outcome != shuttleengine.OutcomeDone {
		return b.degrade(ctx, "shedadapters: bouncer judge run did not complete", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n, "outcome", result.Outcome)
	}
	return b.degrade(ctx, "shedadapters: bouncer judge run completed but its verdict/ledger did not parse", "producer", b.cfg.Name, "engine", bouncerEngineLabel, "round", n)
}
