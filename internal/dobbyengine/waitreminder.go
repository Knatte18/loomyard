// waitreminder.go keeps the start of each child's wait on the operator in the state record.
// While the operator is away, it posts one reminder line per interval to the hub's Slack program
// for each wait and each knock-off the state record holds open, the dobby's own and other senders'.

package dobbyengine

import (
	"context"
	"maps"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

// waitCheckInterval is the shortest gap between two checks of the waits.
const waitCheckInterval = time.Minute

// WaitReminderDeps holds the seams the wait reminders read, apart from the child and pause reads.
// A nil Post, or a nil child read, keeps no wait and sends no reminder.
type WaitReminderDeps struct {
	// Rows are the child rows that wait on the operator alone.
	Rows []string
	// NoteRows maps each child row that waits on a step at the machine to the words that tell the operator the step.
	NoteRows map[string]string
	// FileNote files a user note on the board, and CloseNote closes one.
	// A nil one of them files no note of a row.
	FileNote  func(ctx context.Context, note UserNote) error
	CloseNote func(ctx context.Context, slug string) error
	// LatestResume reads when the latest resumed pause entry covering slug resumed, zero when the record holds none.
	LatestResume func(slug string) (time.Time, error)
	// Away reports whether the operator is away from the orch this dobby serves.
	Away func() (bool, error)
	// Interval reads the reminder interval.
	Interval func() (time.Duration, error)
	// Post leaves one line for the hub's Slack program.
	Post func(ctx context.Context, line string) error
	// RelayPosts reads the posts to the hub's Slack program stored at or after since, oldest first.
	// It leaves out every dobby's posts, which each dobby records itself.
	// A nil RelayPosts records no knock-off of another sender.
	RelayPosts func(since time.Time) ([]RelayPost, error)
}

// OperatorWaitState is one child's wait on the operator, kept in the run's entry of the state record so a restarted dobby keeps its start.
// The zero value means the child is in no wait.
type OperatorWaitState struct {
	// Row is the row the child waits at.
	Row string `json:"row,omitempty"`
	// Since is when the wait started.
	Since time.Time `json:"since,omitzero"`
}

// waitReminders checks the waits at most once per waitCheckInterval.
// It updates each wait, away or not, then reminds of the ones due.
// A failure is logged once per episode and never fails the tick.
func (d *daemon) waitReminders(ctx context.Context, now time.Time) {
	if d.deps.WaitReminders.Post == nil || d.deps.RunNotices.ReadChild == nil {
		return
	}
	if !waitCheckDue(now, d.lastWaitCheck) {
		return
	}
	d.lastWaitCheck = now
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		d.waitFailures.Fail("|state", "dobbyengine: the state record is unreadable; no wait check this minute", "error", err)
		return
	}
	d.waitFailures.Recover("|state", "dobbyengine: the state record reads again for the wait check")
	waits, unread := d.readWaits(now, current.Runs)
	d.recordWaits(current.Runs, waits, unread)
	d.rowNotes(ctx, current.RowNotes)
	operatorPosts := d.trackOperatorPosts(now, current)
	d.remindOfWaits(ctx, now, waits, openKnockOffs(current, operatorPosts))
}

// openKnockOff is one open knock-off: its header's kind and key, and when it was posted.
type openKnockOff struct {
	kind, key string
	at        time.Time
}

// openKnockOffs returns the knock-offs open by slug:
// the dobby's own posts that recorded holds of its runs and of its goal projects, and operatorPosts.
func openKnockOffs(recorded State, operatorPosts map[string][]OperatorPost) map[string][]openKnockOff {
	open := map[string][]openKnockOff{}
	for slug, run := range recorded.Runs {
		for _, post := range run.KnockOff.Posts {
			open[slug] = append(open[slug], openKnockOff{kind: creelengine.KnockOffPhrase, key: post.Key, at: post.At})
		}
	}
	for project, steps := range recorded.OperatorHolds {
		for _, step := range slices.Sorted(maps.Keys(steps)) {
			if told := steps[step]; told.Slack {
				open[project] = append(open[project], openKnockOff{kind: creelengine.KnockOffPhrase, key: step, at: told.At})
			}
		}
	}
	for slug, posts := range operatorPosts {
		for _, post := range posts {
			open[slug] = append(open[slug], openKnockOff{kind: post.Kind, key: post.Key, at: post.At})
		}
	}
	return open
}

