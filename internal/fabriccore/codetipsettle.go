// codetipsettle.go holds the rule that returns a run to its previous transition when its code tip is given up.

package fabriccore

import (
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

const (
	// FieldCodeTipTransitions is the run's newest transitions on origin's records branch.
	FieldCodeTipTransitions Field = "code_tip_transitions"
	// FieldCodeTipStatus is the run's status record as its previous transition left it.
	FieldCodeTipStatus Field = "code_tip_status"
)

// SeamStatusRewind is the seam that writes Content back as the status record of the run Slug of the verb's pair.
// SHA is the transition Content was read at.
const SeamStatusRewind = "status_rewind"

// CodeTipTransition is one records commit that marks a transition of a run.
type CodeTipTransition struct {
	SHA string
	// WarpSHA is the code tip the commit names, empty when it names none.
	WarpSHA string
}

// CodeTipSettleFacts is what is read for returning a run to its previous transition.
type CodeTipSettleFacts struct {
	Slug string
	// HasUpstream reports whether the records branch has an upstream.
	HasUpstream bool
	// Transitions are the run's transitions on the upstream, newest first, at most two.
	Transitions []CodeTipTransition
	// StatusRead is set once the status at the previous transition was read.
	StatusRead  bool
	StatusFound bool
	// Status holds the bytes of the status record at the previous transition.
	Status []byte
	// StatusRel is the status record's path relative to the anchor of the pair.
	StatusRel string
}

// CodeTipSettleRule answers the next step of returning a run to its previous transition.
// It refuses an unsupplied process before anything else is read.
// It then reads the transitions and the previous one's status.
// Last it lists the rewind of the status record and its commit.
func CodeTipSettleRule(snapshot Snapshot) Answer {
	if !slices.Contains(snapshot.Phases, PhasePreLock) {
		return Answer{Phase: PhasePreLock, Read: []Field{FieldSeams}}
	}
	if refusal := RefuseUnsupplied(snapshot, SeamRunRecordPaths, SeamRunLocks, SeamStatusCodec); refusal != nil {
		return Answer{Refusal: refusal}
	}
	if !slices.Contains(snapshot.Phases, PhaseOrigin) {
		return Answer{Phase: PhaseOrigin, Read: []Field{FieldCodeTipTransitions}}
	}
	facts := snapshot.CodeTipSettle
	previous, found := previousTransition(facts)
	if !found || previous.WarpSHA == "" {
		return Answer{}
	}
	if !facts.StatusRead {
		return Answer{Phase: PhaseOrigin, Read: []Field{FieldCodeTipStatus}}
	}
	if !facts.StatusFound || len(snapshot.Outcomes) > 0 {
		return Answer{}
	}
	message := AppendTrailerLine(AppendWarpSHATrailer(facts.Slug+": return to the previous transition", previous.WarpSHA),
		fabriclayout.TransitionTrailerKey, facts.Slug)
	return Answer{Actions: []Action{
		{Kind: ActionSeamCall, Seam: SeamStatusRewind, Slug: facts.Slug, SHA: previous.SHA, Content: facts.Status},
		{Kind: ActionCommit, Store: StoreRecords, Paths: []string{facts.StatusRel}, Message: message},
	}}
}

// CodeTipSettleVerdict reports whether the flow committed the run's return,
// and the text it stopped on when the previous transition cannot be returned to.
func CodeTipSettleVerdict(snapshot Snapshot) (returned bool, stop string) {
	facts := snapshot.CodeTipSettle
	previous, found := previousTransition(facts)
	switch {
	case !found:
		return false, ""
	case previous.WarpSHA == "":
		return false, fmt.Sprintf("the previous transition %s of %q names no code tip", previous.SHA, facts.Slug)
	case facts.StatusRead && !facts.StatusFound:
		return false, fmt.Sprintf("the previous transition %s of %q holds no status record", previous.SHA, facts.Slug)
	}
	n := len(snapshot.Outcomes)
	if n == 0 || snapshot.Outcomes[n-1].Action.Kind != ActionCommit || snapshot.Outcomes[n-1].Class != OutcomeDone {
		return false, ""
	}
	if !snapshot.Outcomes[n-1].Produced.Committed {
		return false, fmt.Sprintf("the status of %q already equals the previous transition's, so the return committed nothing", facts.Slug)
	}
	return true, ""
}

// previousTransition returns the transition before the newest one, and false when there is none to return to.
func previousTransition(facts CodeTipSettleFacts) (CodeTipTransition, bool) {
	if !facts.HasUpstream || len(facts.Transitions) < 2 {
		return CodeTipTransition{}, false
	}
	return facts.Transitions[1], true
}
