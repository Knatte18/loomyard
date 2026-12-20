// burlerreview.go implements BurlerReviewProducer, the shedadapters adapter over a round's review half.
// It resolves the round to review from disk and hydrates prior rounds into the profile.
// It runs one reviewer session with a bounded retry on died or timeout.
// It records the accepted review in the round's acceptance record.
// It hands off to the segment's fix row as a routine Stuck, never Done.
// It also declares BurlerHalfRunner and BurlerHalfDeps, the seam and collaborators both halves' producers share.

package shedadapters

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/runplan"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// burlerReviewEngineLabel and burlerFixEngineLabel name the two producers in logs and errors.
const (
	burlerReviewEngineLabel = "burler-review"
	burlerFixEngineLabel    = "burler-fix"
)

// BurlerHalfRunner is the narrow seam the review and fix producers drive one half of a burler round through.
// Review and Fix spawn a half.
// ProbeReview and ProbeFix report what became of a previous session's half.
// ResumeReview and ResumeFix complete a half that is still live.
type BurlerHalfRunner interface {
	Review(p burlerengine.Profile, opts burlerengine.RunOpts) (burlerengine.ReviewResult, error)
	ProbeReview(p burlerengine.Profile, opts burlerengine.RunOpts) (burlerengine.LiveHalf, error)
	ResumeReview(p burlerengine.Profile, opts burlerengine.RunOpts, live burlerengine.LiveHalf) (burlerengine.ReviewResult, error)
	Fix(p burlerengine.Profile, opts burlerengine.RunOpts, digest string) (burlerengine.FixResult, error)
	ProbeFix(p burlerengine.Profile, opts burlerengine.RunOpts) (burlerengine.LiveHalf, error)
	ResumeFix(p burlerengine.Profile, opts burlerengine.RunOpts, digest string, live burlerengine.LiveHalf) (burlerengine.FixResult, error)
}

// Compile-time proof that *burlerengine.Engine satisfies BurlerHalfRunner.
var _ BurlerHalfRunner = (*burlerengine.Engine)(nil)

// BurlerHalfDeps holds the collaborators and settings of a review or fix producer.
type BurlerHalfDeps struct {
	// Runner drives one half.
	Runner BurlerHalfRunner
	// Models holds the per-round review and fix model lists; each round runs on the pick for its number.
	Models burlerengine.RoundModels
	// Fans holds the segment's per-round reviewer and fixer fan lists, read by the review producer.
	// Nil is a row that records no names and runs its profile's own ClusterFan.
	Fans *RoundFans
	// RequiresFans makes the fix producer read the review producer's recorded fan names and refuse a round with none.
	RequiresFans bool
	// GateFindingsPath is the file an exhausted gate's findings are kept in and the Stuck reason names;
	// a later call whose gate passed leaves it in place.
	// Empty keeps no findings file.
	GateFindingsPath string
	// NotifyParent posts one line to the run's parent.
	// The fix producer sends a round's decision-class findings through it, keeping them out of the fixer's work.
	// Nil sends nothing and keeps every finding as fixer work.
	NotifyParent func(line string) error
	// DecisionsEscalated marks a fix row whose segment's Bouncer escalates decision-class findings to the parent itself.
	// Such a row keeps the findings out of the fixer's work and posts no notice of its own.
	DecisionsEscalated bool
	// Assist is the segment's assistant reviewer settings, read by the review producer; the zero value runs no assistant.
	Assist AssistSettings
	// Parent is the segment's parent seat, read by the review producer; nil asks the parent nothing.
	Parent *ParentReviewSeat
	// Snapshot names the round's review target by an id, read by the review producer.
	// Nil records no target id, so every round counts as changed and no changes file is built.
	Snapshot *TargetSnapshot
	// DecisionRecordPath is the decision record whose added entries the round's start records; empty records none.
	DecisionRecordPath string
	// AmendmentTitles reads the titles of the pending amending decision entries.
	// A later round's review may name findings against them.
	// Nil for a segment that reads none.
	AmendmentTitles func() ([]string, error)
	// HaltConflictDir is the conflict directory holding the plan executor's halt-reason file.
	// The review producer reads it on every call and puts the reason in the review prompt.
	// Empty for a segment that reads none.
	HaltConflictDir string
	// HardenerRound marks a hardener segment's review.
	// Its round check holds no finding to the BLOCKING or changed-file rules.
	HardenerRound bool
	// GotoVerb is the command, short of its --to flag, that sends the run back to a row, read by the fix producer.
	// The producer's refusals name it in their way forward.
	// Empty names the loom verb.
	GotoVerb string
	// ResumeVerb is the command that resumes the run, read by the fix producer for the way forward of a halt.
	// Empty names the loom verb.
	ResumeVerb string
	// Diff reads the unified diff a spawned reviewer is given in pieces, read by the review producer once per spawning call.
	// Nil gives no diff, and so does a failed read, which is logged.
	Diff func() (string, error)
	// Rubric reads the rubric a round's reviewers are given, rendered for the round's review model choice.
	// The round's other seats, an assistant on another engine included, are given the same text.
	// The review producer calls it once per Call, before it builds the round's profile.
	// Its answer replaces the profile's rubric; a read error fails the call, with no reviewer spawned.
	// Nil keeps the profile's rubric, as a row with a literal rubric does.
	Rubric func(review shuttleengine.ModelChoice) (string, error)
}

