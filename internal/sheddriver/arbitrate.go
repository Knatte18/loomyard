// arbitrate.go holds the shed driver's side of the arbiter:
// the seam a recipe wires, the request the driver hands it, the call that acts on its verdict,
// and the outcome line the run's parent hears once a resume is consumed.

package sheddriver

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

// ArbiterSeam is the stronger agent a tackler escalation, or a stop only it may judge, goes to.
type ArbiterSeam struct {
	// EscalationPending reports whether the arbiter admits the awaiting stop at producer: its eligibility, not pendency.
	EscalationPending func(producer string) (bool, error)
	// Judge spawns the arbiter for the stop request names, or returns the verdict of an earlier attempt.
	Judge func(request ArbiterRequest) (ArbiterOutcome, error)
	// AttemptEnvelope returns the stop envelope the arbiter attempt in attemptDir recorded.
	// A restarted driver reads it for an attempt it finds open.
	AttemptEnvelope func(attemptDir string) (envelopePath string, err error)
	// JudgesFirst reports whether a blocked stop goes to the arbiter before the tackler judges it; nil marks no stop.
	JudgesFirst func(producer, reason string) bool
	// BudgetEscalation reports whether the awaiting stop at producer is a review escalation of cause budget.
	// The stop's class names such an escalation; nil marks none.
	BudgetEscalation func(producer string) (bool, error)
	// AwaitsOperator reports whether the awaiting stop at producer is a review escalation recorded as the operator's alone.
	// Such a round is past its perch's hard cap with no extra round open, and holds what no accept passes at full.
	// The driver reads it only at full autonomy, and nil marks none.
	AwaitsOperator func(producer string) (bool, error)
	// FileNote files note on the board, creating it or rewriting the entry of the same slug.
	// The driver calls it for each note an arbiter resume's outcome carries, before the run goes on.
	FileNote func(note ArbiterNote) error
	// TakesHandBack is whether this arbiter takes a tackler's own hand-back before the run's parent.
	// The driver sends it one only where the settlement table also gives lym that call at the run's level.
	TakesHandBack bool
}

// ArbiterRequest is what the driver hands the arbiter about one stop.
type ArbiterRequest struct {
	// EnvelopePath is the stop envelope the driver saved.
	EnvelopePath string
	// ReportPath is the driver's stop report so far.
	ReportPath string
	// CaseBriefPath is the case brief of the tackler's escalate; empty when the tackler did not escalate the stop.
	CaseBriefPath string
	// HandBackPath is the verdict file of the tackler's hand-back, whose question names the tackler's options;
	// empty when the stop reached the arbiter any other way.
	HandBackPath string
}

// ArbiterOutcome is what the driver reads off the arbiter's verdict envelope.
type ArbiterOutcome struct {
	// Resume is true when the arbiter's verdict is to resume the run.
	Resume   bool
	Reason   string
	Question string
	Goto     string
	// Cause is empty for the agent's own verdict, else why the call itself handed the stop on.
	Cause       string
	Attempt     int
	AttemptDir  string
	VerdictPath string
	// Verdict is the verdict word the stop report's attempt line quotes.
	Verdict string
	// Role is the role name the stop report's attempt line quotes.
	Role string
	// Commits lists the commits the arbiter made on the task branch, each a short SHA and its subject.
	// It is empty when the arbiter made none.
	Commits []string
	// Notes are the board notes a resume leaves for the driver to file, in filing order; empty when it leaves none.
	Notes []ArbiterNote
}

// arbiterSettledNotice is what the parent hears once the arbiter's resume is consumed:
// the awaiting stop the arbiter settled and the path of its verdict.
type arbiterSettledNotice struct {
	stop        Stop
	verdictPath string
}

