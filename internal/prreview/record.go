// record.go holds the hub's machine-local review-pair record.
// It also holds the read of which recorded pairs still serve an open pull request.

package prreview

import (
	"context"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/state"
)

// recordFileName is the review-pair record's file name in its directory.
const recordFileName = "pairs.json"

// RecordPath returns the review-pair record of the hub at hubPath.
// It sits under the hub's never-tracked directory, so a pair's removal does not take it.
func RecordPath(hubPath string) string {
	return filepath.Join(fabriclayout.HubScratchDir(hubPath), lymdirs.ReviewPairDirName, recordFileName)
}

// recordLockPath is the lock the record is read and written under.
func recordLockPath(hubPath string) string {
	return RecordPath(hubPath) + ".lock"
}

// Pair is the pull request one review pair serves.
type Pair struct {
	Number int    `json:"number"`
	Branch string `json:"branch"`
	URL    string `json:"url,omitempty"`
}

// Record is the hub's review pairs by slug.
type Record struct {
	Pairs map[string]Pair `json:"pairs,omitempty"`
}

// ReadRecord reads the review-pair record of the hub at hubPath; an absent record has no pairs.
func ReadRecord(hubPath string) (Record, error) {
	rec, _, err := state.ReadJSON[Record](RecordPath(hubPath), recordLockPath(hubPath))
	return rec, err
}

// forgetPair drops slug's entry from the record of prime's hub.
func forgetPair(prime *lymcwd.Location, slug string) error {
	return state.UpdateJSON(RecordPath(prime.HubPath), recordLockPath(prime.HubPath), func(rec Record, _ bool) (Record, error) {
		delete(rec.Pairs, slug)
		return rec, nil
	})
}

// RecordPair records slug's pair as serving pair in the record of prime's hub.
// It drops every other entry whose pair no longer stands.
func RecordPair(prime *lymcwd.Location, slug string, pair Pair) error {
	return state.UpdateJSON(RecordPath(prime.HubPath), recordLockPath(prime.HubPath), func(rec Record, _ bool) (Record, error) {
		for recorded := range rec.Pairs {
			if _, err := os.Stat(fabricengine.WorktreePath(prime, recorded)); os.IsNotExist(err) {
				delete(rec.Pairs, recorded)
			}
		}
		if rec.Pairs == nil {
			rec.Pairs = map[string]Pair{}
		}
		rec.Pairs[slug] = pair
		return rec, nil
	})
}

// unreadableHeads keeps one failure episode per review pair whose pull request does not read, keyed by slug,
// so a lasting failure logs one Warn and not one line per dobby probe tick.
var unreadableHeads logger.EpisodeSet

// OpenReviews returns the slugs of the review pairs rec names whose pull request GitHub does not report closed or merged.
// heads is opened only when rec names a pair, so a hub with none makes no GitHub call.
// A failed open or read counts the pull requests it leaves unread as open, so no pair is torn down on a failed read.
// The whole pass shares one headReadTimeout, and a pull request left unread when it ends counts as open.
// Each failure is logged once per episode.
func OpenReviews(ctx context.Context, rec Record, heads func() (HeadReader, error)) map[string]bool {
	open := map[string]bool{}
	if len(rec.Pairs) == 0 {
		return open
	}
	ctx, cancel := context.WithTimeout(ctx, headReadTimeout)
	defer cancel()
	reader, openErr := heads()
	for slug, pair := range rec.Pairs {
		var head Head
		err := openErr
		if err == nil {
			err = ctx.Err()
		}
		if err == nil {
			head, err = reader.Head(ctx, pair.Number)
		}
		if err != nil {
			open[slug] = true
			unreadableHeads.Fail(slug, "prreview: the review pair's pull request cannot be read, so the pair is kept", "slug", slug, "number", pair.Number, "error", err)
			continue
		}
		unreadableHeads.Recover(slug, "prreview: the review pair's pull request reads again", "slug", slug, "number", pair.Number)
		if head.State == StateOpen {
			open[slug] = true
		}
	}
	return open
}
