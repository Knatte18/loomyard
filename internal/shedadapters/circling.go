// circling.go defines the decision file of an escalated round, recorded by `lym loom circling` or automatically.
// The run's parent or its arbiter runs that command; a continue may rule in scope findings the parent rules on.
// The functions here do not check that the run is awaiting at a Bouncer row.

package shedadapters

import (
	"cmp"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/burlerengine"
	"github.com/Knatte18/loomyard/internal/fsx"
)

// CirclingDecision is the answer to an escalated round.
type CirclingDecision string

// The two legal CirclingDecision spellings.
const (
	CirclingAccept   CirclingDecision = "accept"
	CirclingContinue CirclingDecision = "continue"
)

var (
	// ErrNotEscalated reports that the run directory's latest round is not escalated.
	ErrNotEscalated = errors.New("shedadapters: the latest round is not escalated")
	// ErrCirclingDecided reports that a decision is already recorded for the escalated round.
	ErrCirclingDecided = errors.New("shedadapters: a circling decision is already recorded for this round")
	// ErrInScopeCause reports an in-scope ruling on a round whose escalation cause is not decision.
	// A segment that holds a grant of an extra round past its hard cap admits any cause.
	ErrInScopeCause = errors.New("shedadapters: an in-scope ruling answers only a decision escalation, or one whose segment holds an extra round past its hard cap")
	// ErrInScopeFinding reports an in-scope ruling naming an id that is no finding of the round's review the parent rules on.
	ErrInScopeFinding = errors.New("shedadapters: an in-scope ruling names no finding of the round's review that the parent rules on")
)

// circlingDecisionHeader mirrors a circling decision file's YAML frontmatter.
// Automatic is true for a decision recorded automatically:
// an auto-accept, or the soft-cap rule's accept or continue.
// Arbiter is true for a decision the run's arbiter recorded.
// With both false, the decision is the parent's own.
// InScope lists the findings the parent rules on that a continue rules in scope, as fixer work for the next round.
type circlingDecisionHeader struct {
	Round     int      `yaml:"round"`
	Decision  string   `yaml:"decision"`
	Cause     string   `yaml:"cause"`
	Settled   bool     `yaml:"settled"`
	Automatic bool     `yaml:"automatic"`
	Arbiter   bool     `yaml:"arbiter,omitempty"`
	InScope   []string `yaml:"in_scope,omitempty"`
}

// LatestRound returns the run directory's latest round, 0 when it holds none.
// The latest round is the one a circling decision answers.
func LatestRound(runDir string) (int, error) {
	return ResolveRound(runDir, func(n int) string { return filepath.Base(roundReviewPath(runDir, n)) })
}

// RecordCirclingDecision records d, the parent's decision, as pending for the run directory's latest round.
// On success it returns that round and its escalation cause.
// It returns ErrNotEscalated unless that round carries an escalation record.
// It returns ErrCirclingDecided when a decision file for the round already exists;
// the existing file is left untouched.
func RecordCirclingDecision(runDir string, d CirclingDecision) (int, EscalationCause, error) {
	header, err := pendingDecisionHeader(runDir, d, nil)
	if err != nil {
		return 0, "", err
	}
	return recordDecisionHeader(runDir, header)
}

// RecordArbiterDecision records d as the pending decision of the run's arbiter for the run directory's latest round.
// inScope names the findings a continue rules in scope and is empty otherwise;
// each is a finding of that round's review that the parent rules on and the task's record already asks for.
// The latest round must be escalated and hold no decision yet.
// A non-empty inScope also needs that round's escalation cause to be decision, or a hard-cap grant in the run directory.
// It returns that round and its escalation cause.
func RecordArbiterDecision(runDir string, d CirclingDecision, inScope []string) (int, EscalationCause, error) {
	header, err := pendingDecisionHeader(runDir, d, inScope)
	if err != nil {
		return 0, "", err
	}
	header.Arbiter = true
	return recordDecisionHeader(runDir, header)
}

// RecordInScopeContinue records a pending continue for the run directory's latest round that rules ids in scope.
// Each id is a finding of that round's review the parent rules on and the task's record already asks for,
// so the next round carries it as fixer work instead of a question for the parent.
// The parent rules on the review's decision-class findings and on the design findings the round's fixer handed over.
// On success it returns that round and its escalation cause.
// It returns ErrNotEscalated unless that round carries an escalation record.
// It returns ErrInScopeCause unless that record's cause is decision or the segment holds a hard-cap grant.
// It returns ErrInScopeFinding, naming the ids, when an id is no finding of the round's review the parent rules on.
// It returns ErrCirclingDecided when a decision file for the round already exists, leaving it untouched.
func RecordInScopeContinue(runDir string, ids []string) (int, EscalationCause, error) {
	header, err := pendingDecisionHeader(runDir, CirclingContinue, ids)
	if err != nil {
		return 0, "", err
	}
	return recordDecisionHeader(runDir, header)
}

