// orphan.go notices the orphan pairs that stand idle, those that no board entry or batten record names.
// It keeps the record of sights and notices that decides when an idle one is torn down.

package dobbyengine

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// OrphanGrace is how long an orphan pair must stand idle before the dobby tears it down.
// Its notice goes out at half the grace, and the pair stands at least the other half after it.
const OrphanGrace = 24 * time.Hour

// OrphanView is what the dobby reads of one orphan pair.
type OrphanView struct {
	Slug string
	// LastCommit is the newer commit time of the tips of the pair's code and records branches.
	LastCommit time.Time
	// ProcessLive reports whether a process registered under the pair's slug lives.
	ProcessLive bool
}

// OrphanSights is the machine-local record of the orphan pairs the dobby has seen, by slug.
// It holds when each pair was first seen, noticed and last found live.
type OrphanSights struct {
	// Seen holds when each pair was first seen as an orphan.
	Seen map[string]time.Time `json:"seen,omitempty"`
	// Noticed holds when the notice of each pair posted; a pair without one is absent.
	// The key is always written: a record without it comes from a build that noticed each pair at its first sight.
	Noticed map[string]time.Time `json:"noticed"`
	// LastLive holds the last reading that found a live process of each pair; a pair without one is absent.
	LastLive map[string]time.Time `json:"last_live,omitempty"`
}

// fillAbsent makes every map of the record writable.
// Each pair of a record without the noticed key counts as noticed at its first sight.
func (s *OrphanSights) fillAbsent() {
	if s.Seen == nil {
		s.Seen = map[string]time.Time{}
	}
	if s.Noticed == nil {
		s.Noticed = maps.Clone(s.Seen)
	}
	if s.LastLive == nil {
		s.LastLive = map[string]time.Time{}
	}
}

// observe takes the reading orphans, made at now, into the record.
// A new pair gets its first sight, a pair with a live process its last live time, and a pair not listed is forgotten.
func (s *OrphanSights) observe(orphans []OrphanView, now time.Time) {
	listed := make(map[string]bool, len(orphans))
	for _, orphan := range orphans {
		listed[orphan.Slug] = true
		if _, known := s.Seen[orphan.Slug]; !known {
			s.Seen[orphan.Slug] = now
		}
		if orphan.ProcessLive {
			s.LastLive[orphan.Slug] = now
		}
	}
	for slug := range s.Seen {
		if !listed[slug] {
			s.forget(slug)
		}
	}
}

// forget removes every time of slug from the record.
func (s *OrphanSights) forget(slug string) {
	delete(s.Seen, slug)
	delete(s.Noticed, slug)
	delete(s.LastLive, slug)
}

// idleSince returns when orphan was last in use:
// the latest of its first sight, its last commit and its last live process.
func (s *OrphanSights) idleSince(orphan OrphanView) time.Time {
	return latest(s.Seen[orphan.Slug], orphan.LastCommit, s.LastLive[orphan.Slug])
}

// earliestTeardown returns when orphan, noticed at noticedAt, may be torn down if it stays idle.
func (s *OrphanSights) earliestTeardown(orphan OrphanView, noticedAt time.Time) time.Time {
	return latest(s.idleSince(orphan).Add(OrphanGrace), noticedAt.Add(OrphanGrace/2))
}

// owedNotice returns the pairs of orphans that have no notice yet and have stood idle for half the grace at now.
func (s *OrphanSights) owedNotice(orphans []OrphanView, now time.Time) []OrphanView {
	var owed []OrphanView
	for _, orphan := range orphans {
		_, noticed := s.Noticed[orphan.Slug]
		if !noticed && !orphan.ProcessLive && now.Sub(s.idleSince(orphan)) >= OrphanGrace/2 {
			owed = append(owed, orphan)
		}
	}
	return owed
}

// due returns the slugs of the pairs of orphans whose teardown is due at now.
func (s *OrphanSights) due(orphans []OrphanView, now time.Time) []string {
	var due []string
	for _, orphan := range orphans {
		noticedAt, noticed := s.Noticed[orphan.Slug]
		if noticed && !orphan.ProcessLive && !now.Before(s.earliestTeardown(orphan, noticedAt)) {
			due = append(due, orphan.Slug)
		}
	}
	return due
}

// latest returns the latest of times.
func latest(times ...time.Time) time.Time {
	return slices.MaxFunc(times, time.Time.Compare)
}