// arbiterTakesHandBack reports whether a tackler's own hand-back goes to the arbiter before the run's parent.
// It does when the recipe's arbiter takes one and the settlement table gives lym that call at the run's level.
func (d *goDriver) arbiterTakesHandBack() bool {
	if d.deps.Arbiter == nil || !d.deps.Arbiter.TakesHandBack {
		return false
	}
	level, read := d.autonomy()
	return stopclass.Decide(stopclass.ActionTacklerHandBack, level, read) == stopclass.VerdictLym
}

// withoutHandBackClause returns text without its clause that sends the reader to the run's parent.
// The clause runs to the next semicolon, and whatever follows is kept.
func withoutHandBackClause(text string) string {
	before, after, found := strings.Cut(text, "; "+HandBackWayForward)
	if !found {
		return text
	}
	if next := strings.Index(after, ";"); next >= 0 {
		return before + after[next:]
	}
	return before
}

// withTacklerQuestion returns question followed by the question of a tackler's hand-back the arbiter did not settle,
// so the run's parent still reads the options the tackler named.
// An empty tackler question leaves question as it is.
func withTacklerQuestion(question, tacklerQuestion string) string {
	if tacklerQuestion == "" {
		return question
	}
	line := "The tackler's hand-back, which the arbiter did not settle, asked: " + tacklerQuestion
	if question == "" {
		return line
	}
	return question + " " + line
}

