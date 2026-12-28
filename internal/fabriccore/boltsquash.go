// boltsquash.go holds the flow of the board branch's daily squash, which folds the old days of its history.
// It also holds the verdict on how an attempt ended and the wording of each way it stops.

package fabriccore

import (
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

const (
	// FieldBoltSquashTips is the board branch's local tip and its upstream tip.
	FieldBoltSquashTips Field = "bolt_squash_tips"
	// FieldBoltSquashChain is the board branch's first-parent chain at its local tip.
	FieldBoltSquashChain Field = "bolt_squash_chain"
	// FieldBoltSquashNewTip is the tip the import of the squashed chain wrote.
	FieldBoltSquashNewTip Field = "bolt_squash_new_tip"
	// FieldBoltSquashRebuilt is the first-parent chain read back at the import's new tip.
	FieldBoltSquashRebuilt Field = "bolt_squash_rebuilt"
)

const (
	// ActionBoardPull pulls the board checkout at Path: Path. It produces Pulled.
	ActionBoardPull ActionKind = "board_pull"
	// ActionBoltSquashOwedPush pushes the board checkout at Path when it owes origin commits: Path.
	ActionBoltSquashOwedPush ActionKind = "bolt_squash_owed_push"
	// ActionBoltSquashImport writes Chain as new commits in the board checkout at Path, on top of KeptTip:
	// Path, Chain and KeptTip.
	// It writes no ref and touches no working tree.
	ActionBoltSquashImport ActionKind = "bolt_squash_import"
	// ActionBoltSquashPush force-pushes the commit SHA as the board branch to origin, leased on Expect, from Path:
	// Path, SHA and Expect.
	// A lease origin rejects ends in OutcomeLeaseRejected.
	ActionBoltSquashPush ActionKind = "bolt_squash_push"
)

// BoardPull is what a pull of the board checkout returned: the skip that kept it from pulling, or the error it ended in.
type BoardPull struct {
	Skip       fabriclayout.BoltSkip
	SkipDetail string
	Err        error
}

// OutcomeLeaseRejected is a leased push that origin rejected because the ref moved off the tip the lease expected.
const OutcomeLeaseRejected OutcomeClass = "lease_rejected"

// The ways a squash attempt ends.
const (
	// BoltSquashSquashed is a squash that was pushed.
	BoltSquashSquashed = "squashed"
	// BoltSquashNothingToFold is a board branch with no unfolded commit before the cutoff.
	BoltSquashNothingToFold = "nothing to fold"
	// BoltSquashLeaseRefused is a push whose lease origin rejected.
	BoltSquashLeaseRefused = "lease refused"
	// BoltSquashRefused is a push origin refused for any other reason.
	BoltSquashRefused = "refused"
	// BoltSquashFailed is an attempt that stopped before its push.
	BoltSquashFailed = "failed"
)

const (
	boltSquashSkipGitName  = "skip-git"
	boltSquashSkipPushName = "skip-push"
)

// BoltSquashFacts is what a board squash is handed and what its phases read and its actions report.
// Each error is the one the squash answers for that read.
// The owed push, the pulls, the import and the leased push report through the snapshot's outcomes.
type BoltSquashFacts struct {
	// SkipGit and SkipPush are the sync switches that hold git and the push;
	// either keeps the squash from running.
	SkipGit  bool
	SkipPush bool
	// SwitchKey is the rendered key of the config switch that turns the squash on.
	SwitchKey string
	// Now is the time the squash folds as of.
	Now time.Time
	// BoardPath is the board checkout.
	BoardPath string

	TipsRead bool
	// LocalTip is the board branch's tip, and UpstreamTip its upstream's.
	LocalTip    string
	UpstreamTip string
	TipsErr     error

	ChainRead bool
	// Chain is the first-parent chain at LocalTip, root first.
	Chain    []ChainCommit
	ChainErr error

	NewTipRead bool
	// NewTip is the tip the import of the squashed chain wrote.
	NewTip    string
	NewTipErr error

	RebuiltRead bool
	// Rebuilt is the first-parent chain read back at NewTip, root first.
	Rebuilt    []ChainCommit
	RebuiltErr error
}

// BoltSquashEnd is how a squash attempt ended.
// The zero value is an attempt that has not ended.
type BoltSquashEnd struct {
	// Outcome is one of BoltSquashSquashed, BoltSquashNothingToFold, BoltSquashLeaseRefused.
	// It can also be BoltSquashRefused or BoltSquashFailed.
	Outcome string
	// Plan is the fold the attempt planned, empty when it stopped before planning.
	Plan BoltSquashPlan
	// Err is the way the attempt stopped, with its way forward.
	// A squashed attempt holds the error or skip of the closing pull here, nil when that pull was clean.
	Err error
}

// BoltSquashRule answers the next step of the board's daily squash.
// A held skip switch ends the attempt before anything is read.
// The attempt pushes what the board owes origin, pulls, and folds the old days of the board branch's history.
// It pushes the squashed chain under a lease, and only once that chain, read back, checks out against the one read.
// Once that push has landed, a closing pull ends the attempt.
func BoltSquashRule(snapshot Snapshot) Answer {
	next, _, _ := boltSquashFlow(snapshot)
	return next
}

// BoltSquashVerdict reports how the squash attempt the snapshot ended on ended.
func BoltSquashVerdict(snapshot Snapshot) BoltSquashEnd {
	_, end, _ := boltSquashFlow(snapshot)
	return end
}

// boltSquashFlow returns the answer that asks for or lists the first of the squash's steps that is not yet done,
// or, with ended set, how the attempt ended.
func boltSquashFlow(snapshot Snapshot) (next Answer, end BoltSquashEnd, ended bool) {
	facts := snapshot.BoltSquash
	var plan BoltSquashPlan
	stop := func(outcome string, err error) (Answer, BoltSquashEnd, bool) {
		return Answer{}, BoltSquashEnd{Outcome: outcome, Plan: plan, Err: err}, true
	}
	ask := func(field Field) (Answer, BoltSquashEnd, bool) {
		return askPull(PhaseUnderLock, field), BoltSquashEnd{}, false
	}
	list := func(action Action) (Answer, BoltSquashEnd, bool) {
		return Answer{Actions: []Action{action}}, BoltSquashEnd{}, false
	}
	boardPull := Action{Kind: ActionBoardPull, Path: facts.BoardPath}

	switch {
	case facts.SkipGit:
		return stop(BoltSquashFailed, boltSquashSkippedError(boltSquashSkipGitName))
	case facts.SkipPush:
		return stop(BoltSquashFailed, boltSquashSkippedError(boltSquashSkipPushName))
	}

	owed, ran := ranKind(snapshot, ActionBoltSquashOwedPush)
	if !ran {
		return list(Action{Kind: ActionBoltSquashOwedPush, Path: facts.BoardPath})
	}
	if owed.Class != OutcomeDone {
		return stop(BoltSquashFailed, outcomeError(owed))
	}

	pulls := outcomesOfKind(snapshot.Outcomes, ActionBoardPull)
	if len(pulls) == 0 {
		return list(boardPull)
	}
	if err := boltSquashPullError(pulls[0]); err != nil {
		return stop(BoltSquashFailed, err)
	}

	switch {
	case !facts.TipsRead:
		return ask(FieldBoltSquashTips)
	case facts.TipsErr != nil:
		return stop(BoltSquashFailed, facts.TipsErr)
	case facts.LocalTip != facts.UpstreamTip:
		return stop(BoltSquashFailed, boltSquashDivergedError(facts.LocalTip, facts.UpstreamTip))
	case !facts.ChainRead:
		return ask(FieldBoltSquashChain)
	case facts.ChainErr != nil:
		return stop(BoltSquashFailed, facts.ChainErr)
	}

	plan = PlanBoltSquash(facts.Chain, facts.Now)
	if len(plan.Groups) == 0 {
		return stop(BoltSquashNothingToFold, nil)
	}

	imported, ran := ranKind(snapshot, ActionBoltSquashImport)
	if !ran {
		action := Action{Kind: ActionBoltSquashImport, Path: facts.BoardPath, Chain: SquashedChain(facts.Chain, plan)[plan.Kept:]}
		if plan.Kept > 0 {
			action.KeptTip = facts.Chain[plan.Kept-1].SHA
		}
		return list(action)
	}
	if imported.Class != OutcomeDone {
		return stop(BoltSquashFailed, outcomeError(imported))
	}
	switch {
	case !facts.NewTipRead:
		return ask(FieldBoltSquashNewTip)
	case facts.NewTipErr != nil:
		return stop(BoltSquashFailed, facts.NewTipErr)
	case !facts.RebuiltRead:
		return ask(FieldBoltSquashRebuilt)
	case facts.RebuiltErr != nil:
		return stop(BoltSquashFailed, facts.RebuiltErr)
	}
	if err := CheckSquashedChain(facts.Chain, facts.Rebuilt, plan, facts.Now); err != nil {
		return stop(BoltSquashFailed, boltSquashCheckError(err, facts.SwitchKey))
	}

	pushed, ran := ranKind(snapshot, ActionBoltSquashPush)
	if !ran {
		return list(Action{Kind: ActionBoltSquashPush, Path: facts.BoardPath, SHA: facts.NewTip, Expect: facts.LocalTip})
	}
	switch {
	case pushed.Class == OutcomeLeaseRejected:
		return stop(BoltSquashLeaseRefused, boltSquashLeaseRefusedError(pushed))
	case pushed.Class != OutcomeDone:
		return stop(BoltSquashRefused, boltSquashRefusedError(pushed, facts.SwitchKey))
	case len(pulls) < 2:
		return list(boardPull)
	}
	if err := boltSquashPullError(pulls[1]); err != nil {
		return stop(BoltSquashSquashed, boltSquashUnrealignedError(err))
	}
	return stop(BoltSquashSquashed, nil)
}

// outcomesOfKind returns the outcomes of the actions of kind, in the order they ran.
func outcomesOfKind(outcomes []Outcome, kind ActionKind) []Outcome {
	var found []Outcome
	for _, outcome := range outcomes {
		if outcome.Action.Kind == kind {
			found = append(found, outcome)
		}
	}
	return found
}

// outcomeError returns the error a failed action ended in, or its detail as an error when it ended in none.
func outcomeError(outcome Outcome) error {
	if outcome.Err != nil {
		return outcome.Err
	}
	return errors.New(outcome.Detail)
}

// boltSquashPullError returns the error or skip a board pull ended in as an error, nil for a pull that left none.
func boltSquashPullError(pull Outcome) error {
	if pulled := pull.Produced.Pulled; pulled != nil {
		switch {
		case pulled.Err != nil:
			return pulled.Err
		case pulled.Skip != "" && pulled.SkipDetail != "":
			return errors.New(pulled.SkipDetail)
		case pulled.Skip != "":
			return fmt.Errorf("the board pull was skipped: %s", pulled.Skip)
		}
	}
	if pull.Class != OutcomeDone {
		return outcomeError(pull)
	}
	return nil
}

// boltSquashUnrealignedError returns the error of a pushed squash the board checkout has not realigned onto,
// wrapping err.
func boltSquashUnrealignedError(err error) error {
	return fmt.Errorf(
		"the squash is pushed, but the board checkout has not realigned onto it (%w); a later board pull tries again", err)
}

// boltSquashSkippedError returns the error of a squash that the skip switch name keeps from running.
func boltSquashSkippedError(name string) error {
	return fmt.Errorf("%s is set, so the board squash read nothing and pushed nothing; unset it to let the squash run", name)
}

// boltSquashDivergedError returns the error of a board branch whose tip, local, differs from its upstream's, upstream.
func boltSquashDivergedError(local, upstream string) error {
	return fmt.Errorf(
		"the board branch holds %s but its upstream holds %s, so nothing was squashed; a later attempt pushes and pulls again",
		local, upstream)
}

// boltSquashCheckError returns the error of a rebuilt history that failed its check with err, wrapping err.
func boltSquashCheckError(err error, switchKey string) error {
	if errors.Is(err, ErrBoltSquashBaselineSkew) {
		return fmt.Errorf("%w; nothing was pushed, and the squash holds until a commit newer than the skewed one ages past the cutoff", err)
	}
	return fmt.Errorf(
		"the rebuilt board history does not match the one read (%w); nothing was pushed; turn %s off to stop the attempts, and report this as a bug",
		err, switchKey)
}

// boltSquashLeaseRefusedError returns the error of a push whose lease origin rejected.
func boltSquashLeaseRefusedError(push Outcome) error {
	return fmt.Errorf(
		"origin rejected the lease of the squash's push (%w); the board branch moved on origin, so a later attempt pulls and squashes again",
		outcomeError(push))
}

// boltSquashRefusedError returns the error of a push origin refused for any other reason.
func boltSquashRefusedError(push Outcome, switchKey string) error {
	return fmt.Errorf(
		"origin refused the squash's push (%w); let origin accept a leased force-push of the board ref, or turn %s off",
		outcomeError(push), switchKey)
}
