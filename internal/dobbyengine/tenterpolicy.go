// tenterpolicy.go implements the prime dobby's watch of the hub's tenter policy.
// It posts the operator's approval to the orch once for each change of the policy's content.
// It names to the orch, each time the lag line changes, the keys where the policy lags the one lym ships.

package dobbyengine

import (
	"context"
	"errors"
	"time"
)

// tenterPolicyInterval is the shortest time the dobby lets pass between two reads of the tenter policy.
const tenterPolicyInterval = time.Minute

// TenterPolicyDeps are the seams of the watch of the hub's tenter policy.
type TenterPolicyDeps struct {
	// Fingerprint reads a digest of the policy's content, or "" while sessions start outside tenter, which watches nothing.
	Fingerprint func() (string, error)
	// ChangeLine is the line the orch gets when the policy changed, naming the operator's approval as the way forward.
	ChangeLine string
	// LagLine reads the line the orch gets while the policy differs from the one lym ships, which names the keys that differ.
	// It reads "" while the two agree, and a nil LagLine names no lag.
	LagLine func() (string, error)
}

// TenterPolicyState is the memory of the tenter policy the dobby last saw, which a restarted dobby reads.
type TenterPolicyState struct {
	// Fingerprint is the digest of the policy last seen, empty before the first read.
	Fingerprint string `json:"fingerprint,omitempty"`
	// Lag is the lag line last posted, empty while the policy last read agreed with the one lym ships.
	Lag string `json:"lag,omitempty"`
}

// watchTenterPolicy reads the tenter policy at most once every tenterPolicyInterval.
// It posts the change line once the policy's digest differs from the one State.TenterPolicy records, and then records it.
// The first read records the digest and posts no change line, since it has nothing to differ from.
// A change made before a machine's first read shows only at the next launch's or restart's refusal, if one comes.
// It posts the lag line, the first read's included, once it differs from the lag line State.TenterPolicy records,
// so a shipped change that a deployed binary brings names the lag once, and a lag made good is forgotten.
// A failed read of the digest or the state posts nothing.
// A failed lag read keeps the lag line last posted, still posts the change line and returns its error.
// A failed post leaves its line unrecorded, so the next read posts it again.
// It runs only on the dobby wired with Deps.TenterPolicy.Fingerprint.
func (d *daemon) watchTenterPolicy(ctx context.Context, now time.Time) error {
	watch := d.deps.TenterPolicy
	if watch.Fingerprint == nil || (!d.lastTenterPolicyRead.IsZero() && now.Sub(d.lastTenterPolicyRead) < tenterPolicyInterval) {
		return nil
	}
	d.lastTenterPolicyRead = now
	fingerprint, err := watch.Fingerprint()
	if err != nil || fingerprint == "" {
		return err
	}
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	seen := current.TenterPolicy
	lag := ""
	var lagErr error
	if watch.LagLine != nil {
		if lag, lagErr = watch.LagLine(); lagErr != nil {
			lag = seen.Lag
		}
	}
	if seen == (TenterPolicyState{Fingerprint: fingerprint, Lag: lag}) {
		return lagErr
	}
	if seen.Fingerprint != "" && seen.Fingerprint != fingerprint {
		if err := d.deps.Notice(ctx, watch.ChangeLine); err != nil {
			return errors.Join(err, lagErr)
		}
	}
	recorded := TenterPolicyState{Fingerprint: fingerprint, Lag: lag}
	var postErr error
	if lag != "" && lag != seen.Lag {
		if postErr = d.deps.Notice(ctx, lag); postErr != nil {
			recorded.Lag = seen.Lag
		}
	}
	if err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.TenterPolicy = recorded
		return nil
	}); err != nil {
		return errors.Join(err, lagErr)
	}
	return errors.Join(postErr, lagErr)
}
