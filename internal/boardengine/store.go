// store.go — the in-memory entry store over a board directory's board.json.
//
// Load reads board.json, and Save writes board.json only.
// The store applies the CRUD and validation rules:
// dangling-dependency, isolated, kind and label rules, and cycle detection.
// Batch and merge apply atomically.
// Save and Load take the fine-grained swap lock so a concurrent read never sees a half-written file.

package boardengine

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/lymnet/jsonkeep"
)

// swapLockSuffix names the fine-grained lock that fences readers during a writer swap.
// It is separate from the board write lock to keep read latency low.
const swapLockSuffix = ".swaplock"

// swapLockPath returns the swap lock guarding the board file at path.
// The lock lives in the board checkout's never-tracked lock directory.
func swapLockPath(path string) string {
	return lock.TrackedLockPath(filepath.Dir(path), filepath.Base(path)+swapLockSuffix)
}

const (
	// boardFile names the one store file a board directory holds.
	boardFile = "board.json"

	// storeVersion is the only on-disk version Load accepts.
	storeVersion = 1
)

// storeFile is the on-disk shape of board.json.
// PrimeOwner names the machine that owns the hub's prime, empty when none is recorded.
// Machines is the machine registry and Holds the adopt holds, each omitted while empty.
// ForeignWaits records the other hubs' entries this board's entries wait on, as the reads of those boards found them.
// It is keyed by depends_on value and omitted while empty.
// HandleMarks is the number, by letter, above which every handle number can be given out at once.
// HandleFreed is when each handle up to its letter's mark that no entry holds became free.
// Unknown holds the top-level keys this binary does not know, written back after the known ones in key order.
type storeFile struct {
	Version      int                        `json:"version"`
	Entries      []Task                     `json:"entries"`
	PrimeOwner   string                     `json:"prime_owner,omitempty"`
	Machines     Registry                   `json:"machines,omitempty"`
	Holds        []Hold                     `json:"holds,omitempty"`
	ForeignWaits map[string]ForeignEntry    `json:"foreign_waits,omitempty"`
	HandleMarks  map[string]int             `json:"handle_marks,omitempty"`
	HandleFreed  map[string]time.Time       `json:"handle_freed,omitempty"`
	Unknown      map[string]json.RawMessage `json:"-"`
}

// MarshalJSON encodes the known fields, then the Unknown members after them in key order.
func (f storeFile) MarshalJSON() ([]byte, error) {
	type plain storeFile
	object, err := json.Marshal(plain(f))
	if err != nil {
		return nil, err
	}
	return jsonkeep.AppendUnknown(object, f.Unknown)
}

// taskFields is Task without its methods: it is no json.Unmarshaler, so decoding it fills the known fields alone.
type taskFields Task