// updateOrphanSights applies mutate to the record of orphan pairs at path under its lock, with every map writable.
// It keeps the keys it does not declare.
func updateOrphanSights(path string, mutate func(*OrphanSights)) error {
	return state.UpdateJSON(path, lockPath(path), func(current OrphanSights, _ bool) (OrphanSights, error) {
		current.fillAbsent()
		mutate(&current)
		return current, nil
	})
}

// dueOrphans returns the orphan pairs whose teardown is due.
// A reading of the orphans is made on a probe tick, and the last reading's answer stands between probe ticks.
// The pairs that have stood idle for half the orphan grace share one notice.
// A noticed pair is due once it has stood idle for the whole grace and half of it has passed since the notice,
// so no pair is due before a notice of it.
// A nil Deps.Orphans or an empty Deps.OrphanRecord notices nothing.
func (d *daemon) dueOrphans(ctx context.Context, now time.Time) []string {
	if d.deps.Orphans == nil || d.deps.OrphanRecord == "" {
		return nil
	}
	if d.orphansRead && !d.probeDue {
		return d.orphansDue
	}
	orphans, err := d.deps.Orphans()
	if err != nil {
		d.orphanFailures.Fail("dobbyengine: the orphan pairs are unreadable; the last reading stands", "worktree", d.geom.WorktreeName, "error", err)
		return d.orphansDue
	}
	// The sights are written before the post, so a record that cannot be written mails nothing.
	var sights OrphanSights
	err = updateOrphanSights(d.deps.OrphanRecord, func(s *OrphanSights) {
		s.observe(orphans, now)
		sights = *s
	})
	if err != nil {
		d.failOrphanRecord(err)
		return d.orphansDue
	}
	owed := sights.owedNotice(orphans, now)
	noticeErr := d.postOrphanNotice(ctx, &sights, owed, now)
	if noticeErr == nil && len(owed) > 0 {
		err = updateOrphanSights(d.deps.OrphanRecord, func(s *OrphanSights) {
			for _, orphan := range owed {
				if _, seen := s.Seen[orphan.Slug]; seen {
					s.Noticed[orphan.Slug] = now
				}
			}
			sights = *s
		})
		if err != nil {
			d.failOrphanRecord(err)
			return d.orphansDue
		}
	}
	if noticeErr != nil {
		d.orphanFailures.Fail("dobbyengine: the orphan notice was not posted; the next probe tick posts it again", "worktree", d.geom.WorktreeName, "error", noticeErr)
	} else {
		d.orphanFailures.Recover("dobbyengine: the orphan pairs read again", "worktree", d.geom.WorktreeName)
	}
	d.orphansRead = true
	d.orphansDue = sights.due(orphans, now)
	return d.orphansDue
}

// failOrphanRecord logs err, a failed update of the record of orphan pairs, once per failure episode.
func (d *daemon) failOrphanRecord(err error) {
	d.orphanFailures.Fail("dobbyengine: the record of orphan pairs could not be updated; the last reading stands", "worktree", d.geom.WorktreeName, "error", err)
}

// postOrphanNotice posts one notice of the pairs owed at now, a line for each with its earliest teardown by sights.
// No pair owed, or a nil Deps.Notice, posts nothing.
func (d *daemon) postOrphanNotice(ctx context.Context, sights *OrphanSights, owed []OrphanView, now time.Time) error {
	if d.deps.Notice == nil || len(owed) == 0 {
		return nil
	}
	var notice strings.Builder
	fmt.Fprintf(&notice, "%s: orphan pairs stand idle: no board entry or batten record names them; "+
		"the dobby tears each down at its time below or later, its commits kept under tags, "+
		"once it has gone %.0f hours without a commit or a live process; "+
		"way forward: put a pair on the board to keep it, or run `lym fabric remove <slug>` to remove it now",
		d.geom.WorktreeName, OrphanGrace.Hours())
	for _, orphan := range owed {
		fmt.Fprintf(&notice, "\n%s: %s", orphan.Slug, sights.earliestTeardown(orphan, now).UTC().Format(time.RFC3339))
	}
	return d.deps.Notice(ctx, notice.String())
}

// dropOrphanSight removes slug from the record of orphan pairs once its pair is torn down.
// The slug also leaves the due pairs.
func (d *daemon) dropOrphanSight(slug string) {
	if d.deps.OrphanRecord == "" {
		return
	}
	err := updateOrphanSights(d.deps.OrphanRecord, func(s *OrphanSights) { s.forget(slug) })
	if err != nil {
		logger.Warn("dobbyengine: a removed orphan could not leave the record of orphan pairs", "slug", slug, "error", err)
	}
	d.orphansDue = slices.DeleteFunc(d.orphansDue, func(due string) bool { return due == slug })
}
