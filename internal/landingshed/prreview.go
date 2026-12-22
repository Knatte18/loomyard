// prreview.go implements the PR-Review row: it decides whether the landing goes through a pull request.
// When the landing waits on one, it pushes the task branch, opens or finds the pull request, and records it.
// Then it waits on the pull request until the operator ends the review.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/landingcore"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedtransient"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

const (
	// prWaitFloor is the shortest time between two wakes of the wait, and the wait returns to it when the task head moves.
	prWaitFloor = time.Second
	// prWaitCeiling is the longest time between two wakes while nothing changes.
	prWaitCeiling = time.Minute
	// prPollInterval is how long the wait leaves between two reads of the pull request's status.
	prPollInterval = time.Minute
)

// PRReview is the ShedProducer that lands a run through a GitHub pull request when the landing goes through one.
// That is decided from beam.pull_request for the landing and GitHub's rules for the parent.
// When the landing does not go through one, the row closes any recorded pull request GitHub reports open, and passes.
// With a pull request recorded, a failed read of GitHub's rules is Stuck and closes nothing.
// A transient failure is an error the driver re-steps; a token failure falls back to beam.yaml.
// When the landing merges its pull request at once, the row passes at once,
// and the landing's merge step opens and merges it with no review.
// Otherwise the row pushes the task branch and finds or opens the pull request.
// A re-entry whose record holds another gated head than the task head leaves that push to the wait, behind its gate.
// With the review not ended and the pull request open, a re-entry halts on a hand commit on GitHub before any push.
// A re-entry past an ended review's gated head gates the task head before any push, and halts when the gate refuses it.
// The pull request's title comes from the change description.
// Its body comes from the description's body, the regression check and the credit block.
// The row records the pull request, keeps one interactive session in the task's window, and waits on it.
// The operator works the pull request with that session's agent, whatever the run's autonomy.
// The wait gates and pushes a commit made in the task worktree while it waits.
// It mails a gate failure to the session once per head.
// A gate failure it cannot mail, and one in an ended review, halts the row.
// While the pull request is open and the review goes on, the wait compares its text at each poll.
// It sets the title and body again when GitHub holds other text than the change description yields.
// An open pull request's review does not end while its title and body could not be built or set.
// The wait ends when the pull request is merged or approved on GitHub, or on `lym loom pr-continue`.
// It halts on a pull request closed without a merge and a commit pushed to the branch on GitHub by hand.
// A session that ends while the review is open halts the row, and the resume resumes the session.
// It takes no parent lock.
// Inside a tent it halts before it pushes the task branch or writes on GitHub.
type PRReview struct {
	name string
	deps Deps
	gate verifyGate
}

var _ shedengine.ShedProducer = (*PRReview)(nil)

// NewPRReview constructs a PRReview that reports under name and reads the values it needs from deps.
func NewPRReview(name string, deps Deps) *PRReview {
	gate := newVerifyGate(deps)
	if deps.PullRequest.DirtyPaths != nil {
		gate.dirty = func(string) ([]string, error) { return deps.PullRequest.DirtyPaths() }
	}
	return &PRReview{name: name, deps: deps, gate: gate}
}

// Call runs the row once and is safe to re-enter.
// A record, an open pull request on the task branch or a recorded review ending keeps a re-entry from opening another.
// When the landing waits on a pull request, the row starts or resumes the run's one interactive session.
// It then waits on the pull request, which has no timeout.
// The session is stopped on every verdict, Stuck or non-transient error of the row.
// It is left running when the context is cancelled and on a transient error.
// A cancelled context returns an error.
// A transient push, GitHub or session-start failure is an error the driver re-steps.
// Any other such failure is Stuck with Halt.
func (p *PRReview) Call(ctx context.Context) (shedengine.Outcome, shedengine.OutputPointer, error) {
	if err := entryErr(ctx, p.name); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	if err := p.checkWiring(); err != nil {
		return "", shedengine.OutputPointer{}, err
	}
	end := p.decide(ctx)
	var startHalt *sessionStartHalt
	if errors.As(end.err, &startHalt) {
		end = halt(ctx, p.name, startHalt.haltReason())
	}
	p.endSession(ctx, end.err)
	return end.result()
}

// decide resolves whether the landing goes through a pull request and runs the row's side of the answer.
func (p *PRReview) decide(ctx context.Context) *ending {
	pr := p.deps.PullRequest

	mode, err := pr.Mode()
	facts := landingcore.PROpenFacts{Last: landingcore.PROpenStart, ModeUnreadable: err != nil}
	if landingcore.NextPROpenStep(facts) == landingcore.PROpenHaltMode {
		return halt(ctx, p.name, beamModeUnreadableReason(err))
	}
	origin, err := pr.Origin()
	if err != nil {
		return &ending{err: fmt.Errorf("landingshed: %s: read the origin: %w", p.name, err)}
	}
	hasCommits, err := pr.TaskHasCommits()
	if err != nil {
		return &ending{err: fmt.Errorf("landingshed: %s: read whether the task branch has commits beyond its parent: %w", p.name, err)}
	}

	_, recordFound, err := pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
	if err != nil {
		return &ending{err: fmt.Errorf("landingshed: %s: read the pull request record: %w", p.name, err)}
	}
	decision, err := resolveWithParentRule(ctx, p.name, p.deps, mode, NotABeam, origin, hasCommits, recordFound)
	if err != nil {
		return &ending{err: err}
	}
	facts.Last, facts.ResolverHalt = landingcore.PROpenResolve, decision.Halt != ""
	facts.Open, facts.MergeAtOnce = decision.Open, decision.MergeAtOnce
	switch landingcore.NextPROpenStep(facts) {
	case landingcore.PROpenHaltResolver:
		return halt(ctx, p.name, decision.Halt)
	case landingcore.PROpenCloseRecorded:
		return p.closeRecordedPullRequest(ctx, origin, decision.Reason)
	case landingcore.PROpenDone:
		logger.Info("landingshed: this landing merges its pull request at once, so Finalize opens and merges it with no review", "row", p.name, "reason", decision.Reason)
		return done()
	}
	return p.openPullRequest(ctx, origin)
}

