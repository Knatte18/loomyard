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
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/pacedwait"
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
// When the landing merges its pull request at once, the row passes at once,
// and leaves the pull request to be opened and merged with no review at the landing's merge step.
// Otherwise the row pushes the task branch and finds or opens the pull request.
// A re-entry whose record holds another gated head than the task head pushes that head only once the gate passes over it.
// With the review not ended and the pull request open, a re-entry halts on a hand commit on GitHub before any push.
// A re-entry past an ended review's gated head gates the task head before any push, and halts when the gate refuses it.
// The pull request's title comes from the change description.
// Its body comes from the description's body, the regression check and the credit block.
// The row records the pull request, keeps one interactive session in the task's window, and waits on it.
// The operator works the pull request with that session's agent, whatever the run's autonomy.
// The wait gates and pushes a commit made in the task worktree while it waits.
// It mails a gate failure to the session once per head.
// A gate failure it cannot mail, and one in an ended review, halts the row.
// While the pull request is open and the review goes on,
// the row sets the title and body again when GitHub holds other text than the change description yields.
// An open pull request's review does not end while its title and body could not be built or set.
// The wait ends on a merge on GitHub or an approval from an account that may push, or on `lym loom pr-continue`.
// It halts on a pull request closed without a merge and a commit pushed to the branch on GitHub by hand.
// A session that ends while the review is open halts the row, and the resume resumes the session.
// It takes no parent lock.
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

// decide acts on whether the landing goes through a pull request, and returns how the call ends.
func (p *PRReview) decide(ctx context.Context) *ending {
	pr := p.deps.PullRequest

	mode, err := pr.Mode()
	if err != nil {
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
	if decision.Halt != "" {
		return halt(ctx, p.name, decision.Halt)
	}
	if !decision.Open {
		return p.closeRecordedPullRequest(ctx, origin, decision.Reason)
	}
	if decision.MergeAtOnce {
		logger.Info("landingshed: this landing merges its pull request at once, so Finalize opens and merges it with no review", "row", p.name, "reason", decision.Reason)
		return done()
	}
	return p.openPullRequest(ctx, origin)
}

// optionalPullRequestSeams names the PullRequestDeps fields the row runs without.
var optionalPullRequestSeams = []string{"BeamRecord", "DropBeamRecord"}

// checkWiring returns an error naming the first value the row needs that Deps leaves unset:
// a PullRequestDeps field that optionalPullRequestSeams does not name, TaskHead or ReadParentTips.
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
	if p.deps.ReadParentTips == nil {
		return fmt.Errorf("landingshed: %s: Deps.ReadParentTips is not set", p.name)
	}
	return nil
}

// closeRecordedPullRequest ends the run's pull request when the landing does not go through one.
// It logs reason and closes a recorded pull request GitHub reports open.
// It then stops the recorded session, drops the record, and returns Done.
func (p *PRReview) closeRecordedPullRequest(ctx context.Context, origin Origin, reason string) *ending {
	logger.Info("landingshed: no pull request for this landing", "row", p.name, "reason", reason)
	pr := p.deps.PullRequest

	rec, found, err := pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
	if err != nil {
		return &ending{err: fmt.Errorf("landingshed: %s: read the pull request record: %w", p.name, err)}
	}
	if !found {
		return done()
	}

	api, status, action, err := pullRequestStatus(ctx, pr, origin.URL, rec.Number)
	if err != nil {
		return p.githubFailure(ctx, action, err)
	}
	if status.State == pullrequest.StateOpen {
		if err := api.Close(ctx, rec.Number, "lym closed this pull request: "+reason); err != nil {
			return p.githubFailure(ctx, "close the pull request", err)
		}
	}
	// The session is found through the record, so it is stopped before the record goes,
	// and a failed stop keeps the record for the re-step to retry.
	if _, err := p.keeper().StopLive(rec.StrandGUID); err != nil {
		return &ending{err: err}
	}
	if err := removePRRecord(pr, p.name); err != nil {
		return &ending{err: err}
	}
	return done()
}

