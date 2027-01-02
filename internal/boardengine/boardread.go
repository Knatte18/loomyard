// boardread.go implements Board's reads: one entry, the lists, the view, the owners, the dependencies and the goals.

package boardengine

import (
	"fmt"
	"os"
)

// loadStore returns the store loaded for a read, with the board's vocabulary, parent lookup and pair check,
// and this machine's unread marks of other hubs.
// It persists nothing.
func (b *Board) loadStore() (*Store, error) {
	store := NewStore(b.boardPath)
	store.vocab = &b.vocab
	store.parentOf = b.parentOf
	store.pairExists = b.pairExists
	store.now = b.now
	if err := store.Load(); err != nil {
		return nil, err
	}
	store.foreign = store.foreign.withUnread(readForeignMarks(b.boardPath).Unread)
	return store, nil
}

// Dependencies indexes entries of this board, judging each dependency on another hub's entry by the board's record.
// A record that does not read is only logged, once per episode, and then every such dependency counts as pending.
func (b *Board) Dependencies(entries []Task) Dependencies {
	return newDependencies(entries).withForeign(readForeignRecordLogged(b.boardPath))
}

// Goals returns the goals of entries, judging the dependencies on other hubs' entries by the board's record of them.
// A record that does not read is only logged, once per episode, and then every such dependency counts as pending.
func (b *Board) Goals(entries []Task) Goals {
	return newGoals(entries).withForeign(readForeignRecordLogged(b.boardPath))
}

// View returns the board's view projection as a write would see the board: loaded, with nothing saved.
// An entry whose decision record file is missing reads as undiscussed, as the render treats it.
func (b *Board) View() (BoardView, error) {
	store, err := b.loadStore()
	if err != nil {
		return BoardView{}, err
	}
	tasks := store.Tasks()
	out := b.out
	out.Foreign = store.foreign
	modes := readBeamModes(b.boardPath, tasks, out)
	return buildView(tasks, withMissingRecordsUndiscussed(b.boardPath, tasks), store.primeOwner, out, b.now(), modes)
}

// GetTask returns the task identified by idOrSlug and reports whether one was found.
// A Handle no entry holds finds the entry that held it before it got its present one.
// A missing board directory yields no task and no error.
func (b *Board) GetTask(idOrSlug any) (Task, bool, error) {
	if _, err := os.Stat(b.boardPath); os.IsNotExist(err) {
		return Task{}, false, nil
	}

	store, err := b.loadStore()
	if err != nil {
		return Task{}, false, err
	}

	task, found := store.GetTask(idOrSlug)
	if !found {
		task, found = store.formerHolder(idOrSlug)
	}
	return task, found, nil
}

// EffectiveOwner returns the owner machine the entry slug reads as; "" means owned by no other machine.
// It persists nothing.
func (b *Board) EffectiveOwner(slug string) (string, error) {
	store, err := b.loadStore()
	if err != nil {
		return "", err
	}
	return store.effectiveOwner(slug)
}

// PrimeOwner returns the machine that board.json records as owning the hub's prime.
// It returns "" when none is recorded or the board directory is absent, and it persists nothing.
func (b *Board) PrimeOwner() (string, error) {
	store, err := b.loadStore()
	if err != nil {
		return "", err
	}
	return store.primeOwner, nil
}

// checkFilterLabels refuses a filter label that is in neither list of the vocabulary and that no entry carries.
// A path-only Board has no config to check against and accepts every label.
func (b *Board) checkFilterLabels(store *Store, labels []string) error {
	if b.out.Readme == "" {
		return nil
	}
	for _, label := range labels {
		if !b.vocab.Known(label) && !store.anyEntryCarries(label) {
			return fmt.Errorf("filter label %q is in neither %s nor %s in board.yaml and no entry carries it: add it to one of them, or filter by a configured label", label, typesName(), labelsName())
		}
	}
	return nil
}

// ListTasksBrief returns the tasks carrying every label in labels, or all tasks when labels is empty.
func (b *Board) ListTasksBrief(labels []string) ([]BriefTask, error) {
	if _, err := os.Stat(b.boardPath); os.IsNotExist(err) {
		return nil, nil
	}

	store, err := b.loadStore()
	if err != nil {
		return nil, err
	}
	if err := b.checkFilterLabels(store, labels); err != nil {
		return nil, err
	}

	return store.ListTasksBrief(labels), nil
}

// ListMembersBrief returns the members of project that carry every label in labels, in README order.
// A member is an entry whose project field names project.
// RootSubject names the root, whose members name no project or a project the board no longer holds.
// A done member of a removed project is such a member, and an action, which stands outside every project, is none.
// It refuses a project that is neither RootSubject nor the slug of a project entry.
func (b *Board) ListMembersBrief(project string, labels []string) ([]BriefTask, error) {
	store := NewStore("")
	if _, statErr := os.Stat(b.boardPath); !os.IsNotExist(statErr) {
		loadedStore, err := b.loadStore()
		if err != nil {
			return nil, err
		}
		store = loadedStore
	}
	projectSlugs := make(map[string]bool)
	for _, task := range store.Tasks() {
		if task.Kind == KindProject {
			projectSlugs[task.Slug] = true
		}
	}
	isMember := func(brief BriefTask) bool { return brief.Project == project }
	if project == RootSubject {
		isMember = func(brief BriefTask) bool { return !projectSlugs[brief.Project] && brief.Kind != KindAction }
	} else if !projectSlugs[project] {
		return nil, fmt.Errorf("%q names no project on the board: name a project's slug, or %s for the entries under no project; `lym board list --text` lists the projects", project, RootSubject)
	}
	if err := b.checkFilterLabels(store, labels); err != nil {
		return nil, err
	}
	members := []BriefTask{}
	for _, brief := range store.ListTasksBrief(labels) {
		if isMember(brief) {
			members = append(members, brief)
		}
	}
	return members, nil
}

// ListTasksFull returns every task with all its fields, or nil when the board directory is absent.
func (b *Board) ListTasksFull() ([]Task, error) {
	if _, err := os.Stat(b.boardPath); os.IsNotExist(err) {
		return nil, nil
	}

	store, err := b.loadStore()
	if err != nil {
		return nil, err
	}

	return store.ListTasksFull(), nil
}

// Find returns the entries whose slug, title, brief or body contains text and that carry every label in labels.
// It persists nothing.
func (b *Board) Find(text string, labels []string) ([]BriefTask, error) {
	if _, err := os.Stat(b.boardPath); os.IsNotExist(err) {
		return nil, nil
	}

	store, err := b.loadStore()
	if err != nil {
		return nil, err
	}
	if err := b.checkFilterLabels(store, labels); err != nil {
		return nil, err
	}
	return store.Find(text, labels), nil
}
