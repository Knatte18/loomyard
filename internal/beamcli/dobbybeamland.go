// dobbybeamland.go fills the landing seams of a dobby over a hub:
// a beam's landing reading, land request and recorded pull request, and the root-driven beams whose landing it asks.

package beamcli

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/pawlengine"
)

// mergeWatchInterval is how long a mergeWatch keeps a beam's reading before it asks again.
const mergeWatchInterval = time.Minute

// mergeWatch remembers, by beam, the last reading of whether GitHub merged the beam's pull request.
// It is not safe for concurrent use.
type mergeWatch struct {
	now   func() time.Time
	reads map[string]mergeRead
}

// mergeRead is one reading of a mergeWatch, with the time it was made.
type mergeRead struct {
	at     time.Time
	merged bool
	err    error
}

// merged returns the reading of the beam slug, its error included, and calls read for one only once the last is stale.
func (w *mergeWatch) merged(slug string, read func() (bool, error)) (bool, error) {
	last, found := w.reads[slug]
	if !found || w.now().Sub(last.at) >= mergeWatchInterval {
		last = mergeRead{at: w.now()}
		last.merged, last.err = read()
		w.reads[slug] = last
	}
	return last.merged, last.err
}

// landRefusals remembers, by beam, the last refused landing request, with the time it was made.
// It is not safe for concurrent use.
type landRefusals struct {
	now  func() time.Time
	last map[string]landRefusal
}

// landRefusal is one refused landing request of a landRefusals.
type landRefusal struct {
	at time.Time
	// flagged reports whether the beam was flagged ready when the request was made.
	flagged bool
	err     error
}

// forget drops the refusal remembered for the beam slug.
func (r *landRefusals) forget(slug string) {
	delete(r.last, slug)
}

// ask returns the error of the landing request of the beam slug.
// It returns the last refusal when that is within mergeWatchInterval and flagged is as it was then.
// Otherwise it calls request.
func (r *landRefusals) ask(slug string, flagged bool, request func() error) error {
	if last, found := r.last[slug]; found && last.flagged == flagged && r.now().Sub(last.at) < mergeWatchInterval {
		return last.err
	}
	delete(r.last, slug)
	err := request()
	if err != nil {
		r.last[slug] = landRefusal{at: r.now(), flagged: flagged, err: err}
	}
	return err
}

// beamPullRequestRecorded reports whether the landing record of the beam slug, kept in its worktree, holds a pull request.
func beamPullRequestRecorded(worktree *lymcwd.Location, slug string) (bool, error) {
	record, found, err := pawlengine.ReadLanding(loomengine.BeamLandingPath(worktree), loomengine.BeamLandingLockPath(worktree), slug)
	return found && record.PullRequest != nil, err
}

// hubLandSeams returns the CanLand, Land and DrivenBeams seams of the dobby of geom over the hub of prime.
// CanLand and Land read and write the landing of the beam they are asked for, the dobby's own or a driven one.
func hubLandSeams(prime *lymcwd.Location, geom dobbyengine.Geometry) (func(slug string) (dobbyengine.LandReading, error), func(slug string) error, func() ([]string, error)) {
	watch := &mergeWatch{now: time.Now, reads: map[string]mergeRead{}}
	refusals := &landRefusals{now: time.Now, last: map[string]landRefusal{}}
	canLand := func(slug string) (dobbyengine.LandReading, error) {
		reading, err := beamLandReading(prime, slug, watch)
		// A beam that stops passing and passes again is asked anew, not answered with the earlier refusal.
		if err == nil && !reading.Passes {
			refusals.forget(slug)
		}
		return reading, err
	}
	ask := func(slug string) error {
		deps := hubLandDeps(prime)
		flagged, err := deps.Ready(slug)
		if err != nil {
			return err
		}
		return refusals.ask(slug, flagged, func() error { return askLanding(context.Background(), deps, slug) })
	}
	driven := func() ([]string, error) { return drivenBeams(prime, geom) }
	return canLand, ask, driven
}

