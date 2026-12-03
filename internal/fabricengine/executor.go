// executor.go holds the loop that drives one verb's rule and the one mapping from an error to its outcome class.
// It also holds the runner-map type of the verbs that do not run through the runner registry,
// and the wrapper that keeps the error of such a flow's last action.

package fabricengine

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriccore"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// runnerSet is the runners a rule run's actions run through.
type runnerSet interface {
	// runner returns the runner of kind, and whether the set holds one.
	runner(kind fabriccore.ActionKind) (producingRunner, bool)
}

// producingRunner runs one action and returns the facts it produced beside its error.
type producingRunner func(action fabriccore.Action) (fabriccore.Produced, error)

// actionRunner runs one action of the kind it is registered for in a verb's own runner map.
type actionRunner func(action fabriccore.Action) error

// runnerMap is a verb's own runners, keyed by action kind; they produce no facts.
type runnerMap map[fabriccore.ActionKind]actionRunner

// runner returns the runner of kind, which produces no facts.
func (m runnerMap) runner(kind fabriccore.ActionKind) (producingRunner, bool) {
	run, held := m[kind]
	if !held {
		return nil, false
	}
	return func(action fabriccore.Action) (fabriccore.Produced, error) { return fabriccore.Produced{}, run(action) }, true
}

// keepingLastError returns runners that also store in last the error of the action run last, nil for one that succeeded.
func keepingLastError(last *error, runners map[fabriccore.ActionKind]actionRunner) runnerMap {
	for kind, run := range runners {
		runners[kind] = func(action fabriccore.Action) error {
			*last = run(action)
			return *last
		}
	}
	return runners
}

// fieldReadError is the failure of one field's read in one store.
type fieldReadError struct {
	Field fabriccore.Field
	Store fabriccore.Store
	Err   error
}

// Error names the field and the store and keeps the inner error's message.
func (e *fieldReadError) Error() string {
	return fmt.Sprintf("read %s of the %s store: %v", e.Field, e.Store, e.Err)
}

// Unwrap returns the inner error, so errors.Is sees what it wraps.
func (e *fieldReadError) Unwrap() error {
	return e.Err
}

// runRule drives rule from an empty snapshot, taking start as its first answer, until an answer holds nothing.
// A refusal is returned as the error; a phase request locks and reads that phase through reader;
// an action list runs in order through runners until its first action that is not done.
// Each outcome keeps the action's error and the facts its runner produced, and its reread fields are then read again.
// A read that failed only as transport failures is recorded in the snapshot for the rule to decide on,
// and any other read error is returned with the snapshot as it stands.
// Every lock taken is held until runRule returns and released in reverse order.
// A nil lock takes none, nil runners run no action but a wait, and a nil sleep sleeps for real.
func runRule(
	rule fabriccore.Rule,
	start fabriccore.Answer,
	reader *snapshotReader,
	lock func(phase fabriccore.Phase) (release func(), err error),
	runners runnerSet,
	sleep func(time.Duration),
) (fabriccore.Snapshot, error) {
	var snapshot fabriccore.Snapshot
	var releases []func()
	defer func() {
		for _, release := range slices.Backward(releases) {
			release()
		}
	}()
	if sleep == nil {
		sleep = time.Sleep
	}
	reader.begin()

	// recordTransportFailures records err as read failures of phase and reports whether it did:
	// it does so only when every error err holds is a field's transport failure.
	recordTransportFailures := func(phase fabriccore.Phase, err error) bool {
		parts := []error{err}
		if joined, ok := err.(interface{ Unwrap() []error }); ok {
			parts = joined.Unwrap()
		}
		var failures []fabriccore.ReadFailure
		for _, part := range parts {
			var fieldErr *fieldReadError
			if !errors.As(part, &fieldErr) || outcomeClassOf(fieldErr.Err) != fabriccore.OutcomeTransportFailure {
				return false
			}
			failures = append(failures, fabriccore.ReadFailure{
				Phase:  phase,
				Field:  fieldErr.Field,
				Store:  fieldErr.Store,
				Class:  fabriccore.OutcomeTransportFailure,
				Detail: fieldErr.Err.Error(),
			})
		}
		snapshot.ReadFailures = append(snapshot.ReadFailures, failures...)
		return true
	}

	// latest is the phase requested last, whether or not its read succeeded.
	var latest fabriccore.Phase
	locked := map[fabriccore.Phase]bool{}
	answer := start
	for {
		var parts []string
		if answer.Refusal != nil {
			parts = append(parts, "a refusal")
		}
		if answer.Phase != "" {
			parts = append(parts, "a phase request")
		}
		if len(answer.Actions) > 0 {
			parts = append(parts, "an action list")
		}
		if len(parts) > 1 {
			return snapshot, fmt.Errorf("fabricengine: a rule answered %s at once; an answer holds one of them", strings.Join(parts, " and "))
		}

		switch {
		case answer.Refusal != nil:
			return snapshot, answer.Refusal

		case answer.Phase != "":
			latest = answer.Phase
			if lock != nil && !locked[latest] {
				release, err := lock(latest)
				if err != nil {
					return snapshot, err
				}
				releases = append(releases, release)
				locked[latest] = true
			}
			if err := reader.read(latest, answer.Read, &snapshot); err != nil {
				if !recordTransportFailures(latest, err) {
					return snapshot, err
				}
			} else if !slices.Contains(snapshot.Phases, latest) {
				snapshot.Phases = append(snapshot.Phases, latest)
			}

		case len(answer.Actions) > 0:
			// Checked for the whole list first, so a missing runner leaves no action of the list run.
			run := make([]producingRunner, len(answer.Actions))
			for i, action := range answer.Actions {
				if action.Kind == fabriccore.ActionWait {
					continue
				}
				held := false
				if runners != nil {
					run[i], held = runners.runner(action.Kind)
				}
				if !held {
					return snapshot, fmt.Errorf("fabricengine: no runner is registered for the action kind %q", action.Kind)
				}
			}
			for i, action := range answer.Actions {
				var err error
				var produced fabriccore.Produced
				if action.Kind == fabriccore.ActionWait {
					sleep(action.Delay)
				} else {
					produced, err = run[i](action)
				}
				outcome := fabriccore.Outcome{Action: action, Class: outcomeClassOf(err), Err: err, Produced: produced}
				if err != nil {
					outcome.Detail = err.Error()
				}
				snapshot.Outcomes = append(snapshot.Outcomes, outcome)
				if outcome.Class != fabriccore.OutcomeDone {
					break
				}
			}
			if err := reader.reread(latest, answer.Reread, &snapshot); err != nil && !recordTransportFailures(latest, err) {
				return snapshot, err
			}

		default:
			return snapshot, nil
		}
		answer = rule(snapshot)
	}
}