// arbitrate asks the arbiter to judge stop and acts on its verdict, holding any pause first.
// from is the tackler verdict that sent the stop on, the zero envelope when no tackler verdict did:
// an escalate hands the arbiter its case brief, and a hand-back its verdict file.
// A resume leaves the attempt the next step consumes;
// at an awaiting stop it also leaves the outcome notice that step sends once it has consumed the attempt.
// A refusal or a hand-on hands back, and at an awaiting stop relays its parent notice.
// A refusal, a failed spawn among them, also asks the parent to decide the stop.
// The question names why the arbiter did not judge it, so the parent learns of the failure at once.
// It leaves out the error's way forward that sends its reader to that parent, and keeps the rest of the error.
// After a tackler's hand-back, the question of a refusal or a hand-on ends with the tackler's own.
// With no arbiter wired it hands back at once, relaying the same notice.
// The moved-run and spawn-record rules are the tackler's.
func (d *goDriver) arbitrate(ctx context.Context, stop Stop, from TacklerEnvelope) (next Stop, exit bool, err error) {
	relay := ""
	if stop.Key().State == string(shedengine.StateAwaiting) {
		relay = stop.ParentNotice
	}
	if d.deps.Arbiter == nil {
		return Stop{}, true, d.handBackAs(stop, driveHandBack{Relay: relay, Rules: []string{"no arbiter is wired: hand back"}}, "no arbiter is wired")
	}
	request := ArbiterRequest{EnvelopePath: stop.EnvelopePath}
	tacklerQuestion := ""
	switch from.Verdict {
	case TacklerVerdictEscalate:
		request.CaseBriefPath = from.CaseBriefPath
	case TacklerVerdictHandBack:
		request.HandBackPath = from.VerdictPath
		tacklerQuestion = from.Question
	}
	if err := d.holdPause(ctx); err != nil {
		return Stop{}, true, err
	}
	reportPath, err := d.startReport(stop)
	if err != nil {
		return Stop{}, true, d.handBackAs(stop, driveHandBack{Relay: relay, Rules: []string{err.Error()}}, "the stop report could not be written")
	}
	request.ReportPath = reportPath
	_, before, _, err := d.deps.OpenAttempts(stop.Key())
	if err != nil {
		return Stop{}, true, d.handBackAs(stop, driveHandBack{Relay: relay, Rules: []string{"listing the stop's attempts: " + err.Error()}}, "the stop's attempts could not be listed")
	}

	outcome, err := d.deps.Arbiter.Judge(request)
	if err != nil {
		if settled, handOverErr := d.handOverOnNewerBoardCopy(ctx, stop, "arbiter", err); settled {
			return Stop{}, true, handOverErr
		}
		h := driveHandBack{
			Relay:    relay,
			Question: withTacklerQuestion(fmt.Sprintf("The arbiter did not judge this stop (%s); decide it yourself and report the choice in the stop report.", withoutHandBackClause(err.Error())), tacklerQuestion),
			Rules:    []string{"the arbiter refused the stop: " + err.Error()},
		}
		return Stop{}, true, d.handBackAs(stop, h, "the arbiter refused the stop")
	}
	if outcome.AttemptDir != before {
		d.settle(stop, shedrun.SettlerArbiter, shedrun.SettleSpawn, "arbiter spawned", fmt.Sprintf("attempt-%d", outcome.Attempt))
	}
	d.attempts = append(d.attempts, driveAttemptNote{Role: outcome.Role, Number: outcome.Attempt, Verdict: outcome.Verdict, Cause: outcome.Cause, VerdictPath: outcome.VerdictPath, Commits: outcome.Commits})

	if moved, movedExit, err := d.recheckAfterVerdict(stop, reportPath, "arbiter"); err != nil || movedExit || moved.Key() != stop.Key() || moved.Restep {
		if err != nil {
			return Stop{}, true, d.handBackAs(stop, driveHandBack{Relay: relay, Rules: []string{"the driver could not act: " + err.Error()}}, "the run could not be rechecked")
		}
		return moved, movedExit, nil
	}

	if outcome.Resume {
		for _, note := range outcome.Notes {
			if err := d.deps.Arbiter.FileNote(note); err != nil {
				h := driveHandBack{Relay: relay, Rules: note.FilingFailure(err)}
				return Stop{}, true, d.handBackAs(stop, h, "the arbiter's board note could not be filed")
			}
		}
		settled := "arbiter resume"
		if request.HandBackPath != "" {
			settled = "arbiter resume of the tackler's hand-back"
		}
		d.appendSettle(SettleRecord{
			StopKey: stop.Key(), Settler: shedrun.SettlerArbiter, Action: shedrun.SettleRestep, Outcome: settled,
			At: d.deps.Now(), Target: outcome.Goto, Commits: outcome.Commits,
		})
		if stop.Key().State == string(shedengine.StateAwaiting) {
			d.pendingNotice = &arbiterSettledNotice{stop: stop, verdictPath: outcome.VerdictPath}
		}
		d.pendingAttempt = strconv.Itoa(outcome.Attempt)
		stop.Restep = true
		return stop, false, nil
	}
	h := driveHandBack{Question: withTacklerQuestion(outcome.Question, tacklerQuestion), Relay: relay, Rules: []string{"the arbiter handed the stop on: " + outcome.Reason}}
	return Stop{}, true, d.handBackAs(stop, h, "the arbiter handed the stop on")
}

// noticeArbiterSettled tells the run's parent that the arbiter settled the review escalation and resumed the run,
// so the parent hears the outcome and is asked nothing.
// It is called once a step has consumed the arbiter's resume, and does nothing when no outcome is pending;
// a refused resume hands back and sends no outcome line.
// With no orch strand recorded the line is logged and posted nowhere;
// a failed send is logged, and neither stops the driver.
func (d *goDriver) noticeArbiterSettled() {
	pending := d.pendingNotice
	if pending == nil {
		return
	}
	d.pendingNotice = nil
	line := fmt.Sprintf("Run %s: the arbiter settled the review escalation at %s and resumed the run; verdict %s. Nothing to answer.", d.deps.RunID, pending.stop.CurrentProducer, pending.verdictPath)
	recorded, err := d.deps.HandBack.OrchRecorded()
	if err != nil || !recorded {
		logger.Info("sheddriver: drive: no orch strand recorded; outcome notice posted nowhere", "run", d.deps.RunID, "notice", line, "error", err)
		return
	}
	if _, err := d.deps.HandBack.Notify(pending.stop, line); err != nil {
		logger.Warn("sheddriver: drive: outcome notice send failed", "run", d.deps.RunID, "error", err)
	}
}