// UnmarshalJSON implements json.Unmarshaler.
// It keeps every key it does not know, top-level and per entry, in the Unknown of the file or the entry,
// and it reads an entry's former recipe name as the current one.
// The load stays as cheap as one decode.
func (f *storeFile) UnmarshalJSON(data []byte) error {
	type plain storeFile
	var decoded struct {
		plain
		Entries []taskFields `json:"entries"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return err
	}
	*f = storeFile(decoded.plain)
	f.Unknown = jsonkeep.UnknownMembers(data, storeFileKeys)
	f.Entries = make([]Task, len(decoded.Entries))
	for i, unknown := range jsonkeep.UnknownMembersOfList(data, "entries", taskKeys) {
		task := Task(decoded.Entries[i])
		task.Recipe = shedrun.CurrentRecipeName(task.Recipe)
		task.Unknown = unknown
		f.Entries[i] = task
	}
	return nil
}

// storeFileKeys is the set of lower-cased JSON keys storeFile declares.
var storeFileKeys = jsonKeySet(reflect.TypeFor[storeFile]())

// Store holds the in-memory entry list for one board directory's board.json.
type Store struct {
	tasks []Task
	// primeOwner is the board.json prime_owner record, the machine that owns the hub's prime; empty when none is recorded.
	primeOwner string
	// machines is the board.json machine registry, kept and written back unchanged; nil when none is recorded.
	machines Registry
	// holds is the board.json adopt holds, kept and written back unchanged.
	holds []Hold
	// handleMarks is the board.json handle_marks, by upper-case letter.
	handleMarks map[string]int
	// handleFreed is the board.json handle_freed, by handle.
	handleFreed map[string]time.Time
	// unknown is the top-level keys of board.json this binary does not know, kept raw and written back by Save.
	unknown  map[string]json.RawMessage
	boardDir string
	// vocab is the label vocabulary that writes check labels against.
	// A bare NewStore store has none, and nil skips the label check.
	vocab *Vocabulary
	// parentOf gives the slug of an entry's parent pair, "" for the prime; nil reads every parent as the prime.
	// The board sets it on every store it builds.
	parentOf func(slug string) (string, error)
	// pairExists reports whether an entry's pair exists on this machine; nil reads every pair as absent.
	pairExists func(slug string) bool
	// foreign is the board.json record of the other hubs' entries that the board's entries wait on.
	// It can also hold this machine's unread marks.
	foreign ForeignRecord
	// now returns the time a listing reads when the chores next act as of, and at which a status write ends a project.
	// A handle becomes free, and its wait is judged, at that time too.
	now func() time.Time
	// bodyGiven holds the slugs of the entries a payload patched with a body since the last Load.
	bodyGiven map[string]bool
}

// NewStore creates an empty Store over boardDir, which Load populates from disk.
// An empty boardDir gives a purely in-memory store that Load leaves empty.
func NewStore(boardDir string) *Store {
	return &Store{
		tasks:    []Task{},
		boardDir: boardDir,
		now:      time.Now,
	}
}

// Load populates the store from boardDir and never writes.
// An absent board.json leaves the store empty.
// An entry without a handle of its own letter gets one in memory, persisted on the next Save.
// A note with recur under another type label becomes a chore, and the handle rule above then judges it as one.
// The chore is in memory, persisted on the next Save.
func (s *Store) Load() error {
	s.tasks = []Task{}
	s.primeOwner = ""
	s.machines = nil
	s.holds = nil
	s.handleMarks, s.handleFreed = nil, nil
	s.foreign = ForeignRecord{}
	s.unknown = nil
	s.bodyGiven = nil
	if s.boardDir == "" {
		return nil
	}

	path := filepath.Join(s.boardDir, boardFile)
	var entries []Task
	var unknown map[string]json.RawMessage
	var primeOwner string
	var machines Registry
	var holds []Hold
	if fileExists(path) {
		// The raw bytes are read under the shared lock and decoded after it is released,
		// so the decode never holds off a writer waiting for the exclusive lock.
		raw, found, err := state.ReadJSON[json.RawMessage](path, swapLockPath(path))
		if err != nil {
			return fmt.Errorf("load store: %w", err)
		}
		if found {
			var file storeFile
			if err := json.Unmarshal(raw, &file); err != nil {
				return fmt.Errorf("load store: %w: unmarshal state: %w", state.ErrDecode, err)
			}
			if file.Version != storeVersion {
				return fmt.Errorf("load store: %s has version %d; this binary reads only version %d", boardFile, file.Version, storeVersion)
			}
			entries, unknown = file.Entries, file.Unknown
			primeOwner = file.PrimeOwner
			machines, holds = file.Machines, file.Holds
			s.handleMarks, s.handleFreed = file.HandleMarks, file.HandleFreed
			s.foreign = ForeignRecord{Entries: file.ForeignWaits}
		}
	}

	if entries == nil {
		entries = []Task{}
	}
	for i := range entries {
		if entries[i].DependsOn == nil {
			entries[i].DependsOn = []string{}
		}
		if entries[i].Issues == nil {
			entries[i].Issues = []int{}
		}
		if entries[i].Labels == nil {
			entries[i].Labels = []string{}
		}
		s.settleChore(&entries[i])
	}
	s.tasks = entries
	s.assignHandles()
	s.primeOwner = primeOwner
	s.machines = machines
	s.holds = holds
	s.unknown = unknown
	return nil
}

// BoardFileRel returns the board file's name relative to the board directory, the board checkout's root.
func BoardFileRel() string {
	return boardFile
}

// ParseBoardTasks decodes board.json bytes read from a board commit.
// It takes no lock, and an unknown key is ignored.
// A version other than the one this binary reads is an error.
func ParseBoardTasks(data []byte) ([]Task, error) {
	var file storeFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("load store: %w: unmarshal state: %w", state.ErrDecode, err)
	}
	if file.Version != storeVersion {
		return nil, fmt.Errorf("load store: %s has version %d; this binary reads only version %d", boardFile, file.Version, storeVersion)
	}
	return file.Entries, nil
}

// EntryState is the part of a board entry a walk over many board commits follows: its slug, status and labels.
// Status is nil for an entry with none.
type EntryState struct {
	Slug   string   `json:"slug"`
	Status *string  `json:"status"`
	Labels []string `json:"labels"`
}

// ParseEntryStates decodes only the slug, status and labels of each entry in board.json bytes, in board order.
// It costs a fraction of a whole decode.
// A version other than the one this binary reads is an error.
func ParseEntryStates(data []byte) ([]EntryState, error) {
	var file struct {
		Version int          `json:"version"`
		Entries []EntryState `json:"entries"`
	}
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("read entry states: %w: unmarshal state: %w", state.ErrDecode, err)
	}
	if file.Version != storeVersion {
		return nil, fmt.Errorf("read entry states: %s has version %d; this binary reads only version %d", boardFile, file.Version, storeVersion)
	}
	return file.Entries, nil
}

// fileExists reports whether path names an existing file.
func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// Save writes board.json and nothing else.
func (s *Store) Save() error {
	if s.boardDir == "" {
		return fmt.Errorf("save store: no board directory")
	}
	path := filepath.Join(s.boardDir, boardFile)
	return state.WriteJSON(path, swapLockPath(path), storeFile{
		Version:      storeVersion,
		Entries:      s.tasks,
		PrimeOwner:   s.primeOwner,
		Machines:     s.machines,
		Holds:        s.holds,
		ForeignWaits: s.foreign.stored(),
		HandleMarks:  s.handleMarks,
		HandleFreed:  s.handleFreed,
		Unknown:      s.unknown,
	})
}

// Tasks returns a copy of the entry slice, so the caller can reorder it without touching the store.
func (s *Store) Tasks() []Task {
	result := make([]Task, len(s.tasks))
	copy(result, s.tasks)
	return result
}

// slugIndex returns the store's entries by slug, each as a pointer to the entry in the store.
func (s *Store) slugIndex() map[string]*Task {
	index := make(map[string]*Task)
	for i := range s.tasks {
		index[s.tasks[i].Slug] = &s.tasks[i]
	}
	return index
}

// nextID returns the ID for a task appended to the store.
func (s *Store) nextID() int {
	return nextIDIn(s.tasks)
}

// nextIDIn returns the ID for a task appended to tasks, as sequential upserts would assign it.
func nextIDIn(tasks []Task) int {
	if len(tasks) == 0 {
		return 0
	}
	maxID := tasks[0].ID
	for _, t := range tasks {
		if t.ID > maxID {
			maxID = t.ID
		}
	}
	return maxID + 1
}

// validateWrite checks incoming against snapshot for dangling dependencies and isolated constraints,
// and it checks cycles, the kind rules, the recur rule and, when the store has a vocabulary, the labels.
// snapshot is the projected state after any pending removals.
func (s *Store) validateWrite(snapshot []Task, incoming Task) error {
	if err := checkRecur(incoming); err != nil {
		return err
	}
	snapshotIndex := make(map[string]*Task)
	for i := range snapshot {
		snapshotIndex[snapshot[i].Slug] = &snapshot[i]
	}

	seenIssues := make(map[int]bool, len(incoming.Issues))
	for _, n := range incoming.Issues {
		if n <= 0 {
			return fmt.Errorf("entry %q lists issue %d, and an issue number is a positive integer: correct or drop it from issues", incoming.Slug, n)
		}
		if seenIssues[n] {
			return fmt.Errorf("entry %q lists issue %d more than once: list each issue number once", incoming.Slug, n)
		}
		seenIssues[n] = true
	}

	// A dependency on another hub's entry names no entry of this board, so neither rule judges it.
	for _, dep := range incoming.DependsOn {
		depTask, exists := snapshotIndex[dep]
		switch _, _, foreign := ParseForeignRef(dep); {
		case foreign:
		case !exists && s.waitsOnRemoved(incoming.Slug, dep):
		case !exists:
			return fmt.Errorf("dangling dependency: %q does not exist", dep)
		case depTask.Isolated:
			return fmt.Errorf("cannot depend on isolated task %q", dep)
		}
	}

	if err := checkHoldsExist(incoming, snapshotIndex); err != nil {
		return err
	}
	projected := slices.Clone(snapshot)
	if index := slices.IndexFunc(projected, func(t Task) bool { return t.Slug == incoming.Slug }); index >= 0 {
		projected[index] = incoming
	} else {
		projected = append(projected, incoming)
	}
	if err := checkCycle(projected, incoming.Slug); err != nil {
		return err
	}

	if incoming.Isolated {
		for _, t := range snapshot {
			for _, dep := range t.DependsOn {
				if dep == incoming.Slug {
					return fmt.Errorf("cannot isolate task %q: %q depends on it", incoming.Slug, t.Slug)
				}
			}
		}
	}

	if s.vocab != nil {
		return validateLabels(incoming, snapshotIndex[incoming.Slug], *s.vocab)
	}
	return nil
}

// waitsOnRemoved reports whether the stored entry slug already waits on dep, which the store no longer holds.
func (s *Store) waitsOnRemoved(slug, dep string) bool {
	stored, _ := s.GetTask(slug)
	_, held := s.index(dep)
	return !held && slices.Contains(stored.DependsOn, dep)
}

// MergeStatusUpdate carries the resolved set_status step of a merge.
// Selector identifies the task: a Go string for a slug, a float64 for a numeric id, or a Handle for a handle.
// JSON numbers decode as float64, so a numeric id arrives in that type.
// Status is nil to clear the status field.
type MergeStatusUpdate struct {
	Selector any
	Status   *string
}

// UpsertTask creates or updates the task identified by fields["slug"].
// fields must name a non-empty string slug and only keys that UpsertPayloadKeys returns.
// An owner_machine key must equal the entry's effective owner, and it changes nothing.
// The caller's fields map is never changed, so callers may share one payload across concurrent writes.
func (s *Store) UpsertTask(fields map[string]any) (Task, error) {
	fields = maps.Clone(fields)
	if err := validateUpsertFields(fields); err != nil {
		return Task{}, err
	}
	if err := checkOwnerPayload(s, fields); err != nil {
		return Task{}, err
	}
	if err := checkBeamPayload(s, fields); err != nil {
		return Task{}, err
	}
	if err := checkFrontPayload(s, fields); err != nil {
		return Task{}, err
	}
	if err := checkDiscussedPayload(s, fields); err != nil {
		return Task{}, err
	}

	index := s.slugIndex()
	slugVal, hasSlug := fields["slug"]
	if !hasSlug {
		return Task{}, fmt.Errorf("slug key is missing")
	}

	slugStr, ok := slugVal.(string)
	if !ok || slugStr == "" {
		return Task{}, fmt.Errorf("slug must be a non-empty string")
	}

	var incoming Task
	var err error

	if existing, exists := index[slugStr]; exists {
		incoming, err = s.patchedEntry(*existing, fields)
	} else {
		incoming, err = s.newEntry(fields, s.nextID())
	}
	if err != nil {
		return Task{}, err
	}

	if err := s.validateWrite(s.tasks, incoming); err != nil {
		return Task{}, err
	}
	if err := checkNotePayload(fields, incoming); err != nil {
		return Task{}, err
	}

	// An existing entry keeps its position in the store.
	if _, exists := index[slugStr]; exists {
		for i := range s.tasks {
			if s.tasks[i].Slug == slugStr {
				s.tasks[i] = incoming
				break
			}
		}
	} else {
		s.tasks = append(s.tasks, incoming)
	}

	return incoming, nil
}

// selects reports whether selector identifies t.
// An int or float64 matches the id, a string matches the slug, and a Handle matches the handle.
// A Handle's letter matches case-insensitively.
func selects(t Task, selector any) bool {
	switch v := selector.(type) {
	case int:
		return t.ID == v
	case float64:
		return t.ID == int(v)
	case string:
		return t.Slug == v
	case Handle:
		letter, number, ok := ParseHandle(string(v))
		storedLetter, storedNumber, stored := ParseHandle(t.Handle)
		return ok && stored && letter == storedLetter && number == storedNumber
	}
	return false
}

// index returns the position of the entry that selector identifies, and false when no entry matches.
// The selector is a slug string, a numeric id or a Handle.
func (s *Store) index(selector any) (int, bool) {
	for i := range s.tasks {
		if selects(s.tasks[i], selector) {
			return i, true
		}
	}
	return -1, false
}

// GetTask returns the entry that selector identifies: a slug string, a numeric id or a Handle.
// The boolean reports whether an entry matched.
func (s *Store) GetTask(selector any) (Task, bool) {
	i, found := s.index(selector)
	if !found {
		return Task{}, false
	}
	return s.tasks[i], true
}

// RemoveTask deletes the entry that selector identifies: a slug string, a numeric id or a Handle.
// It strips the entry's slug from the depends_on, holds and ahead_of of every remaining entry.
// A project removed before it landed stays in each depends_on, so what waits on it does not start.
// The selector must match an entry.
func (s *Store) RemoveTask(selector any) error {
	return s.removeEntry(selector, true)
}

// removeEntry deletes the entry that selector identifies.
// When stripDependencies is set, it also strips that slug from every remaining entry's depends_on, holds and ahead_of.
// Pass false when the same write puts an entry of that slug back, so its dependents keep waiting.
// The slug of a project that has not landed stays in each depends_on.
func (s *Store) removeEntry(selector any, stripDependencies bool) error {
	i, found := s.index(selector)
	if !found {
		return s.notFoundError(selector)
	}
	slug, unlanded := s.tasks[i].Slug, endsUnlanded(s.tasks, s.tasks[i])
	s.tasks = append(s.tasks[:i], s.tasks[i+1:]...)
	isSlug := func(named string) bool { return named == slug }
	switch {
	case stripDependencies && unlanded:
		stripHolds(s.tasks, isSlug)
	case stripDependencies:
		stripReferences(s.tasks, isSlug)
	}
	return nil
}

// ErrTaskNotFound is wrapped by a write that names an entry the board does not hold, such as one a sync pruned.
var ErrTaskNotFound = errors.New("task not found")

// SetStatus sets or clears the status field of the entry that selector identifies.
// The selector is a slug string, a numeric id or a Handle.
// A status that is not a run status also clears the entry's ahead_of.
// The hours of an approved goal's budget stop counting when its project becomes done, and go on when it is reopened.
// It returns an error wrapping ErrTaskNotFound when no entry matches.
func (s *Store) SetStatus(selector any, status *string) error {
	i, found := s.index(selector)
	if !found {
		return s.notFoundError(selector)
	}
	incoming := s.tasks[i]
	incoming.Status = status
	if err := s.validateWrite(s.tasks, incoming); err != nil {
		return err
	}
	wasDone := isDone(s.tasks[i])
	s.tasks[i].Status = status
	clearEndedRunFacts(&s.tasks[i])
	settleGoalEnd(&s.tasks[i], wasDone, s.now())
	if IsDoneStatus(status) {
		markMergeLanded(s.tasks, s.tasks[i].Slug)
	}
	return nil
}

// SetAheadOf replaces the ahead_of list of the entry that selector identifies, and reports whether the entry changed.
// The selector is a slug string, a numeric id or a Handle.
// The list is stored sorted and without duplicates, and a nil or empty list clears it.
// It changes nothing when the entry already holds exactly that list, nil and empty being equal.
// The selector must match an entry.
// To change the list to a non-empty one, the entry's status must be a run status.
func (s *Store) SetAheadOf(selector any, aheadOf []string) (changed bool, err error) {
	i, found := s.index(selector)
	if !found {
		return false, s.notFoundError(selector)
	}
	list := slices.Compact(slices.Sorted(slices.Values(aheadOf)))
	if slices.Equal(s.tasks[i].AheadOf, list) {
		return false, nil
	}
	if len(list) > 0 && !IsRunStatus(s.tasks[i].Status) {
		return false, fmt.Errorf("entry %q has no run status, and ahead_of records what a run plans or parks ahead of; "+
			"way forward: set ahead_of while a run holds the entry, once its status names the run's state and producer", s.tasks[i].Slug)
	}
	s.tasks[i].AheadOf = list
	return true, nil
}

// SetDeps replaces the depends_on list of the entry that selector identifies.
// The selector is a slug string, a numeric id or a Handle.
// The selector must match an entry, and the entry with its new list must pass full validation.
func (s *Store) SetDeps(selector any, dependsOn []string) error {
	i, found := s.index(selector)
	if !found {
		return s.notFoundError(selector)
	}

	incoming := s.tasks[i]
	incoming.DependsOn = dependsOn

	if err := s.validateWrite(s.tasks, incoming); err != nil {
		return err
	}

	s.tasks[i] = incoming
	return nil
}

// promoteTo makes the entry identified by idOrSlug a task and clears its priority.
// When recipe is not empty, it is set in the same write, and so is account when it is not empty.
// The task keeps the note's account when account is empty.
// The task keeps the note's depends_on, and a non-nil dependsOn replaces it in the same write,
// so a write that also releases the task never lets a run start ahead of them.
// An entry that is already a task takes no write,
// so for one dependsOn must be nil or equal its depends_on, and account must be empty or its own.
// A discussed note takes recipe raddle when recipe is empty and its record is stored, or it carries the sketch label.
// Raddle is the one recipe such a note may take.
// With recipe raddle, a note whose record is stored keeps its record and flag,
// and it gets the sketch label back when a note write dropped it.
// A nil recordStored reports no record stored, so only the label then gives recipe raddle.
func (s *Store) promoteTo(idOrSlug any, recipe, account string, dependsOn []string, recordStored func(slug string) bool) (task Task, changed bool, err error) {
	current, ok := s.GetTask(idOrSlug)
	if !ok {
		return Task{}, false, s.notFoundError(idOrSlug)
	}
	if err := refusePromotion(current); err != nil {
		return Task{}, false, err
	}
	if current.Kind == KindTask {
		if dependsOn != nil && !slices.Equal(current.DependsOn, dependsOn) {
			return Task{}, false, fmt.Errorf("entry %q is a task already, so promote writes nothing and sets no depends_on: change it with `lym board set-deps`", current.Slug)
		}
		if account != "" && account != current.Account {
			return Task{}, false, fmt.Errorf("entry %q is a task already, so promote writes nothing and sets no account: change it with `lym board upsert '{\"slug\":\"%s\",\"account\":\"%s\"}'`", current.Slug, current.Slug, account)
		}
		return current, false, nil
	}

	incoming := current
	incoming.Kind = KindTask
	incoming.Priority = ""
	if dependsOn != nil {
		incoming.DependsOn = dependsOn
	}
	if account != "" {
		incoming.Account = account
	}
	recordHeld := current.Discussed && recordStored != nil && recordStored(current.Slug)
	if recipe == "" && current.Discussed && (recordHeld || slices.Contains(current.Labels, SketchType)) {
		recipe = shedrun.RecipeRaddle
	}
	if recipe != "" {
		incoming.Recipe = recipe
	}
	if recipe == shedrun.RecipeRaddle && recordHeld && !slices.Contains(incoming.Labels, SketchType) {
		incoming.Labels = append([]string{SketchType}, incoming.Labels...)
	}
	if err := s.validateWrite(s.tasks, incoming); err != nil {
		return Task{}, false, err
	}

	for i := range s.tasks {
		if s.tasks[i].Slug == current.Slug {
			s.tasks[i] = incoming
			break
		}
	}
	return incoming, true, nil
}

// Find returns the BriefTask entries whose slug, title, brief or body contains text, case-insensitively.
// Done entries are included; only entries carrying every label in labels are kept, in store order.
func (s *Store) Find(text string, labels []string) []BriefTask {
	needle := strings.ToLower(text)
	matches := make(map[string]bool)
	for _, t := range s.tasks {
		for _, field := range []string{t.Slug, t.Title, t.Brief, t.Body} {
			if strings.Contains(strings.ToLower(field), needle) {
				matches[t.Slug] = true
				break
			}
		}
	}

	result := []BriefTask{}
	for _, b := range s.ListTasksBrief(labels) {
		if matches[b.Slug] {
			result = append(result, b)
		}
	}
	return result
}

// ListTasksFull returns a copy of the raw task list with no enrichment.
func (s *Store) ListTasksFull() []Task {
	result := make([]Task, len(s.tasks))
	copy(result, s.tasks)
	return result
}

// UpsertTasksBatch applies multiple upserts atomically: all or none.
// Each map in tasks must name a non-empty string slug and only keys that UpsertPayloadKeys returns.
// The caller's field maps are never changed, so callers may share one payload across concurrent writes.
func (s *Store) UpsertTasksBatch(tasks []map[string]any) error {
	payloads := make([]map[string]any, len(tasks))
	for i, fields := range tasks {
		payloads[i] = maps.Clone(fields)
	}
	tasks = payloads
	for _, fields := range tasks {
		if err := validateUpsertFields(fields); err != nil {
			return err
		}
		if err := checkOwnerPayload(s, fields); err != nil {
			return err
		}
		if err := checkBeamPayload(s, fields); err != nil {
			return err
		}
		if err := checkFrontPayload(s, fields); err != nil {
			return err
		}
		if err := checkDiscussedPayload(s, fields); err != nil {
			return err
		}
	}

	snapshot := make([]Task, len(s.tasks))
	copy(snapshot, s.tasks)
	projectedSlugs := make([]string, 0, len(tasks))
	for _, fields := range tasks {
		slugVal, hasSlug := fields["slug"]
		if !hasSlug {
			return fmt.Errorf("slug key is missing in batch")
		}
		slugStr, ok := slugVal.(string)
		if !ok || slugStr == "" {
			return fmt.Errorf("slug must be a non-empty string in batch")
		}
		projectedSlugs = append(projectedSlugs, slugStr)

		foundIdx := -1
		for i, t := range snapshot {
			if t.Slug == slugStr {
				foundIdx = i
				break
			}
		}
		if foundIdx >= 0 {
			incoming, err := s.patchedEntry(snapshot[foundIdx], fields)
			if err != nil {
				return err
			}
			snapshot[foundIdx] = incoming
		} else {
			incoming, err := s.newEntry(fields, nextIDIn(snapshot))
			if err != nil {
				return err
			}
			snapshot = append(snapshot, incoming)
		}
	}

	for i, slugStr := range projectedSlugs {
		var incoming Task
		for _, t := range snapshot {
			if t.Slug == slugStr {
				incoming = t
				break
			}
		}
		if err := s.validateWrite(snapshot, incoming); err != nil {
			return err
		}
		if err := checkNotePayload(tasks[i], incoming); err != nil {
			return err
		}
	}

	s.tasks = snapshot
	return nil
}

// MergeTasks removes the removeSlugs entries, upserts one entry, and optionally sets a status.
// upsert must name a non-empty string slug and only keys that UpsertPayloadKeys returns.
// The upserted entry's issues are its own, then those of each removed entry; a merge never loses a recorded issue.
// It names the dossiers each removed entry names, and each removed dossier, unless it is an action.
// Its creation time is the oldest known among the upserted and removed entries.
// An upserted entry with no project of its own takes the project of the first removed entry the store holds.
// Every order that names a removed slug names the upserted slug once, in its place.
// So does every depends_on, bar that of a done entry or a running action.
// A wait already met is dropped instead, and the upserted entry never waits on itself.
// The holds of every action not done name the upserted slug in place of each removed open task, a running action's too.
// A moved wait or hold must close no cycle.
// A merge may remove a project only when no surviving entry names it in project.
// A removed entry the merge upserts again keeps its handle, and its park unless the upsert names parked.
// The upserted entry takes the handles and former handles of the removed entries as former handles.
// A nil setStatus skips the status update.
// If setStatus targets a missing task, MergeTasks returns an error after it has changed the store in memory,
// so the caller must not save the store.
// The caller's upsert map is never changed, so callers may share one payload across concurrent writes.
func (s *Store) MergeTasks(removeSlugs []string, upsert map[string]any, setStatus *MergeStatusUpdate) (Task, error) {
	upsert = maps.Clone(upsert)
	projected := make([]Task, 0, len(s.tasks))
	for _, t := range s.tasks {
		shouldRemove := false
		for _, slug := range removeSlugs {
			if t.Slug == slug {
				shouldRemove = true
				break
			}
		}
		if !shouldRemove {
			projected = append(projected, t)
		}
	}

	if err := validateUpsertFields(upsert); err != nil {
		return Task{}, err
	}
	if err := checkOwnerPayload(s, upsert); err != nil {
		return Task{}, err
	}
	if err := checkBeamPayload(s, upsert); err != nil {
		return Task{}, err
	}
	if err := checkFrontPayload(s, upsert); err != nil {
		return Task{}, err
	}
	if err := checkDiscussedPayload(s, upsert); err != nil {
		return Task{}, err
	}

	slugVal, hasSlug := upsert["slug"]
	if !hasSlug {
		return Task{}, fmt.Errorf("slug key is missing in merge upsert")
	}
	slugStr, ok := slugVal.(string)
	if !ok || slugStr == "" {
		return Task{}, fmt.Errorf("slug must be a non-empty string")
	}

	moveWaits(projected, s.tasks, removeSlugs, slugStr)
	moveHolds(projected, s.tasks, removeSlugs, slugStr)

	var incoming Task
	var err error

	foundIdx := -1
	for i, t := range projected {
		if t.Slug == slugStr {
			foundIdx = i
			break
		}
	}

	if foundIdx >= 0 {
		incoming, err = s.patchedEntry(projected[foundIdx], upsert)
	} else {
		incoming, err = s.newEntry(upsert, nextIDIn(projected))
	}

	if err != nil {
		return Task{}, err
	}

	incoming.Issues = s.carriedIssues(incoming.Issues, removeSlugs)
	incoming.Created = s.oldestCreated(incoming.Created, removeSlugs)
	upsert["issues"] = incoming.Issues
	if !incoming.Created.IsZero() {
		upsert["created"] = incoming.Created
	}
	if carried := s.carriedDossiers(slugStr, incoming.Dossiers, removeSlugs); len(carried) > 0 && incoming.Kind != KindAction {
		upsert[DossiersKey] = carried
	}
	if incoming.Project == "" && incoming.Kind != KindAction {
		if carried := s.firstRemovedProject(removeSlugs); carried != "" {
			incoming.Project = carried
			upsert["project"] = carried
		}
	}
	if err := s.checkRemovedProjectsUnnamed(projected, incoming, removeSlugs); err != nil {
		return Task{}, err
	}

	if err := s.validateWrite(projected, incoming); err != nil {
		return Task{}, err
	}

	// A removed entry the merge upserts again keeps its discussed flag and record stamp, as it keeps its record file.
	removedEntry, upsertedAgain := s.GetTask(slugStr)
	keepDiscussed := upsertedAgain && removedEntry.Discussed && slices.Contains(removeSlugs, slugStr)
	outsider := s.anyOutsiderText(append([]string{slugStr}, removeSlugs...))
	if _, named := upsert[parkedKey]; !named && upsertedAgain && removedEntry.Parked != "" && slices.Contains(removeSlugs, slugStr) {
		upsert[parkedKey] = removedEntry.Parked
	}

	carriedHandles := s.carriedHandles(slugStr, removeSlugs)
	moveWaits(s.tasks, s.tasks, removeSlugs, slugStr)
	moveHolds(s.tasks, s.tasks, removeSlugs, slugStr)
	for _, slug := range removeSlugs {
		s.removeEntry(slug, slug != slugStr)
	}

	upserted, err := s.UpsertTask(upsert)
	if err != nil {
		return Task{}, err
	}
	if keepDiscussed {
		i, _ := s.index(upserted.Slug)
		s.tasks[i].Discussed = true
		s.tasks[i].RecordBodySHA256 = removedEntry.RecordBodySHA256
		upserted.Discussed = true
		upserted.RecordBodySHA256 = removedEntry.RecordBodySHA256
	}
	// The kept entry holds every merged entry's text, so it carries the outsider mark when any of them did.
	if outsider {
		i, _ := s.index(upserted.Slug)
		s.tasks[i].OutsiderText = true
		upserted.OutsiderText = true
	}
	// It keeps its place in the release queue too.
	// A queued entry with no release stamp is placed by its creation date, which the merge may move.
	// That date therefore becomes its stamp.
	if upsertedAgain && slices.Contains(removeSlugs, slugStr) {
		released := removedEntry.Released
		if Queued(removedEntry) {
			released = queueTime(removedEntry)
		}
		i, _ := s.index(upserted.Slug)
		s.tasks[i].Released = released
		upserted.Released = released
		s.tasks[i].Handle = removedEntry.Handle
		upserted.Handle = removedEntry.Handle
	}
	if len(carriedHandles) > 0 {
		i, _ := s.index(upserted.Slug)
		upserted.FormerHandles = slices.Concat(upserted.FormerHandles, carriedHandles)
		s.tasks[i].FormerHandles = upserted.FormerHandles
	}
	s.mergeOrders(removeSlugs, upserted.Slug)

	if setStatus != nil {
		if err := s.SetStatus(setStatus.Selector, setStatus.Status); err != nil {
			return Task{}, err
		}
	}

	return upserted, nil
}