// AssistSettings is one review segment's assistant reviewer seat: the per-round model and fan lists, the keys they came from and the assistant's run bound.
type AssistSettings struct {
	// Models holds one model choice per round, the last entry serving every later round; an entry with no model runs no assistant that round.
	Models []shuttleengine.ModelChoice
	// Fans holds one fan name per round in the fan-list grammar, the last entry serving every later round; an empty entry runs the assistant solo.
	Fans []string
	// ModelKey and FanKey name the config keys the two lists came from.
	ModelKey shuttleengine.ModelKey
	FanKey   string
	// Timeout bounds the assistant's run, already capped to end before the chair's own timeout.
	Timeout time.Duration
	// SkipReason, when set, is why the cap left the assistant no time;
	// an assistant the round names then does not start, and its end marker carries the reason.
	SkipReason string
}

// pick returns round's assistant model choice and fan, counting rounds from 1.
// A round past a list takes its last entry, and an empty list gives the zero choice or an empty fan;
// a round with no assistant gets no fan either.
func (a AssistSettings) pick(round int) (shuttleengine.ModelChoice, string) {
	var choice shuttleengine.ModelChoice
	if len(a.Models) > 0 {
		choice = a.Models[min(max(round, 1), len(a.Models))-1]
	}
	if choice.Model == "" {
		return choice, ""
	}
	return choice, roundFan(a.Fans, round)
}

// checkHalfProducerArgs returns the constructor error of a half producer named name under label, or nil.
// It is a distinct error for each of: a nil runner, an empty name, an empty runDir and a runDir that is not absolute.
func checkHalfProducerArgs(name, label string, haveRunner bool, runDir string) error {
	switch {
	case !haveRunner:
		return fmt.Errorf("shedadapters: %s (%s): runner must not be nil", name, label)
	case name == "":
		return fmt.Errorf("shedadapters: %s (%s): name must not be empty", name, label)
	case runDir == "":
		return fmt.Errorf("shedadapters: %s (%s): runDir must not be empty", name, label)
	case !filepath.IsAbs(runDir):
		return fmt.Errorf("shedadapters: %s (%s): runDir %q is not absolute", name, label, runDir)
	}
	return nil
}

// BurlerReviewProducer is the shedadapters adapter over the review half of a burlerengine round.
//
// Call returns shedengine.Stuck on every successful review and never shedengine.Done.
// That Stuck is a routine hand-off to the segment's fix row via the row's OnStuck, never a real stuck condition.
// A review that was not accepted after the bounded retry is a hard error rather than Stuck.
// The Bouncer tells its seed call from its judge call by the round artifacts on disk,
// so a failed review returning Stuck with no review written would be misread as a seed call.
//
// Every hand-back is BudgetExempt:
// the segment's budget on judged rounds is the Bouncer row's own check, and this row has no counted exit.
type BurlerReviewProducer struct {
	name   string
	runner BurlerHalfRunner
	models burlerengine.RoundModels
	fans   *RoundFans
	assist AssistSettings
	parent *ParentReviewSeat
	// snapshot, when non-nil, names the target recorded at each round's start.
	snapshot *TargetSnapshot
	// decisionRecordPath, when non-empty, is the decision record whose added entries each round's start records.
	decisionRecordPath string
	// amendmentTitles, when set, reads the pending amendment titles into each round's context.
	amendmentTitles func() ([]string, error)
	// haltConflictDir, when non-empty, is the conflict directory whose halt-reason file each call reads.
	haltConflictDir string
	// hardenerRound marks a hardener segment's review.
	// Its round context holds no finding to the BLOCKING or changed-file rules.
	hardenerRound bool
	// diff, when non-nil, reads the diff a spawned reviewer is given.
	diff func() (string, error)
	// rubric, when non-nil, reads each round's rubric for the round's review model choice.
	rubric func(review shuttleengine.ModelChoice) (string, error)
	// gateFindingsPath, when non-empty, is the file an exhausted gate's findings are kept in.
	gateFindingsPath string
	profile          burlerengine.Profile
	opts             burlerengine.RunOpts
	runDir           string
	now              func() time.Time
}

