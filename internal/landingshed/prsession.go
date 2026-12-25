// prsession.go owns the PR-Review row's one interactive agent session, which the operator works the pull request with.
// It starts or resumes the session, stops it, and builds its spec.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/editdirective"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/parentdirective"
	"github.com/Knatte18/loomyard/internal/pullrequest"
	"github.com/Knatte18/loomyard/internal/segmentcolor"
	"github.com/Knatte18/loomyard/internal/shedtransient"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/stencil"
	"github.com/Knatte18/loomyard/internal/stencilstore"
)

// prReviewStencilName is the registered name of the PR-Review session's opening prompt.
const prReviewStencilName = "landing-template-pr-review"

// prSessions is the seam the PR-Review row starts and stops its interactive session through.
type prSessions interface {
	shuttleengine.EngineNamer
	// StartSession starts one unawaited session and returns once its provider is past startup.
	StartSession(spec shuttleengine.Spec) (shuttleengine.OpenResult, error)
	// StopStrand ends the strand guid names and records the stop.
	StopStrand(guid string) error
	// CutOffStarts lists the open sessions of roles whose start was cut off.
	// The sessions returned beside an error are cut off too.
	CutOffStarts(roles []string) ([]shuttleengine.CutOffStart, error)
}

var _ prSessions = (*shuttleengine.Runner)(nil)

// sessionStartHalt is a session start that failed for a reason that is not transient, and the row halts on it.
type sessionStartHalt struct {
	cause error
}

// Error implements error.
func (h *sessionStartHalt) Error() string {
	return fmt.Sprintf("the PR-Review session could not be started: %v", h.cause)
}

// Unwrap returns the cause of the failed start, for `errors.Is` and `errors.As`.
func (h *sessionStartHalt) Unwrap() error { return h.cause }

// haltReason returns the reason the row reports as stuck for the failed start.
func (h *sessionStartHalt) haltReason() string {
	return fmt.Sprintf("%s; way forward: run lym loom resume", h.Error())
}

// ensureSession makes sure the run has a live PR-Review session and returns rec with the session's identity.
// A recorded strand that is live is reused;
// a recorded session id whose strand is not live is resumed;
// with none recorded, a new session starts.
// A failed registration is logged, since the registration only lets a teardown end the pane process.
func (p *PRReview) ensureSession(ctx context.Context, rec pullrequest.Record) (pullrequest.Record, error) {
	pr := p.deps.PullRequest
	if rec.StrandGUID != "" {
		live, err := pr.SessionLive(rec.StrandGUID)
		if err != nil {
			return rec, fmt.Errorf("landingshed: %s: read whether the PR-Review session is live: %w", p.name, err)
		}
		if live {
			return rec, nil
		}
	}

	spec, err := p.sessionSpec(rec)
	if err != nil {
		return rec, err
	}
	spec.ResumeSessionID = rec.SessionID
	// The record travels with the pair's push, so its run directory may belong to another machine or be swept.
	if _, statErr := os.Stat(rec.RunDir); statErr == nil {
		spec.ResumeRunDir = rec.RunDir
	}
	p.endCutOffSessions()
	result, err := pr.Sessions.StartSession(spec)
	if err != nil {
		if terr := transientFailure(ctx, p.name, "start the PR-Review session", err); terr != nil {
			return rec, terr
		}
		return rec, &sessionStartHalt{cause: err}
	}
	if err := pr.RegisterSession(result.StrandGUID); err != nil {
		logger.Warn("landingshed: could not register the PR-Review session's process, so a teardown will not end it", "row", p.name, "strand", result.StrandGUID, "cause", err)
	}
	rec.StrandGUID, rec.StrandName, rec.SessionID, rec.Engine, rec.RunDir = result.StrandGUID, result.StrandName, result.SessionID, result.Engine, result.RunDir
	err = p.updateRecord(func(r *pullrequest.Record) {
		r.StrandGUID, r.StrandName, r.SessionID, r.Engine, r.RunDir = rec.StrandGUID, rec.StrandName, rec.SessionID, rec.Engine, rec.RunDir
	})
	if err != nil {
		// A session the record does not name could never be found again, and the re-entry would start a second one.
		if stopErr := pr.Sessions.StopStrand(result.StrandGUID); stopErr != nil {
			logger.Warn("landingshed: could not stop the PR-Review session whose record write failed", "row", p.name, "strand", result.StrandGUID, "cause", stopErr)
		}
	}
	return rec, err
}

// endCutOffSessions ends each PR-Review session whose start was cut off, which no record names.
// A failure is logged and holds no start back.
func (p *PRReview) endCutOffSessions() {
	sessions := p.deps.PullRequest.Sessions
	cut, err := sessions.CutOffStarts([]string{string(agentconfig.RolePRReviewer)})
	if err != nil {
		logger.Warn("landingshed: could not list every PR-Review session whose start was cut off", "row", p.name, "cause", err)
	}
	for _, start := range cut {
		logger.Warn("landingshed: ending a PR-Review session whose start was cut off", "row", p.name, "strand", start.StrandName, "strandGUID", start.StrandGUID)
		if err := sessions.StopStrand(start.StrandGUID); err != nil {
			logger.Warn("landingshed: could not stop the PR-Review session whose start was cut off", "row", p.name, "strandGUID", start.StrandGUID, "cause", err)
		}
	}
}