// errRetryDeferred is the error of a retry that left the commits to the branch's next push.
var errRetryDeferred = errors.New("fabricengine: the retry deferred the push")

// outcomeClassOf returns the class of the error an action or a read ended in; nil is done.
// A rule's refusal ranks ahead of every other class.
// A takeover stop and a protected-branch refusal rank ahead of the rejection an error of theirs may wrap,
// and an exhausted push ranks ahead of the transport failure its last attempt may hold.
func outcomeClassOf(err error) fabriccore.OutcomeClass {
	var anchorStop *AnchorStopError
	var destructive *destructiveRefusal
	var refusal *fabriccore.Refusal
	switch {
	case err == nil:
		return fabriccore.OutcomeDone
	case errors.As(err, &refusal):
		return fabriccore.OutcomeRefused
	case errors.As(err, &anchorStop):
		return fabriccore.OutcomeAnchorStop
	case errors.Is(err, gitrepo.ErrPushAuthRefused):
		return fabriccore.OutcomeAuthRefused
	case isTakeoverStop(err):
		return fabriccore.OutcomeTakeover
	case ProtectedBranchRefusal(err) && errors.Is(err, gitrepo.ErrPushRejected):
		return fabriccore.OutcomeProtected
	case ProtectedBranchRefusal(err):
		return fabriccore.OutcomeProtectedUnrejected
	case errors.Is(err, gitrepo.ErrPushRejected):
		return fabriccore.OutcomeRejected
	case errors.Is(err, ErrReplayConflict):
		return fabriccore.OutcomeReplayConflict
	case errors.Is(err, ErrReplayDirty):
		return fabriccore.OutcomeReplayDirty
	case errors.As(err, &destructive):
		return fabriccore.OutcomeDestructiveRefusal
	case errors.Is(err, gitrepo.ErrPushRetriesExhausted):
		return fabriccore.OutcomeRetriesExhausted
	case gitexec.IsTransportFailure(err):
		return fabriccore.OutcomeTransportFailure
	case errors.Is(err, errOriginAhead):
		return fabriccore.OutcomeOriginAhead
	case errors.Is(err, errRetryDeferred):
		return fabriccore.OutcomeDeferred
	default:
		return fabriccore.OutcomeFailed
	}
}
