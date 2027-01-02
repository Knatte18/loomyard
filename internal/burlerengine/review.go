// review.go implements the review half of a round.
// Engine.Review runs one fresh reviewer session as the chair of a one-seat table and accepts the review it leaves.
// ProbeReview and ResumeReview attach to a reviewer a previous session left live.
// The half neither waits on, messages nor knows of the fix half;
// it hands back the accepted review's digest, which the fix half checks the review against.

package burlerengine

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/agentconfig"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/Knatte18/loomyard/internal/seatengine"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// ReviewRolePrefix is the role prefix of the review half's one seat; the seats engine forms its strand role from it.
const ReviewRolePrefix = "burler-review"

// ReviewChairRole returns the strand role the review half's chair runs under for a profile whose RolePrefix is rolePrefix.
// It is ReviewRolePrefix alone for an empty rolePrefix, and rolePrefix and ReviewRolePrefix joined by a hyphen otherwise.
func ReviewChairRole(rolePrefix string) string {
	return ledRole(rolePrefix, ReviewRolePrefix)
}

// burlerDirName is the directory under the anchor's ephemeral .lym for burler's files.
// It holds burler's instruction files and an assistant's paths.
const burlerDirName = "burler"

// ReviewResult is the review half's outcome.
// Verdict, Findings and Digest are set only when the reviewer's review was accepted.
type ReviewResult struct {
	Outcome  shuttleengine.Outcome
	Verdict  Verdict
	Findings []Finding
	// Digest is the hex SHA-256 of the accepted review's bytes, to check the review file against.
	Digest     string
	ReviewPath string
	Review     Half
	// ForkAudit is the audit of the reviewer's forks, set only for a cluster round whose reviewer reached done.
	ForkAudit *shuttleengine.ForkAudit
	// Lenses names the lenses the reviewer ran, in fan order after exclusion; nil for a solo round.
	Lenses []string
	// ClusterWarnings carries the non-fatal findings of the cluster audit; empty for a non-cluster round.
	// It is set beside an error too, when the review was audited and then not accepted.
	ClusterWarnings []string
	// NotStarted is true when the reviewer's provider never came up,
	// which sets that apart from an agent that died mid-run.
	NotStarted bool
	// Gate is the report of the review-parse gate entry; nil when the reviewer never ran gated.
	Gate *shuttleengine.GateOutcome
	// SessionStates records how the chair ended, set on every ending even when the audit errs, so a failure can say so.
	SessionStates []shuttleengine.SessionState
	// Assists holds what became of each assistant seat of an assisted round; nil for a round with no assistant.
	// The verdict and findings are the chair's review alone.
	Assists []AssistOutcome
}

// ErrReviewChanged reports that the review file no longer holds the bytes the review half accepted.
var ErrReviewChanged = errors.New("burler: the review file changed after it was accepted")

// reviewTable builds the review half's one-seat table for p under opts:
// the reviewer as the chair, gated by the review-parse entry and then the round-check entry.
// The entries of opts follow, and judge an approving review alone.
// The reviewer writes the review file alone and may fork exactly when p names a cluster fan.
// values carries the marker values the seat's stencil is filled from, and skills names the skills the seat loads.
func (p *Profile) reviewTable(opts RunOpts, values map[string]string, skills []string) seatengine.Table {
	gate := shuttleengine.GateSpec{ReviewGateEntry(p.ReviewPath), RoundCheckGateEntry(p.ReviewPath, p.Round)}
	for _, entry := range opts.Gate {
		entry.Gate = approvalGate(entry.Gate, p.ReviewPath)
		gate = append(gate, entry)
	}
	return seatengine.Table{
		RolePrefix: ReviewChairRole(p.RolePrefix),
		Segment:    p.segment(),
		Gate:       gate,
		Round:      opts.Round,
		RowName:    opts.RowName,
		Timeout:    opts.Timeout,
		ParentForm: seatengine.ParentAsk,
		Seats: []seatengine.Seat{
			{
				Stencil:       "burler-template-reviewer",
				ModelChoice:   opts.Review,
				ModelKey:      opts.ReviewKey,
				Outputs:       []string{p.ReviewPath},
				ConfigRole:    agentconfig.RoleBurler,
				Skills:        skills,
				Values:        values,
				ForkSubagents: p.ClusterFan != "",
			},
		},
	}
}

// approvalGate returns gate for an approving review at reviewPath alone: a review with another verdict passes unjudged.
// So does a review that does not parse, which never counts as an approval.
func approvalGate(gate shuttleengine.Gate, reviewPath string) shuttleengine.Gate {
	return func() (shuttleengine.GateResult, error) {
		content, err := os.ReadFile(reviewPath)
		if err != nil {
			return shuttleengine.GateResult{}, fmt.Errorf("burler: read review file %q: %w", reviewPath, err)
		}
		if verdict, _, err := ParseReview(content); err != nil || verdict != VerdictApproved {
			return shuttleengine.GateResult{Passed: true}, nil
		}
		return gate()
	}
}