// askLanding writes the land request of the beam slug.
// A beam not flagged ready is flagged first when its pull request is merged into its parent with every beam commit.
// Any other beam not flagged ready is refused.
func askLanding(ctx context.Context, deps landDeps, slug string) error {
	ready, err := deps.Ready(slug)
	if err != nil {
		return err
	}
	if !ready {
		merged, err := mergedWithEveryCommit(ctx, deps, slug)
		if err != nil {
			return err
		}
		if merged {
			if _, err := markReady(deps, slug); err != nil {
				return err
			}
		}
	}
	// The landing is asked for only once the review is over, so no agent strand judges the call.
	_, err = land(deps, "", slug)
	return err
}

// beamLandReading reads whether the beam slug can land.
// A beam can land once nothing works under it and it is flagged ready.
// One whose pull request is merged into its parent with every beam commit needs no flag, and watch bounds that read.
// Under beam.pull_request review, a flagged beam also waits for the operator's review of its recorded pull request,
// and the reading then carries that pull request's address.
// For a beam that can land, it reports the owner of its parent when another machine holds it.
// That report also carries the subject `lym adopt` takes to move the beam.
func beamLandReading(prime *lymcwd.Location, slug string, watch *mergeWatch) (dobbyengine.LandReading, error) {
	deps := hubLandDeps(prime)
	flagged, err := deps.Ready(slug)
	ready := flagged
	if err == nil && !ready {
		ready, err = watch.merged(slug, func() (bool, error) { return mergedWithEveryCommit(context.Background(), deps, slug) })
	}
	if err != nil || !ready {
		return dobbyengine.LandReading{}, err
	}
	blockers, err := battencli.ReadBeamLandBlockers(prime, slug)
	if err != nil {
		return dobbyengine.LandReading{}, err
	}
	if !blockers.Empty() {
		return dobbyengine.LandReading{}, nil
	}
	// A merged pull request ends the wait for review, so only a flagged beam can wait.
	if flagged {
		awaits, err := reviewWait(context.Background(), deps, slug)
		if err != nil {
			return dobbyengine.LandReading{}, err
		}
		if awaits != "" {
			return dobbyengine.LandReading{AwaitsReview: awaits}, nil
		}
	}
	here, err := machinename.ReadIdentity()
	if err != nil {
		return dobbyengine.LandReading{}, err
	}
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return dobbyengine.LandReading{}, err
	}
	parentOf := func(entry string) (string, error) { return hubgeom.ParentOf(prime, entry) }
	parent, err := parentOf(slug)
	if err != nil {
		return dobbyengine.LandReading{}, err
	}
	owner, subject := owners.Prime, boardengine.RootSubject
	if parent != "" {
		if owner, err = owners.Effective(parent, parentOf); err != nil {
			return dobbyengine.LandReading{}, err
		}
		if subject, err = owners.AdoptSubject(parent, parentOf); err != nil {
			return dobbyengine.LandReading{}, err
		}
	}
	reading := dobbyengine.LandReading{Passes: true}
	if boardengine.OwnedElsewhere(owner, owners.Registry, here) {
		reading.ParentOwner, reading.ParentSubject = owner, subject
	}
	return reading, nil
}

// drivenBeams lists, sorted, the open root-driven beams whose tasks the dobby of geom drives and whose pair stands here.
// The beams are read from the local board at geom.BoardDir, and a beam with no pair here has no land request to write.
func drivenBeams(prime *lymcwd.Location, geom dobbyengine.Geometry) ([]string, error) {
	tasks, err := boardengine.ReadTasks(geom.BoardDir)
	if err != nil {
		return nil, fmt.Errorf("read the board: %w", err)
	}
	var beams []string
	for slug := range boardengine.RootDrivenBeams(tasks) {
		if boardengine.DrivingBeam(tasks, slug) != geom.Slug {
			continue
		}
		stands, err := fileExists(fabricengine.WorktreePath(prime, slug))
		if err != nil {
			return nil, fmt.Errorf("read whether the pair of %s stands here: %w", slug, err)
		}
		if stands {
			beams = append(beams, slug)
		}
	}
	slices.Sort(beams)
	return beams, nil
}