// prStatusOf is the pull request status the landing's rules judge.
func prStatusOf(status pullrequest.Status) landingcore.PRStatus {
	state := landingcore.PRUnknown
	switch status.State {
	case pullrequest.StateOpen:
		state = landingcore.PROpen
	case pullrequest.StateClosed:
		state = landingcore.PRClosed
	case pullrequest.StateMerged:
		state = landingcore.PRMerged
	}
	return landingcore.PRStatus{State: state, Draft: status.Draft, Approved: status.Approved, ChangesRequested: status.ChangesRequested, HeadSHA: status.HeadSHA}
}

// optionalPullRequestSeams names the PullRequestDeps fields the row runs without.
var optionalPullRequestSeams = []string{"BeamRecord", "DropBeamRecord"}

// checkWiring returns an error naming the first value the row needs that Deps leaves unset:
// a PullRequestDeps field that optionalPullRequestSeams does not name, or TaskHead.
func (p *PRReview) checkWiring() error {
	seams := reflect.ValueOf(p.deps.PullRequest)
	for i := range seams.NumField() {
		name := seams.Type().Field(i).Name
		if seams.Field(i).IsZero() && !slices.Contains(optionalPullRequestSeams, name) {
			return fmt.Errorf("landingshed: %s: Deps.PullRequest.%s is not set", p.name, name)
		}
	}
	if p.deps.TaskHead == nil {
		return fmt.Errorf("landingshed: %s: Deps.TaskHead is not set", p.name)
	}
	return nil
}

// closeRecordedPullRequest ends the run's pull request when the landing does not go through one.
// It logs reason and closes a recorded pull request GitHub reports open.
// It then stops the recorded session, drops the record, and returns Done.
// Inside a tent it halts only before closing an open pull request, closing nothing and keeping the record.
func (p *PRReview) closeRecordedPullRequest(ctx context.Context, origin Origin, reason string) *ending {
	logger.Info("landingshed: no pull request for this landing", "row", p.name, "reason", reason)
	pr := p.deps.PullRequest

	rec, found, err := pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
	if err != nil {
		return &ending{err: fmt.Errorf("landingshed: %s: read the pull request record: %w", p.name, err)}
	}
	facts := landingcore.PROpenFacts{Last: landingcore.PROpenCloseRecorded, Found: found}
	if landingcore.NextPROpenStep(facts) == landingcore.PROpenDone {
		return done()
	}

	api, status, action, err := pullRequestStatus(ctx, pr, origin.URL, rec.Number)
	if err != nil {
		return p.githubFailure(ctx, action, err)
	}
	facts.Last, facts.Status = landingcore.PROpenReadToClose, prStatusOf(status)
	if landingcore.NextPROpenStep(facts) == landingcore.PROpenClose {
		if end := tentedHalt(ctx, p.deps, p.name, ""); end != nil {
			return end
		}
		if err := api.Close(ctx, rec.Number, "lym closed this pull request: "+reason); err != nil {
			return p.githubFailure(ctx, "close the pull request", err)
		}
	}
	// The session is found through the record, so it is stopped before the record goes,
	// and a failed stop keeps the record for the re-step to retry.
	if _, err := p.stopLiveSession(rec); err != nil {
		return &ending{err: err}
	}
	if err := removePRRecord(pr, p.name); err != nil {
		return &ending{err: err}
	}
	return done()
}