// postReminderKey returns the key of an open knock-off's last reminder: its slug, kind and key.
func postReminderKey(slug string, knockOff openKnockOff) string {
	return slug + "|" + knockOff.kind + "|" + knockOff.key
}

// readWaits returns the wait of each run whose batten state is running with no cancel under way, by slug.
// A cancel under way is an unfinished cancel intent, or a cancel lock another process holds.
// It also returns the slugs whose reading failed, which stand as recorded and get no reminder.
// A run whose records do not read is among them.
// A run in no wait has no key in the waits.
func (d *daemon) readWaits(now time.Time, recorded map[string]RunState) (waits map[string]OperatorWaitState, unread map[string]bool) {
	waits, unread = map[string]OperatorWaitState{}, map[string]bool{}
	for _, run := range d.unreadRuns {
		unread[run.Slug] = true
	}
	for _, run := range d.runs {
		if run.State != runStateRunning || run.CancelMarker {
			continue
		}
		wait, err := d.readWait(now, run.Slug, recorded[run.Slug].OperatorWait)
		if err != nil {
			d.waitFailures.Fail(run.Slug, "dobbyengine: the wait of the run is unreadable; it stands as recorded", "slug", run.Slug, "error", err)
			unread[run.Slug] = true
			continue
		}
		d.waitFailures.Recover(run.Slug, "dobbyengine: the wait of the run reads again", "slug", run.Slug)
		if wait != (OperatorWaitState{}) {
			waits[run.Slug] = wait
		}
	}
	return waits, unread
}

// readWait returns the wait of the child of slug at now, given the one recorded:
// zero unless the child runs at a reminded row with no pause covering it.
// A wait starts at the first such reading of its row.
// A later resume of a pause covering the child moves its start to that resume,
// so a pause and resume no check saw restarts it too.
func (d *daemon) readWait(now time.Time, slug string, recorded OperatorWaitState) (OperatorWaitState, error) {
	child, found, err := d.deps.RunNotices.ReadChild(slug)
	if err != nil {
		return OperatorWaitState{}, err
	}
	if !found || child.State != childStateRunning || !slices.Contains(d.deps.WaitReminders.Rows, child.CurrentProducer) {
		return OperatorWaitState{}, nil
	}
	pause, err := d.deps.RunNotices.Pause(slug)
	if err != nil {
		return OperatorWaitState{}, err
	}
	if pause.Covered {
		return OperatorWaitState{}, nil
	}
	resumed, err := d.deps.WaitReminders.LatestResume(slug)
	if err != nil {
		return OperatorWaitState{}, err
	}
	wait := recorded
	if wait.Row != child.CurrentProducer {
		wait = OperatorWaitState{Row: child.CurrentProducer, Since: now}
	}
	if resumed.After(wait.Since) {
		wait.Since = resumed
	}
	return wait, nil
}

// recordWaits writes every wait that differs from the record's and clears the wait of each recorded run in none.
// It also forgets the last reminder of every wait that ended.
// The slugs in unread stay as they are.
// A write failure is a Warn: a lost start only delays a reminder.
func (d *daemon) recordWaits(recorded map[string]RunState, waits map[string]OperatorWaitState, unread map[string]bool) {
	changes := map[string]OperatorWaitState{}
	for slug, run := range recorded {
		if !unread[slug] && waits[slug] != run.OperatorWait {
			changes[slug] = waits[slug]
		}
	}
	for slug, wait := range waits {
		if _, known := recorded[slug]; !known {
			changes[slug] = wait
		}
	}
	maps.DeleteFunc(d.lastReminders, func(slug string, _ time.Time) bool {
		_, waiting := waits[slug]
		return !waiting && !unread[slug]
	})
	if len(changes) == 0 {
		return
	}
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		if s.Runs == nil {
			s.Runs = map[string]RunState{}
		}
		for slug, wait := range changes {
			run := s.Runs[slug]
			run.OperatorWait = wait
			s.Runs[slug] = run
		}
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the waits could not be recorded", "error", err)
	}
}

