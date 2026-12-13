// foreign.go holds the dependencies on another hub's board entries:
// the `<hub shortname>:<slug>` form depends_on names them in, the check a write that adds one passes,
// and the record of what the reads of those hubs' boards found, with its refresh.

package boardengine

import (
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/state"
)

// ForeignRefSeparator joins a hub's shortname and a slug of that hub's board into one depends_on value.
// `ten:standing-approval` is one such value.
const ForeignRefSeparator = ":"

// ParseForeignRef splits a depends_on value of the form `<hub shortname>:<slug>` into the shortname and the slug.
// It reports false for a dependency on an entry of the board's own hub, which holds no separator.
func ParseForeignRef(dependency string) (hub, slug string, foreign bool) {
	return strings.Cut(dependency, ForeignRefSeparator)
}

// The states a read of another hub's board finds one of its entries in.
const (
	// ForeignOpen is an entry the hub's board holds and has not marked done.
	ForeignOpen = "open"
	// ForeignDone is an entry seen done.
	// It stays done once seen, so a later prune of the entry from its board keeps the wait ended.
	// A plain project with no done status is the exception: a member filed under it later reopens it.
	ForeignDone = "done"
	// ForeignGone is an entry the hub's board no longer holds that no read saw done, so it may have been removed unbuilt.
	ForeignGone = "gone"
)

// ForeignEntry is what the reads of another hub's board found of one of its entries.
type ForeignEntry struct {
	// Handle is the entry's handle at the last read that found it, empty while none has.
	Handle string `json:"handle,omitempty"`
	// State is ForeignOpen, ForeignDone or ForeignGone, empty while no read of the hub's board has succeeded.
	State string `json:"state,omitempty"`
	// Unread is why this machine's last read of the hub's board failed, empty when it succeeded.
	// It is a fact of the machine, so board.json does not store it.
	Unread string `json:"-"`
}

// ForeignRecord is the record of the other hubs' entries that this board's entries wait on, keyed by depends_on value.
// board.json stores each entry's handle and state, so every machine judges and names a wait alike.
// An empty record counts every such wait open.
type ForeignRecord struct {
	Entries map[string]ForeignEntry
}

// Shown returns how the board files and the listings name the dependency ref:
// the hub's shortname and the entry's handle at the last read that found it, such as `ten:T3`.
// An entry no read has found yet is named by its slug.
// A gone entry is marked gone, and one whose hub's board did not read at the last try is marked unread.
func (r ForeignRecord) Shown(ref string) string {
	hub, slug, _ := ParseForeignRef(ref)
	entry := r.Entries[ref]
	if entry.Handle != "" {
		slug = entry.Handle
	}
	shown := hub + ForeignRefSeparator + slug
	switch {
	case entry.State == ForeignGone:
		return shown + " (gone)"
	case entry.Unread != "" || entry.State == "":
		return shown + " (unread)"
	}
	return shown
}

// ForeignBoard is one read of another hub's board: its entries, or why the read failed.
type ForeignBoard struct {
	Entries []Task
	Err     error
}

// Refreshed returns the record of the dependencies refs after the reads in boards, keyed by hub shortname.
// A dependency whose hub's board read takes the entry's handle and state:
// done once the entry is done or was seen done; open while the board holds it otherwise;
// gone once the board no longer holds an entry no read saw done.
// A plain project whose landing members are all done counts as done.
// One with no done status is open again while a landing member of it is not done, whatever was seen before.
// A dependency whose hub's board did not read, or that boards lacks, keeps its handle and state and records why.
// The record keeps no dependency that refs does not name.
func (r ForeignRecord) Refreshed(refs []string, boards map[string]ForeignBoard) ForeignRecord {
	indexes := make(map[string]Dependencies, len(boards))
	for hub, board := range boards {
		indexes[hub] = NewDependencies(board.Entries)
	}
	refreshed := ForeignRecord{Entries: make(map[string]ForeignEntry, len(refs))}
	for _, ref := range refs {
		hub, slug, _ := ParseForeignRef(ref)
		entry := r.Entries[ref]
		board, read := boards[hub]
		switch {
		case !read:
			entry.Unread = fmt.Sprintf("the board of hub %s was not read", hub)
		case board.Err != nil:
			entry.Unread = board.Err.Error()
		default:
			entry.Unread = ""
			index := slices.IndexFunc(board.Entries, func(t Task) bool { return t.Slug == slug })
			switch {
			case index >= 0:
				found := board.Entries[index]
				entry.Handle = found.Handle
				reopens := found.Kind == KindProject && !found.Beam && len(indexes[hub].members[slug]) > 0
				switch {
				case isDone(found) || (found.Kind == KindProject && indexes[hub].met(slug)):
					entry.State = ForeignDone
				case reopens || entry.State != ForeignDone:
					entry.State = ForeignOpen
				}
			case entry.State != ForeignDone:
				entry.State = ForeignGone
			}
		}
		refreshed.Entries[ref] = entry
	}
	return refreshed
}