// openPullRequest pushes the task branch, then finds or opens the run's pull request.
// For a recorded review that has not ended, it reads the pull request before the push.
// While GitHub reports that pull request open, a hand commit on its branch there halts with nothing pushed.
// Such a review whose gated head is not the task head gets no push here:
// the wait pushes that head once the gate passed over it.
// It sets the title from the change description.
// It sets the body from the description's body, the regression check and the credit block.
// It records the pull request, starts or resumes the session, and waits on it.
// A recorded pull request GitHub reports closed gets a session only under a continue flag, whose agent cleans the tree.
// A merged pull request, and a review already ended, get none.
// A pause that covers the run holds the call before the push.
// Inside a tent it halts first, since the push and the wait's pushes and edits are GitHub writes.
func (p *PRReview) openPullRequest(ctx context.Context, origin Origin) *ending {
	if end := tentedHalt(ctx, p.deps, p.name, ""); end != nil {
		return end
	}
	pr := p.deps.PullRequest
	if err := p.holdWhileCovered(ctx); err != nil {
		return &ending{err: err}
	}

	head, err := p.deps.TaskHead()
	if err != nil {
		return &ending{err: fmt.Errorf("landingshed: %s: read the task head: %w", p.name, err)}
	}
	rec, found, err := pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
	if err != nil {
		return &ending{err: fmt.Errorf("landingshed: %s: read the pull request record: %w", p.name, err)}
	}
	facts := landingcore.PROpenFacts{Found: found, ReviewEnded: rec.ReviewEnded, Continue: rec.Continue, Head: head, GatedHead: rec.GatedHead}
	nextAfter := func(last landingcore.PROpenStep) landingcore.PROpenStep {
		facts.Last = last
		return landingcore.NextPROpenStep(facts)
	}
	next := nextAfter(landingcore.PROpenHold)
	// A head past an ended review's gated head starts the review afresh with that head recorded as gated,
	// so the gate runs over it before anything pushes it.
	if next == landingcore.PROpenGate {
		if end := p.gateBeforeRestart(ctx, head, rec); end != nil {
			return end
		}
		next = landingcore.PROpenPush
	}
	if next == landingcore.PROpenPush {
		if end := pushTask(ctx, p.deps, p.name, "", ""); end != nil {
			return end
		}
	}
	api, err := pr.API(origin.URL)
	if err != nil {
		return p.githubFailure(ctx, "open the GitHub client", err)
	}
	switch nextAfter(landingcore.PROpenClient) {
	case landingcore.PROpenWaitEnded:
		return p.wait(ctx, api, rec, nil, time.Time{}, false)
	case landingcore.PROpenDropEnded:
		if err := removePRRecord(pr, p.name); err != nil {
			return &ending{err: err}
		}
		found, facts.Found = false, false
	}

	text, err := p.pullRequestText()
	if err != nil {
		return &ending{err: fmt.Errorf("landingshed: %s: %w", p.name, err)}
	}

	// A recorded pull request that GitHub reports as not open is left as it is, for the wait to judge.
	var ref pullrequest.Ref
	var entryStatus *pullrequest.Status
	var entryReadAt time.Time
	editTitleAndBody := true
	if nextAfter(landingcore.PROpenText) == landingcore.PROpenReadStatus {
		entryReadAt = pr.Now()
		status, err := api.Status(ctx, rec.Number)
		if err != nil {
			return p.githubFailure(ctx, "read the pull request's status", err)
		}
		entryStatus = &status
		facts.Status = prStatusOf(status)
		next = nextAfter(landingcore.PROpenReadStatus)
		// A push can drop a hand commit from the branch on GitHub, so that commit is judged first.
		if next == landingcore.PROpenJudgeForeign {
			if end := p.foreignHeadHalt(ctx, status, rec, head); end != nil {
				return end
			}
			next = nextAfter(landingcore.PROpenJudgeForeign)
		}
		// The row does not itself push a head the gate refused or never ran.
		if next == landingcore.PROpenPushFound {
			if end := pushTask(ctx, p.deps, p.name, "", ""); end != nil {
				return end
			}
			next = nextAfter(landingcore.PROpenPushFound)
		}
		// GitHub refuses to merge a draft pull request, so the review starts by marking a found draft ready.
		if next == landingcore.PROpenMarkReady {
			if err := api.SetDraft(ctx, rec.Number, false); err != nil {
				return p.githubFailure(ctx, "mark the pull request ready for review", err)
			}
			next = nextAfter(landingcore.PROpenMarkReady)
		}
		switch next {
		case landingcore.PROpenSessionClosed:
			if rec, err = p.ensureSession(ctx, rec); err != nil {
				return &ending{err: err}
			}
			return p.wait(ctx, api, rec, entryStatus, entryReadAt, true)
		case landingcore.PROpenWaitClosed:
			return p.wait(ctx, api, rec, entryStatus, entryReadAt, false)
		}
		ref = pullrequest.Ref{Number: rec.Number, URL: rec.URL}
	} else {
		var action string
		if ref, facts.FoundOpen, action, err = findOrOpenPullRequest(ctx, api, p.deps.TaskBranch, p.deps.ParentBranch, text); err != nil {
			return p.githubFailure(ctx, action, err)
		}
		editTitleAndBody = nextAfter(landingcore.PROpenFindOrOpen) == landingcore.PROpenEdit
	}
	if editTitleAndBody {
		if err := api.Edit(ctx, ref.Number, text.title, text.body); err != nil {
			return p.githubFailure(ctx, "set the pull request's title and body", err)
		}
		// The status read before the edit holds the text just set, so the wait's first poll does not edit again.
		if entryStatus != nil {
			entryStatus.Title, entryStatus.Body = text.title, text.body
		}
	}
	if err := p.recordPullRequest(ref, head, found); err != nil {
		return &ending{err: err}
	}
	rec, found, err = pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
	if err != nil || !found {
		return &ending{err: fmt.Errorf("landingshed: %s: read back the pull request record (found %v): %w", p.name, found, err)}
	}
	if rec, err = p.ensureSession(ctx, rec); err != nil {
		return &ending{err: err}
	}
	return p.wait(ctx, api, rec, entryStatus, entryReadAt, true)
}

// gateBeforeRestart runs the pr-review gate over head, a commit made past the gated head of the ended review rec records.
// It returns nil when the gate passes, and otherwise how the call ends.
func (p *PRReview) gateBeforeRestart(ctx context.Context, head string, rec pullrequest.Record) *ending {
	reason, halting, err := p.gate.checkHead(ctx, p.name)
	if err != nil {
		return &ending{err: err}
	}
	switch landingcore.NextPROpenStep(landingcore.PROpenFacts{Last: landingcore.PROpenGate, GateHalting: halting, GateRefused: reason != ""}) {
	case landingcore.PROpenHaltGate:
		return halt(ctx, p.name, reason)
	case landingcore.PROpenHaltRefused:
		return halt(ctx, p.name, landingcore.GateRefusalReason(rec.Number, head, reason))
	}
	return nil
}