// Review runs the review half for p, tuned by opts: one fresh reviewer session that writes the review file.
// It writes the reviewer's instruction files, and p's diff in per-package pieces,
// into a fresh directory under the anchor's ephemeral burler directory.
// When opts names an assistant, the round also holds the assistant seat.
// The assistant's own instruction files, for its engine, go into a directory of their own;
// an assistant whose files cannot be composed does not start, and the round goes on without it.
// A reviewer that never starts because its provider never came up is OutcomeDied with NotStarted set and a nil error.
// A reviewer that died or timed out is its outcome with a nil error.
// A reviewer that is done is accepted through the cluster audit and the strict parse.
// A failure of either is returned with the outcome and fork audit set.
// A reviewer that could not be stopped is returned wrapped in ErrHalfNotStopped.
func (e *Engine) Review(p Profile, opts RunOpts) (ReviewResult, error) {
	if err := p.validateReview(e.geom.WorktreeRoot, e.cfg); err != nil {
		return ReviewResult{}, err
	}

	logger.Info("burler: review starting", "round", opts.Round, "clusterFan", p.ClusterFan, "forkCount", len(p.clusterLenses), "reviewPath", p.ReviewPath)

	declared, err := discussionparser.DeclaredPatternChanges(e.geom.PatternRecordPath)
	if err != nil {
		return ReviewResult{}, fmt.Errorf("burler: %w re-step the review row with %q", err, "lym loom start")
	}
	directive, err := pattern.Directive(e.geom.WorktreeRoot, e.geom.RepoRoot, e.stencilsDir, pattern.RoleReviewFix, declared)
	if err != nil {
		return ReviewResult{}, fmt.Errorf("burler: %w", err)
	}
	dir, err := e.instructionDir("review")
	if err != nil {
		return ReviewResult{}, err
	}
	p.diffPieces, err = writeDiffPieces(filepath.Join(dir, diffDirName), p.Diff, pieceCap{maxBytes: diffPieceMaxBytes, maxLines: diffPieceMaxLines})
	if err != nil {
		return ReviewResult{}, err
	}
	chairEngine := e.seatEngine(opts.Review)
	assistRules, err := assistRulesBlock(e.stencilsDir, chairEngine, opts)
	if err != nil {
		return ReviewResult{}, err
	}
	parentRules, err := parentRulesBlock(e.stencilsDir, chairEngine, opts)
	if err != nil {
		return ReviewResult{}, err
	}
	prompt, err := composeReviewPrompt(e.stencilsDir, e.geom.SpecsDir, chairEngine, &p, directive, assistRules, parentRules, reviewFilesIn(dir))
	if err != nil {
		return ReviewResult{}, err
	}
	if err := writeInstructionFiles(prompt.Files); err != nil {
		return ReviewResult{}, err
	}

	var assist *seatengine.Seat
	if opts.assisted() {
		files, skipReason := e.composeAssist(&p, opts, directive)
		assist = e.assistSeat(&p, opts, files, e.seatSkills(&p), skipReason)
	}
	table := e.withParentCoverage(withAssistant(p.reviewTable(opts, prompt.Values, e.seatSkills(&p)), assist), &p, opts)
	seats, err := e.seats.Run(e.withForkTarget(table))
	return e.concludeReview(&p, opts, seats, err)
}

// probeTable returns the review table for a probe or resume of p's review under opts.
// The assistant seat is included when opts names one, and the parent coverage entry when opts names a parent-review ask.
// No prompt is composed.
func (e *Engine) probeTable(p *Profile, opts RunOpts) seatengine.Table {
	files := reviewFilesIn(e.probeDirOf())
	assist := e.assistSeat(p, opts, files, e.seatSkills(p), "")
	return e.withForkTarget(e.withParentCoverage(withAssistant(p.reviewTable(opts, reviewSeatValues(p, files), e.seatSkills(p)), assist), p, opts))
}

// SeatTables returns the tables a round of p under opts runs: the review table, then the fix table.
// The review table holds the assistant seat when opts names one, and the parent coverage entry when opts names an ask.
// It composes no prompt and reads or writes nothing, and it runs no validation of p.
func (e *Engine) SeatTables(p *Profile, opts RunOpts) []seatengine.Table {
	return []seatengine.Table{
		e.probeTable(p, opts),
		e.withForkTarget(p.fixTable(opts, fixSeatValues(p, fixFilesIn(e.probeDirOf())), e.seatSkills(p))),
	}
}