// ForeignRefs returns every dependency on another hub's entry that an open entry of entries names, each once, sorted.
func ForeignRefs(entries []Task) []string {
	refs := map[string]bool{}
	for _, entry := range entries {
		if isDone(entry) {
			continue
		}
		for _, dep := range entry.DependsOn {
			if _, _, foreign := ParseForeignRef(dep); foreign {
				refs[dep] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(refs))
}

// readForeignBoards reads the board of each hub that refs name, once per hub.
func readForeignBoards(refs []string, read func(hub string) ([]Task, error)) map[string]ForeignBoard {
	boards := map[string]ForeignBoard{}
	for _, ref := range refs {
		hub, _, _ := ParseForeignRef(ref)
		if _, done := boards[hub]; !done {
			entries, err := read(hub)
			boards[hub] = ForeignBoard{Entries: entries, Err: err}
		}
	}
	return boards
}

// stored returns the entries board.json keeps: each one a read has given a state, and nil for none.
func (r ForeignRecord) stored() map[string]ForeignEntry {
	stored := maps.Clone(r.Entries)
	maps.DeleteFunc(stored, func(_ string, entry ForeignEntry) bool { return entry.State == "" })
	if len(stored) == 0 {
		return nil
	}
	return stored
}

// only returns the entries r holds of the dependencies refs.
func (r ForeignRecord) only(refs []string) ForeignRecord {
	kept := ForeignRecord{Entries: make(map[string]ForeignEntry, len(refs))}
	for _, ref := range refs {
		if entry, held := r.Entries[ref]; held {
			kept.Entries[ref] = entry
		}
	}
	return kept
}

// withUnread returns a copy of r that marks each dependency of unread with the reason it gives.
func (r ForeignRecord) withUnread(unread map[string]string) ForeignRecord {
	marked := ForeignRecord{Entries: make(map[string]ForeignEntry, len(r.Entries))}
	maps.Copy(marked.Entries, r.Entries)
	for ref, reason := range unread {
		entry := marked.Entries[ref]
		entry.Unread = reason
		marked.Entries[ref] = entry
	}
	return marked
}

// unreadReasons returns why each dependency of r whose hub's board did not read is marked unread, keyed like r.
func (r ForeignRecord) unreadReasons() map[string]string {
	unread := map[string]string{}
	for ref, entry := range r.Entries {
		if entry.Unread != "" {
			unread[ref] = entry.Unread
		}
	}
	return unread
}

// showsAs reports whether r holds the entries other holds, each with the same handle, state and unread mark.
// Two such records name and judge every wait on another hub's entry alike.
func (r ForeignRecord) showsAs(other ForeignRecord) bool {
	if len(r.Entries) != len(other.Entries) {
		return false
	}
	for ref, entry := range r.Entries {
		was, held := other.Entries[ref]
		if !held || was.Handle != entry.Handle || was.State != entry.State || (was.Unread == "") != (entry.Unread == "") {
			return false
		}
	}
	return true
}

// foreignMarks is what this machine's refreshes keep beside the board for its own renders.
// It is a cache: an absent one marks nothing unread and owes no render.
type foreignMarks struct {
	// Unread is why each dependency's hub board did not read, keyed by depends_on value.
	Unread map[string]string `json:"unread,omitempty"`
	// RenderOwed counts the refreshes that changed the record since the board files were last known written.
	// Zero owes no render.
	RenderOwed int `json:"render_owed,omitempty"`
}

// foreignMarksPaths returns the path of the marks beside the board at boardDir and of the lock beside it.
// The board directory is the hub's Bolt checkout, so its parent is the hub.
func foreignMarksPaths(boardDir string) (path, lockPath string) {
	path = fabriclayout.ForeignWaitsFile(filepath.Dir(boardDir))
	return path, path + ".lock"
}

// foreignMarkReads guards the read of the marks, which a cache's reader never fails on.
var foreignMarkReads logger.Episode

// readForeignMarks reads the marks beside the board at boardDir.
// Marks that do not read are logged once per episode and read as empty.
func readForeignMarks(boardDir string) foreignMarks {
	path, lockPath := foreignMarksPaths(boardDir)
	marks, _, err := state.ReadJSON[foreignMarks](path, lockPath)
	if err != nil {
		foreignMarkReads.Fail("board: the unread marks of other hubs' boards do not read; none is shown", "board", boardDir, "cause", err)
		return foreignMarks{}
	}
	foreignMarkReads.Recover("board: the unread marks of other hubs' boards read again", "board", boardDir)
	return marks
}

// writeForeignMarks writes marks beside the board at boardDir.
func writeForeignMarks(boardDir string, marks foreignMarks) error {
	path, lockPath := foreignMarksPaths(boardDir)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("create the directory of the marks of other hubs' boards: %w", err)
	}
	if err := state.WriteJSON(path, lockPath, marks); err != nil {
		return fmt.Errorf("write the marks of other hubs' boards: %w", err)
	}
	return nil
}

// clearForeignRenderOwed records that the board files hold what the refresh that counted owed saved.
// A later refresh raised the count, and its own render stays owed.
func clearForeignRenderOwed(boardDir string, owed int) error {
	path, lockPath := foreignMarksPaths(boardDir)
	err := state.UpdateJSON(path, lockPath, func(marks foreignMarks, _ bool) (foreignMarks, error) {
		if marks.RenderOwed == owed {
			marks.RenderOwed = 0
		}
		return marks, nil
	})
	if err != nil {
		return fmt.Errorf("write the marks of other hubs' boards: %w", err)
	}
	return nil
}

// RefreshForeignWaits reads the boards of the other hubs that hold the dependencies waitsOn names, once per hub.
// waitsOn picks from the board's entries the dependencies on other hubs' entries that this caller refreshes.
// Every other waited-on dependency keeps what the record holds.
// Callers that name different ones, on whatever machines, therefore never overwrite each other's reads.
// read returns the entries of the board of the hub that a shortname names.
// It saves what it found in board.json and renders the board files again.
// It does so only when that changed a handle, a state or an unread mark, or an earlier refresh's render failed.
// It returns the record, with an error when the board files could not be written;
// the render then stays owed, so the next refresh tries it again.
// The record is empty when nothing was saved over an error.
func (b *Board) RefreshForeignWaits(read func(hub string) ([]Task, error), waitsOn func(entries []Task) []string) (ForeignRecord, error) {
	entries, err := ReadTasks(b.boardPath)
	if err != nil {
		return ForeignRecord{}, fmt.Errorf("read the board: %w", err)
	}
	// The other hubs are read before the write lock is taken.
	boards := readForeignBoards(waitsOn(entries), read)

	var refreshed ForeignRecord
	owed := 0
	_, renderWarning, err := b.boardCriticalSection(func(store *Store) (any, error) {
		prior := readForeignMarks(b.boardPath)
		current := store.foreign.withUnread(prior.Unread)
		found := current.Refreshed(waitsOn(store.Tasks()), boards)
		refreshed = current.only(ForeignRefs(store.Tasks()))
		maps.Copy(refreshed.Entries, found.Entries)
		if prior.RenderOwed == 0 && refreshed.showsAs(current) {
			return noWrite{}, nil
		}
		store.foreign = refreshed
		owed = prior.RenderOwed + 1
		// Written before the save, so a saved record never lacks its owed render.
		return nil, writeForeignMarks(b.boardPath, foreignMarks{Unread: refreshed.unreadReasons(), RenderOwed: owed})
	}, nil)
	if err != nil {
		return ForeignRecord{}, fmt.Errorf("record what the other hubs' boards hold: %w", err)
	}
	if renderWarning != "" {
		return refreshed, errors.New(renderWarning)
	}
	if owed > 0 {
		if err := clearForeignRenderOwed(b.boardPath, owed); err != nil {
			return refreshed, err
		}
	}
	return refreshed, nil
}

// seedForeignWaits records in store what the other hubs' boards hold of the dependencies a write adds.
// The write's own render then names each such entry by its handle.
// before holds the entries as they stood ahead of the write.
// A hub whose board does not read records nothing, and a board with no reader of other hubs reads none.
func (b *Board) seedForeignWaits(before []Task, store *Store) {
	if b.foreignEntries == nil {
		return
	}
	held := ForeignRefs(before)
	added := slices.DeleteFunc(ForeignRefs(store.tasks), func(ref string) bool {
		_, recorded := store.foreign.Entries[ref]
		return recorded || slices.Contains(held, ref)
	})
	if len(added) == 0 {
		return
	}
	found := ForeignRecord{}.Refreshed(added, readForeignBoards(added, b.foreignEntries))
	seeded := store.foreign.withUnread(nil)
	maps.Copy(seeded.Entries, found.stored())
	store.foreign = seeded
}

// foreignRecordReads guards the read of the record for a judgement of waits, which never fails on it.
var foreignRecordReads logger.Episode

// DependenciesAt indexes entries of the board at boardDir.
// It judges a dependency on another hub's entry by that board's record.
// A record that does not read is logged once per episode, and every such dependency then counts as pending.
func DependenciesAt(boardDir string, entries []Task) Dependencies {
	return NewDependencies(entries).WithForeign(readForeignRecordLogged(boardDir))
}

// readForeignRecordLogged reads the record of the board at boardDir and adds this machine's unread marks.
// An empty boardDir gives an empty record.
// A board that does not read is logged once per episode and gives an empty record.
func readForeignRecordLogged(boardDir string) ForeignRecord {
	if boardDir == "" {
		return ForeignRecord{}
	}
	store := NewStore(boardDir)
	if err := store.Load(); err != nil {
		foreignRecordReads.Fail("board: the record of the other hubs' entries does not read; every wait on one counts as open", "board", boardDir, "cause", err)
		return ForeignRecord{}
	}
	foreignRecordReads.Recover("board: the record of the other hubs' entries reads again", "board", boardDir)
	return store.foreign.withUnread(readForeignMarks(boardDir).Unread)
}

// checkForeignWaits refuses a write that gives an entry a dependency on another hub's entry it did not have before.
// It passes one that names a hub and a valid slug when listed reports the hub as one `lym creel hubs` lists.
// A nil listed refuses every such new dependency, since the board then has no list to judge it by.
func checkForeignWaits(before, after []Task, listed func(hub string) error) error {
	held := map[string][]string{}
	for _, entry := range before {
		held[entry.Slug] = entry.DependsOn
	}
	for _, entry := range after {
		for _, dep := range entry.DependsOn {
			hub, slug, foreign := ParseForeignRef(dep)
			if !foreign || slices.Contains(held[entry.Slug], dep) {
				continue
			}
			if hub == "" || slug == "" || ValidateEntrySlug(slug) != nil {
				return fmt.Errorf("entry %q depends on %q, and a dependency on another hub's entry is written <hub shortname>%s<slug>: correct it with `lym board set-deps`", entry.Slug, dep, ForeignRefSeparator)
			}
			if listed == nil {
				return fmt.Errorf("entry %q depends on %q, and this board was opened with no list of hubs to judge %s by: write the dependency with `lym board set-deps` in a worktree of the hub", entry.Slug, dep, hub)
			}
			if err := listed(hub); err != nil {
				return fmt.Errorf("entry %q depends on %q, and %s is no hub `lym creel hubs` lists on this machine (%v); way forward: name an entry of a hub it lists, or say in the entry's body what it waits on", entry.Slug, dep, hub, err)
			}
		}
	}
	return nil
}