// prText is a pull request's title and body.
type prText struct {
	title string
	body  string
}

// matches reports whether a pull request holding title and body carries this text.
// GitHub may store a body with \r\n line endings.
// Both sides are therefore compared with those read as \n and with their trailing whitespace trimmed.
func (t prText) matches(title, body string) bool {
	return normalisedText(t.title) == normalisedText(title) && normalisedText(t.body) == normalisedText(body)
}

// normalisedText returns s with every \r\n read as \n and its trailing whitespace trimmed.
func normalisedText(s string) string {
	return strings.TrimRight(strings.ReplaceAll(s, "\r\n", "\n"), " \t\r\n")
}

// pullRequestText returns the title and body the pull request carries for the change description read at the call.
// The title is the description's title,
// and the body is the description's body followed by the regression check and the credit block.
func (p *PRReview) pullRequestText() (prText, error) {
	summary, err := summaryparser.Parse(p.deps.DescriptionPath)
	if err != nil {
		return prText{}, fmt.Errorf("read the change description: %w", err)
	}
	credit, err := p.deps.completeSummary(summary)
	if err != nil {
		return prText{}, err
	}
	return prText{title: summary.Title, body: bodyWithCredit(summary.Body, credit)}, nil
}

// syncText sets pull request number's title and body again when status, as polled, holds stale text.
// Stale text is any other than what the change description yields.
// The pull request therefore follows the description at every poll, whatever set the text GitHub holds.
// A text that cannot be built is left for a later poll, since the file may be mid-edit.
// That failure is logged once per episode, with the way forward.
// A transient failure of the edit is logged once per episode of failed edits and left for a later poll;
// any other failed edit ends the call with a verdict.
// It returns nil when the wait goes on.
func (p *PRReview) syncText(ctx context.Context, api pullrequest.API, state *prWaitState, number int, status pullrequest.Status) *ending {
	text, err := p.pullRequestText()
	facts := landingcore.PROpenFacts{Last: landingcore.PROpenSync, TextFailed: err != nil, TextWarned: state.textWarned}
	facts.TextCurrent = err == nil && text.matches(status.Title, status.Body)
	next := landingcore.NextPROpenStep(facts)
	switch next {
	case landingcore.PROpenSyncWarnText:
		logger.Warn("landingshed: no pull request text could be built, so the review stays open and the pull request keeps its title and body; "+
			"way forward: fix what the cause names, for the change description until lym loom validate-description passes, "+
			"and a later poll sets the text and lets an approval or lym loom pr-continue end the review", "row", p.name, "cause", err)
		state.textWarned, state.textStale = true, true
		return nil
	case landingcore.PROpenSyncUnbuilt:
		state.textStale = true
		return nil
	}
	state.textWarned = false
	if next == landingcore.PROpenSyncCurrent {
		state.editWarned, state.textStale = false, false
		return nil
	}
	if err := api.Edit(ctx, number, text.title, text.body); err != nil {
		state.textStale = true
		return p.pollFailure(ctx, &state.editWarned, "set the pull request's title and body", err)
	}
	state.editWarned, state.textStale = false, false
	return nil
}

// recordPullRequest writes ref into the run's record and commits the record.
// A new record is written whole with head as its gated head;
// an existing one gets only the pull request's fields, plus the gated head when it carries none,
// so a continue flag written meanwhile survives.
func (p *PRReview) recordPullRequest(ref pullrequest.Ref, head string, hadRecord bool) error {
	pr := p.deps.PullRequest
	var err error
	if hadRecord {
		err = pullrequest.UpdateRecord(pr.RecordPath, pr.RecordLockPath, func(rec *pullrequest.Record) error {
			rec.Number, rec.URL = ref.Number, ref.URL
			rec.Base, rec.Head = p.deps.ParentBranch, p.deps.TaskBranch
			if rec.GatedHead == "" {
				rec.GatedHead = head
			}
			return nil
		})
	} else {
		err = pullrequest.WriteRecord(pr.RecordPath, pr.RecordLockPath, pullrequest.Record{
			Number:    ref.Number,
			URL:       ref.URL,
			Base:      p.deps.ParentBranch,
			Head:      p.deps.TaskBranch,
			GatedHead: head,
		})
	}
	if err != nil {
		return fmt.Errorf("landingshed: %s: record the pull request: %w", p.name, err)
	}
	return commitPRRecord(p.deps.PullRequest, p.name)
}

// nextPRWait returns the wait that follows current.
// It is a second once the task head moved; otherwise it doubles current, up to a minute and never under a second.
func nextPRWait(current time.Duration, moved bool) time.Duration {
	return landingcore.PRWake(landingcore.PRWakeFacts{Ask: landingcore.PRAskNextWait, Current: current, Floor: prWaitFloor, Ceiling: prWaitCeiling, Moved: moved}).Wait
}