// Compile-time proof that *BurlerReviewProducer satisfies shedengine.ShedProducer.
var _ shedengine.ShedProducer = (*BurlerReviewProducer)(nil)

// NewBurlerReviewProducer returns a BurlerReviewProducer identified as name, driving profile through deps.Runner under opts, with round artifacts under runDir.
// profile is a template; each round overwrites its per-round fields, such as ReviewPath and FocusDirective.
// When deps.Rubric is set, it overwrites Rubric too, with that seam's answer.
// opts is a template whose Round, Review and Fix fields are overwritten per attempt, the last two from deps.Models.
// A nil now defaults to time.Now.
// The injected clock resolves the archive filename's same-second collision suffix and stamps a parent-review ask.
// It returns a distinct error for each of: a nil runner, an empty name, an empty runDir and a runDir that is not absolute.
// It never stats, creates or otherwise touches runDir; creating it is Call's job.
func NewBurlerReviewProducer(name string, deps BurlerHalfDeps, profile burlerengine.Profile, opts burlerengine.RunOpts, runDir string, now func() time.Time) (*BurlerReviewProducer, error) {
	if err := checkHalfProducerArgs(name, burlerReviewEngineLabel, deps.Runner != nil, runDir); err != nil {
		return nil, err
	}
	if now == nil {
		now = time.Now
	}
	opts.RowName = name
	return &BurlerReviewProducer{name: name, runner: deps.Runner, models: deps.Models, fans: deps.Fans, assist: deps.Assist, parent: deps.Parent, snapshot: deps.Snapshot, decisionRecordPath: deps.DecisionRecordPath, amendmentTitles: deps.AmendmentTitles, haltConflictDir: deps.HaltConflictDir, hardenerRound: deps.HardenerRound, diff: deps.Diff, rubric: deps.Rubric, gateFindingsPath: deps.GateFindingsPath, profile: profile, opts: opts, runDir: runDir, now: now}, nil
}

// recordRoundStart writes round's snapshot record when none exists yet.
// It fills the fix scope and target paths from the stored profile.
// It fills the target id from the snapshot, and the digests of the added decisions and rulings from the decision record.
// A record already there is kept.
// A retried attempt, a resumed reviewer or a half run again therefore never moves the round's start.
// The start stays before a dead fixer's partial edits.
// A failed id or digest read leaves that field empty and a failed write is logged;
// neither fails the round, since a round with no record or no target id only counts as changed.
// It also writes the round's changes file when the round's start allows one.
func (p *BurlerReviewProducer) recordRoundStart(round int) {
	p.recordRoundChanges(round)
	_, found, err := readRoundSnapshot(p.runDir, round)
	if err != nil {
		logger.Warn("shedadapters: burler review could not read the round's snapshot record; none written", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "error", err)
		return
	}
	if found {
		return
	}

	start := roundSnapshot{FixScope: string(p.profile.FixScope), TargetPaths: p.profile.Target.Paths}
	if p.snapshot != nil {
		if start.TargetID, err = p.snapshot.Take(); err != nil {
			logger.Warn("shedadapters: burler review could not take the target snapshot; the round records no target id", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "error", err)
		}
	}
	if start.AddedDecisions, err = addedDecisionDigests(p.decisionRecordPath); err != nil {
		logger.Warn("shedadapters: burler review could not digest the decision record's added entries; the round records none", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "error", err)
	}
	if start.RulingDigests, err = rulingDigests(p.decisionRecordPath); err != nil {
		logger.Warn("shedadapters: burler review could not digest the decision record's rulings; the round records none", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "error", err)
	}
	err = updateRoundSnapshot(p.runDir, round, func(rec *roundSnapshot, exists bool) {
		if !exists {
			*rec = start
		}
	})
	if err != nil {
		logger.Warn("shedadapters: burler review could not write the round's snapshot record", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "error", err)
	}
}

// attemptOpts returns the run options one review attempt of round runs under:
// the stored template with attempt's token, the round's models, attempt's assistant and the round's parent-review ask.
func (p *BurlerReviewProducer) attemptOpts(round int, attempt roundAttempt, parentAsk int) burlerengine.RunOpts {
	opts := p.opts
	opts.Round = attempt.token
	opts.Review, opts.Fix = p.models.Pick(round)
	opts.Assist, opts.AssistFan = attempt.assist, attempt.assistFan
	opts.AssistKey, opts.AssistTimeout, opts.AssistSkip = p.assist.ModelKey, p.assist.Timeout, p.assist.SkipReason
	opts.ParentAsk = parentAsk
	return opts
}