// openPullRequest pushes the task branch, then finds or opens the run's pull request.
// For a recorded review that has not ended, while GitHub reports its pull request open,
// a hand commit on its branch there halts with nothing pushed.
// Such a review whose gated head is not the task head has that head pushed only once the gate passes over it.
// It sets the title from the change description.
// It sets the body from the description's body, the regression check and the credit block.
// A title or body that holds a secret halts before either is sent.
// It records the pull request, starts or resumes the session, and waits on it.
// A recorded pull request GitHub reports closed gets a session only under a continue flag, whose agent cleans the tree.
// A merged pull request, and a review already ended, get none.
// A pause that covers the run holds the call before the push.
func (p *PRReview) openPullRequest(ctx context.Context, origin Origin) *ending {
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
	// A head past an ended review's gated head starts the review afresh with that head recorded as gated,
	// so the gate runs over it before anything pushes it.
	if found && rec.ReviewEnded && head != rec.GatedHead {
		if end := p.gateBeforeRestart(ctx, head, rec); end != nil {
			return end
		}
	}
	// A recorded review not yet ended is pushed only further down, once GitHub's head has been judged.
	if !found || rec.ReviewEnded {
		if end := pushTask(ctx, p.deps, p.name, "", ""); end != nil {
			return end
		}
	}
	api, err := pr.API(origin.URL)
	if err != nil {
		return p.githubFailure(ctx, "open the GitHub client", err)
	}
	if found && rec.ReviewEnded {
		// The operator already ended this review.
		// A head other than the gated head means commits were added that need review, so the review starts afresh.
		if head == rec.GatedHead {
			return p.wait(ctx, api, rec, nil, time.Time{}, false)
		}
		if err := removePRRecord(pr, p.name); err != nil {
			return &ending{err: err}
		}
		found = false
	}

	text, err := p.pullRequestText()
	var secret *pullrequest.SecretError
	if errors.As(err, &secret) {
		return halt(ctx, p.name, secretTextReason(p.deps.DescriptionPath, secret))
	}
	if err != nil {
		return &ending{err: fmt.Errorf("landingshed: %s: %w", p.name, err)}
	}

	// A recorded pull request that GitHub reports as not open is left as it is, for the wait to judge.
	var ref pullrequest.Ref
	var entryStatus *pullrequest.Status
	var entryReadAt time.Time
	editTitleAndBody := true
	if found {
		entryReadAt = pr.Now()
		status, err := api.Status(ctx, rec.Number)
		if err != nil {
			return p.githubFailure(ctx, "read the pull request's status", err)
		}
		entryStatus = &status
		// A push can drop a hand commit from the branch on GitHub, so that commit is judged first.
		if status.State == pullrequest.StateOpen {
			if end := p.foreignHeadHalt(ctx, status, rec, head); end != nil {
				return end
			}
		}
		// With a gated head recorded, the row does not itself push another head,
		// which the gate refused or never ran.
		if rec.GatedHead == "" || head == rec.GatedHead {
			if end := pushTask(ctx, p.deps, p.name, "", ""); end != nil {
				return end
			}
		}
		// GitHub refuses to merge a draft pull request, so the review starts by marking a found draft ready.
		if status.State == pullrequest.StateOpen && status.Draft {
			if err := api.SetDraft(ctx, rec.Number, false); err != nil {
				return p.githubFailure(ctx, "mark the pull request ready for review", err)
			}
		}
		if status.State != pullrequest.StateOpen {
			keepsSession := status.State == pullrequest.StateClosed && rec.Continue
			if keepsSession {
				if rec, err = p.ensureSession(ctx, rec); err != nil {
					return &ending{err: err}
				}
			}
			return p.wait(ctx, api, rec, entryStatus, entryReadAt, keepsSession)
		}
		ref = pullrequest.Ref{Number: rec.Number, URL: rec.URL}
	} else {
		var action string
		if ref, editTitleAndBody, action, err = findOrOpenPullRequest(ctx, api, p.deps.TaskBranch, p.deps.ParentBranch, text); err != nil {
			return p.githubFailure(ctx, action, err)
		}
	}
	if editTitleAndBody {
		if err := api.Edit(ctx, ref.Number, text); err != nil {
			return p.githubFailure(ctx, "set the pull request's title and body", err)
		}
		// The status read before the edit holds the text just set, so the wait's first poll does not edit again.
		if entryStatus != nil {
			entryStatus.Title, entryStatus.Body = text.Title(), text.Body()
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
	switch {
	case err != nil:
		return &ending{err: err}
	case halting:
		return halt(ctx, p.name, reason)
	case reason != "":
		return halt(ctx, p.name, gateRefusalReason(rec.Number, head, reason))
	}
	return nil
}

// pullRequestText returns the title and body the pull request carries for the change description read at the call.
// The title is the description's title,
// and the body is the description's body followed by the regression check and the credit block.
func (p *PRReview) pullRequestText() (pullrequest.Text, error) {
	summary, err := summaryparser.Parse(p.deps.DescriptionPath)
	if err != nil {
		return pullrequest.Text{}, fmt.Errorf("read the change description: %w", err)
	}
	credit, err := p.deps.completeSummary(summary)
	if err != nil {
		return pullrequest.Text{}, err
	}
	return pullrequest.NewText(summary.Title, bodyWithCredit(summary.Body, credit))
}

// syncText sets pull request number's title and body again when status holds stale text.
// Stale text is any other than what the change description yields, whatever set the text GitHub holds.
// A text that cannot be built, or that holds a secret, is left for a later poll, since the file may be mid-edit.
// That failure is logged once per episode with the way forward, a secret apart from any other cause.
// A transient failure of the edit that is not a token failure is logged once per episode of failed edits
// and left for a later poll.
// It returns nil when the wait goes on, and otherwise how the call ends.
func (p *PRReview) syncText(ctx context.Context, api pullrequest.API, state *prWaitState, number int, status pullrequest.Status) *ending {
	text, err := p.pullRequestText()
	if err != nil {
		var secret *pullrequest.SecretError
		switch holdsSecret := errors.As(err, &secret); {
		case holdsSecret && !state.secretWarned:
			logger.Warn("landingshed: the pull request's text holds a secret, so the review stays open and the pull request keeps its title and body; "+
				"way forward: take the secret out of the change description, or out of the regression check or the ruling added to it, "+
				"and a later poll sets the text and lets an approval or lym loom pr-continue end the review", "row", p.name, "cause", err)
			state.secretWarned = true
		case !holdsSecret && !state.textWarned:
			logger.Warn("landingshed: no pull request text could be built, so the review stays open and the pull request keeps its title and body; "+
				"way forward: fix what the cause names, for the change description until lym loom validate-description passes, "+
				"and a later poll sets the text and lets an approval or lym loom pr-continue end the review", "row", p.name, "cause", err)
			state.textWarned = true
		}
		state.textStale = true
		return nil
	}
	state.textWarned, state.secretWarned = false, false
	if text.Matches(status.Title, status.Body) {
		state.editWarned, state.textStale = false, false
		return nil
	}
	if err := api.Edit(ctx, number, text); err != nil {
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

// pacer returns how a wait on the pull request paces its wakes.
func (d PullRequestDeps) pacer() pacedwait.Pacer {
	return pacedwait.Pacer{Sleep: d.Sleep, Now: d.Now, Floor: prWaitFloor, Ceiling: prWaitCeiling}
}

// holdWhileCovered returns once no pause covers the run.
// A live session is stopped while a pause covers the run, and resumed once none does.
// An unreadable pause record counts as uncovered, and every such read is logged.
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
		wait = pr.pacer().Next(wait, false)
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
	// textWarned is set after a failure to build the pull request text, other than a secret, logged its Warn.
	// The next build that succeeds clears it.
	textWarned bool
	// secretWarned is set after a pull request text held back for a secret logged its Warn.
	// The next build that succeeds clears it.
	secretWarned bool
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
// It gates and pushes a new commit of the task worktree unless the pull request is merged.
// A pull request merged, closed, approved or continued by the operator is Done or Stuck;
// anything else keeps waiting.
// A continue flag the operator writes is read within a second.
// While the pull request is open and its review not ended,
// it sets the title and body again when GitHub holds other text than the change description yields.
// An approval or the continue flag does not end the wait while the text cannot be built.
// Neither ends it while that edit fails transiently.
// The text is yielded from the change description, the regression check and the credit block.
// rec is the record the wait starts from.
// entryStatus and entryReadAt are the status read before the wait and its time, nil and zero when none was read.
// keepsSession is set when the call started or reused the review's session.
// While the review is open, it halts once that session is no longer live.
// Nothing else would end a review whose agent is gone.
func (p *PRReview) wait(ctx context.Context, api pullrequest.API, rec pullrequest.Record, entryStatus *pullrequest.Status, entryReadAt time.Time, keepsSession bool) *ending {
	changes, stopWatch := p.deps.PullRequest.RecordChanges()
	defer stopWatch()

	state := prWaitState{continueSeen: rec.Continue, pending: entryStatus, lastPoll: entryReadAt, keepsSession: keepsSession}
	for {
		if end := p.wake(ctx, api, &state); end != nil {
			return end
		}
		if _, err := pacedwait.Pause(ctx, p.deps.PullRequest.pacer(), state.interval, state.wokeAt, changes); err != nil {
			return fail(ctx, p.name, fmt.Errorf("landingshed: %s: sleep between wakes: %w", p.name, err))
		}
	}
}

// wake runs one wake of the review, which gates the task head when one is due and judges the review.
// A hand commit on the pull request's branch on GitHub halts before a due gate.
// A head whose gate failure was mailed is not gated again until `lym loom pr-continue` clears it.
// A wake that reads the status and leaves the review open halts when the session the call keeps is no longer live.
// It returns nil when the wait goes on, and otherwise how the call ends.
func (p *PRReview) wake(ctx context.Context, api pullrequest.API, state *prWaitState) *ending {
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
	gateDue := len(dirty) == 0 && head != rec.GatedHead && head != rec.MailedHead
	status, polled, end := p.pollStatus(ctx, api, state, rec, gateDue)
	if end != nil {
		return end
	}

	// The gate's push can drop a hand commit from the branch on GitHub, so that commit is judged first.
	if gateDue && polled && status.State == pullrequest.StateOpen && !rec.ReviewEnded {
		if end := p.foreignHeadHalt(ctx, status, rec, head); end != nil {
			return end
		}
	}
	if gateDue && polled && status.State != pullrequest.StateMerged {
		// A failure is mailed only while the call keeps a session and the review goes on with it.
		// A pull request closed with no continue flag halts at this wake, and a mailed head would not be gated again.
		mailable := state.keepsSession && !rec.ReviewEnded && (status.State != pullrequest.StateClosed || rec.Continue)
		if end := p.gateHead(ctx, head, rec, mailable); end != nil {
			return end
		}
		moved = true
		if rec, found, err = pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath); err != nil || !found {
			return &ending{err: fmt.Errorf("landingshed: %s: read the pull request record (found %v): %w", p.name, found, err)}
		}
	}
	state.continueSeen = rec.Continue
	state.interval = pr.pacer().Next(state.interval, moved)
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
		if stopped, err = p.keeper().StopLive(rec.StrandGUID); err != nil {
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
// A failed read of whether the session is live logs one Warn per episode and lets the wait go on.
// It returns nil while the wait goes on.
func (p *PRReview) haltOnEndedSession(ctx context.Context, state *prWaitState, rec pullrequest.Record) *ending {
	if !state.keepsSession {
		return nil
	}
	live, err := p.deps.PullRequest.SessionLive(rec.StrandGUID)
	if err != nil {
		if !state.liveWarned {
			logger.Warn("landingshed: could not read whether the PR-Review session is live, the wait goes on", "row", p.name, "cause", err)
			state.liveWarned = true
		}
		return nil
	}
	state.liveWarned = false
	if live {
		return nil
	}
	return halt(ctx, p.name, fmt.Sprintf("the PR-Review session of pull request #%d ended while the review was open; way forward: run lym loom resume, which resumes the recorded session", rec.Number))
}

// sessionStopWanted reports whether the read of status against rec may end the review or act on its ending,
// so the session must be stopped before the tree is read again.
// head and dirty are the task head and uncommitted paths.
// staleText says an open pull request's text could not be built or set.
// The cases are a merged pull request and a recorded ending.
// Beside them are the continue flag, and an approval of an open pull request, on a clean tree at the gated head.
// A stale text holds back an open pull request's ending.
// A review that can only keep waiting thus leaves the session at work instead of stopping and resuming it over and over.
func sessionStopWanted(status pullrequest.Status, rec pullrequest.Record, head string, dirty []string, staleText bool) bool {
	ready := len(dirty) == 0 && head == rec.GatedHead
	switch {
	case status.State == pullrequest.StateMerged, rec.ReviewEnded:
		return true
	case status.State == pullrequest.StateClosed:
		return rec.Continue && ready
	case staleText:
		return false
	}
	approved := status.Approved && !status.ChangesRequested && status.HeadSHA == rec.GatedHead
	return ready && (rec.Continue || approved)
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

// gateRetryHint closes the mail of a gate failure, naming the way to gate the same head again and what else it does.
const gateRetryHint = "; when the failure lies outside the change, such as a file another process held open, lym loom pr-continue gates this head again, " +
	"but it also ends the review once a head passes the gate, so run it only on the operator's word"

// gateRefusalReason is the Stuck reason for a head the gate refused that the row does not mail to a session.
func gateRefusalReason(number int, head, reason string) string {
	return fmt.Sprintf("the pr-review gate refused task head %s of pull request #%d, committed in the task worktree while the review waited: %s; "+
		"way forward: commit a fix in the task worktree, or leave the head as it is when the failure lies outside the change, "+
		"then run lym loom resume, which gates the task head again before the row pushes it", head, number, reason)
}

// gateHead runs the pr-review gate over head, a clean tree whose head the record has not gated.
// A pass pushes head and records it as gated,
// and a failure pushes nothing and mails its reason to the PR-Review session once per head.
// The record keeps the mailed head until `lym loom pr-continue` clears it, so that the head is gated again.
// A failure that mailable rules out, and one whose post fails, halts the row instead and records no mailed head.
// A result that judged no code halts the row naming its cause and mails nothing;
// the resume gates the head again.
// A result whose only failures are test packages over their time budget, cost baseline or test count halts the same way.
// Its reason names the packages.
// A head moved or a tree dirtied during the gate discards the verdict.
// It returns nil when the wait goes on.
func (p *PRReview) gateHead(ctx context.Context, head string, rec pullrequest.Record, mailable bool) *ending {
	reason, halting, err := p.gate.checkHead(ctx, p.name)
	if err != nil {
		return &ending{err: err}
	}
	after, dirty, err := p.readTree()
	if err != nil {
		return &ending{err: err}
	}
	if after != head || len(dirty) > 0 {
		return nil
	}

	if halting {
		return halt(ctx, p.name, reason)
	}
	if reason == "" {
		if end := pushTask(ctx, p.deps, p.name, "", ""); end != nil {
			return end
		}
		if err := p.updateRecord(func(r *pullrequest.Record) { r.GatedHead = head }); err != nil {
			return &ending{err: err}
		}
		return nil
	}

	if rec.MailedHead == head {
		return nil
	}
	// Judging an ended review would pass the refused head.
	if !mailable || !p.mailFailure(rec.StrandName, fmt.Sprintf("the pr-review gate refused task head %s of pull request #%d, so it is not pushed: %s%s", head, rec.Number, reason, gateRetryHint)) {
		return halt(ctx, p.name, gateRefusalReason(rec.Number, head, reason))
	}
	if err := p.updateRecord(func(r *pullrequest.Record) { r.MailedHead = head }); err != nil {
		return &ending{err: err}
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
// A transient failure that is not a token failure is only logged, one Warn per episode,
// and leaves the wake without a status.
// A non-nil ending ends the call at once.
func (p *PRReview) pollStatus(ctx context.Context, api pullrequest.API, state *prWaitState, rec pullrequest.Record, force bool) (pullrequest.Status, bool, *ending) {
	now := p.deps.PullRequest.Now()
	due := state.lastPoll.IsZero() || now.Sub(state.lastPoll) >= prPollInterval
	pending := state.pending
	state.pending = nil
	switch {
	case pending != nil && !due:
		return *pending, true, nil
	case !due && !force && !(rec.Continue && !state.continueSeen):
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
	if !tokenFailure(err) && shedtransient.Class(err) != "" {
		if !*warned {
			logger.Warn("landingshed: a GitHub call failed transiently, the wait goes on", "row", p.name, "action", action, "cause", err)
			*warned = true
		}
		return nil
	}
	return p.githubFailure(ctx, action, err)
}

// judge reads the pull request's status against the record and the task worktree.
// It returns nil while the review goes on, and otherwise how the call ends.
// A merged pull request takes the merged verdicts whatever the continue flag says, since nothing is left to merge.
// One merged at a commit the task worktree cannot read halts, once a fetch of the parent branch did not bring it.
// The operator's ending leaves the pull request as GitHub has it, to be merged on GitHub.
// Ending the review therefore never lands the run by a direct push to the parent.
// An open pull request whose branch on GitHub holds a commit the task worktree lacks halts before any ending.
// While staleText says an open pull request's text could not be built or set, its review goes on.
func (p *PRReview) judge(ctx context.Context, status pullrequest.Status, rec pullrequest.Record, head string, dirty []string, staleText bool) *ending {
	clean := len(dirty) == 0
	gated := head == rec.GatedHead

	switch status.State {
	case pullrequest.StateMerged:
		missing, end := p.commitsMissingFromMerge(ctx, status.HeadSHA, head, rec.Number)
		if end != nil {
			return end
		}
		switch {
		case len(missing) > 0:
			return halt(ctx, p.name, fmt.Sprintf("pull request #%d was merged on GitHub without these task commits: %s; way forward: file them as a board note, then run lym batten cancel %s, then lym board set-status '{\"slug\":\"%s\",\"status\":\"done\"}', since the pull request's work is on the parent and the cancel leaves the entry cleared", rec.Number, listShown(missing), p.deps.Slug, p.deps.Slug))
		case status.HeadSHA != rec.GatedHead:
			return halt(ctx, p.name, fmt.Sprintf("pull request #%d was merged on GitHub at %s, but the head this row gated is %s; way forward: %s", rec.Number, status.HeadSHA, rec.GatedHead, p.closeMergedRunSteps()))
		case !clean:
			return halt(ctx, p.name, p.dirtyEndReason(rec.Number, dirty))
		}
		return done()

	case pullrequest.StateClosed:
		switch {
		case rec.ReviewEnded && clean:
			return done()
		case rec.ReviewEnded:
			return halt(ctx, p.name, p.dirtyEndReason(rec.Number, dirty))
		case rec.Continue && clean && gated:
			return p.endReview(rec)
		case rec.Continue:
			return nil
		}
		return halt(ctx, p.name, fmt.Sprintf("pull request #%d was closed on GitHub without being merged; way forward: reopen it on GitHub and run lym loom resume, or run lym batten cancel %s", rec.Number, p.deps.Slug))

	case pullrequest.StateOpen:
		if rec.ReviewEnded {
			if clean {
				return done()
			}
			return halt(ctx, p.name, p.dirtyEndReason(rec.Number, dirty))
		}
		if end := p.foreignHeadHalt(ctx, status, rec, head); end != nil {
			return end
		}
		if staleText {
			return nil
		}
		if rec.Continue {
			if !clean || !gated {
				return nil
			}
			return p.endReview(rec)
		}
		if status.Approved && !status.ChangesRequested && status.HeadSHA == rec.GatedHead && status.HeadSHA == head && clean {
			return done()
		}
	}
	return nil
}

// commitsMissingFromMerge lists the task commits, up to head, that pull request number merged at mergedHead lacks.
// When mergedHead does not read, it fetches the parent branch, where the merge can have brought that commit.
// A non-nil ending is a transient failure of that fetch, or a halt over a mergedHead that still does not read.
func (p *PRReview) commitsMissingFromMerge(ctx context.Context, mergedHead, head string, number int) ([]string, *ending) {
	missing, err := p.deps.PullRequest.CommitsMissing(mergedHead, head)
	if err == nil {
		return missing, nil
	}
	_, tipsErr := p.deps.ReadParentTips(true)
	if tipsErr != nil {
		if transient := transientFailure(ctx, p.name, "fetch the parent's upstream after the merge", tipsErr); transient != nil {
			return nil, &ending{err: transient}
		}
	}
	// The read of the tips can fail after its fetch brought the commit.
	if missing, err = p.deps.PullRequest.CommitsMissing(mergedHead, head); err == nil {
		return missing, nil
	}
	if tipsErr != nil {
		return nil, halt(ctx, p.name, fmt.Sprintf("pull request #%d was merged on GitHub at %s, a commit the task worktree cannot read (%v), and the parent branch's tips could not be read (%v); way forward: mend that failure, then run lym loom resume, which fetches and judges again", number, mergedHead, err, tipsErr))
	}
	return nil, halt(ctx, p.name, fmt.Sprintf("pull request #%d was merged on GitHub at %s, a commit the task worktree cannot read (%v), so the task commits the merge lacks are not known; way forward: compare the commits GitHub lists on the pull request with those of the task branch and file any the merge lacks as a board note, then %s", number, mergedHead, err, p.closeMergedRunSteps()))
}

// closeMergedRunSteps returns the steps that close a run merged on GitHub and check the parent branch.
func (p *PRReview) closeMergedRunSteps() string {
	return fmt.Sprintf("run lym batten cancel %s, then lym board set-status '{\"slug\":\"%s\",\"status\":\"done\"}', then run `lym fabric pull` in the parent branch's worktree and the gate there, and file a board note for any fix it needs", p.deps.Slug, p.deps.Slug)
}

// foreignHeadHalt halts the row when the pull request's branch on GitHub holds a commit the task worktree lacks:
// one pushed to the branch by hand, which the row never gated.
// A head the row gated or the task worktree holds, or an older one GitHub has not caught up from, waits on.
// A head the task worktree cannot read is foreign too, since every commit the run pushes is in that worktree.
// It returns nil when it does not halt.
func (p *PRReview) foreignHeadHalt(ctx context.Context, status pullrequest.Status, rec pullrequest.Record, head string) *ending {
	if status.HeadSHA == "" || status.HeadSHA == rec.GatedHead || status.HeadSHA == head {
		return nil
	}
	foreign, err := p.deps.PullRequest.CommitsMissing(head, status.HeadSHA)
	if err == nil && len(foreign) == 0 {
		return nil
	}
	held := "these commits the task worktree lacks: " + listShown(foreign)
	if err != nil {
		held = fmt.Sprintf("commits the task worktree cannot read (%v)", err)
	}
	return halt(ctx, p.name, fmt.Sprintf("pull request #%d's branch %s on GitHub is at %s and holds %s, pushed there by hand, so the run never gated them; way forward: bring them into the task branch in the task worktree, or drop them from the branch on GitHub, then run lym loom resume, which gates a task head not yet gated before it pushes it", rec.Number, p.deps.TaskBranch, status.HeadSHA, held))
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

// dirtyEndReason is the Stuck reason for a review that ended with uncommitted changes in the task worktree.
func (p *PRReview) dirtyEndReason(number int, dirty []string) string {
	return fmt.Sprintf("pull request #%d ended the review, but the task worktree has uncommitted changes: %s; way forward: discard them in the task worktree, after filing any worth keeping as a board note, then run lym loom resume", number, listShown(dirty))
}

// githubFailure judges the row's failed GitHub call named by action.
// A token failure and any other failure that is not transient are Stuck with Halt,
// and a transient one is an error to be re-stepped.
func (p *PRReview) githubFailure(ctx context.Context, action string, err error) *ending {
	return githubFailure(ctx, p.name, "", "", action, err)
}