// holdWhileCovered returns once no pause covers the run, sleeping with a growing interval while one does.
// The first covered read stops a live session, and the first uncovered read after that resumes it.
// An unreadable pause record is logged on every read and read as uncovered, and a cancelled context is an error.
func (p *PRReview) holdWhileCovered(ctx context.Context) error {
	pr := p.deps.PullRequest
	wait := prWaitFloor
	paused, stopped := false, false
	for {
		covered, err := pr.PauseCovered()
		if err != nil {
			logger.Warn("landingshed: the pause record is unreadable, reading the run as uncovered", "row", p.name, "cause", err)
			covered = false
		}
		if !covered {
			if stopped {
				return p.resumeSession(ctx)
			}
			return nil
		}
		if !paused {
			paused = true
			if stopped, err = p.stopRecordedSession(); err != nil {
				return err
			}
		}
		if err := pr.Sleep(ctx, wait); err != nil {
			if cerr := cancelErr(ctx, p.name); cerr != nil {
				return cerr
			}
			return fmt.Errorf("landingshed: %s: sleep while a pause covers the run: %w", p.name, err)
		}
		wait = nextPRWait(wait, false)
	}
}

// prWaitState is what a wait carries from one wake to the next.
type prWaitState struct {
	// interval is the time slept after the last wake.
	interval time.Duration
	// wokeAt is when the last wake began.
	wokeAt time.Time
	// head is the task head the last wake read, empty before the first.
	head string
	// continueSeen is the continue flag the last wake read, or the starting record's before the first.
	continueSeen bool
	// pending is the status read before the wait starts, which the first wake takes as its poll while it is fresh.
	pending *pullrequest.Status
	// lastPoll is when the status was last read, the entry read's time before the first poll.
	lastPoll time.Time
	// transientWarned is set after a transient poll failure logged its Warn and cleared by the next good poll.
	transientWarned bool
	// textWarned is set after a failure to build the pull request text logged its Warn.
	// The next build that succeeds clears it.
	textWarned bool
	// editWarned is set after a transient failure of the title and body edit logged its Warn.
	// The next edit that succeeds, and a poll that finds the text current, clear it.
	editWarned bool
	// textStale is true while the last compare could not bring the pull request's text to the description's.
	// The text could not be built, or the edit failed; an open pull request's review does not end then.
	textStale bool
	// keepsSession is set when the call started or reused the review's session, so a wake halts once it is gone.
	keepsSession bool
	// liveWarned is set after a failed read of whether the session is live logged its Warn.
	// The next read that succeeds clears it.
	liveWarned bool
}

// wait holds the call on the pull request until the review ends.
// Each wake reads the pull request's status at most once a minute.
// It gates and pushes a new commit of the task worktree unless the pull request is merged,
// and it judges the status: merged, closed, approved or continued by the operator is Done or Stuck;
// anything else keeps waiting.
// A wake with a head to gate reads the status whatever the minute says.
// A change to the record ends the sleep between two wakes early,
// so a continue flag the operator writes is read within a second.
// A poll that finds the pull request open and its review not ended compares its title and body.
// A poll that reads the continue flag compares them too.
// It sets them again when GitHub holds other text than the change description yields.
// An approval or the continue flag does not end the wait while the text cannot be built.
// Neither ends it while that edit fails transiently.
// The text is yielded from the change description, the regression check and the credit block.
// rec is the record the wait starts from.
// entryStatus and entryReadAt are the status read before the wait and its time, nil and zero when none was read.
// keepsSession is set when the call started or reused the review's session.
// A wake that reads the status and leaves the review open halts once that session is no longer live.
// Nothing else would end a review whose agent is gone.
// A cancelled context is an error.
func (p *PRReview) wait(ctx context.Context, api pullrequest.API, rec pullrequest.Record, entryStatus *pullrequest.Status, entryReadAt time.Time, keepsSession bool) *ending {
	label := fmt.Sprintf("PR #%d", rec.Number)
	p.gate.markWait(label)
	defer p.gate.markWait("")
	changes, stopWatch := p.deps.PullRequest.RecordChanges()
	defer stopWatch()

	state := prWaitState{continueSeen: rec.Continue, pending: entryStatus, lastPoll: entryReadAt, keepsSession: keepsSession}
	for {
		if end := p.wake(ctx, api, &state, label); end != nil {
			return end
		}
		if err := p.pause(ctx, state.interval, state.wokeAt, changes); err != nil {
			return fail(ctx, p.name, fmt.Errorf("landingshed: %s: sleep between wakes: %w", p.name, err))
		}
	}
}

// pause sleeps `interval`, or until `changes` delivers a change to the record.
// A change still waits out the rest of `prWaitFloor` since `wokeAt`,
// so no wake follows another by less than `prWaitFloor`.
func (p *PRReview) pause(ctx context.Context, interval time.Duration, wokeAt time.Time, changes <-chan struct{}) error {
	pr := p.deps.PullRequest
	sleepCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	slept := make(chan error, 1)
	go func() { slept <- pr.Sleep(sleepCtx, interval) }()
	select {
	case err := <-slept:
		return err
	case <-changes:
		cancel()
		<-slept
		if rest := prWaitFloor - pr.Now().Sub(wokeAt); rest > 0 {
			return pr.Sleep(ctx, rest)
		}
		return nil
	}
}

