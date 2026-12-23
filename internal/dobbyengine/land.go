// land.go is the landing step of a dobby: of its own beam, and of each root-driven beam whose tasks it drives.
// Such a beam can land when it is flagged ready or its pull request is merged, and nothing works under it.
// The step then asks the beam's pawl run to land.
// It posts a notice to the nearest live orch when it cannot, and when the landing waits for the operator's review.

package dobbyengine

import (
	"context"
	"fmt"
	"slices"

	"github.com/Knatte18/loomyard/internal/logger"
)

// LandReading is what one read of a beam's landing state tells the dobby.
// Passes reports whether the beam can land and nothing works under it.
// A beam can land once it is flagged ready or its pull request is merged.
// Merged means GitHub merged the recorded pull request into the beam's parent branch with every beam commit.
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

// landBeams takes the landing step of each beam this dobby lands.
// Those are its own beam, none for the prime, and each root-driven beam Deps.DrivenBeams lists.
// A list that does not read is logged once per episode, and the own beam's step still runs.
// Once the list reads, the record of a driven beam no longer on it is dropped.
// A dobby without a landing reader does nothing.
func (d *daemon) landBeams(ctx context.Context) error {
	if d.deps.CanLand == nil {
		return nil
	}
	var beams []string
	if d.geom.Slug != "" {
		beams = append(beams, d.geom.Slug)
	}
	if d.deps.DrivenBeams != nil {
		driven, err := d.deps.DrivenBeams()
		if err != nil {
			d.drivenRead.Fail("dobbyengine: the root-driven beams this dobby lands are unreadable; none of them is landed", "worktree", d.geom.WorktreeName, "error", err)
		} else {
			d.drivenRead.Recover("dobbyengine: the root-driven beams this dobby lands read again", "worktree", d.geom.WorktreeName)
			d.dropDrivenLands(driven)
			beams = append(beams, driven...)
		}
	}
	for _, slug := range beams {
		if err := d.landBeam(ctx, slug); err != nil {
			return err
		}
	}
	return nil
}

// dropDrivenLands removes from the state record the landing step of each driven beam that driven does not list.
// A failed write is logged, and the next tick drops it again.
func (d *daemon) dropDrivenLands(driven []string) {
	record, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return
	}
	stale := false
	for slug := range record.DrivenLands {
		stale = stale || !slices.Contains(driven, slug)
	}
	if !stale {
		return
	}
	err = UpdateState(d.geom.StatePath, func(s *State) error {
		for slug := range s.DrivenLands {
			if !slices.Contains(driven, slug) {
				delete(s.DrivenLands, slug)
			}
		}
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the landing step of a beam this dobby no longer lands could not be dropped", "worktree", d.geom.WorktreeName, "error", err)
	}
}