// roundProfile returns a fresh per-round copy of the stored template profile for round running under fan.
// It fills in the fan, the rubric, the round's own review and fixer-report paths, and the focus directive.
// It also hydrates earlier complete rounds and, from round 2 on, sets the cluster exclusions.
// A complete round before it gives the profile its round context; a failed build is logged and leaves the round full.
// The stored template itself is never mutated; every slice field set is a freshly allocated slice.
func (p *BurlerReviewProducer) roundProfile(round int, fan, rubric string) burlerengine.Profile {
	focus := readRoundFocus(p.name, p.runDir, round)
	priorReviews, priorFixerReports, _ := hydrationPaths(p.runDir, round)

	profile := p.profile
	profile.Rubric = rubric
	profile.ClusterFan = fan
	profile.ReviewPath = roundReviewPath(p.runDir, round)
	profile.FixerReportPath = roundFixerReportPath(p.runDir, round)
	profile.FocusDirective = focus.DirectivePath
	profile.PriorReviews = append(append([]string{}, p.profile.PriorReviews...), priorReviews...)
	profile.PriorFixerReports = append(append([]string{}, p.profile.PriorFixerReports...), priorFixerReports...)
	profile.ClusterExclude = nil
	profile.ClusterExcludeHeld = nil
	roundContext, err := BuildRoundContext(p.runDir, round, RoundContextSources{DecisionRecordPath: p.decisionRecordPath, AmendmentTitles: p.amendmentTitles, ConflictDir: p.haltConflictDir, HardenerRound: p.hardenerRound})
	if err != nil {
		logger.Warn("shedadapters: burler review could not build the round context; the round is reviewed in full", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "error", err)
	}
	profile.Round = roundContext
	switch {
	case fan != "" && round >= 2:
		var dropped []string
		profile.ClusterExclude, dropped = excludedLenses(p.name, p.runDir, round, fan)
		profile.ClusterExcludeHeld, _ = excludedLenses(p.name, p.runDir, round-1, fan)
		if len(dropped) > 0 {
			logger.Warn("shedadapters: focus file excludes lenses the previous round did not run under this fan; dropping them", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "lenses", dropped)
		}
	case fan != "" && len(focus.ExcludeLenses) > 0:
		logger.Warn("shedadapters: round 1 focus file names cluster excludes but the whole fan runs in round 1; dropping them", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "lenses", focus.ExcludeLenses)
	case len(focus.ExcludeLenses) > 0:
		logger.Warn("shedadapters: focus file names cluster excludes but this round's profile has no cluster fan; dropping them", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "lenses", focus.ExcludeLenses)
	}
	return profile
}