// wake runs one wake of the review:
// it reads the task head and the pull request record, gates the head when one is due, and judges the review.
// A hand commit on the pull request's branch on GitHub halts before a due gate.
// A head whose gate failure was mailed is not gated again until `lym loom pr-continue` clears it.
// A wake that reads the status and leaves the review open checks that the session the call keeps is still live.
// It returns nil when the wait goes on, and otherwise how the call ends.
func (p *PRReview) wake(ctx context.Context, api pullrequest.API, state *prWaitState, label string) *ending {
	pr := p.deps.PullRequest
	state.wokeAt = pr.Now()
	if err := cancelErr(ctx, p.name); err != nil {
		return &ending{err: err}
	}
	if err := p.holdWhileCovered(ctx); err != nil {
		return &ending{err: err}
	}

	head, dirty, err := p.readTree()
	if err != nil {
		return &ending{err: err}
	}
	moved := state.head != "" && head != state.head
	state.head = head
	rec, found, err := pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
	if err != nil || !found {
		return &ending{err: fmt.Errorf("landingshed: %s: read the pull request record (found %v): %w", p.name, found, err)}
	}

	// The status is read before the gate, and forced when a gate is due,
	// so a pull request merged at a head the row never gated is not gated, pushed and recorded as if it had been.
	gateDue := landingcore.PRWake(landingcore.PRWakeFacts{Ask: landingcore.PRAskGateDue, Head: head, Dirty: len(dirty) > 0, GatedHead: rec.GatedHead, MailedHead: rec.MailedHead}).GateDue
	status, polled, end := p.pollStatus(ctx, api, state, rec, gateDue)
	if end != nil {
		return end
	}

	due := landingcore.PRWake(landingcore.PRWakeFacts{
		Ask: landingcore.PRAskAfterPoll, GateDue: gateDue, Polled: polled, State: prStatusOf(status).State,
		ReviewEnded: rec.ReviewEnded, Continue: rec.Continue, KeepsSession: state.keepsSession,
	})
	// The gate's push can drop a hand commit from the branch on GitHub, so that commit is judged first.
	if due.CheckForeign {
		if end := p.foreignHeadHalt(ctx, status, rec, head); end != nil {
			return end
		}
	}
	if due.Gate {
		if end := p.gateHead(ctx, head, rec, label, due.Mailable); end != nil {
			return end
		}
		moved = true
		if rec, found, err = pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath); err != nil || !found {
			return &ending{err: fmt.Errorf("landingshed: %s: read the pull request record (found %v): %w", p.name, found, err)}
		}
	}
	state.continueSeen = rec.Continue
	state.interval = nextPRWait(state.interval, moved)
	if !polled {
		return nil
	}
	if status.State == pullrequest.StateOpen && !rec.ReviewEnded {
		if end := p.syncText(ctx, api, state, rec.Number, status); end != nil {
			return end
		}
	}

	// The session is stopped before the read that may end the review.
	// The agent therefore cannot change the tree between the read and the verdict.
	// A wake whose read cannot end the review leaves the session at work and judges the tree it read.
	stopped := false
	if sessionStopWanted(status, rec, head, dirty, state.textStale) {
		if stopped, err = p.stopLiveSession(rec); err != nil {
			return &ending{err: err}
		}
		if head, dirty, err = p.readTree(); err != nil {
			return &ending{err: err}
		}
	}
	if end := p.judge(ctx, status, rec, head, dirty, state.textStale); end != nil {
		return end
	}
	if stopped {
		if err := p.resumeSession(ctx); err != nil {
			return &ending{err: err}
		}
		return nil
	}
	return p.haltOnEndedSession(ctx, state, rec)
}

// haltOnEndedSession halts the call when the call keeps a session for an open review and that session is no longer live.
// Its agent is the one the operator works the pull request with, so a wait without it would show no one to work with.
// The resume re-enters the row, which resumes the recorded session.
// A failed read of whether the session is live logs one Warn per episode and lets the wait go on.
// It returns nil while the wait goes on.
func (p *PRReview) haltOnEndedSession(ctx context.Context, state *prWaitState, rec pullrequest.Record) *ending {
	facts := landingcore.PRSessionFacts{Last: landingcore.PRSessionCheck, Keeps: state.keepsSession}
	if landingcore.NextPRSessionStep(facts) != landingcore.PRSessionReadKept {
		return nil
	}
	live, err := p.deps.PullRequest.SessionLive(rec.StrandGUID)
	facts.Last, facts.Live, facts.ReadFailed, facts.Warned = landingcore.PRSessionReadKept, live, err != nil, state.liveWarned
	if err == nil {
		state.liveWarned = false
	}
	switch landingcore.NextPRSessionStep(facts) {
	case landingcore.PRSessionWarnUnread:
		logger.Warn("landingshed: could not read whether the PR-Review session is live, the wait goes on", "row", p.name, "cause", err)
		state.liveWarned = true
	case landingcore.PRSessionHaltEnded:
		return halt(ctx, p.name, fmt.Sprintf("the PR-Review session of pull request #%d ended while the review was open; way forward: run lym loom resume, which resumes the recorded session", rec.Number))
	}
	return nil
}

// sessionStopWanted reports whether the read of status against rec may end the review or act on its ending,
// so the session must be stopped before the tree is read again.
// head and dirty are the task head and uncommitted paths the wake read.
// staleText says an open pull request's text could not be built or set.
// The cases are a merged pull request and a recorded ending.
// Beside them are the continue flag, and an approval of an open pull request, on a clean tree at the gated head.
// A stale text holds back an open pull request's ending.
// A wake that can only keep waiting leaves the session at work instead of stopping and resuming it at every poll.
func sessionStopWanted(status pullrequest.Status, rec pullrequest.Record, head string, dirty []string, staleText bool) bool {
	return landingcore.JudgePR(landingcore.PRFacts{
		Status: prStatusOf(status), ReviewEnded: rec.ReviewEnded, Continue: rec.Continue, GatedHead: rec.GatedHead,
		Head: head, DirtyList: listShown(dirty), StaleText: staleText,
	}).StopSession
}

