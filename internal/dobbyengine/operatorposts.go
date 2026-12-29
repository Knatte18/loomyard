// operatorposts.go records the knock-offs other senders post to the hub's Slack program, such as a held line.
// Each gets wait reminders, as the dobby's own knock-off posts do, until the event that settles it.

package dobbyengine

import (
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

// relayScanPersistAfter is the longest the recorded scan time stands still while scans read no post.
const relayScanPersistAfter = time.Hour

// RelayPost is one post to the hub's Slack program, from a sender other than a dobby, as creel's log shows it.
type RelayPost struct {
	// Subject is the post's first line.
	Subject string
	// At is when creel stored the post.
	At time.Time
}

// OperatorPost is a knock-off another sender posted to the hub's Slack program about a run the dobby lists.
// It is keyed by its header: the kind phrase, the run's slug and, for a halt, the key.
type OperatorPost struct {
	// Kind is the header's kind phrase, the earlier knock-off phrase read as the current one.
	Kind string `json:"kind"`
	// Key is the halt's key a knock-off names, empty for none.
	Key string `json:"key,omitempty"`
	// At is when creel stored the post.
	At time.Time `json:"at"`
	// Place is where the run stood once the dobby first read it after the post, empty before that.
	// A post of any kind but held ends once the run stands elsewhere.
	Place string `json:"place,omitempty"`
}

// sameOperatorPost reports whether two posts carry the same header and post time and stand at the same place.
func sameOperatorPost(a, b OperatorPost) bool {
	return a.Kind == b.Kind && a.Key == b.Key && a.At.Equal(b.At) && a.Place == b.Place
}

// trackOperatorPosts returns the operator posts that stand after this check, by slug.
// It records each knock-off posted to the hub's Slack program since the recorded scan time about a listed run.
// A post whose header and run the record already holds is recorded once.
// It drops each recorded post whose end event came:
// a held post's once no pause covers its run, and any other's once its run stands elsewhere.
// A run no longer listed ends its posts.
// No post made before the dobby first scanned is recorded.
// A scan or a reading that fails keeps what is recorded, logged once per episode.
func (d *daemon) trackOperatorPosts(now time.Time, current State) map[string][]OperatorPost {
	recorded := map[string][]OperatorPost{}
	for slug, run := range current.Runs {
		if len(run.OperatorPosts) > 0 {
			recorded[slug] = run.OperatorPosts
		}
	}
	seams := d.deps.WaitReminders
	if seams.RelayPosts == nil {
		return recorded
	}
	listed := map[string]RunView{}
	for _, run := range d.knownRuns() {
		listed[run.Slug] = run
	}
	posts := map[string][]OperatorPost{}
	for slug, open := range recorded {
		posts[slug] = slices.Clone(open)
	}
	scanAt, read := current.RelayScanAt, 0
	if scanAt.IsZero() {
		scanAt = now
	} else if scanned, err := seams.RelayPosts(scanAt); err != nil {
		d.waitFailures.Fail("|relay-posts", "dobbyengine: the posts to the Slack program are unreadable; no operator post is recorded", "error", err)
	} else {
		d.waitFailures.Recover("|relay-posts", "dobbyengine: the posts to the Slack program read again")
		read = len(scanned)
		for _, post := range scanned {
			addOperatorPost(posts, listed, post)
		}
		scanAt = now
	}
	for slug, open := range posts {
		run, isListed := listed[slug]
		if !isListed {
			delete(posts, slug)
			continue
		}
		var standing []OperatorPost
		var readErr error
		for _, post := range open {
			ended, err := d.operatorPostEnded(run, &post)
			if err != nil && readErr == nil {
				readErr = err
			}
			if err != nil || !ended {
				standing = append(standing, post)
			}
		}
		if readErr != nil {
			d.waitFailures.Fail(slug+"|operator-post", "dobbyengine: the run is unreadable; its operator posts stand as recorded", "slug", slug, "error", readErr)
		} else {
			d.waitFailures.Recover(slug+"|operator-post", "dobbyengine: the run reads again for its operator posts", "slug", slug)
		}
		if len(standing) == 0 {
			delete(posts, slug)
			continue
		}
		posts[slug] = standing
	}
	changed := !maps.EqualFunc(recorded, posts, func(a, b []OperatorPost) bool { return slices.EqualFunc(a, b, sameOperatorPost) })
	if changed || read > 0 || current.RelayScanAt.IsZero() || now.Sub(current.RelayScanAt) >= relayScanPersistAfter {
		d.saveOperatorPosts(scanAt, recorded, posts)
	}
	return posts
}

// addOperatorPost adds post to posts when its subject opens with a knock-off header about a run of listed.
// It adds nothing when posts holds a post of the same header for that run.
func addOperatorPost(posts map[string][]OperatorPost, listed map[string]RunView, post RelayPost) {
	header, ok := creelengine.ParseKnockOffHeader(post.Subject)
	if !ok {
		return
	}
	if _, isListed := listed[header.Slug]; !isListed {
		return
	}
	kind := header.Kind
	if header.IsKnockOff() {
		kind = creelengine.KnockOffPhrase
	}
	if slices.ContainsFunc(posts[header.Slug], func(held OperatorPost) bool { return held.Kind == kind && held.Key == header.Key }) {
		return
	}
	posts[header.Slug] = append(posts[header.Slug], OperatorPost{Kind: kind, Key: header.Key, At: post.At})
}

// operatorPostEnded reports whether the end event of post, about the listed run, came.
// A held post ends once no pause covers the run.
// Any other post ends once the run stands at another place than the one recorded;
// a post with no place recorded takes the run's current one and stands.
func (d *daemon) operatorPostEnded(run RunView, post *OperatorPost) (bool, error) {
	if post.Kind == creelengine.HeldPhrase {
		pause, err := d.deps.RunNotices.Pause(run.Slug)
		if err != nil {
			return false, err
		}
		return !pause.Covered, nil
	}
	place, err := d.runPlace(run)
	if err != nil {
		return false, err
	}
	if post.Place == "" {
		post.Place = place
		return false, nil
	}
	return place != post.Place, nil
}

// runPlace returns where the listed run stands: its child's stop or row visit, or batten's own row visit without a child.
func (d *daemon) runPlace(run RunView) (string, error) {
	child, found, err := d.deps.RunNotices.ReadChild(run.Slug)
	if err != nil {
		return "", err
	}
	if found {
		return stallPlace(child), nil
	}
	return fmt.Sprintf("batten-%s-%d-%d", run.Producer, run.HistoryLen, run.LastRepeats), nil
}

// saveOperatorPosts writes scanAt and the operator posts of each run that recorded or posts holds.
// A write failure is a Warn: a lost record costs at most a post recorded again or a reminder too many.
func (d *daemon) saveOperatorPosts(scanAt time.Time, recorded, posts map[string][]OperatorPost) {
	err := UpdateState(d.geom.StatePath, func(s *State) error {
		s.RelayScanAt = scanAt
		if s.Runs == nil {
			s.Runs = map[string]RunState{}
		}
		slugs := slices.Collect(maps.Keys(recorded))
		for slug := range posts {
			if _, held := recorded[slug]; !held {
				slugs = append(slugs, slug)
			}
		}
		for _, slug := range slugs {
			run := s.Runs[slug]
			run.OperatorPosts = posts[slug]
			s.Runs[slug] = run
		}
		return nil
	})
	if err != nil {
		logger.Warn("dobbyengine: the operator posts could not be recorded", "error", err)
	}
}

// OpenKnockOffs lists the knock-offs the state record holds open:
// the dobby's own knock-off posts, of its runs and of its goal projects, and the operator posts of other senders.
func OpenKnockOffs(current State) []slackengine.OpenKnockOff {
	var open []slackengine.OpenKnockOff
	for _, slug := range slices.Sorted(maps.Keys(current.Runs)) {
		run := current.Runs[slug]
		for _, post := range run.KnockOff.Posts {
			open = append(open, slackengine.OpenKnockOff{Kind: creelengine.KnockOffPhrase, Slug: slug, Key: post.Key, Posted: post.At})
		}
		for _, post := range run.OperatorPosts {
			open = append(open, slackengine.OpenKnockOff{Kind: post.Kind, Slug: slug, Key: post.Key, Posted: post.At})
		}
	}
	for _, project := range slices.Sorted(maps.Keys(current.OperatorHolds)) {
		steps := current.OperatorHolds[project]
		for _, step := range slices.Sorted(maps.Keys(steps)) {
			if steps[step].Slack {
				open = append(open, slackengine.OpenKnockOff{Kind: creelengine.KnockOffPhrase, Slug: project, Key: step, Posted: steps[step].At})
			}
		}
	}
	return open
}