// pendingDecisionHeader returns the header of a pending decision d for the run directory's latest escalated round.
// d must be accept or continue, and the latest round must be escalated.
// A non-empty inScope must name only findings of that round that may be ruled in scope there.
func pendingDecisionHeader(runDir string, d CirclingDecision, inScope []string) (circlingDecisionHeader, error) {
	if d != CirclingAccept && d != CirclingContinue {
		return circlingDecisionHeader{}, fmt.Errorf("shedadapters: circling decision must be %q or %q, got %q", CirclingAccept, CirclingContinue, d)
	}
	round, err := LatestRound(runDir)
	if err != nil {
		return circlingDecisionHeader{}, err
	}
	if round == 0 {
		return circlingDecisionHeader{}, ErrNotEscalated
	}
	cause, _, escalated, err := readEscalation(runDir, round)
	if err != nil {
		return circlingDecisionHeader{}, err
	}
	if !escalated {
		return circlingDecisionHeader{}, ErrNotEscalated
	}
	if len(inScope) > 0 {
		if err := checkInScope(runDir, round, cause, inScope); err != nil {
			return circlingDecisionHeader{}, err
		}
	}
	return circlingDecisionHeader{Round: round, Decision: string(d), Cause: string(cause), InScope: inScope}, nil
}

// recordDecisionHeader writes header as its round's decision file and returns that round and its escalation cause.
// The round must hold no decision yet.
func recordDecisionHeader(runDir string, header circlingDecisionHeader) (int, EscalationCause, error) {
	if err := writeNewDecision(runDir, header); err != nil {
		return 0, "", err
	}
	return header.Round, EscalationCause(header.Cause), nil
}

// checkInScope returns why ids may not be ruled in scope at round, escalated with cause, and nil when they may.
func checkInScope(runDir string, round int, cause EscalationCause, ids []string) error {
	if cause != EscalationDecision {
		_, granted, err := ReadHardCapGrant(runDir)
		if err != nil {
			return err
		}
		if !granted {
			return fmt.Errorf("%w: round %d's escalation cause is %s", ErrInScopeCause, round, cause)
		}
	}
	raw, err := os.ReadFile(roundReviewPath(runDir, round))
	if err != nil {
		return fmt.Errorf("shedadapters: read round %d's review: %w", round, err)
	}
	_, findings, err := burlerengine.ParseReview(raw)
	if err != nil {
		return fmt.Errorf("shedadapters: parse round %d's review: %w", round, err)
	}
	handed := handedFindings(runDir, round, findings)
	var ruled, unknown []string
	for _, finding := range findings {
		if _, isHanded := handed[finding.ID]; isHanded || finding.Class == burlerengine.ClassDecision {
			ruled = append(ruled, finding.ID)
		}
	}
	for _, id := range ids {
		if !slices.Contains(ruled, id) {
			unknown = append(unknown, id)
		}
	}
	if len(unknown) > 0 {
		return fmt.Errorf("%w: %s, while round %d's findings the parent rules on are %s", ErrInScopeFinding, strings.Join(unknown, ", "), round, cmp.Or(strings.Join(ruled, ", "), "none"))
	}
	return nil
}

// InScopeFindings returns the ids round's circling decision rules in scope, none when the round holds no such ruling.
func InScopeFindings(runDir string, round int) ([]string, error) {
	path := circlingDecisionPath(runDir, round)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("shedadapters: read circling decision %s: %w", path, err)
	}
	header, err := splitFrontmatter(raw, "circling decision")
	if err != nil {
		return nil, err
	}
	var parsed circlingDecisionHeader
	if err := yaml.Unmarshal([]byte(header), &parsed); err != nil {
		return nil, fmt.Errorf("shedadapters: circling decision %s frontmatter is not valid YAML: %w", path, err)
	}
	return parsed.InScope, nil
}

// recordAutoAccept records round's circling decision as an automatic, not yet settled accept with cause budget.
// It returns ErrCirclingDecided when a decision file for the round already exists, leaving it untouched.
func recordAutoAccept(runDir string, round int) error {
	return createCirclingDecision(runDir, round, CirclingAccept, EscalationBudget)
}

// recordAutoContinue records round's circling decision as an automatic, not yet settled continue with cause budget.
// It returns ErrCirclingDecided when a decision file for the round already exists, leaving it untouched.
func recordAutoContinue(runDir string, round int) error {
	return createCirclingDecision(runDir, round, CirclingContinue, EscalationBudget)
}