// Call runs one review.
// It resolves the round to review from disk.
// When that round is already reviewed or still unjudged, it hands control on without spawning.
// Otherwise it builds the round's profile and runs at most two attempts.
// A second attempt runs only after a died or timeout first attempt, or one whose chair spawned the wrong fork count.
// The outcome is mapped onto shedengine's contract.
//
// The round to review is the highest complete round's successor;
// it is taken only when that round carries a parsing Bouncer verdict and ledger.
// Otherwise this call hands the review of the round still owed a verdict straight on, spawning nothing.
// The hand-back is BudgetExempt, so the fix row passes it to the Bouncer.
// A round whose review already carries an acceptance record is handed on the same way,
// so a restart with the fixer pending resumes at the fix row without re-running the reviewer;
// that hand-on first settles the round's parent-review ask, as an accepted review does.
//
// A row with a parent seat asks the run's parent orch before the probe and before any spawn.
// A seat that asks before the judge leaves its asks to the segment's Bouncer.
// It tells the round's table the ask's number.
// A live reviewer is probed before anything is archived, since archiving renames the file it is about to write.
// On a row with fan lists, the round's reviewer and fixer fan names go into its usage record before the first spawn;
// a failed write is a failure exit with nothing spawned.
// Every return without an accepted review archives the round's review, fixer report and acceptance record first.
// Two exits archive nothing.
// The first is a reviewer that could not be stopped, since a live session may still be writing its files.
// The second is a cancellation observed after the review was accepted and recorded.
//
// No mid-run cancellation bridge is installed, because burlerengine exposes no pause seam:
// a cancel is observed only once the review reaches a terminal outcome or its own timeout elapses.
func (p *BurlerReviewProducer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name, burlerReviewEngineLabel); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if err := os.MkdirAll(p.runDir, 0o755); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): create run dir %q: %w", p.name, burlerReviewEngineLabel, p.runDir, err)
	}

	highest, err := highestCompleteRound(p.runDir)
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): resolve round: %w", p.name, burlerReviewEngineLabel, err)
	}
	if highest > 0 {
		if _, _, judged := recordedVerdict(p.runDir, highest); !judged {
			logger.Warn("shedadapters: burler review producer reached with the highest complete round unjudged; handing on for judgment instead of running a fresh review", "producer", p.name, "engine", burlerReviewEngineLabel, "round", highest)
			return p.handOn(ctx, roundReviewPath(p.runDir, highest), fmt.Sprintf("round %d is complete but unjudged; handing on for judgment", highest))
		}
	}

	round := highest + 1
	reviewPath := roundReviewPath(p.runDir, round)
	_, accepted, err := readAcceptance(p.runDir, round)
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d: %w", p.name, burlerReviewEngineLabel, round, err)
	}
	if _, statErr := os.Stat(reviewPath); accepted && statErr == nil {
		asker := p.parentAsker()
		asker.settle(round, asker.heldAsk(round), reviewPath)
		return p.handOn(ctx, reviewPath, fmt.Sprintf("round %d review is accepted; handing on to the fixer", round))
	}

	rubric := p.profile.Rubric
	if p.rubric != nil {
		review, _ := p.models.Pick(round)
		if rubric, err = p.rubric(review); err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d: read the rubric: %w", p.name, burlerReviewEngineLabel, round, err)
		}
	}

	haltReason := ""
	if p.haltConflictDir != "" {
		if haltReason, err = runplan.ReadHaltReason(p.haltConflictDir); err != nil {
			return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d: read the halt reason: %w", p.name, burlerReviewEngineLabel, round, err)
		}
	}

	p.recordRoundStart(round)

	fan, fixFan := p.profile.ClusterFan, ""
	probeFan := fan
	if p.fans != nil {
		fan, fixFan = roundFan(p.fans.Review, round), roundFan(p.fans.Fix, round)
		probeFan = fan
		// A reviewer spawned before a list edit is probed and audited under the fan it was spawned with.
		if recordedFan, _, recordedErr := readRecordedFans(p.runDir, round); recordedErr == nil {
			probeFan = recordedFan
		}
	}
	profile := p.roundProfile(round, fan, rubric)
	profile.HaltReason = haltReason
	probeProfile := profile
	if probeFan != fan {
		probeProfile = p.roundProfile(round, probeFan, rubric)
		probeProfile.HaltReason = haltReason
	}
	paths := []string{profile.ReviewPath, profile.FixerReportPath, roundAcceptancePath(p.runDir, round), burlerengine.AssistCopyPath(profile.ReviewPath, burlerengine.AssistSeatName), burlerengine.ParentCopyPath(profile.ReviewPath)}
	archiveRound := func() {
		if archErr := archiveStaleOutputs(paths, p.now); archErr != nil {
			logger.Warn("shedadapters: archive round outputs on exit failed", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "error", archErr)
		}
		if clearErr := clearFixerRerun(p.runDir, round); clearErr != nil {
			logger.Warn("shedadapters: burler review could not drop the rerun record of a retired round", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "error", clearErr)
		}
	}
	failureExit := func(primaryErr error) (shedengine.Outcome, shedengine.OutputPointer, error) {
		archiveRound()
		if cerr := cancelErr(ctx, p.name, burlerReviewEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		return "", shedengine.OutputPointer{}, primaryErr
	}

	parentAsk := p.parentAsker().roundStartAsk(round)
	if parentAsk != 0 {
		withParentReportPath(&profile, p.parent.Files.ReportPath(parentAsk))
		withParentReportPath(&probeProfile, p.parent.Files.ReportPath(parentAsk))
	}
	if outcome, ptr, exitErr, handled := p.probeLiveReview(ctx, round, probeProfile, parentAsk, archiveRound); handled {
		return outcome, ptr, exitErr
	}

	// The names are fixed before the spawn,
	// so the fix half and a resumed reviewer read the fans this round was spawned under.
	if p.fans != nil {
		if err := recordRoundFans(p.runDir, round, p.now, fan, fixFan); err != nil {
			return failureExit(fmt.Errorf("shedadapters: %s (%s): round %d: record the round's fan names: %w", p.name, burlerReviewEngineLabel, round, err))
		}
	}

	profile.Diff = p.readDiff(round)
	assist, assistFan := p.assist.pick(round)
	var priorResult burlerengine.ReviewResult
	var priorToken string
	var priorErr error
	for attempt := 1; attempt <= 2; attempt++ {
		if attempt == 2 {
			if cerr := cancelErr(ctx, p.name, burlerReviewEngineLabel); cerr != nil {
				archiveRound()
				return "", shedengine.OutputPointer{}, cerr
			}
		}

		// A leftover file at the round's own paths is renamed to a stamped sibling;
		// passing it to a run would fail that run's spec validation, which rejects a pre-existing output file.
		if err := archiveStaleOutputs(paths, p.now); err != nil {
			if cerr := cancelErr(ctx, p.name, burlerReviewEngineLabel); cerr != nil {
				return "", shedengine.OutputPointer{}, cerr
			}
			return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d: archive stale outputs before attempt %d: %w", p.name, burlerReviewEngineLabel, round, attempt, err)
		}

		attemptToken := strconv.Itoa(round)
		if attempt == 2 {
			attemptToken += "b"
		}
		spawned := roundAttempt{token: attemptToken, assist: assist, assistFan: assistFan}
		// The token and assistant are recorded before each attempt spawns,
		// so a probe after lym dies mid-attempt builds this attempt's table.
		if err := recordRoundAttempt(p.runDir, round, p.now, spawned); err != nil {
			return failureExit(fmt.Errorf("shedadapters: %s (%s): round %d: record attempt %s: %w", p.name, burlerReviewEngineLabel, round, attemptToken, err))
		}

		result, runErr := p.runner.Review(profile, p.attemptOpts(round, spawned, parentAsk))
		if errors.Is(runErr, burlerengine.ErrHalfNotStopped) {
			return p.unstoppedExit(ctx, fmt.Errorf("shedadapters: %s (%s): round %d attempt %s: review: %w", p.name, burlerReviewEngineLabel, round, attemptToken, runErr))
		}
		forkMismatch := errors.Is(runErr, burlerengine.ErrClusterForksMissing)
		if runErr != nil && !forkMismatch {
			return failureExit(fmt.Errorf("shedadapters: %s (%s): round %d attempt %s: review: %w", p.name, burlerReviewEngineLabel, round, attemptToken, runErr))
		}

		ended := result.Outcome
		if shuttleengine.EndedOnAPIErrorStall(ended, result.Review.DeathCause) {
			ended = shuttleengine.OutcomeDied
		}
		switch decideHalf(halfFacts{ended: ended, attempt: attempt, forkMismatch: forkMismatch, priorForkFail: priorErr != nil}) {
		case halfAccept:
			return p.acceptedExit(ctx, round, result, parentAsk, archiveRound)

		case halfRetry:
			if forkMismatch {
				logger.Warn("shedadapters: burler review attempt's chair spawned the wrong fork count, retrying", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "attempt", attemptToken, "error", runErr, "strand", result.Review.StrandGUID)
				priorResult, priorErr = result, runErr
				continue
			}
			logger.Warn("shedadapters: burler review attempt died or timed out, retrying", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "attempt", attemptToken, "outcome", result.Outcome, "review", describeHalf("review", result.Review))
			priorResult, priorToken = result, attemptToken
			continue

		case halfFailForkRun:
			return failureExit(forkMismatchError(p.name, round, priorResult, result, priorErr, runErr))

		case halfFailAfterFork:
			failed := forkMismatchError(p.name, round, priorResult, result, priorErr, nil)
			if result.NotStarted {
				failed = fmt.Errorf("%w: %w", failed, shuttleengine.ErrNotStarted)
			}
			return failureExit(wrapAPIErrorStall(failed, result.Review))

		case halfFailTwice:
			twice := fmt.Errorf("shedadapters: %s (%s): round %d: two consecutive died/timeout outcomes (attempt %s outcome %s %s; attempt %s outcome %s %s)", p.name, burlerReviewEngineLabel, round, priorToken, priorResult.Outcome, describeHalf("review", priorResult.Review), attemptToken, result.Outcome, describeHalf("review", result.Review))
			if result.NotStarted {
				twice = fmt.Errorf("%w: %w", twice, shuttleengine.ErrNotStarted)
			}
			return failureExit(wrapAPIErrorStall(twice, result.Review))

		default:
			return failureExit(fmt.Errorf("shedadapters: %s (%s): round %d attempt %s: unrecognized burler outcome %q", p.name, burlerReviewEngineLabel, round, attemptToken, result.Outcome))
		}
	}

	// Unreachable: every path through the loop above returns.
	return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d: attempt loop exited without a verdict", p.name, burlerReviewEngineLabel, round)
}