// instructionDir creates a fresh instruction directory named from prefix under the anchor's ephemeral burler directory.
// It returns its path.
func (e *Engine) instructionDir(prefix string) (string, error) {
	burlerDir := filepath.Join(e.geom.AnchorPath, lymdirs.DotLymDirName, burlerDirName)
	if err := os.MkdirAll(burlerDir, 0o755); err != nil {
		logger.Warn("burler: create instruction dir failed", "burlerDir", burlerDir, "error", err)
		return "", fmt.Errorf("burler: materialize instruction files: %w", err)
	}
	dir, err := os.MkdirTemp(burlerDir, prefix+"-")
	if err != nil {
		logger.Warn("burler: create half temp dir failed", "burlerDir", burlerDir, "prefix", prefix, "error", err)
		return "", fmt.Errorf("burler: materialize instruction files: %w", err)
	}
	return dir, nil
}

// writeInstructionFiles writes each composed instruction file to its path.
func writeInstructionFiles(files []instructionFile) error {
	for _, f := range files {
		if err := os.WriteFile(f.Path, []byte(f.Content), 0o644); err != nil {
			return fmt.Errorf("burler: materialize instruction files: %w", err)
		}
	}
	return nil
}

// probeDirOf returns the directory a probe of a half names its instruction files under.
// The directory is never created.
func (e *Engine) probeDirOf() string {
	return filepath.Join(e.geom.AnchorPath, lymdirs.DotLymDirName, burlerDirName, "round-probe")
}

// ProbeReview reports the state of the review half p describes under opts, without waiting on it:
// live when a reviewer run is live, even one whose review file is already on disk;
// done when it has no live run and the review file is present; and gone otherwise.
// A reviewer repairing its review in the parse gate counts as live.
// When the chair is not live, a live assistant that opts names is stopped with the chair.
// A reviewer that could not be stopped is returned wrapped in ErrHalfNotStopped.
func (e *Engine) ProbeReview(p Profile, opts RunOpts) (LiveHalf, error) {
	if err := p.validateReview(e.geom.WorktreeRoot, e.cfg); err != nil {
		return LiveHalf{}, err
	}
	return e.probeHalf(e.probeTable(&p, opts), p.ReviewPath)
}

// ResumeReview completes the review half whose reviewer ProbeReview found live.
// It attaches to that reviewer and then concludes the half as a fresh review does.
// Nothing is stopped or started.
func (e *Engine) ResumeReview(p Profile, opts RunOpts, live LiveHalf) (ReviewResult, error) {
	if live.State != HalfLive {
		return ReviewResult{}, fmt.Errorf("burler: resume needs the review half live (state %d)", live.State)
	}
	if live.table == nil {
		return ReviewResult{}, fmt.Errorf("burler: resume needs the table ProbeReview found; way forward: take the LiveHalf from ProbeReview, or run the row again so it starts the review fresh")
	}
	if err := p.validateReview(e.geom.WorktreeRoot, e.cfg); err != nil {
		return ReviewResult{}, err
	}

	logger.Info("burler: resuming a live review", "round", opts.Round, "reviewStrand", live.Handle.StrandGUID())

	seats, err := e.seats.Resume(e.probeTable(&p, opts), *live.table)
	return e.concludeReview(&p, opts, seats, err)
}

// reviewResultOf returns the part of the review half's result that every ending shares.
// It holds the review path, the reviewer's identity and the lenses it ran.
func reviewResultOf(p *Profile, reviewer shuttleengine.Result) ReviewResult {
	result := ReviewResult{
		Outcome:       reviewer.Outcome,
		ReviewPath:    p.ReviewPath,
		Review:        halfOf(reviewer, "", ""),
		Gate:          reviewer.Gate,
		SessionStates: reviewer.SessionStates,
	}
	for _, lens := range p.clusterLenses {
		result.Lenses = append(result.Lenses, lens.Name)
	}
	return result
}

// concludeReview turns the seats engine's answer into the review half's one result.
func (e *Engine) concludeReview(p *Profile, opts RunOpts, seats seatengine.Result, runErr error) (ReviewResult, error) {
	reviewer := seats.Chair
	decided := concludeHalf(factsOfRun(reviewer, runErr))
	switch decided.Shape {
	case shapeNotStarted:
		result := reviewResultOf(p, shuttleengine.Result{Outcome: shuttleengine.OutcomeDied})
		result.Review = Half{StartError: runErr.Error()}
		result.NotStarted = true
		return result, nil
	case shapeEmpty:
		return ReviewResult{}, decided.Err
	}

	if runErr == nil {
		logger.Info("burler: review joined", "round", opts.Round, "reviewOutcome", reviewer.Outcome)
	}

	result := reviewResultOf(p, reviewer)
	for _, read := range decided.Reads {
		switch read {
		case readKeepAssistReports:
			result.Assists = keepAssistReports(p.ReviewPath, seats.Advisors, e.assistLensNames(opts.AssistFan))
		case readAcceptReview:
			result.ForkAudit = reviewer.ForkAudit
			accepted, err := acceptReview(p, reviewer)
			result.ClusterWarnings = accepted.warnings
			if err != nil {
				return result, err
			}
			result.Verdict = accepted.verdict
			result.Findings = accepted.findings
			result.Digest = reviewDigest(accepted.content)
		}
	}
	return result, decided.Err
}