// readTree reads the task head and the task worktree's uncommitted paths.
func (p *PRReview) readTree() (string, []string, error) {
	head, err := p.deps.TaskHead()
	if err != nil {
		return "", nil, fmt.Errorf("landingshed: %s: read the task head: %w", p.name, err)
	}
	dirty, err := p.deps.PullRequest.DirtyPaths()
	if err != nil {
		return "", nil, fmt.Errorf("landingshed: %s: read the task worktree's uncommitted paths: %w", p.name, err)
	}
	return head, dirty, nil
}

// gateHead runs the pr-review gate over head, a clean tree whose head the record has not gated.
// A pass pushes head and records it as gated,
// and a failure pushes nothing and mails its reason to the PR-Review session once per head.
// The record keeps the mailed head, which `lym loom pr-continue` clears so that the next wake gates it again.
// A failure that mailable rules out, and one whose post fails, halts the row instead and records no mailed head.
// A runner crash, a memory pressure stop, a gate config refusal or a lost prebuilt binary judges no code.
// It halts the row naming it and mails nothing;
// the resume gates the head again.
// A result whose only failures are test packages over their time budget, cost baseline or test count halts the same way.
// Its reason names the packages.
// A head moved or a tree dirtied during the gate discards the verdict.
// It returns nil when the wait goes on.
func (p *PRReview) gateHead(ctx context.Context, head string, rec pullrequest.Record, label string, mailable bool) *ending {
	reason, halting, err := p.gate.checkHead(ctx, p.name)
	p.gate.markWait(label)
	if err != nil {
		return &ending{err: err}
	}
	after, dirty, err := p.readTree()
	if err != nil {
		return &ending{err: err}
	}
	facts := landingcore.PRWakeFacts{
		Ask: landingcore.PRAskGate, Head: head, HeadAfter: after, Dirty: len(dirty) > 0, Halting: halting, GateReason: reason,
		MailedHead: rec.MailedHead, Mailable: mailable, Number: rec.Number,
	}
	answer := landingcore.PRWake(facts)
	if answer.GateStep == landingcore.PRGateMail {
		facts.MailTried, facts.MailPosted = true, p.mailFailure(rec.StrandName, answer.Mail)
		answer = landingcore.PRWake(facts)
	}
	switch answer.GateStep {
	case landingcore.PRGateHalt:
		return halt(ctx, p.name, answer.Reason)
	case landingcore.PRGatePass:
		if end := pushTask(ctx, p.deps, p.name, "", ""); end != nil {
			return end
		}
		if err := p.updateRecord(func(r *pullrequest.Record) { r.GatedHead = head }); err != nil {
			return &ending{err: err}
		}
	case landingcore.PRGateRecordMailed:
		if err := p.updateRecord(func(r *pullrequest.Record) { r.MailedHead = head }); err != nil {
			return &ending{err: err}
		}
	}
	return nil
}

// mailFailure posts reason to the PR-Review session's strand, and reports whether the post succeeded.
// A failed post is logged.
func (p *PRReview) mailFailure(strandName, reason string) bool {
	if err := p.deps.PullRequest.MailAgent(strandName, reason); err != nil {
		logger.Warn("landingshed: could not tell the PR-Review session the pr-review gate refused the task head", "row", p.name, "strand", strandName, "cause", err)
		return false
	}
	return true
}

// updateRecord applies mutate to the run's pull request record under its lock, so a flag written meanwhile survives.
// It then commits the record.
func (p *PRReview) updateRecord(mutate func(rec *pullrequest.Record)) error {
	pr := p.deps.PullRequest
	err := pullrequest.UpdateRecord(pr.RecordPath, pr.RecordLockPath, func(rec *pullrequest.Record) error {
		mutate(rec)
		return nil
	})
	if err != nil {
		return fmt.Errorf("landingshed: %s: update the pull request record: %w", p.name, err)
	}
	return commitPRRecord(p.deps.PullRequest, p.name)
}

// pollStatus returns the pull request's status for this wake when one is due, and reports whether it did.
// The status read on entry is the first wake's poll while it is under a minute old;
// after that a poll is due once a minute, and at once on the wake whose record first carries the continue flag.
// A forced poll is also due whenever no fresh entry status is at hand.
// A failed poll is judged as a GitHub failure, unless it is transient:
// it logs one Warn per episode and leaves the wake without a status.
// A non-nil ending ends the call at once.
func (p *PRReview) pollStatus(ctx context.Context, api pullrequest.API, state *prWaitState, rec pullrequest.Record, force bool) (pullrequest.Status, bool, *ending) {
	now := p.deps.PullRequest.Now()
	pending := state.pending
	state.pending = nil
	switch landingcore.PRWake(landingcore.PRWakeFacts{
		Ask: landingcore.PRAskPoll, Now: now, LastPoll: state.lastPoll, PollInterval: prPollInterval,
		Pending: pending != nil, Force: force, Continue: rec.Continue, ContinueSeen: state.continueSeen,
	}).Poll {
	case landingcore.PRPollPending:
		return *pending, true, nil
	case landingcore.PRPollSkip:
		return pullrequest.Status{}, false, nil
	}

	state.lastPoll = now
	status, err := api.Status(ctx, rec.Number)
	if err != nil {
		return pullrequest.Status{}, false, p.pollFailure(ctx, &state.transientWarned, "read the pull request's status", err)
	}
	state.transientWarned = false
	return status, true, nil
}

