// burlerfix.go implements BurlerFixProducer, the adapter over the fix half of a burlerengine round.
// It reads the round's acceptance record and sends the review's decision-class findings to the run's parent.
// Once the fix finishes, it sends the parent the design findings the fixer handed over too.
// It runs one fixer session over the accepted review, with a bounded retry on died/timeout.
// It hands off to the segment's Bouncer as a routine Stuck, never Done.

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
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// defaultGotoVerb and defaultResumeVerb are the commands a fix row names in its way forward when its deps tell none.
const (
	defaultGotoVerb   = "lym loom goto"
	defaultResumeVerb = "lym loom resume"
)

// BurlerFixProducer is the shedadapters adapter over the fix half of a burlerengine round.
//
// Call returns shedengine.Stuck on every successful fix and never shedengine.Done.
// That Stuck is a routine hand-off to the segment's Bouncer via OnStuck, not a real stuck condition.
// A fixer that did not finish after the bounded retry is a hard error rather than Stuck.
//
// Both hand-backs for judgment, a finished fix and the highest complete round found still unjudged, are BudgetExempt.
// Only the gate-failed exit is counted against this row, so its MaxBounces caps the gate-failed rounds of one generation.
// When that count blocks the run at this row, a resume finds the round the exit retired.
// It then hands on as the exit would have.
// A gate that failed terminally halts the run at this row instead, since no fresh review round mends such a failure.
// A budget stop keeps the round for judgment.
// Any other stop archives the fixer report alone, so a resume runs the fixer again.
type BurlerFixProducer struct {
	name      string
	reviewRow string
	runner    BurlerHalfRunner
	models    burlerengine.RoundModels
	// requiresFans makes the producer read the round's recorded fixer fan and refuse a round that holds none.
	requiresFans bool
	// gateFindingsPath, when non-empty, is the file an exhausted fixer gate's findings are kept in.
	gateFindingsPath string
	// notifyParent, when non-nil, is where a round's decision-class findings and handed-over design findings are sent.
	notifyParent func(line string) error
	// decisionsEscalated is set when the segment's Bouncer sends the decision-class findings to the parent, so this producer sends none.
	decisionsEscalated bool
	profile            burlerengine.Profile
	opts               burlerengine.RunOpts
	runDir             string
	now                func() time.Time
	// gotoVerb and resumeVerb are the commands the way forward of a refusal or a halt names.
	gotoVerb, resumeVerb string
}

// Compile-time proof that *BurlerFixProducer satisfies shedengine.ShedProducer.
var _ shedengine.ShedProducer = (*BurlerFixProducer)(nil)

// NewBurlerFixProducer returns a BurlerFixProducer identified as name.
// It drives profile through deps.Runner under opts, with round artifacts under runDir.
// reviewRow names the review row of the same segment, which the refusals' way forward sends the operator back to.
// That way forward names deps.GotoVerb and deps.ResumeVerb, which default to the loom verbs when empty.
// profile is a template whose ReviewPath and FixerReportPath fields are overwritten per round;
// opts is a template whose Round, Review, Fix and NoteID fields are overwritten per attempt.
// The first three come from the attempt and deps.Models.
// The Gate field gates the fixer.
// A nil now defaults to time.Now, and the injected clock resolves only the archive filename's same-second collision suffix.
// It returns a distinct error for each of:
// a nil runner, an empty name, an empty reviewRow, an empty runDir, and a runDir that is not absolute.
// It never stats, creates or otherwise touches runDir -- creating it is Call's job.
func NewBurlerFixProducer(name, reviewRow string, deps BurlerHalfDeps, profile burlerengine.Profile, opts burlerengine.RunOpts, runDir string, now func() time.Time) (*BurlerFixProducer, error) {
	if err := checkHalfProducerArgs(name, burlerFixEngineLabel, deps.Runner != nil, runDir); err != nil {
		return nil, err
	}
	if reviewRow == "" {
		return nil, fmt.Errorf("shedadapters: %s (%s): review row must not be empty", name, burlerFixEngineLabel)
	}
	if now == nil {
		now = time.Now
	}
	gotoVerb, resumeVerb := deps.GotoVerb, deps.ResumeVerb
	if gotoVerb == "" {
		gotoVerb = defaultGotoVerb
	}
	if resumeVerb == "" {
		resumeVerb = defaultResumeVerb
	}
	opts.DecisionsRouted = deps.NotifyParent != nil || deps.DecisionsEscalated
	opts.RowName = name
	return &BurlerFixProducer{name: name, reviewRow: reviewRow, runner: deps.Runner, models: deps.Models, requiresFans: deps.RequiresFans, gateFindingsPath: deps.GateFindingsPath, notifyParent: deps.NotifyParent, decisionsEscalated: deps.DecisionsEscalated, profile: profile, opts: opts, runDir: runDir, now: now, gotoVerb: gotoVerb, resumeVerb: resumeVerb}, nil
}

