// land.go is the landing step of a beam's dobby.
// When the beam is flagged ready and nothing works under it, the step asks the beam's pawl run to land.
// It posts a notice to the beam's orch when it cannot, and when the landing waits for the operator's review.

package dobbyengine

import (
	"context"
	"fmt"

	"github.com/Knatte18/loomyard/internal/logger"
)

// LandReading is what one read of a beam's landing state tells the dobby.
// Passes reports whether the beam is flagged ready to merge and the landing's refusal finds nothing working under it.
// ParentOwner and ParentSubject name the machine that owns the beam's parent and what `lym adopt` takes to move it.
// Both are empty unless another machine owns the parent.
// AwaitsReview is the web address of the beam's pull request while the landing waits there for the operator's review.
// It is empty otherwise.
// Passes is false while it is set.
type LandReading struct {
	Passes        bool
	ParentOwner   string
	ParentSubject string
	AwaitsReview  string
}

// landBeam acts once per episode, where an episode runs from a passing reading to the next reading that does not pass.
// It asks the beam's pawl run to land, and posts a notice to the beam's own orch only when it cannot:
// another machine owns the parent, or the landing was refused.
// A refusal is posted once, and the landing is asked again each tick.
// It may only wait on the run, so it is asked until it succeeds or the reading stops passing.
// A reading that awaits the operator's review posts one notice naming the pull request and asks for no landing;
// the landing is asked once a later reading passes.
// Such a reading after the landing was asked for changes nothing, since that episode is closed.
// The prime's dobby, and a dobby without a landing reader, do nothing.
// A failed read or post is logged once per episode and changes nothing, so the next tick tries again.
func (d *daemon) landBeam(ctx context.Context) error {
	if d.deps.CanLand == nil || d.geom.Slug == "" {
		return nil
	}
	reading, err := d.deps.CanLand()
	if err != nil {
		d.landRead.Fail("dobbyengine: the beam's landing state is unreadable; the beam is not landed", "worktree", d.geom.WorktreeName, "error", err)
		return nil
	}
	d.landRead.Recover("dobbyengine: the beam's landing state reads again", "worktree", d.geom.WorktreeName)

	record, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	if reading.AwaitsReview != "" {
		if record.Land != nil && (record.Land.ReviewWait || !record.Land.Refused) {
			return nil
		}
		return d.postLandNotice(ctx, fmt.Sprintf("%s: the beam is flagged ready and nothing works under it, and it waits at its pull request %s for the operator's review; it lands once the operator approves or merges the pull request on GitHub, or on the operator's word through `lym beam land %s`", d.geom.Slug, reading.AwaitsReview, d.geom.Slug), LandState{ReviewWait: true})
	}
	if !reading.Passes {
		if record.Land == nil {
			return nil
		}
		return UpdateState(d.geom.StatePath, func(s *State) error {
			s.Land = nil
			return nil
		})
	}
	if record.Land != nil && !record.Land.Refused && !record.Land.ReviewWait {
		return nil
	}

	if reading.ParentOwner != "" {
		return d.postLandNotice(ctx, fmt.Sprintf("%s: the beam is flagged ready and nothing works under it, but machine %s owns its parent, so it cannot land here; run `lym adopt %s` to take the parent over", d.geom.Slug, reading.ParentOwner, reading.ParentSubject), LandState{})
	}
	if err := d.deps.Land(); err != nil {
		if record.Land != nil && record.Land.Refused {
			return nil
		}
		return d.postLandNotice(ctx, fmt.Sprintf("%s: the beam is flagged ready and nothing works under it, but its dobby could not ask for the landing: %v", d.geom.Slug, err), LandState{Refused: true})
	}
	d.logOwn(d.deps.Now(), "dobby: asked the pawl run to land the beam")
	d.recordLand(LandState{})
	return nil
}

// postLandNotice posts line to the beam's own orch and, once it went out, records the episode as step.
func (d *daemon) postLandNotice(ctx context.Context, line string, step LandState) error {
	if err := d.deps.Notice(ctx, line); err != nil {
		d.landPost.Fail("dobbyengine: the landing notice did not go out; the next tick tries again", "worktree", d.geom.WorktreeName, "error", err)
		return nil
	}
	d.landPost.Recover("dobbyengine: the landing notice goes out again", "worktree", d.geom.WorktreeName)
	d.recordLand(step)
	return nil
}

// recordLand records step, stamped with the dobby's clock, as the step taken in the episode.
// A step that is neither a refusal nor a review wait closes the episode:
// neither this dobby nor a restarted one then acts on it again.
func (d *daemon) recordLand(step LandState) {
	step.At = d.deps.Now()
	if err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.Land = &step
		return nil
	}); err != nil {
		logger.Warn("dobbyengine: the landing step could not be recorded; the next tick acts again", "worktree", d.geom.WorktreeName, "error", err)
	}
}
