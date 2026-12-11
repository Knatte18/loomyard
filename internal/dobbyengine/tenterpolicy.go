// tenterpolicy.go implements the prime dobby's watch of the hub's tenter policy.
// It posts the operator's approval to the orch once for each change of the policy's content.

package dobbyengine

import (
	"context"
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
}

// TenterPolicyState is the memory of the tenter policy the dobby last saw, which a restarted dobby reads.
type TenterPolicyState struct {
	// Fingerprint is the digest of the policy last seen, empty before the first read.
	Fingerprint string `json:"fingerprint,omitempty"`
}

// watchTenterPolicy reads the tenter policy at most once every tenterPolicyInterval.
// It posts the change line once the policy's digest differs from the one State.TenterPolicy records, and then records it.
// The first read records the digest and posts nothing, since it has nothing to differ from.
// A change made before a machine's first read shows only at the next launch's or restart's refusal, if one comes.
// A failed post records nothing, so the next read posts again.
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
	seen := current.TenterPolicy.Fingerprint
	if seen == fingerprint {
		return nil
	}
	if seen != "" {
		if err := d.deps.Notice(ctx, watch.ChangeLine); err != nil {
			return err
		}
	}
	return UpdateState(d.geom.StatePath, func(s *State) error {
		s.TenterPolicy.Fingerprint = fingerprint
		return nil
	})
}