// readDiff returns the diff round's spawned reviewer is given, or "" when the row reads none.
// A failed read is logged and gives no diff: the reviewer then derives the range from its rubric, as without one.
func (p *BurlerReviewProducer) readDiff(round int) string {
	if p.diff == nil {
		return ""
	}
	diff, err := p.diff()
	if err != nil {
		logger.Warn("shedadapters: burler review could not read the round's diff; the reviewer gets no pieces", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "error", err)
		return ""
	}
	return diff
}

// forkMismatchError builds the failure of a round whose two attempts both failed, one of them on the chair's fork count.
// It names each attempt by its error, or by its outcome when it has none.
// The message carries the chair's strand and the session states the chair passed through,
// so the halt note says how the chair ended.
// The result wraps secondErr when it is set.
func forkMismatchError(name string, round int, first, second burlerengine.ReviewResult, firstErr, secondErr error) error {
	describeAttempt := func(attempt int, result burlerengine.ReviewResult, err error) string {
		what := fmt.Sprintf("outcome %s", result.Outcome)
		if err != nil {
			what = err.Error()
		}
		return fmt.Sprintf("attempt %d: %s (chair strand %q, session states: %s)", attempt, what, result.Review.StrandGUID, describeSessionStates(result.SessionStates))
	}
	message := fmt.Sprintf("shedadapters: %s (%s): round %d: two failed attempts, one on the chair's fork count (%s; %s)", name, burlerReviewEngineLabel, round, describeAttempt(1, first, firstErr), describeAttempt(2, second, secondErr))
	if secondErr != nil {
		return fmt.Errorf("%s: %w", message, secondErr)
	}
	return errors.New(message)
}