// sendDecisionFindings posts the decision-class findings of round's accepted review at reviewPath to the run's parent in one line.
// It sends nothing without a notifier, with no such finding, or when the segment's Bouncer escalates the decisions itself.
// A review that does not parse and a failed post are logged at Warn and never fail the round.
// The findings stay in the review on disk.
func (p *BurlerFixProducer) sendDecisionFindings(round int, reviewPath string) {
	if p.notifyParent == nil || p.decisionsEscalated {
		return
	}
	content, err := os.ReadFile(reviewPath)
	var findings []burlerengine.Finding
	if err == nil {
		_, findings, err = burlerengine.ParseCurrentReview(content)
	}
	if err != nil {
		logger.Warn("shedadapters: burler fix could not read the review's decision findings; none sent to the parent", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
		return
	}
	var items []string
	for _, f := range findings {
		if f.Class == burlerengine.ClassDecision {
			items = append(items, fmt.Sprintf("%s: %s Fix: %s", f.ID, strings.TrimSpace(f.Summary), strings.TrimSpace(f.Fix)))
		}
	}
	if len(items) == 0 {
		return
	}
	line := fmt.Sprintf("%s round %d raised decision findings its fixer does not take, each a call for you: %s. Review: %s. Way forward: record each call with \"lym loom decision add <slug> --by parent\", or leave it open; the round goes on.", p.name, round, strings.Join(items, "; "), reviewPath)
	if err := p.notifyParent(line); err != nil {
		logger.Warn("shedadapters: burler fix could not send the review's decision findings to the parent", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "findings", len(items), "error", err)
		return
	}
	logger.Info("shedadapters: burler fix sent the review's decision findings to the parent", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "findings", len(items))
}

// sendHandedFindings posts the design findings round's fixer handed to the run's parent in one line, with each reason.
// It sends nothing without a notifier, with no such finding, or when the segment's Bouncer escalates them itself.
// A review or fixer-report that does not read, and a failed post, are logged at Warn and never fail the round.
func (p *BurlerFixProducer) sendHandedFindings(round int) {
	if p.notifyParent == nil || p.decisionsEscalated {
		return
	}
	reportPath := roundFixerReportPath(p.runDir, round)
	review, err := os.ReadFile(roundReviewPath(p.runDir, round))
	var findings []burlerengine.Finding
	if err == nil {
		_, findings, err = burlerengine.ParseCurrentReview(review)
	}
	var report burlerengine.FixerReport
	if err == nil {
		var content []byte
		if content, err = os.ReadFile(reportPath); err == nil {
			report, err = burlerengine.ParseFixerReport(content)
		}
	}
	if err != nil {
		logger.Warn("shedadapters: burler fix could not read the findings its fixer handed to the parent; none sent", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
		return
	}
	handed := burlerengine.HandedToParent(report, findings)
	var items []string
	for _, f := range findings {
		if reason, isHanded := handed[f.ID]; isHanded {
			items = append(items, fmt.Sprintf("%s: %s The fixer's reason: %s", f.ID, strings.TrimSpace(f.Summary), strings.TrimSpace(reason)))
		}
	}
	if len(items) == 0 {
		return
	}
	line := fmt.Sprintf("%s round %d: its fixer handed you design findings that no fix round can build, each a call for you: %s. Fixer-report: %s. "+
		"Way forward: record each call with \"lym loom decision add <slug> --by parent\"; the next round's review holds each finding until a recorded entry answers it.", p.name, round, strings.Join(items, "; "), reportPath)
	if err := p.notifyParent(line); err != nil {
		logger.Warn("shedadapters: burler fix could not send the findings its fixer handed to the parent", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "findings", len(items), "error", err)
		return
	}
	logger.Info("shedadapters: burler fix sent the findings its fixer handed to the parent", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "findings", len(items))
}

// wayForward is the way forward every refusal that needs the round reviewed again ends with.
func (p *BurlerFixProducer) wayForward() string {
	where := ""
	if p.gotoVerb == defaultGotoVerb {
		where = ", in the task worktree"
	}
	return fmt.Sprintf("way forward: run \"%s --to %s\", then \"%s\"%s", p.gotoVerb, p.reviewRow, p.resumeVerb, where)
}

// archive renames the files of round that exist to stamped siblings, logging but never masking a failure.
// Every caller is on an exit whose round did not finish.
func (p *BurlerFixProducer) archive(round int, files []string) {
	if err := archiveStaleOutputs(files, p.now); err != nil {
		logger.Warn("shedadapters: archive round outputs on exit failed", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
	}
}

// archiveWholeRound archives round's review, fixer report and acceptance record together, so no record outlives its review.
// It also drops the round's rerun record, which answered the retired review.
func (p *BurlerFixProducer) archiveWholeRound(round int) {
	p.archive(round, []string{roundReviewPath(p.runDir, round), roundFixerReportPath(p.runDir, round), roundAcceptancePath(p.runDir, round)})
	p.clearRerun(round)
}

// archiveReport archives round's fixer report alone, keeping the accepted review and its record,
// so a resume re-spawns the fixer without re-running the reviewer.
// It records reason, or the cancellation when ctx is done,
// so the next fixer over the same review is told why it runs again.
// A call that archived no report keeps the report an earlier call recorded for the same review.
func (p *BurlerFixProducer) archiveReport(ctx context.Context, round int, reason string) {
	archived, err := archiveStaleOutput(roundFixerReportPath(p.runDir, round), p.now)
	if err != nil {
		logger.Warn("shedadapters: archive round outputs on exit failed", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
		return
	}
	if ctx.Err() != nil {
		reason = "the run was cancelled while the fixer ran"
	}
	p.recordRerun(round, burlerengine.FixRerun{Reason: reason, Report: archived})
}

// recordRerun keeps rerun in round's snapshot record under the digest of the round's accepted review.
// A rerun with no report keeps the report the record already holds for that digest.
// A failed write is logged and never fails the round; the next fixer is then told nothing of the rerun.
func (p *BurlerFixProducer) recordRerun(round int, rerun burlerengine.FixRerun) {
	digest, _, err := readAcceptance(p.runDir, round)
	if err == nil {
		err = updateRoundSnapshot(p.runDir, round, func(rec *roundSnapshot, _ bool) {
			report := rerun.Report
			if report == "" && rec.FixerRerun != nil && rec.FixerRerun.ReviewDigest == digest {
				report = rec.FixerRerun.Report
			}
			rec.FixerRerun = &fixerRerunRecord{ReviewDigest: digest, Reason: rerun.Reason, Report: report}
		})
	}
	if err != nil {
		logger.Warn("shedadapters: burler fix could not record why it set the fixer report aside", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
	}
}

// clearRerun drops the rerun record from round's snapshot record, when the snapshot holds one.
// A failed write is logged and never fails the round.
func (p *BurlerFixProducer) clearRerun(round int) {
	if err := clearFixerRerun(p.runDir, round); err != nil {
		logger.Warn("shedadapters: burler fix could not drop the rerun record of a retired round", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
	}
}

// markGateRetired records in round's snapshot record that a finished fix whose gate failed retired the round.
// A failed write is logged and never fails the round;
// a resume of this row then refuses the round as one with no accepted review.
func (p *BurlerFixProducer) markGateRetired(round int) {
	if err := updateRoundSnapshot(p.runDir, round, func(rec *roundSnapshot, _ bool) { rec.GateRetired = true }); err != nil {
		logger.Warn("shedadapters: burler fix could not record that its failed gate retired the round", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
	}
}

// gateRetired reports whether round's snapshot record marks the round retired by a failed gate.
// The mark lasts until the next fix over the round starts.
// A read failure is logged and reads as false.
func (p *BurlerFixProducer) gateRetired(round int) bool {
	rec, _, err := readRoundSnapshot(p.runDir, round)
	if err != nil {
		logger.Warn("shedadapters: burler fix could not read whether a failed gate retired the round", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
		return false
	}
	return rec.GateRetired
}

// recordedRerun returns the rerun round's snapshot record keeps for the accepted review whose digest is digest.
// It returns the zero rerun when the record keeps none for that review, and logs a read failure the same way.
func (p *BurlerFixProducer) recordedRerun(round int, digest string) burlerengine.FixRerun {
	rec, _, err := readRoundSnapshot(p.runDir, round)
	if err != nil {
		logger.Warn("shedadapters: burler fix could not read why an earlier fixer report was set aside", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
		return burlerengine.FixRerun{}
	}
	if rec.FixerRerun == nil || rec.FixerRerun.ReviewDigest != digest {
		return burlerengine.FixRerun{}
	}
	return burlerengine.FixRerun{Reason: rec.FixerRerun.Reason, Report: rec.FixerRerun.Report}
}

// Call runs one fix.
// It resolves the round to fix from disk.
// When the highest complete round is still unjudged, it hands control on without spawning.
// It refuses a round with no accepted review, unless a failed gate retired that round.
// A resume finds such a round after the gate-failed Stuck spent the row's bounce budget and blocked the run here.
// The round is handed on BudgetExempt with an empty Path, as that Stuck would have been,
// so the Bouncer's next round reviews afresh.
// On a row told to require fans, it refuses a round whose usage record holds no recorded fan names.
// It does so only once no live fixer is found.
// The refusal archives the round's review, fixer report and acceptance record.
// Otherwise it sends the review's decision-class findings to the run's parent when given a notifier.
// It then runs at most two attempts over the accepted review, and maps the outcome onto shedengine's contract.
// A second attempt runs only after a died/timeout first attempt.
// The findings are sent once per call that starts a fresh fix, never on the resume of a live fixer.
//
// A live fixer is probed before anything is archived.
// Archiving would rename the very file that a live fixer is about to write.
// Only a stale fixer report is archived before an attempt.
// A fixer that runs again over a review an earlier fixer session worked is told why, with the report that session left:
// one archived before this attempt, or one an earlier call's failure exit archived for the same review.
// A failure exit records its halt even when it archived no report, and keeps the report an earlier call recorded.
// A retry whose first attempt left no report replaces the reason and keeps the report.
// A fixer that finished with a failed gate archives the review, fixer report and acceptance record together.
// So does a review that changed since it was accepted.
// The Bouncer's next round, or the operator's goto to the review row, then reviews afresh.
// A gate that failed terminally halts the run with the gate's reason.
// A budget stop whose fixer report passes its check archives nothing; any other stop archives the fixer report alone.
// Every other failure archives the fixer report alone.
// A fixer that could not be stopped returns its error with nothing archived.
// A live session may still be writing the round's files.
func (p *BurlerFixProducer) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name, burlerFixEngineLabel); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if err := os.MkdirAll(p.runDir, 0o755); err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): create run dir %q: %w", p.name, burlerFixEngineLabel, p.runDir, err)
	}

	highest, err := highestCompleteRound(p.runDir)
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): resolve round: %w", p.name, burlerFixEngineLabel, err)
	}
	if highest > 0 {
		if _, _, judged := recordedVerdict(p.runDir, highest); !judged {
			if cerr := cancelErr(ctx, p.name, burlerFixEngineLabel); cerr != nil {
				return "", shedengine.OutputPointer{}, cerr
			}
			logger.Warn("shedadapters: burler fix producer reached with the highest complete round unjudged; handing on for judgment instead of running a fixer", "producer", p.name, "engine", burlerFixEngineLabel, "round", highest)
			return shedengine.Stuck, shedengine.OutputPointer{Path: roundReviewPath(p.runDir, highest), Reason: fmt.Sprintf("round %d is complete but unjudged; handing on for judgment", highest), BudgetExempt: true}, nil
		}
	}

	round := highest + 1
	reviewPath := roundReviewPath(p.runDir, round)
	digest, accepted, err := readAcceptance(p.runDir, round)
	if err != nil {
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d: %w", p.name, burlerFixEngineLabel, round, err)
	}
	if _, statErr := os.Stat(reviewPath); !accepted || statErr != nil {
		if p.gateRetired(round) {
			if cerr := cancelErr(ctx, p.name, burlerFixEngineLabel); cerr != nil {
				return "", shedengine.OutputPointer{}, cerr
			}
			logger.Info("shedadapters: burler fix producer reached with its round retired by a failed gate; handing on for a fresh review", "producer", p.name, "engine", burlerFixEngineLabel, "round", round)
			return shedengine.Stuck, shedengine.OutputPointer{Reason: fmt.Sprintf("round %d was retired after its fixer's gate failed; handing on for a fresh review", round), BudgetExempt: true}, nil
		}
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d has no accepted review; %s", p.name, burlerFixEngineLabel, round, p.wayForward())
	}

	profile := p.profile
	profile.ReviewPath = reviewPath
	profile.FixerReportPath = roundFixerReportPath(p.runDir, round)
	archiveRound := func() { p.archiveWholeRound(round) }

	// A row told to require fans runs the fixer fan its reviewer was spawned with,
	// so a list edited between the halves cannot reach this round.
	// A round with no recorded names is probed as a single fixer, and the refusal waits for that probe.
	var unrecorded error
	if p.requiresFans {
		_, fixFan, recordedErr := readRecordedFans(p.runDir, round)
		profile.FixFan = fixFan
		if recordedErr != nil {
			unrecorded = fmt.Errorf("shedadapters: %s (%s): round %d's usage record holds no recorded fan names (%v); the row's fixer fan comes from %s; %s", p.name, burlerFixEngineLabel, round, recordedErr, p.opts.FixFanKey, p.wayForward())
		}
	}

	if outcome, ptr, exitErr, handled := p.probeLiveFix(ctx, round, profile, digest, archiveRound); handled {
		return outcome, ptr, exitErr
	}
	if unrecorded != nil {
		// The refusal archives the round, so a mark left by an earlier failed gate must not outlive it:
		// a resume would otherwise hand the round on instead of refusing it again.
		if err := updateRoundSnapshot(p.runDir, round, func(rec *roundSnapshot, _ bool) { rec.GateRetired = false }); err != nil {
			logger.Warn("shedadapters: burler fix could not clear the failed-gate mark of a round refused for its fans", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
		}
		archiveRound()
		if cerr := cancelErr(ctx, p.name, burlerFixEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		return "", shedengine.OutputPointer{}, unrecorded
	}

	routed := p.opts.DecisionsRouted
	err = updateRoundSnapshot(p.runDir, round, func(rec *roundSnapshot, _ bool) { rec.DecisionsRouted, rec.GateRetired = &routed, false })
	if err != nil {
		logger.Warn("shedadapters: burler fix could not record whether decisions were routed in the round's snapshot record", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
	}

	p.sendDecisionFindings(round, reviewPath)

	rerun := p.recordedRerun(round, digest)
	var priorResult burlerengine.FixResult
	var priorToken string
	for attempt := 1; attempt <= 2; attempt++ {
		if attempt == 2 {
			if cerr := cancelErr(ctx, p.name, burlerFixEngineLabel); cerr != nil {
				p.archiveReport(ctx, round, "")
				return "", shedengine.OutputPointer{}, cerr
			}
		}

		archived, err := archiveStaleOutput(profile.FixerReportPath, p.now)
		if err != nil {
			if cerr := cancelErr(ctx, p.name, burlerFixEngineLabel); cerr != nil {
				return "", shedengine.OutputPointer{}, cerr
			}
			return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d: archive stale outputs before attempt %d: %w", p.name, burlerFixEngineLabel, round, attempt, err)
		}
		switch {
		case archived != "" && attempt == 1:
			rerun = burlerengine.FixRerun{Reason: "that session never finished the round", Report: archived}
		case archived != "":
			rerun = burlerengine.FixRerun{Reason: fmt.Sprintf("attempt %s's session ended with outcome %q before the round finished", priorToken, priorResult.Outcome), Report: archived}
		case attempt == 2:
			rerun.Reason = fmt.Sprintf("attempt %s's session ended with outcome %q", priorToken, priorResult.Outcome)
		}
		if archived != "" {
			p.recordRerun(round, rerun)
		}

		attemptToken := strconv.Itoa(round)
		if attempt == 2 {
			attemptToken += "b"
		}
		attemptOpts := p.opts
		attemptOpts.Rerun = rerun
		attemptOpts.Round = attemptToken
		attemptOpts.Review, attemptOpts.Fix = p.models.Pick(round)
		// The run directory's base is the segment's own run_subdir recipe value,
		// so this stem tells one segment's round apart from another's in one friction directory.
		attemptOpts.NoteID = "burler-" + filepath.Base(p.runDir) + "-r" + strconv.Itoa(round)

		result, runErr := p.runner.Fix(profile, attemptOpts, digest)
		if runErr != nil {
			p.recordWarnings(round, result.Warnings)
			return p.errorExit(ctx, round, attemptToken, "fix", runErr)
		}

		ended := result.Outcome
		if shuttleengine.EndedOnAPIErrorStall(ended, result.Fix.DeathCause) {
			ended = shuttleengine.OutcomeDied
		}
		switch decideHalf(halfFacts{ended: ended, attempt: attempt}) {
		case halfAccept:
			return p.fixedExit(ctx, round, result, archiveRound)

		case halfRetry:
			logger.Warn("shedadapters: burler fix attempt died or timed out, retrying", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "attempt", attemptToken, "outcome", result.Outcome, "fix", describeHalf("fix", result.Fix))
			priorResult, priorToken = result, attemptToken
			continue

		case halfFailTwice:
			twice := fmt.Errorf("shedadapters: %s (%s): round %d: two consecutive died/timeout outcomes (attempt %s outcome %s %s; attempt %s outcome %s %s)", p.name, burlerFixEngineLabel, round, priorToken, priorResult.Outcome, describeHalf("fix", priorResult.Fix), attemptToken, result.Outcome, describeHalf("fix", result.Fix))
			if result.NotStarted {
				twice = fmt.Errorf("%w: %w", twice, shuttleengine.ErrNotStarted)
			}
			return p.reportFailureExit(ctx, round, wrapAPIErrorStall(twice, result.Fix))

		default:
			return p.reportFailureExit(ctx, round, fmt.Errorf("shedadapters: %s (%s): round %d attempt %s: unrecognized burler outcome %q", p.name, burlerFixEngineLabel, round, attemptToken, result.Outcome))
		}
	}

	// Unreachable: every path through the loop above returns.
	return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d: attempt loop exited without a verdict", p.name, burlerFixEngineLabel, round)
}

// recordWarnings merges the warnings of the fixer's fork audit into round's usage record, leaving its fix half unset.
// It does nothing with no warning, and a failed write is logged and never fails the round.
func (p *BurlerFixProducer) recordWarnings(round int, warnings []string) {
	if len(warnings) == 0 {
		return
	}
	if err := mergeRoundUsage(p.runDir, round, p.now, func(u *roundUsage) { u.FixWarnings = warnings }); err != nil {
		logger.Warn("shedadapters: burler fix's audit warnings were not written", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
	}
}

// reportFailureExit archives round's fixer report, recording err as the reason the next fixer is told.
// It returns the context's error if it was cancelled, and err otherwise.
func (p *BurlerFixProducer) reportFailureExit(ctx context.Context, round int, err error) (shedengine.Outcome, shedengine.OutputPointer, error) {
	p.archiveReport(ctx, round, "the round halted: "+err.Error())
	if cerr := cancelErr(ctx, p.name, burlerFixEngineLabel); cerr != nil {
		return "", shedengine.OutputPointer{}, cerr
	}
	return "", shedengine.OutputPointer{}, err
}

// errorExit maps runErr, the error of the fix or resume call that verb names, onto a round's return values.
// A fixer that could not be stopped returns bare with nothing archived.
// A changed review archives the whole round and ends with the way forward back to the review row.
// Any other error archives the fixer report alone.
func (p *BurlerFixProducer) errorExit(ctx context.Context, round int, token, verb string, runErr error) (shedengine.Outcome, shedengine.OutputPointer, error) {
	switch {
	case errors.Is(runErr, burlerengine.ErrHalfNotStopped):
		if cerr := cancelErr(ctx, p.name, burlerFixEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d attempt %s: %s: %w", p.name, burlerFixEngineLabel, round, token, verb, runErr)
	case errors.Is(runErr, burlerengine.ErrReviewChanged):
		p.archiveWholeRound(round)
		if cerr := cancelErr(ctx, p.name, burlerFixEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d attempt %s: %s: %w; %s", p.name, burlerFixEngineLabel, round, token, verb, runErr, p.wayForward())
	}
	return p.reportFailureExit(ctx, round, fmt.Errorf("shedadapters: %s (%s): round %d attempt %s: %s: %w", p.name, burlerFixEngineLabel, round, token, verb, runErr))
}

// fixedExit maps a fix that reached OutcomeDone onto a round's return values.
// It serves a spawned, a resumed and a skipped fix alike.
//
// A fixer gate that failed after its re-prompts archives the review, fixer report and acceptance record.
// It marks the round retired by its gate in the round's snapshot record.
// The audit's warnings are merged into the round's usage record all the same.
// It returns a counted Stuck with an empty Path, plus the gate's reason and attempts and the gate-attempts cause.
// The Bouncer's next round then reviews afresh; a gate exhaustion is a determinate verdict, so it consumes no retry.
// Otherwise it merges the fix half's usage, and a twill fixer's lenses and fork count, into the round's usage record.
// It sends the parent the design findings the fixer handed over.
// It then returns Stuck with the review as Path and BudgetExempt set.
// A gate that failed terminally, on a stop no code change mends, ends as a Halt with the gate's reason.
// A cancellation observed after the fix finished still yields an error, but a finished round's artifacts survive.
// A terminal stop is the exception: the Halt is returned whatever the context says, so the run blocks on the stop.
func (p *BurlerFixProducer) fixedExit(ctx context.Context, round int, result burlerengine.FixResult, archiveRound func()) (shedengine.Outcome, shedengine.OutputPointer, error) {
	terminal := result.Gate != nil && !result.Gate.Passed && result.Gate.Reason != ""
	if result.Gate != nil && !result.Gate.Passed && !terminal {
		p.recordWarnings(round, result.Warnings)
		archiveRound()
		p.markGateRetired(round)
		if cerr := cancelErr(ctx, p.name, burlerFixEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
		logger.Warn("shedadapters: burler fix's gate did not pass", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "attempts", result.Gate.Attempts, "findingsPath", result.Gate.FindingsPath)
		return shedengine.Stuck, shedengine.OutputPointer{GateAttempts: gateAttemptsPointer(result.Gate), GateSpans: gateSpansOf(result.Gate), Reason: gateFailedReason(result.Gate, p.gateFindingsPath), StuckCause: shedengine.StuckGateAttempts}, nil
	}
	if !terminal {
		if cerr := cancelErr(ctx, p.name, burlerFixEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr
		}
	}
	_, fix := p.models.Pick(round)
	half := newHalfUsage(fix, result.Fix)
	err := mergeRoundUsage(p.runDir, round, p.now, func(u *roundUsage) {
		u.Fix, u.FixWarnings = &half, result.Warnings
		if len(result.Lenses) > 0 {
			forks := result.Forks
			u.FixLenses, u.FixForks = result.Lenses, &forks
		}
	})
	if err != nil {
		logger.Warn("shedadapters: burler fix's usage record was not written", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "error", err)
	}
	p.sendHandedFindings(round)
	if terminal {
		return p.haltOnTerminalGate(ctx, round, result)
	}
	ptr := shedengine.OutputPointer{Path: roundReviewPath(p.runDir, round), GateAttempts: gateAttemptsPointer(result.Gate), GateSpans: gateSpansOf(result.Gate), BudgetExempt: true}
	return shedengine.Stuck, ptr, nil
}

// haltOnTerminalGate returns the Halt for a fix whose gate stopped on a failure no fix or review round mends.
// A budget stop whose fixer report passes its check keeps the whole round.
// A resume then hands the finished fix to judgment.
// Any other stop archives the fixer report alone, as does a report that is missing or fails the check:
// a terminal result ends the run before the fixer-report check runs, and a tree no test judged has no verdict to hand on.
// A resume then runs the fixer again over the same review, and its gate runs again.
func (p *BurlerFixProducer) haltOnTerminalGate(ctx context.Context, round int, result burlerengine.FixResult) (shedengine.Outcome, shedengine.OutputPointer, error) {
	logger.Warn("shedadapters: burler fix's gate stopped on a terminal failure; halting the run", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "attempts", result.Gate.Attempts)
	stop := terminalGateStop(result.Gate.Reason)
	resumes := fmt.Sprintf("so a resume with \"%s\" once that is settled hands the finished fix to judgment", p.resumeVerb)
	if !strings.Contains(stop, verifytree.BudgetStopLead) || !p.fixerReportPasses(round) {
		p.archiveReport(ctx, round, "the round halted: its gate stopped on a failure that no fix or review round mends: "+stop)
		resumes = fmt.Sprintf("so a resume with \"%s\" once that is settled runs the fixer again over the same review, and its gate runs again", p.resumeVerb)
	}
	reason := fmt.Sprintf("%s round %d's gate stopped on a failure that no fix or review round mends: %s; the accepted review is kept, %s", p.name, round, stop, resumes)
	return shedengine.Stuck, shedengine.OutputPointer{Path: roundReviewPath(p.runDir, round), GateAttempts: gateAttemptsPointer(result.Gate), GateSpans: gateSpansOf(result.Gate), Halt: true, Reason: reason}, nil
}

// fixerReportPasses reports whether round's fixer report parses and lists a disposition for each finding of its review.
// The fixer-report gate entry makes the same check, but a terminal result ends the run before that entry runs.
// The engine's own report of a skipped fix carries a `spawned` key, which a fixer's report may not;
// the key is not held against it.
func (p *BurlerFixProducer) fixerReportPasses(round int) bool {
	reviewContent, err := os.ReadFile(roundReviewPath(p.runDir, round))
	if err != nil {
		return false
	}
	_, findings, err := burlerengine.ParseCurrentReview(reviewContent)
	if err != nil {
		return false
	}
	reportContent, err := os.ReadFile(roundFixerReportPath(p.runDir, round))
	if err != nil {
		return false
	}
	report, err := burlerengine.ParseFixerReport(reportContent)
	if err != nil {
		return false
	}
	report.Spawned = nil
	return burlerengine.CheckFixerReport(report, findings, p.opts.DecisionsRouted) == nil
}

// terminalGateStop returns the first paragraph of a terminal gate's reason on one line, closed with the log's path.
// That paragraph states the stop and its way forward; the paragraphs after it quote the log.
// The path comes from the `Full log:` line among them, since the findings file dies with the run directory.
func terminalGateStop(reason string) string {
	first, rest, _ := strings.Cut(strings.TrimSpace(reason), "\n\n")
	stop := strings.TrimSuffix(strings.Join(strings.Fields(first), " "), ".")
	for _, line := range strings.Split(rest, "\n") {
		if path, found := strings.CutPrefix(strings.TrimSpace(line), "Full log: "); found {
			return stop + "; full log: " + path
		}
	}
	return stop
}

// probeLiveFix asks the runner what became of a previous session's fixer for this round.
// When that fixer is still live, it resumes the fixer against digest.
//
// It reports handled=false whenever the caller should proceed to its ordinary archive-then-spawn path:
// the fixer is not live, or the resumed fixer had already died or timed out, which falls through to a fresh attempt 1.
// Every other case reports handled=true, along with the outcome, pointer and error the caller returns.
// A probe error is returned bare, as is a resume error wrapping burlerengine.ErrHalfNotStopped.
// Neither goes through an archiving exit: a fixer that may still be live may be mid-write on the round's files.
func (p *BurlerFixProducer) probeLiveFix(ctx context.Context, round int, profile burlerengine.Profile, digest string, archiveRound func()) (shedengine.Outcome, shedengine.OutputPointer, error, bool) {
	token := strconv.Itoa(round)
	opts := p.opts
	opts.Round = token
	opts.Review, opts.Fix = p.models.Pick(round)
	opts.NoteID = "burler-" + filepath.Base(p.runDir) + "-r" + token

	live, err := p.runner.ProbeFix(profile, opts)
	if err != nil {
		if cerr := cancelErr(ctx, p.name, burlerFixEngineLabel); cerr != nil {
			return "", shedengine.OutputPointer{}, cerr, true
		}
		return "", shedengine.OutputPointer{}, fmt.Errorf("shedadapters: %s (%s): round %d: probe the fixer: %w", p.name, burlerFixEngineLabel, round, err), true
	}
	if live.State != burlerengine.HalfLive {
		return "", shedengine.OutputPointer{}, nil, false
	}

	result, err := p.runner.ResumeFix(profile, opts, digest, live)
	if err != nil {
		p.recordWarnings(round, result.Warnings)
		outcome, ptr, exitErr := p.errorExit(ctx, round, token, "resume", err)
		return outcome, ptr, exitErr, true
	}

	logger.Info("shedadapters: resumed a live burler fixer instead of respawning", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "fix", describeHalf("fix", result.Fix))

	ended := result.Outcome
	if shuttleengine.EndedOnAPIErrorStall(ended, result.Fix.DeathCause) {
		ended = shuttleengine.OutcomeDied
	}
	switch decideHalf(halfFacts{ended: ended, resumeProbe: true}) {
	case halfAccept:
		outcome, ptr, exitErr := p.fixedExit(ctx, round, result, archiveRound)
		return outcome, ptr, exitErr, true

	case halfRespawn:
		logger.Warn("shedadapters: resumed burler fixer had already died or timed out; respawning", "producer", p.name, "engine", burlerFixEngineLabel, "round", round, "outcome", result.Outcome)
		return "", shedengine.OutputPointer{}, nil, false

	default:
		outcome, ptr, exitErr := p.reportFailureExit(ctx, round, fmt.Errorf("shedadapters: %s (%s): round %d resumed run reported unrecognized outcome %q", p.name, burlerFixEngineLabel, round, result.Outcome))
		return outcome, ptr, exitErr, true
	}
}
