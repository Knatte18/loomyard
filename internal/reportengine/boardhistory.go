// boardhistory.go reads the board branch's history:
// per slug, the board commits at which its entry reads done and the labels it carries.

package reportengine

import (
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// olderBoardPage is the number of board commits older than the window that are listed per page while looking for labels.
const olderBoardPage = 64

// commitSpan is a run of consecutive board commits, by index into boardHistory.times, first and last included.
type commitSpan struct {
	first, last int
}

// labelSpan is a run of consecutive board commits at which an entry carries one set of labels.
type labelSpan struct {
	commitSpan
	labels []string
}

// boardHistory is the board's commit history, read only as far as the questions asked so far need.
// `times` holds the committer time of each board commit read, oldest first.
// `done` and `labels` hold, per slug, the spans of those commits at which its entry reads done,
// and the spans at which it carries one set of labels.
// Each listed commit is read at most once, oldest first,
// and its board is decoded only when it is another blob than the commit read before it held.
// `newest` is the board of the newest commit read.
// `unread` holds the listed commits not read yet, newest first.
// `before` is the commit from which older commits are still to be read, empty when none is left.
// `olderLabels` holds, for each slug asked for, the labels of its entry at the newest older commit that holds it.
// Beside that one board's entry states, its size follows the entries' changes, not the board's size.
type boardHistory struct {
	times  []time.Time
	done   map[string][]commitSpan
	labels map[string][]labelSpan

	board       BoardReader
	newest      boardStates
	unread      []gitrepo.LogCommit
	before      string
	olderLabels map[string][]string
}

// boardStates holds the entry states of one board file and the id of its contents.
// The id is empty for a commit that holds no board, and so is the zero value's, which has no entries either.
type boardStates struct {
	id      string
	entries []boardengine.EntryState
}

// listBoardHistory returns a history of the board's first-parent commits committed at or after floor,
// none of them read yet.
// With a floor, the history also lists the board in effect at floor:
// the first commit of that line older than it.
// A zero floor lists the whole history.
func listBoardHistory(board BoardReader, tip string, floor time.Time) (*boardHistory, error) {
	newestFirst, err := board.Log(tip, gitrepo.LogQuery{FirstParent: true, Since: floor})
	if err != nil {
		return nil, fmt.Errorf("reportengine: walk the board branch: %w", err)
	}
	if !floor.IsZero() {
		before := tip
		if n := len(newestFirst); n > 0 {
			before = ""
			if parents := newestFirst[n-1].Parents; len(parents) > 0 {
				before = parents[0]
			}
		}
		if before != "" {
			prior, err := board.Log(before, gitrepo.LogQuery{Limit: 1})
			if err != nil {
				return nil, fmt.Errorf("reportengine: read the board commit before %s: %w", floor.Format(time.RFC3339), err)
			}
			newestFirst = append(newestFirst, prior...)
		}
	}

	history := &boardHistory{board: board, unread: newestFirst, done: map[string][]commitSpan{}, labels: map[string][]labelSpan{}, olderLabels: map[string][]string{}}
	if n := len(newestFirst); n > 0 && len(newestFirst[n-1].Parents) > 0 {
		history.before = newestFirst[n-1].Parents[0]
	}
	return history, nil
}

// readNext reads the oldest unread commit, and reports whether there was one to read.
func (h *boardHistory) readNext() (bool, error) {
	n := len(h.unread)
	if n == 0 {
		return false, nil
	}
	commit := h.unread[n-1]
	states, err := boardStatesAt(h.board, commit.SHA, h.newest)
	if err != nil {
		return false, err
	}
	h.newest = states
	h.unread = h.unread[:n-1]
	h.add(commit.Committed, states.entries)
	return true, nil
}

// readRest reads every listed commit not read yet.
func (h *boardHistory) readRest() error {
	for {
		more, err := h.readNext()
		if err != nil || !more {
			return err
		}
	}
}

// readOlderLabels reads, for each slug in slugs, the labels of the newest older board commit holding its entry,
// and keeps only the labels.
// Older means older than every commit listed.
// A slug that no older commit holds gets no labels.
func (h *boardHistory) readOlderLabels(slugs []string) error {
	pending := map[string]bool{}
	for _, slug := range slugs {
		pending[slug] = true
	}
	var states boardStates
	for h.before != "" && len(pending) > 0 {
		page, err := h.board.Log(h.before, gitrepo.LogQuery{FirstParent: true, Limit: olderBoardPage})
		if err != nil {
			return fmt.Errorf("reportengine: walk the board branch before its window: %w", err)
		}
		for _, commit := range page {
			if states, err = boardStatesAt(h.board, commit.SHA, states); err != nil {
				return err
			}
			for _, entry := range states.entries {
				if pending[entry.Slug] {
					h.olderLabels[entry.Slug] = slices.Clone(entry.Labels)
					delete(pending, entry.Slug)
				}
			}
			if len(pending) == 0 {
				return nil
			}
		}
		h.before = ""
		if parents := page[len(page)-1].Parents; len(parents) > 0 {
			h.before = parents[0]
		}
	}
	return nil
}

// boardStatesAt returns the board at a board commit.
// It has no entries when the commit holds no board or one that does not parse.
// It returns known, unread, when the commit's board has known's contents.
func boardStatesAt(board BoardReader, sha string, known boardStates) (boardStates, error) {
	id, err := board.FileIDAtRevision(sha, boardengine.BoardFileRel())
	if errors.Is(err, gitrepo.ErrPathNotAtRevision) {
		return boardStates{}, nil
	}
	if err != nil {
		return boardStates{}, fmt.Errorf("reportengine: look up the board at %s: %w", sha, err)
	}
	if id == known.id {
		return known, nil
	}
	data, _, err := boardFileAt(board, sha)
	if err != nil {
		return boardStates{}, err
	}
	entries, err := boardengine.ParseEntryStates(data)
	if err != nil {
		return boardStates{id: id}, nil
	}
	return boardStates{id: id, entries: entries}, nil
}

// boardFileAt returns the board file's bytes at a board commit, and reports whether the commit holds a board.
func boardFileAt(board Reader, sha string) (data []byte, found bool, err error) {
	data, err = board.FileAtRevision(sha, boardengine.BoardFileRel())
	switch {
	case errors.Is(err, gitrepo.ErrPathNotAtRevision):
		return nil, false, nil
	case err != nil:
		return nil, false, fmt.Errorf("reportengine: read the board at %s: %w", sha, err)
	}
	return data, true, nil
}

// add appends the board commit committed at committed, holding tasks, as the newest commit read.
// A slug's first entry on the board gives its labels, and any of its entries reading done marks it done.
func (h *boardHistory) add(committed time.Time, tasks []boardengine.EntryState) {
	index := len(h.times)
	h.times = append(h.times, committed)
	labelled := map[string]bool{}
	done := map[string]bool{}
	for _, task := range tasks {
		if task.Status != nil && *task.Status == boardStatusDone && !done[task.Slug] {
			done[task.Slug] = true
			h.done[task.Slug] = extendSpans(h.done[task.Slug], index)
		}
		if labelled[task.Slug] {
			continue
		}
		labelled[task.Slug] = true
		spans := h.labels[task.Slug]
		if n := len(spans); n > 0 && spans[n-1].last == index-1 && slices.Equal(spans[n-1].labels, task.Labels) {
			spans[n-1].last = index
			continue
		}
		h.labels[task.Slug] = append(spans, labelSpan{commitSpan: commitSpan{first: index, last: index}, labels: slices.Clone(task.Labels)})
	}
}

// extendSpans returns spans with the commit at index included,
// and merges it into the newest span when index directly follows that span.
func extendSpans(spans []commitSpan, index int) []commitSpan {
	if n := len(spans); n > 0 && spans[n-1].last == index-1 {
		spans[n-1].last = index
		return spans
	}
	return append(spans, commitSpan{first: index, last: index})
}

// doneAfter returns the time of the first board commit after open at which slug's entry reads done,
// and reports whether there is one.
// Commits not read yet are read only until that commit is found.
func (h *boardHistory) doneAfter(slug string, open time.Time) (time.Time, bool, error) {
	for _, span := range h.done[slug] {
		for k := span.first; k <= span.last; k++ {
			if h.times[k].After(open) {
				return h.times[k], true, nil
			}
		}
	}
	for {
		more, err := h.readNext()
		if err != nil || !more {
			return time.Time{}, false, err
		}
		newest := len(h.times) - 1
		spans := h.done[slug]
		if n := len(spans); n > 0 && spans[n-1].last == newest && h.times[newest].After(open) {
			return h.times[newest], true, nil
		}
	}
}

// labelsAt returns the labels of slug's entry in the newest commit read at or before at that holds it,
// and reports whether it found any.
// When no such commit holds the slug, it falls back to the labels found in older commits, if any.
// Every listed commit must be read first, as unread commits are not considered.
func (h *boardHistory) labelsAt(slug string, at time.Time) ([]string, bool) {
	spans := h.labels[slug]
	for s := len(spans) - 1; s >= 0; s-- {
		for k := spans[s].last; k >= spans[s].first; k-- {
			if !h.times[k].After(at) {
				return spans[s].labels, true
			}
		}
	}
	labels, found := h.olderLabels[slug]
	return labels, found
}