// landBeam acts on the beam slug once per episode.
// An episode runs from a passing reading to the next reading that does not pass.
// It asks the beam's pawl run to land, and posts a notice to the nearest live orch only when it cannot:
// another machine owns the parent, or the landing was refused.
// A parent owned elsewhere is posted once, and the landing is asked once a reading passes with no owner.
// A refusal is posted once, and the landing is asked again each tick.
// It may only wait on the run, so it is asked until it succeeds or the reading stops passing.
// A reading that awaits the operator's review posts one notice naming the pull request and asks for no landing;
// the landing is asked once a later reading passes.
// Such a reading after the landing was asked for changes nothing, since that episode is closed.
// A failed read or post is logged once per episode and changes nothing, so the next tick tries again.
func (d *daemon) landBeam(ctx context.Context, slug string) error {
	reading, err := d.deps.CanLand(slug)
	if err != nil {
		d.landRead.Fail(slug, "dobbyengine: the beam's landing state is unreadable; the beam is not landed", "worktree", d.geom.WorktreeName, "beam", slug, "error", err)
		return nil
	}
	d.landRead.Recover(slug, "dobbyengine: the beam's landing state reads again", "worktree", d.geom.WorktreeName, "beam", slug)

	record, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return err
	}
	step := d.landStepOf(record, slug)
	if reading.AwaitsReview != "" {
		if step != nil && (step.ReviewWait || !step.Refused && !step.ParentElsewhere) {
			return nil
		}
		return d.postLandNotice(ctx, slug, fmt.Sprintf("%s: the beam is flagged ready and nothing works under it, and it waits at its pull request %s for the operator's review; it lands once the operator approves or merges the pull request on GitHub, or on the operator's word through `lym beam land %s`", slug, reading.AwaitsReview, slug), LandState{ReviewWait: true})
	}
	if !reading.Passes {
		if step == nil {
			return nil
		}
		return UpdateState(d.geom.StatePath, func(s *State) error {
			d.setLandStep(s, slug, nil)
			return nil
		})
	}
	if step != nil && !step.Refused && !step.ReviewWait && !step.ParentElsewhere {
		return nil
	}

	if reading.ParentOwner != "" {
		if step != nil && step.ParentElsewhere {
			return nil
		}
		return d.postLandNotice(ctx, slug, fmt.Sprintf("%s: the beam is flagged ready or its pull request is merged, and nothing works under it, but machine %s owns its parent, so it cannot land here; run `lym adopt %s` to take the parent over", slug, reading.ParentOwner, reading.ParentSubject), LandState{ParentElsewhere: true})
	}
	if err := d.deps.Land(slug); err != nil {
		if step != nil && step.Refused {
			return nil
		}
		return d.postLandNotice(ctx, slug, fmt.Sprintf("%s: the beam is flagged ready or its pull request is merged, and nothing works under it, but its dobby could not ask for the landing: %v", slug, err), LandState{Refused: true})
	}
	d.logOwn(d.deps.Now(), "dobby: asked the pawl run to land the beam "+slug)
	d.recordLand(slug, LandState{})
	return nil
}

// landStepOf returns the landing step record holds for the beam slug, nil when none.
// The dobby's own beam keeps its step in State.Land, and a driven beam in State.DrivenLands.
func (d *daemon) landStepOf(record State, slug string) *LandState {
	if slug == d.geom.Slug {
		return record.Land
	}
	if step, found := record.DrivenLands[slug]; found {
		return &step
	}
	return nil
}

// setLandStep records step as the landing step of the beam slug in s, nil clearing it.
func (d *daemon) setLandStep(s *State, slug string, step *LandState) {
	if slug == d.geom.Slug {
		s.Land = step
		return
	}
	if step == nil {
		delete(s.DrivenLands, slug)
		return
	}
	if s.DrivenLands == nil {
		s.DrivenLands = map[string]LandState{}
	}
	s.DrivenLands[slug] = *step
}

// postLandNotice posts line to the nearest live orch and, once it went out, records the episode of the beam slug as step.
func (d *daemon) postLandNotice(ctx context.Context, slug, line string, step LandState) error {
	if err := d.deps.Notice(ctx, line); err != nil {
		d.landPost.Fail(slug, "dobbyengine: the landing notice did not go out; the next tick tries again", "worktree", d.geom.WorktreeName, "beam", slug, "error", err)
		return nil
	}
	d.landPost.Recover(slug, "dobbyengine: the landing notice goes out again", "worktree", d.geom.WorktreeName, "beam", slug)
	d.recordLand(slug, step)
	return nil
}

// recordLand records step, stamped with the dobby's clock, as the step taken in the episode of the beam slug.
// A step that is none of a refusal, a review wait and a parent owned elsewhere closes the episode:
// neither this dobby nor a restarted one then acts on it again.
func (d *daemon) recordLand(slug string, step LandState) {
	step.At = d.deps.Now()
	if err := UpdateState(d.geom.StatePath, func(s *State) error {
		d.setLandStep(s, slug, &step)
		return nil
	}); err != nil {
		logger.Warn("dobbyengine: the landing step could not be recorded; the next tick acts again", "worktree", d.geom.WorktreeName, "beam", slug, "error", err)
	}
}