// remindOfWaits posts one line for each wait at least an interval old while the operator is away.
// It also posts one for each knock-off of posts at least an interval old.
// A wait or knock-off is reminded of only if it has no reminder or its last reminder is an interval old.
// An operator who is present forgets every last reminder, so the next away reminds at once of a wait past the interval.
// A post that fails is logged at Warn and tried at the next check.
func (d *daemon) remindOfWaits(ctx context.Context, now time.Time, waits map[string]OperatorWaitState, posts map[string][]openKnockOff) {
	seams := d.deps.WaitReminders
	maps.DeleteFunc(d.lastPostReminders, func(key string, _ time.Time) bool {
		for slug, open := range posts {
			if slices.ContainsFunc(open, func(knockOff openKnockOff) bool { return postReminderKey(slug, knockOff) == key }) {
				return false
			}
		}
		return true
	})
	away, err := seams.Away()
	if err != nil {
		d.waitFailures.Fail("|away", "dobbyengine: the away state is unreadable; no wait reminder", "error", err)
		return
	}
	d.waitFailures.Recover("|away", "dobbyengine: the away state reads again")
	if !away {
		clear(d.lastReminders)
		clear(d.lastPostReminders)
		return
	}
	if len(waits) == 0 && len(posts) == 0 {
		return
	}
	interval, err := seams.Interval()
	if err != nil {
		d.waitFailures.Fail("|interval", "dobbyengine: the reminder interval is unreadable; no wait reminder", "error", err)
		return
	}
	d.waitFailures.Recover("|interval", "dobbyengine: the reminder interval reads again")
	for _, slug := range waitRemindersDue(now, interval, waits, d.lastReminders) {
		wait := waits[slug]
		line := slackengine.FormatWaitReminder(slug, wait.Row, now.Sub(wait.Since))
		if err := seams.Post(ctx, line); err != nil {
			logger.Warn("dobbyengine: a wait reminder was not posted; the next check tries again", "slug", slug, "row", wait.Row, "error", err)
			continue
		}
		if d.lastReminders == nil {
			d.lastReminders = map[string]time.Time{}
		}
		d.lastReminders[slug] = now
	}
	d.remindOfKnockOffs(ctx, now, posts, interval)
}

// remindOfKnockOffs posts one line for each open knock-off at least an interval old.
// A knock-off whose last reminder is less than an interval old is skipped.
// The line names the knock-off's kind and key and carries no prefix that gets the operator mentioned.
// A post that fails is logged at Warn and tried at the next check.
func (d *daemon) remindOfKnockOffs(ctx context.Context, now time.Time, posts map[string][]openKnockOff, interval time.Duration) {
	due := knockOffRemindersDue(now, interval, posts, d.lastPostReminders)
	for _, slug := range slices.Sorted(maps.Keys(posts)) {
		for _, post := range posts[slug] {
			key := postReminderKey(slug, post)
			// Two knock-offs may share a key, and only one old enough is reminded.
			if !slices.Contains(due, key) || now.Sub(post.at) < interval {
				continue
			}
			line := slackengine.FormatKnockOffReminder(slug, post.kind, post.key, now.Sub(post.at))
			if err := d.deps.WaitReminders.Post(ctx, line); err != nil {
				logger.Warn("dobbyengine: a knock-off reminder was not posted; the next check tries again", "slug", slug, "kind", post.kind, "key", post.key, "error", err)
				continue
			}
			if d.lastPostReminders == nil {
				d.lastPostReminders = map[string]time.Time{}
			}
			d.lastPostReminders[key] = now
			due = slices.DeleteFunc(due, func(posted string) bool { return posted == key })
		}
	}
}
