// closedmentions.go finds the open entries whose body still names an entry that a write closes.
// Such a body may go on asking for an answer the closed entry already holds.

package boardengine

// ClosedMention is one entry a write closed that the body of an open entry still names.
type ClosedMention struct {
	// Closed is the slug of the closed entry.
	Closed string
	// NamedBy are the slugs of the open entries whose body names it, in board order, and never empty.
	NamedBy []string
}

// isClosed reports whether t is done or given up for good.
func isClosed(t Task) bool {
	return isDone(t) || statusText(t.Status) == StatusAbandoned
}

// closedMentions returns the mentions of each entry one write closed, in the order of before.
// before holds the entries as loaded and after the entries as the write left them.
// An entry is closed when it was open before and is done, abandoned or gone after.
func closedMentions(before, after []Task) []ClosedMention {
	left := tasksBySlug(after)
	var mentions []ClosedMention
	for _, prior := range before {
		if entry, held := left[prior.Slug]; isClosed(prior) || (held && !isClosed(entry)) {
			continue
		}
		var namedBy []string
		for _, entry := range after {
			if !isClosed(entry) && mentionsSlug(entry.Body, prior.Slug) {
				namedBy = append(namedBy, entry.Slug)
			}
		}
		if len(namedBy) > 0 {
			mentions = append(mentions, ClosedMention{Closed: prior.Slug, NamedBy: namedBy})
		}
	}
	return mentions
}

// writeNamingClosed runs fn as a board write under the write lock and returns its result.
// The report holds only the closed mentions of the write as saved and the warning of a render that failed after the save.
// A refused write returns its error and an empty report.
func (b *Board) writeNamingClosed(fn func(store *Store) (any, error)) (any, WriteReport, error) {
	var loaded []Task
	var written *Store
	var report WriteReport
	result, renderWarning, err := b.boardCriticalSection(func(store *Store) (any, error) {
		loaded, written = cloneTasks(store.Tasks()), store
		return fn(store)
	}, func() error {
		// The write may close an entry after fn, such as a dossier a new task names, so the saved entries are read.
		report.ClosedMentions = closedMentions(loaded, written.Tasks())
		return nil
	})
	if err != nil {
		return nil, WriteReport{}, err
	}
	report.RenderWarning = renderWarning
	return result, report, nil
}