// RenderPRReviewPrompt renders the PR-Review session's opening prompt for the pull request at prURL.
// The edit directive in it is the copy for the named engine, so the prompt suits the engine the session runs on.
// The prompt carries paths only, never file content, except the drift verdict, which no file holds.
func RenderPRReviewPrompt(deps Deps, prURL, engine string) (string, error) {
	template, err := stencilstore.ReadForEngine(deps.StencilsDir, engine, prReviewStencilName)
	if err != nil {
		return "", err
	}
	directive, err := parentdirective.Directive(deps.StencilsDir, deps.ParentName, true)
	if err != nil {
		return "", err
	}
	editDirective, err := editdirective.Directive(deps.StencilsDir, engine)
	if err != nil {
		return "", err
	}
	verdict, err := deps.driftVerdict()
	if err != nil {
		return "", err
	}
	if verdict == "" {
		verdict = noDriftVerdict
	}
	prompt, err := stencil.Fill(template, map[string]string{
		"drift_verdict":            verdict,
		"slug":                     deps.Slug,
		"pr_url":                   prURL,
		"task_worktree":            deps.WorktreeRoot,
		"task_branch":              deps.TaskBranch,
		"parent_branch":            deps.ParentBranch,
		"description_path":         deps.DescriptionPath,
		"run_material":             deps.runMaterial(),
		parentdirective.MarkerName: directive,
		editdirective.MarkerName:   editDirective,
	})
	if err != nil {
		return "", fmt.Errorf("fill the PR-Review prompt: %w", err)
	}
	return string(prompt), nil
}

// sessionSpec builds the spec the PR-Review session starts under for the pull request rec records.
// The prompt is rendered for the engine the session's model choice resolves to.
func (p *PRReview) sessionSpec(rec pullrequest.Record) (shuttleengine.Spec, error) {
	choice, err := resolveModelChoice(p.deps.Config.PRReviewer, p.deps.Registry)
	if err != nil {
		return shuttleengine.Spec{}, fmt.Errorf("landingshed: %s: %s model-spec: %w", p.name, keyName(prReviewerKey), err)
	}
	engine := p.deps.PullRequest.Sessions.EngineName(choice)

	prompt, err := RenderPRReviewPrompt(p.deps, rec.URL, engine)
	if err != nil {
		return shuttleengine.Spec{}, fmt.Errorf("landingshed: %s: %w", p.name, err)
	}

	return shuttleengine.Spec{
		Prompt:       prompt,
		PromptEngine: engine,
		ModelChoice:  choice,
		Interactive:  true,
		Unawaited:    true,
		DenyPublish:  true,
		Role:         string(agentconfig.RolePRReviewer),
		RowName:      p.name,
		Segment:      segmentcolor.Landing,
		ConfigRole:   agentconfig.RolePRReviewer,
		Skills:       p.deps.LanguageSkills,
	}, nil
}

// runMaterial lists, one path per line, the decision record and plan directory the run has on disk.
// The result is never empty, so a run with none of them lists that instead.
func (d Deps) runMaterial() string {
	var lines []string
	for _, path := range []string{d.DecisionRecordPath, d.PlanDir} {
		if path == "" {
			continue
		}
		if _, err := os.Stat(path); err == nil {
			lines = append(lines, "- "+path)
		}
	}
	if len(lines) == 0 {
		return "- none"
	}
	return strings.Join(lines, "\n")
}

// stopLiveSession stops the session rec records when its strand is live, and reports whether it stopped one.
func (p *PRReview) stopLiveSession(rec pullrequest.Record) (bool, error) {
	if rec.StrandGUID == "" {
		return false, nil
	}
	pr := p.deps.PullRequest
	live, err := pr.SessionLive(rec.StrandGUID)
	if err != nil {
		return false, fmt.Errorf("landingshed: %s: read whether the PR-Review session is live: %w", p.name, err)
	}
	if !live {
		return false, nil
	}
	if err := pr.Sessions.StopStrand(rec.StrandGUID); err != nil {
		return false, fmt.Errorf("landingshed: %s: stop the PR-Review session: %w", p.name, err)
	}
	return true, nil
}

// stopRecordedSession stops the session the run's record names, and reports whether it stopped one.
// A run with no record has no session.
func (p *PRReview) stopRecordedSession() (bool, error) {
	pr := p.deps.PullRequest
	rec, found, err := pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
	if err != nil {
		return false, fmt.Errorf("landingshed: %s: read the pull request record: %w", p.name, err)
	}
	if !found {
		return false, nil
	}
	return p.stopLiveSession(rec)
}

// resumeSession brings the session back after a stop that left the review going.
// A review that already ended has no session to bring back.
func (p *PRReview) resumeSession(ctx context.Context) error {
	pr := p.deps.PullRequest
	rec, found, err := pullrequest.ReadRecord(pr.RecordPath, pr.RecordLockPath)
	if err != nil {
		return fmt.Errorf("landingshed: %s: read the pull request record: %w", p.name, err)
	}
	if !found || rec.ReviewEnded {
		return nil
	}
	_, err = p.ensureSession(ctx, rec)
	return err
}

// endSession stops the session when the call ends with a verdict or a non-transient failure.
// It leaves the session running when the context was cancelled and when err is transient,
// so the next call after an interrupt or a transient failure finds it live.
// A failed stop is logged, since the verdict stands whatever it says.
func (p *PRReview) endSession(ctx context.Context, err error) {
	if ctx.Err() != nil || errors.Is(err, context.Canceled) || shedtransient.Class(err) != "" {
		return
	}
	if _, stopErr := p.stopRecordedSession(); stopErr != nil {
		logger.Warn("landingshed: could not stop the PR-Review session at the end of the row", "row", p.name, "cause", stopErr)
	}
}
