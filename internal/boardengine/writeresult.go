// writeresult.go brings the result of a board write up to date with what the write stamped on its entries.

package boardengine

// rereadResult returns result with each entry it holds read again from store, so it carries the entry's dates and handle.
// A result that holds no entry is returned unchanged.
func rereadResult(store *Store, result any) any {
	switch r := result.(type) {
	case Task:
		entry, _ := store.GetTask(r.Slug)
		return entry
	case ImportResult:
		r.Entry, _ = store.GetTask(r.Entry.Slug)
		return r
	case RenameResult:
		r.Task, _ = store.GetTask(r.Task.Slug)
		return r
	case mergeResult:
		r.task, _ = store.GetTask(r.task.Slug)
		return r
	}
	return result
}