// createCirclingDecision writes round's pending decision file, recorded automatically, whole or not at all.
// It refuses with ErrCirclingDecided to overwrite one.
func createCirclingDecision(runDir string, round int, d CirclingDecision, cause EscalationCause) error {
	return writeNewDecision(runDir, circlingDecisionHeader{Round: round, Decision: string(d), Cause: string(cause), Automatic: true})
}

// writeNewDecision writes header as its round's decision file, whole or not at all.
// It refuses with ErrCirclingDecided to overwrite one.
func writeNewDecision(runDir string, header circlingDecisionHeader) error {
	path := circlingDecisionPath(runDir, header.Round)
	content, err := renderCirclingDecision(header)
	if err != nil {
		return err
	}
	temp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return fmt.Errorf("shedadapters: create circling decision %s: %w", path, err)
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(content)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return fmt.Errorf("shedadapters: write circling decision %s: %w", path, err)
	}
	// A hard link publishes the complete file under its name and refuses a name already taken.
	if err := os.Link(temp.Name(), path); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return ErrCirclingDecided
		}
		return fmt.Errorf("shedadapters: create circling decision %s: %w", path, err)
	}
	return nil
}

// WithdrawCirclingDecision archives the pending decision of the run directory's latest round, stamped by now.
// The round's escalation record and parent notice stay, so the round awaits a decision again.
// A run directory with no round, or a round with no decision, is left as it is.
func WithdrawCirclingDecision(runDir string, now func() time.Time) error {
	round, err := LatestRound(runDir)
	if err != nil || round == 0 {
		return err
	}
	_, _, settled, exists, err := readCirclingDecision(runDir, round)
	if err != nil || !exists {
		return err
	}
	if settled {
		return fmt.Errorf("shedadapters: the circling decision of round %d is settled and cannot be withdrawn", round)
	}
	return archiveStaleOutputs([]string{circlingDecisionPath(runDir, round)}, now)
}

// PendingCirclingDecision reports whether the run directory's latest round carries an unsettled circling decision file.
// A run directory with no round has no pending decision.
func PendingCirclingDecision(runDir string) (bool, error) {
	round, err := ResolveRound(runDir, func(n int) string { return filepath.Base(roundReviewPath(runDir, n)) })
	if err != nil {
		return false, err
	}
	if round == 0 {
		return false, nil
	}
	_, _, settled, exists, err := readCirclingDecision(runDir, round)
	if err != nil {
		if exists {
			return false, fmt.Errorf("shedadapters: circling decision %s: %w", circlingDecisionPath(runDir, round), err)
		}
		return false, err
	}
	return exists && !settled, nil
}

// PendingEscalation reports whether the run directory's latest round is escalated and still awaits a circling decision.
// When pending, it returns that round and the path of its escalation brief.
// A run directory with no round is not pending.
// Nor is a round with no escalation record, or one whose decision file exists, settled or not.
// A malformed escalation record is returned as its error, wrapping ErrEscalationMalformed.
func PendingEscalation(runDir string) (round int, briefPath string, pending bool, err error) {
	round, _, briefPath, pending, err = pendingEscalation(runDir)
	return round, briefPath, pending, err
}

// PendingEscalationCause returns the cause and brief path of a pending escalation, and whether one is pending.
// The cause is empty where nothing is pending.
func PendingEscalationCause(runDir string) (cause EscalationCause, briefPath string, pending bool, err error) {
	_, cause, briefPath, pending, err = pendingEscalation(runDir)
	return cause, briefPath, pending, err
}

// DecidedEscalation reports whether the run directory's latest round is escalated and holds a circling decision.
// The decision may be settled or not.
// A run directory with no round is not decided, nor is a latest round with no escalation record.
func DecidedEscalation(runDir string) (bool, error) {
	round, err := LatestRound(runDir)
	if err != nil || round == 0 {
		return false, err
	}
	_, _, escalated, err := readEscalation(runDir, round)
	if err != nil || !escalated {
		return false, err
	}
	_, _, _, decided, err := readCirclingDecision(runDir, round)
	if err != nil {
		return false, fmt.Errorf("shedadapters: circling decision %s: %w", circlingDecisionPath(runDir, round), err)
	}
	return decided, nil
}

// pendingEscalation reads the pending escalation of runDir's latest round, returning its round, cause and brief path.
func pendingEscalation(runDir string) (round int, cause EscalationCause, briefPath string, pending bool, err error) {
	round, err = ResolveRound(runDir, func(n int) string { return filepath.Base(roundReviewPath(runDir, n)) })
	if err != nil || round == 0 {
		return 0, "", "", false, err
	}
	cause, _, escalated, err := readEscalation(runDir, round)
	if err != nil || !escalated {
		return 0, "", "", false, err
	}
	_, _, _, decided, err := readCirclingDecision(runDir, round)
	if err != nil {
		if decided {
			return 0, "", "", false, fmt.Errorf("shedadapters: circling decision %s: %w", circlingDecisionPath(runDir, round), err)
		}
		return 0, "", "", false, err
	}
	if decided {
		return 0, "", "", false, nil
	}
	return round, cause, escalationPath(runDir, round), true, nil
}

