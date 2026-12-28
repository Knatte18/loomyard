// innerrun_binaryrestep.go implements the halted arm's binary re-step.
// After its Go driver hands back and exits, a deploy of a new lym re-steps the halted child once.
// The re-step lands a fix without a parent turn.

package battenshed

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

const (
	// binaryRestepFileSuffix is the suffix joined onto the producer's name for the marker of a re-stepped halt and build.
	binaryRestepFileSuffix = "-binary-restep"
	// binaryRestepCeiling caps how far the interval between two build checks backs off while nothing changes.
	binaryRestepCeiling = 30 * time.Minute
	// binaryRestepAttemptCap caps the refused or failed spawns of one halt and build before the re-step gives up.
	binaryRestepAttemptCap = 5
)

// binaryRestepFile returns the path of the binary re-step marker:
// the halt's stop key on its first line and the build label on its second.
func binaryRestepFile(scratchDir, producer string) string {
	return filepath.Join(scratchDir, producer+binaryRestepFileSuffix)
}

// restepWatch is the binary re-step's state across the checks and Calls of one producer.
// It is stored between passes, so a changed JSON name loses it for a run in flight.
type restepWatch struct {
	// Stop is the stop key of the halt last seen, and Build the on-disk build label last read for it.
	Stop  string `json:"stop"`
	Build string `json:"build"`
	// Interval is the wait between build checks; NextAt is the next due check; Attempts counts refused or failed spawns.
	Interval time.Duration `json:"interval"`
	NextAt   time.Time     `json:"next_at"`
	Attempts int           `json:"attempts"`
	// DirtyLogged is the uncommitted-path list last logged at Info for this halt and build.
	// An unchanged list logs at Debug.
	DirtyLogged []string `json:"dirty_logged"`
	// Off reports that the re-step never acts on this halt: it is not wired, or the halt is a hand-back halt.
	Off bool `json:"off"`
}

// restepStopKey identifies one halt of the child: its state, its row and the length of its history.
func restepStopKey(status shedengine.Status) string {
	return fmt.Sprintf("%s|%s|%d", status.State, status.CurrentProducer, len(status.History))
}