// describeSessionStates renders states as name/cause pairs in order, or as none read when there are none.
func describeSessionStates(states []shuttleengine.SessionState) string {
	if len(states) == 0 {
		return "none read"
	}
	parts := make([]string, len(states))
	for i, state := range states {
		parts[i] = string(state.Name) + "/" + state.Cause
	}
	return strings.Join(parts, ", ")
}

// handOn returns the routine Stuck that hands the review at path on without spawning anything, BudgetExempt.
// A cancelled context takes precedence.
func (p *BurlerReviewProducer) handOn(ctx context.Context, path, reason string) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if cerr := cancelErr(ctx, p.name, burlerReviewEngineLabel); cerr != nil {
		return "", shedengine.OutputPointer{}, cerr
	}
	return shedengine.Stuck, shedengine.OutputPointer{Path: path, Reason: reason, BudgetExempt: true}, nil
}

// unstoppedExit returns err without archiving, unless the context was cancelled, whose error takes precedence.
// A reviewer that could not be stopped may still be writing the round's files.
func (p *BurlerReviewProducer) unstoppedExit(ctx context.Context, err error) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if cerr := cancelErr(ctx, p.name, burlerReviewEngineLabel); cerr != nil {
		return "", shedengine.OutputPointer{}, cerr
	}
	return "", shedengine.OutputPointer{}, err
}

// acceptedExit maps a review that reached `OutcomeDone` to the round's result, whether it was spawned or resumed.
// It records the accepted review's digest in the round's acceptance record.
// It then settles the round's parent-review ask numbered parentAsk, 0 for none.
// It merges the lenses and the review half's usage into the round's usage record;
// it leaves the fan names the spawn recorded as they are.
// It returns Stuck with the review as Path, BudgetExempt.
// A failed acceptance write is a hard error with the round's paths archived.
// A review with no record would be reviewed again on resume.
// A cancellation observed after the record was written still yields an error,
// but the accepted review and its record survive.
func (p *BurlerReviewProducer) acceptedExit(ctx context.Context, round int, result burlerengine.ReviewResult, parentAsk int, archiveRound func()) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := writeAcceptance(p.runDir, round, result.Digest); err != nil {
		archiveRound()
		if cerr := cancelErr(ctx, p.name, burlerReviewEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d: %w", p.name, burlerReviewEngineLabel, round, err)
	}
	p.parentAsker().settle(round, parentAsk, roundReviewPath(p.runDir, round))
	if cerr := cancelErr(ctx, p.name, burlerReviewEngineLabel); cerr != nil {
		return "", shedengine.OutputPointer{}, cerr
	}
	review, _ := p.models.Pick(round)
	half := reviewHalfUsage(review, result.Review)
	err := mergeRoundUsage(p.runDir, round, p.now, func(u *roundUsage) {
		u.Lenses, u.Review = result.Lenses, &half
		// Cleared first so a later attempt that ran no assistant never keeps an earlier attempt's ending.
		u.AssistEnding, u.AssistLensesMissing = "", nil
		// A review table holds one assistant at most.
		for _, assist := range result.Assists {
			u.AssistEnding, u.AssistLensesMissing = assist.Ending, assist.MissingLenses
		}
	})
	if err != nil {
		logger.Warn("shedadapters: burler review's usage record was not written", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "error", err)
	}
	return shedengine.Stuck, shedengine.OutputPointer{Path: roundReviewPath(p.runDir, round), GateAttempts: gateAttemptsPointer(result.Gate), GateSpans: gateSpansOf(result.Gate), BudgetExempt: true}, nil
}

