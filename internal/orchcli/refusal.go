// refusal.go declares the pure decisions behind orch's refusals.
// The pre-run's rule is that every orch verb runs from the hub's prime worktree or a beam.
// The bring-up's refusals are the checks of a worktree and a beam before orch comes up.
//
// refuseNonPrime repeats a sibling cli package's check with orch wording rather than importing it.
// A cli package importing another would couple two cobra seams.
// The caller runs fabricengine.RequireDrivableWorktree first.
// The name comparison alone admits the prime's fabric sibling, whose own prime is itself.

package orchcli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// beamFacts are what the bring-up's refusals read from the local Bolt and the worktree.
type beamFacts struct {
	// slug is the beam's slug, empty for the prime.
	slug string
	// here is this machine's name.
	here string
	// owner is the machine the worktree reads as owned by, empty for none.
	owner string
	// elsewhere is whether the machine registry reads owner as a machine other than this one.
	elsewhere bool
	// moveWayForward is the way forward of an anchor change standing on the worktree or the prime, empty when none stands.
	moveWayForward string
	// held is whether the worktree's entry is held by its run, and status is that entry's status.
	held   bool
	status string
	// ownLanding is whether a held entry's hold is the beam's own pawl run's landing.
	ownLanding bool
	// rootDriven is whether the board marks the beam root-driven, so it runs no dobby or orch of its own.
	rootDriven bool
}

// ownLandingHold reports whether a held beam's hold is its own pawl run's:
// the beam pair's own run status is found, not done, and its current producer is the producer half of the board status.
// That covers Finalize and Beam-Down, and a halt at a retired row, before the move off it lifts it;
// a hold whose producer the pair's own run does not stand at is held by something else.
func ownLandingHold(boardStatus *string, run shedengine.Status, runFound bool) bool {
	producer, isRunStatus := boardengine.RunStatusProducer(boardStatus)
	return isRunStatus && runFound && run.State != shedengine.StateDone && run.CurrentProducer == producer
}

// beamUpRefusal returns nil when an orch may come up in the beam slug, or in the prime when slug is empty, on the machine here.
// owner is the machine the worktree reads as owned by, empty for none.
// elsewhere says owner is another machine than here.
// moveWayForward is the way forward of a standing anchor change, empty for none.
// A root-driven beam, rootDriven, is refused naming where its tasks are driven and the adopt that makes it self-driven;
// a worktree another machine owns is refused naming the owner and the takeover;
// a standing anchor change is refused naming its way forward;
// and a beam whose entry a run other than its own landing holds is refused naming that run's status verb.
// A beam held by its own landing, ownLanding, is no refusal.
func beamUpRefusal(slug, here, owner string, elsewhere bool, moveWayForward string, held, ownLanding bool, status string, rootDriven bool) error {
	subject, adopted := fmt.Sprintf("beam %q", slug), slug
	if slug == "" {
		subject, adopted = "the prime", "root"
	}
	if rootDriven {
		return fmt.Errorf("orch: %s is root-driven: the dobby and orch of the worktree above it drive its tasks, so it runs neither of its own; way forward: run `lym beam start` in the prime or in the beam above it, or run `lym adopt %s` to make the beam self-driven with a dobby and orch of its own", subject, adopted)
	}
	if elsewhere {
		return fmt.Errorf("orch: %s is owned by machine %q, not this machine (%q); way forward: run `lym adopt %s` from this machine's prime to take it over, then run `lym beam start` again", subject, owner, here, adopted)
	}
	if moveWayForward != "" {
		return fmt.Errorf("orch: an anchor change stands on %s or the prime; way forward: %s", subject, moveWayForward)
	}
	if held && !ownLanding {
		return fmt.Errorf("orch: %s is held by its landing run (status %q); way forward: watch it with `lym batten status %s`, and run `lym beam start` again once the landing has ended", subject, status, slug)
	}
	return nil
}

// refuseNonPrime returns nil only when primeNameErr is nil and worktreeName equals primeName or the worktree is a beam.
// An unresolvable prime name is a refusal, never a pass-through: it means the hub geometry is already broken,
// and orch must not create a session from an unverified vantage point.
func refuseNonPrime(worktreeName, primeName string, primeNameErr error, beam bool) error {
	if primeNameErr != nil {
		return fmt.Errorf("orch: cannot verify this is the hub's prime worktree: %w", primeNameErr)
	}
	if worktreeName == primeName || beam {
		return nil
	}
	return fmt.Errorf(
		"orch: lym orch runs from the hub's prime worktree or a beam; %q is neither the prime worktree (%q is) nor a beam -- re-run it from the prime, or make a project a beam with `lym beam create <slug>`",
		worktreeName, primeName,
	)
}