// binaryRestep re-steps w's halted driverless go child once per halt and build.
// It returns how the wait ends, or nil when the wait goes on.
// It acts only when every condition holds:
// the child is blocked or failed;
// its halt is not a hand-back halt;
// it has no driver strand;
// neither its run lock nor its driver lock is held;
// the on-disk build differs from the child's last step's,
// and the task pair has no uncommitted path outside the run's records;
// and the marker does not already name this halt and this build.
// A blocked or failed halt it never acts on, with the re-step unwired or a hand-back halt, is recorded as off,
// so no check of that halt is ever due.
// It spawns nothing while another machine owns the run,
// and a spawn refused as owned elsewhere pauses the run and writes no marker.
// The marker is written only after the spawn returns success, so a batten restart repeats nothing.
// A refused spawn writes no marker and is retried at the next due check, up to a cap on attempts,
// and a dirty tree is retried at the next due check too; neither fails the row.
// A check runs once per interval.
// The interval starts at the notice probe and doubles up to a ceiling while the halt and build stay the same.
// It returns to the probe on a change.
func (p *innerRunProducer) binaryRestep(ctx context.Context, w *childWait) *waitEnd {
	status := w.status
	if status.State != shedengine.StateBlocked && status.State != shedengine.StateFailed {
		return nil
	}
	stop := restepStopKey(status)
	if !p.restepOn || p.deps.HandBack(status) {
		p.restep = restepWatch{Stop: stop, Off: true}
		return nil
	}
	if p.ownedBy != "" {
		return nil
	}
	if stop != p.restep.Stop || p.restep.Off {
		p.restep = restepWatch{Stop: stop, Interval: p.noticeProbe}
	}
	now := p.deps.Now()
	if now.Before(p.restep.NextAt) {
		return nil
	}
	p.restep.NextAt = now.Add(p.restep.Interval)
	p.restep.Interval = min(2*p.restep.Interval, binaryRestepCeiling)

	strand, err := p.deps.DriverStrand(ctx)
	if err != nil {
		return p.restepSkipped(ctx, failRestepDriverStrand, err)
	}
	p.seamRecovered(failRestepDriverStrand)
	if strand != ChildDriverNone {
		return nil
	}
	atWork, err := p.driverAtWork(ctx)
	if err != nil {
		return p.restepSkipped(ctx, failRestepLocks, err)
	}
	p.seamRecovered(failRestepLocks)
	if atWork {
		return nil
	}

	build, changed, err := p.deps.ChildBuildChanged()
	if err != nil {
		return p.restepSkipped(ctx, failRestepBuild, err)
	}
	p.seamRecovered(failRestepBuild)
	if p.restep.Build != "" && build != p.restep.Build {
		p.restep.Interval = p.noticeProbe
		p.restep.NextAt = now.Add(p.restep.Interval)
		p.restep.Attempts = 0
		p.restep.DirtyLogged = nil
	}
	p.restep.Build = build
	recorded := changed && p.restepRecorded(stop, build)

	var dirty []string
	if changed && !recorded {
		if dirty, err = p.deps.ChildDirtyPaths(); err != nil {
			return p.restepSkipped(ctx, failRestepDirtyPaths, err)
		}
		p.seamRecovered(failRestepDirtyPaths)
	}
	switch binaryRestepAction(changed, recorded, len(dirty) > 0, p.restep.Attempts) {
	case restepDirtyTree:
		logAttempt(!slices.Equal(dirty, p.restep.DirtyLogged), "battenshed: not re-stepping the halted child on the new build; the task pair has uncommitted paths", "producer", p.name, "slug", p.slug, "build", build, "paths", dirty)
		p.restep.DirtyLogged = dirty
		return nil
	case restepUnchanged, restepAlreadyDone, restepSpent:
		return nil
	}

	logger.Info("battenshed: re-stepping the halted child on the new build", "producer", p.name, "slug", p.slug, "build", build, "stop", stop)
	spawnErr := p.deps.Spawn(ctx)
	logger.Info("battenshed: inner shed run wait complete", "producer", p.name, "slug", p.slug)
	if spawnErr != nil {
		if cerr := cancelErr(ctx, p.name); cerr != nil {
			return hardEnd(cerr)
		}
		if owner, owned := spawnOwnedElsewhere(spawnErr); owned {
			p.ownedElsewhere(ctx, w, owner, "")
			return nil
		}
		p.restep.Attempts++
		logger.Warn("battenshed: the halted child's re-step was refused; retrying at the next due check", "producer", p.name, "slug", p.slug, "build", build, "attempt", p.restep.Attempts, "cap", binaryRestepAttemptCap, "refused_as_not_parked", errors.Is(spawnErr, ErrChildNotParked), "refused_as_busy", errors.Is(spawnErr, ErrChildDriverBusy), "error", spawnErr)
		return nil
	}
	recordSpawnConfirmed(p.name, p.slug, p.scratchDir, SpawnConfirmedFile(p.scratchDir, p.name))
	if err := p.writeBinaryRestepMarker(stop, build); err != nil {
		return hardEnd(err)
	}
	return nil
}

// restepSkipped counts a seam failure of the re-step check, named by failure.
// The halt then goes to the usual handling, and the wait ends only when the context was cancelled.
func (p *innerRunProducer) restepSkipped(ctx context.Context, failure string, err error) *waitEnd {
	if cerr := cancelErr(ctx, p.name); cerr != nil {
		return hardEnd(cerr)
	}
	p.seamFailed(failure, err)
	return nil
}

// restepRecorded reports whether the marker already names this halt and this build.
// An unreadable marker reads as not recorded.
func (p *innerRunProducer) restepRecorded(stop, build string) bool {
	raw, err := os.ReadFile(binaryRestepFile(p.scratchDir, p.name))
	if err != nil {
		if !os.IsNotExist(err) {
			p.seamFailed(failRestepMarker, err)
			return false
		}
		p.seamRecovered(failRestepMarker)
		return false
	}
	p.seamRecovered(failRestepMarker)
	return string(raw) == stop+"\n"+build+"\n"
}

// writeBinaryRestepMarker records the halt and the build the child was re-stepped on.
func (p *innerRunProducer) writeBinaryRestepMarker(stop, build string) error {
	if err := os.MkdirAll(p.scratchDir, 0o755); err != nil {
		return fmt.Errorf("battenshed: %s: create scratch directory for binary re-step marker: %w", p.name, err)
	}
	if err := os.WriteFile(binaryRestepFile(p.scratchDir, p.name), []byte(stop+"\n"+build+"\n"), 0o644); err != nil {
		return fmt.Errorf("battenshed: %s: write binary re-step marker: %w", p.name, err)
	}
	return nil
}