// reviewHalfUsage builds the review half's usage record from the model it ran on and the half's identity.
// It adds the reviewer's fork reading when the half's usage is known.
func reviewHalfUsage(model shuttleengine.ModelChoice, half burlerengine.Half) halfUsage {
	record := newHalfUsage(model, half)
	if usage := half.Usage; usage.Known {
		forks := usage.Forks
		record.Forks = &forks
		record.ForkFreshTokens = &usage.ForkFresh
		record.ForkCacheReadTokens = &usage.ForkCacheRead
		if usage.Fresh > 0 {
			share := float64(usage.ForkFresh) / float64(usage.Fresh)
			record.ForkFreshShare = &share
		}
	}
	return record
}

// probeLiveReview asks the runner what became of a previous session's reviewer for this round.
// It resumes that reviewer when it is still live.
//
// It probes the table the round's record says the last attempt spawned, with its attempt token and assistant,
// and the round's parent-review ask numbered parentAsk.
// It never builds that table from config edited since that attempt.
// A round with no recorded attempt is probed as the bare round with no assistant.
//
// It reports handled=false whenever the caller should proceed to its ordinary archive-then-spawn path:
// the reviewer is not live, or the resumed reviewer had already died, timed out, or failed on the fork count.
// The resumed-reviewer cases fall through to a fresh attempt 1.
// Every other case reports handled=true along with the outcome, output pointer and error to return.
// A live reviewer is resumed and mapped the same way as a spawned one.
//
// A probe error and a resume error wrapping `burlerengine.ErrHalfNotStopped` are returned without archiving the round.
// A reviewer that may still be live may be mid-write on the round's files, so archiving them is most dangerous there.
func (p *BurlerReviewProducer) probeLiveReview(ctx context.Context, round int, profile burlerengine.Profile, parentAsk int, archiveRound func()) (shedengine.Outcome, shedengine.OutputPointer, error, bool) {
	opts := p.attemptOpts(round, readRoundAttempt(p.runDir, round), parentAsk)

	live, err := p.runner.ProbeReview(profile, opts)
	if err != nil {
		outcome, ptr, exitErr := p.unstoppedExit(ctx, fmt.Errorf("shedadapters: %s (%s): round %d: probe the reviewer: %w", p.name, burlerReviewEngineLabel, round, err))
		return outcome, ptr, exitErr, true
	}
	if live.State != burlerengine.HalfLive {
		return "", shedengine.OutputPointer{}, nil, false
	}

	result, err := p.runner.ResumeReview(profile, opts, live)
	forkMismatch := errors.Is(err, burlerengine.ErrClusterForksMissing)
	if err != nil && !forkMismatch {
		wrapped := fmt.Errorf("shedadapters: %s (%s): round %d: resume: %w", p.name, burlerReviewEngineLabel, round, err)
		if errors.Is(err, burlerengine.ErrHalfNotStopped) {
			outcome, ptr, exitErr := p.unstoppedExit(ctx, wrapped)
			return outcome, ptr, exitErr, true
		}
		archiveRound()
		if cerr := cancelErr(ctx, p.name, burlerReviewEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr, true
		}
		return "", shedengine.OutputPointer{}, wrapped, true
	}

	if !forkMismatch {
		logger.Info("shedadapters: resumed a live burler reviewer instead of respawning", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "review", describeHalf("review", result.Review))
	}

	ended := result.Outcome
	if shuttleengine.EndedOnAPIErrorStall(ended, result.Review.DeathCause) {
		ended = shuttleengine.OutcomeDied
	}
	switch decideHalf(halfFacts{ended: ended, forkMismatch: forkMismatch, resumeProbe: true}) {
	case halfAccept:
		outcome, ptr, exitErr := p.acceptedExit(ctx, round, result, parentAsk, archiveRound)
		return outcome, ptr, exitErr, true

	case halfRespawn:
		if forkMismatch {
			logger.Warn("shedadapters: resumed burler reviewer's chair spawned the wrong fork count; respawning", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "error", err)
		} else {
			logger.Warn("shedadapters: resumed burler reviewer had already died or timed out; respawning", "producer", p.name, "engine", burlerReviewEngineLabel, "round", round, "outcome", result.Outcome)
		}
		return "", shedengine.OutputPointer{}, nil, false

	default:
		archiveRound()
		if cerr := cancelErr(ctx, p.name, burlerReviewEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr, true
		}
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d resumed run reported unrecognized outcome %q", p.name, burlerReviewEngineLabel, round, result.Outcome), true
	}
}