// pollFailure judges a failed GitHub call of the wait named by action.
// A transient failure that is not a token failure logs one Warn per episode, tracked in warned, and lets the wait go on.
// Any other failure, token failures included, ends the call with the outcome of judging it as a GitHub failure.
// It returns nil when the wait goes on.
func (p *PRReview) pollFailure(ctx context.Context, warned *bool, action string, err error) *ending {
	if cerr := cancelErr(ctx, p.name); cerr != nil {
		return &ending{err: cerr}
	}
	switch landingcore.PRWake(landingcore.PRWakeFacts{
		Ask: landingcore.PRAskPollFailure, TokenFailure: tokenFailure(err), Transient: shedtransient.Class(err) != "", Warned: *warned,
	}).Failure {
	case landingcore.PRFailureEnd:
		return p.githubFailure(ctx, action, err)
	case landingcore.PRFailureWarn:
		logger.Warn("landingshed: a GitHub call failed transiently, the wait goes on", "row", p.name, "action", action, "cause", err)
		*warned = true
	}
	return nil
}

// prFacts is what a status read is judged from, against rec, the task head and the uncommitted paths.
func (p *PRReview) prFacts(status pullrequest.Status, rec pullrequest.Record, head string, dirty []string, staleText bool) landingcore.PRFacts {
	return landingcore.PRFacts{
		Status: prStatusOf(status), ReviewEnded: rec.ReviewEnded, Continue: rec.Continue, GatedHead: rec.GatedHead, Number: rec.Number,
		Head: head, DirtyList: listShown(dirty), StaleText: staleText, Slug: p.deps.Slug, TaskBranch: p.deps.TaskBranch,
	}
}

// readForeignCommits adds to facts the commits of GitHub's head the task worktree lacks at head.
func (p *PRReview) readForeignCommits(facts *landingcore.PRFacts, head string) {
	foreign, err := p.deps.PullRequest.CommitsMissing(head, facts.Status.HeadSHA)
	facts.CommitsRead, facts.Commits, facts.CommitsError = true, listShown(foreign), err
}

// judge reads the pull request's status against the record and the task worktree.
// It returns nil while the review goes on, and otherwise how the call ends.
// A merged pull request takes the merged verdicts whatever the continue flag says, since nothing is left to merge.
// The operator's ending leaves the pull request as GitHub has it, for Finalize to merge on GitHub.
// Ending the review therefore never lands the run by a direct push to the parent.
// An open pull request whose branch on GitHub holds a commit the task worktree lacks halts before any ending.
// While staleText says an open pull request's text could not be built or set, its review goes on.
func (p *PRReview) judge(ctx context.Context, status pullrequest.Status, rec pullrequest.Record, head string, dirty []string, staleText bool) *ending {
	facts := p.prFacts(status, rec, head, dirty, staleText)
	answer := landingcore.JudgePR(facts)
	switch answer.Verdict {
	case landingcore.PRReadLackedCommits:
		missing, err := p.deps.PullRequest.CommitsMissing(status.HeadSHA, head)
		if err != nil {
			return &ending{err: fmt.Errorf("landingshed: %s: list the task commits the merged pull request lacks: %w", p.name, err)}
		}
		facts.CommitsRead, facts.Commits = true, listShown(missing)
		answer = landingcore.JudgePR(facts)
	case landingcore.PRReadForeignCommits:
		p.readForeignCommits(&facts, head)
		answer = landingcore.JudgePR(facts)
	}
	switch answer.Verdict {
	case landingcore.PRDone:
		return done()
	case landingcore.PREndReview:
		return p.endReview(rec)
	case landingcore.PRHalt:
		return halt(ctx, p.name, answer.Reason)
	}
	return nil
}

// foreignHeadHalt halts the row when the pull request's branch on GitHub holds a commit the task worktree lacks:
// one pushed to the branch by hand, which the row never gated.
// A head the row gated or the task worktree holds, or an older one GitHub has not caught up from, waits on.
// A head the task worktree cannot read is foreign too, since every commit the run pushes is in that worktree.
// It returns nil when it does not halt.
func (p *PRReview) foreignHeadHalt(ctx context.Context, status pullrequest.Status, rec pullrequest.Record, head string) *ending {
	facts := p.prFacts(status, rec, head, nil, false)
	facts.ForeignOnly = true
	answer := landingcore.JudgePR(facts)
	if answer.Verdict == landingcore.PRReadForeignCommits {
		p.readForeignCommits(&facts, head)
		answer = landingcore.JudgePR(facts)
	}
	if answer.Verdict == landingcore.PRHalt {
		return halt(ctx, p.name, answer.Reason)
	}
	return nil
}

// endReview records the operator's ending in the record, unless rec already carries it, and ends the call Done.
func (p *PRReview) endReview(rec pullrequest.Record) *ending {
	if !rec.ReviewEnded {
		if err := p.updateRecord(func(r *pullrequest.Record) { r.ReviewEnded = true }); err != nil {
			return &ending{err: err}
		}
	}
	return done()
}

// githubFailure judges the row's failed GitHub call named by action.
// A token failure and any other failure that is not transient are Stuck with Halt,
// and a transient one is an error the driver re-steps.
func (p *PRReview) githubFailure(ctx context.Context, action string, err error) *ending {
	return githubFailure(ctx, p.name, "", "", action, err)
}