// readCirclingDecision reads round's decision file.
// It returns the decision, its escalation cause, whether it is settled, and whether a file exists.
// A well-formed file names the round in its filename, holds a legal decision and a legal cause,
// and is settled only on an accept.
func readCirclingDecision(runDir string, round int) (CirclingDecision, EscalationCause, bool, bool, error) {
	decision, cause, settled, _, exists, err := readCirclingFile(runDir, round)
	return decision, cause, settled, exists, err
}

// readCirclingFile reads round's decision file, returning its decision, escalation cause and whether it is settled.
// It also reports whether the decision was recorded automatically, and whether a file exists.
func readCirclingFile(runDir string, round int) (decision CirclingDecision, cause EscalationCause, settled, automatic, exists bool, err error) {
	header, exists, err := readCirclingHeader(runDir, round)
	return CirclingDecision(header.Decision), EscalationCause(header.Cause), header.Settled, header.Automatic, exists, err
}

// readCirclingHeader reads the header of round's decision file and reports whether the file exists.
// The header is the zero one when no file exists, and with any error.
func readCirclingHeader(runDir string, round int) (header circlingDecisionHeader, exists bool, err error) {
	path := circlingDecisionPath(runDir, round)
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return circlingDecisionHeader{}, false, nil
		}
		return circlingDecisionHeader{}, false, fmt.Errorf("shedadapters: read circling decision %s: %w", path, err)
	}
	frontmatter, err := splitFrontmatter(raw, "circling decision")
	if err != nil {
		return circlingDecisionHeader{}, true, err
	}
	var parsed circlingDecisionHeader
	if err := yaml.Unmarshal([]byte(frontmatter), &parsed); err != nil {
		return circlingDecisionHeader{}, true, fmt.Errorf("bouncer: circling decision frontmatter is not valid YAML: %w", err)
	}
	if parsed.Round != round {
		return circlingDecisionHeader{}, true, fmt.Errorf("bouncer: circling decision round %d disagrees with its filename's round %d", parsed.Round, round)
	}
	decision := CirclingDecision(parsed.Decision)
	if decision != CirclingAccept && decision != CirclingContinue {
		return circlingDecisionHeader{}, true, fmt.Errorf("bouncer: circling decision must be %q or %q, got %q", CirclingAccept, CirclingContinue, parsed.Decision)
	}
	if !EscalationCause(parsed.Cause).valid() {
		return circlingDecisionHeader{}, true, fmt.Errorf("bouncer: circling decision cause must be %q, %q, %q, %q or %q, got %q", EscalationCircling, EscalationBudget, EscalationHardCap, EscalationDecision, EscalationStalemate, parsed.Cause)
	}
	if parsed.Settled && decision != CirclingAccept {
		return circlingDecisionHeader{}, true, fmt.Errorf("bouncer: circling decision %q cannot be settled; only an accept settles", parsed.Decision)
	}
	return parsed, true, nil
}

// settleCirclingAccept rewrites round's pending accept as settled, whole or not at all.
// It keeps the record's marks of who recorded it.
func settleCirclingAccept(runDir string, round int) error {
	header, exists, err := readCirclingHeader(runDir, round)
	if err != nil {
		return err
	}
	if !exists {
		return fmt.Errorf("shedadapters: no circling decision recorded for round %d", round)
	}
	if header.Decision != string(CirclingAccept) {
		return fmt.Errorf("shedadapters: round %d circling decision is %q; only an accept settles", round, header.Decision)
	}
	header.Settled = true
	content, err := renderCirclingDecision(header)
	if err != nil {
		return err
	}
	path := circlingDecisionPath(runDir, round)
	if err := fsx.AtomicWriteBytes(path, content); err != nil {
		return fmt.Errorf("shedadapters: write circling decision %s: %w", path, err)
	}
	return nil
}

// renderCirclingDecision marshals a decision file's bytes: header as YAML frontmatter alone.
func renderCirclingDecision(header circlingDecisionHeader) ([]byte, error) {
	headerBytes, err := yaml.Marshal(header)
	if err != nil {
		return nil, fmt.Errorf("bouncer: render circling decision frontmatter: %w", err)
	}
	return append(append([]byte("---\n"), headerBytes...), []byte("---\n")...), nil
}
