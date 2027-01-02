// handles.go — an entry's short handle, such as T4 or B2: its letter, its parse, and its assignment across entries.
// It also holds the titles that carry handles:
// a run window's name, and a console window's title with its project's handle.

package boardengine

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/consoletitle"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/logger"
)

// Handle is an entry's short name, a letter and a number such as T4 or B2, or empty when the entry has none.
type Handle string

// taskHandleLetter is the letter of every task's handle.
const taskHandleLetter = "T"

// projectHandleLetter is the letter of every project's handle.
const projectHandleLetter = "P"

// actionHandleLetter is the letter of every action's handle.
const actionHandleLetter = "A"

// typeHandleLetter returns the handle letter of a note carrying the type label typeLabel:
// the label's first letter, upper-cased.
func typeHandleLetter(typeLabel string) string {
	first, _ := utf8.DecodeRuneInString(typeLabel)
	return string(unicode.ToUpper(first))
}

// validateTypeLetters returns nil when every type label begins with a letter and gives its notes a handle letter
// that no other type takes, nor the letter of tasks, projects or actions.
func validateTypeLetters(types []Label) error {
	owner := map[string]string{taskHandleLetter: "tasks", projectHandleLetter: "projects", actionHandleLetter: "actions"}
	for _, typeLabel := range types {
		first, _ := utf8.DecodeRuneInString(typeLabel.Name)
		if !unicode.IsLetter(first) {
			return fmt.Errorf("board.yaml: type label %q does not begin with a letter, and a note's handle letter is the first letter of its type: rename the type label", typeLabel.Name)
		}
		letter := typeHandleLetter(typeLabel.Name)
		if taken, ok := owner[letter]; ok {
			return fmt.Errorf("board.yaml: type label %q takes handle letter %s, which %s already take, and each type needs a letter of its own: rename one of the type labels", typeLabel.Name, letter, taken)
		}
		owner[letter] = fmt.Sprintf("notes of type %q", typeLabel.Name)
	}
	return nil
}

// ParseHandle splits handle into its upper-cased letter and its number.
// It reports whether handle has the shape of one letter and a positive number, and the letter may be in either case.
func ParseHandle(handle string) (string, int, bool) {
	first, size := utf8.DecodeRuneInString(handle)
	if !unicode.IsLetter(first) {
		return "", 0, false
	}
	digits := handle[size:]
	if digits == "" || strings.TrimLeft(digits, "0123456789") != "" || digits[0] == '0' {
		return "", 0, false
	}
	number, err := strconv.Atoi(digits)
	if err != nil {
		return "", 0, false
	}
	return string(unicode.ToUpper(first)), number, true
}

// handleLetter returns the handle letter t takes and whether it can be decided.
// A task, a project and an action each take the letter of their kind.
// A note takes the letter of its first type label,
// and it is undecided without a vocabulary or when it carries no configured type label.
func handleLetter(t Task, vocab *Vocabulary) (string, bool) {
	switch t.Kind {
	case KindTask:
		return taskHandleLetter, true
	case KindProject:
		return projectHandleLetter, true
	case KindAction:
		return actionHandleLetter, true
	}
	if vocab == nil {
		return "", false
	}
	for _, label := range t.Labels {
		if vocab.IsType(label) {
			return typeHandleLetter(label), true
		}
	}
	return "", false
}

// formerHandlesKey is the board.json key of Task.FormerHandles.
const formerHandlesKey = "former_handles"

// handleReuseWait is how long no entry has held a handle before a new entry can get it.
const handleReuseWait = 24 * time.Hour

// assignHandles gives a new handle to each entry of the store that needs one.
// An entry needs one when its handle is missing, of another letter, or held by an entry of lower id.
// The entries that need one are taken in id order,
// and each gets the lowest number of its letter that has been free for handleReuseWait, else one above the letter's mark.
// An entry whose handle is replaced by one of another letter keeps the old one among its former handles.
// Every other entry keeps its handle, except that an entry whose letter cannot be decided
// loses its handle when an entry of lower id already holds it.
// A handle leads to one entry afterwards: a former handle that another entry holds is dropped.
// Each number up to its letter's mark that no entry holds has a free time afterwards: now when it had none.
func (s *Store) assignHandles() {
	now := entryTime(s.now())
	order := make([]int, len(s.tasks))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return s.tasks[a].ID - s.tasks[b].ID })
	s.raiseHandleMarks()

	claimed := map[string]bool{}
	claim := func(letter string, number int) bool {
		handle := letter + strconv.Itoa(number)
		if claimed[handle] {
			return false
		}
		claimed[handle] = true
		return true
	}

	var pending []int
	for _, i := range order {
		letter, decided := handleLetter(s.tasks[i], s.vocab)
		stored, number, parsed := ParseHandle(s.tasks[i].Handle)
		switch {
		case !decided:
			if parsed && !claim(stored, number) {
				s.tasks[i].Handle = ""
			}
		case parsed && stored == letter && claim(letter, number):
		default:
			pending = append(pending, i)
		}
	}
	s.settleFreedHandles(claimed, now)
	for _, i := range pending {
		letter, _ := handleLetter(s.tasks[i], s.vocab)
		if stored, _, parsed := ParseHandle(s.tasks[i].Handle); parsed && stored != letter {
			s.tasks[i].FormerHandles = append(slices.Clone(s.tasks[i].FormerHandles), s.tasks[i].Handle)
		}
		number := s.takeHandleNumber(letter, now)
		s.tasks[i].Handle = letter + strconv.Itoa(number)
		claim(letter, number)
	}
	for _, i := range order {
		s.tasks[i].FormerHandles = slices.DeleteFunc(slices.Clone(s.tasks[i].FormerHandles), func(former string) bool {
			letter, number, parsed := ParseHandle(former)
			return !parsed || !claim(letter, number)
		})
	}
	s.lowerHandleMarks(claimed, now)
}

// raiseHandleMarks raises each letter's mark to the highest number under it that an entry of the store holds or held,
// or that has a free time.
func (s *Store) raiseHandleMarks() {
	if s.handleMarks == nil {
		s.handleMarks = map[string]int{}
	}
	raise := func(handle string) {
		if letter, number, parsed := ParseHandle(handle); parsed {
			s.handleMarks[letter] = max(s.handleMarks[letter], number)
		}
	}
	for _, task := range s.tasks {
		raise(task.Handle)
		for _, former := range task.FormerHandles {
			raise(former)
		}
	}
	for handle := range s.handleFreed {
		raise(handle)
	}
}

// settleFreedHandles leaves a free time for exactly the numbers up to each letter's mark that are not in held.
// A number keeps the time it has, and one with none gets now.
func (s *Store) settleFreedHandles(held map[string]bool, now time.Time) {
	settled := map[string]time.Time{}
	for letter, mark := range s.handleMarks {
		for number := 1; number <= mark; number++ {
			handle := letter + strconv.Itoa(number)
			if held[handle] {
				continue
			}
			// An older lym frees a number without recording when, so a missing time never reads as long ago.
			freed, known := s.handleFreed[handle]
			if !known {
				freed = now
			}
			settled[handle] = freed
		}
	}
	s.handleFreed = settled
}

// takeHandleNumber returns the number a new entry under letter gets, and records it as no longer free.
// It raises the letter's mark when no number up to the mark can be given out at now.
func (s *Store) takeHandleNumber(letter string, now time.Time) int {
	for number := 1; number <= s.handleMarks[letter]; number++ {
		if handle := letter + strconv.Itoa(number); s.waitedOut(handle, now) {
			delete(s.handleFreed, handle)
			return number
		}
	}
	s.handleMarks[letter]++
	return s.handleMarks[letter]
}

// lowerHandleMarks lowers each letter's mark past the highest numbers that can be given out at now.
// Those numbers lose their free times.
// It stops at a number in named, the handles that lead to an entry.
func (s *Store) lowerHandleMarks(named map[string]bool, now time.Time) {
	for letter, mark := range s.handleMarks {
		for ; mark > 0; mark-- {
			handle := letter + strconv.Itoa(mark)
			if named[handle] || !s.waitedOut(handle, now) {
				break
			}
			delete(s.handleFreed, handle)
		}
		s.handleMarks[letter] = mark
		if mark == 0 {
			delete(s.handleMarks, letter)
		}
	}
}

// waitedOut reports whether handle has a free time and has been free for handleReuseWait at now.
func (s *Store) waitedOut(handle string, now time.Time) bool {
	freed, free := s.handleFreed[handle]
	return free && !now.Before(freed.Add(handleReuseWait))
}

// canGiveOut reports whether the store can give handle to a new entry now.
// It is false for an empty handle and one of another shape.
func (s *Store) canGiveOut(handle string) bool {
	letter, number, parsed := ParseHandle(handle)
	return parsed && (number > s.handleMarks[letter] || s.waitedOut(handle, entryTime(s.now())))
}

// takeFreedTimes takes over the free times that the board.json commit sets and the board.json parent does not hold.
// A handle that has a free time in the store too keeps the later of the two.
func (s *Store) takeFreedTimes(parent, commit []byte) error {
	before, err := parseFreedHandles(parent)
	if err != nil {
		return fmt.Errorf("parent %s: %w", boardFile, err)
	}
	after, err := parseFreedHandles(commit)
	if err != nil {
		return fmt.Errorf("commit %s: %w", boardFile, err)
	}
	for handle, freed := range after {
		if !freed.Equal(before[handle]) && freed.After(s.handleFreed[handle]) {
			s.handleFreed[handle] = freed
		}
	}
	return nil
}

// parseFreedHandles decodes the free times of the handles in a board.json read from a commit.
// An absent or empty file, or an absent key, yields none.
func parseFreedHandles(data []byte) (map[string]time.Time, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, nil
	}
	var decoded struct {
		HandleFreed map[string]time.Time `json:"handle_freed"`
	}
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, err
	}
	return decoded.HandleFreed, nil
}

// formerHolder returns the entry that held the handle selector names before it got its present one.
// A selector that is no Handle matches none.
func (s *Store) formerHolder(selector any) (Task, bool) {
	handle, isHandle := selector.(Handle)
	if !isHandle {
		return Task{}, false
	}
	letter, number, parsed := ParseHandle(string(handle))
	if !parsed {
		return Task{}, false
	}
	named := letter + strconv.Itoa(number)
	for _, task := range s.tasks {
		if slices.Contains(task.FormerHandles, named) {
			return task, true
		}
	}
	return Task{}, false
}

// notFoundError returns the refusal of a write whose selector names no entry; it wraps ErrTaskNotFound.
// For a handle an entry held before, it names the entry's slug, and its present handle when it has one.
func (s *Store) notFoundError(selector any) error {
	moved, held := s.formerHolder(selector)
	switch {
	case !held:
		return fmt.Errorf("%w: %v", ErrTaskNotFound, selector)
	case moved.Handle == "":
		return fmt.Errorf("%w: %v: that handle's entry is now %q; way forward: name it by that slug",
			ErrTaskNotFound, selector, moved.Slug)
	}
	return fmt.Errorf("%w: %v: that entry's handle is now %s; way forward: name it by that handle or its slug %q",
		ErrTaskNotFound, selector, moved.Handle, moved.Slug)
}

// notFoundErrorWithListHint returns the refusal of a write whose selector names no entry.
// A selector that is no handle an entry held before gets a hint to list the board.
func (s *Store) notFoundErrorWithListHint(selector any) error {
	if _, held := s.formerHolder(selector); held {
		return s.notFoundError(selector)
	}
	return fmt.Errorf("%w: check the slug, id or handle with lym board list", s.notFoundError(selector))
}

// handleTitleSeparator joins an entry's handle to the name it opens in a title.
const handleTitleSeparator = ": "

// TitleWithHandle returns name prefixed with the handle of the entry with slug on the board in boardDir.
// The result reads `<handle>: <name>`.
// It returns name alone if the board holds no entry with slug, or that entry has no handle.
// An unreadable board is only logged as a warning, and name alone is returned.
func TitleWithHandle(boardDir, slug, name string) string {
	tasks, err := ReadTasks(boardDir)
	if err != nil {
		logger.Warn("board: could not read the board for a title's handle; titling with the name alone", "slug", slug, "name", name, "cause", err)
		return name
	}
	for _, task := range tasks {
		if task.Slug == slug && task.Handle != "" {
			return task.Handle + handleTitleSeparator + name
		}
	}
	return name
}

// WorkspaceFolderNames returns the hub workspace folder name of each entry that belongs to a project, keyed by slug.
// The name reads `<P#>: <slug>`, the project's handle read from the board of the hub at hubPath at the call.
// An entry with no project, or whose project the board does not hold with a handle, is left out.
// An unreadable board is only logged as a warning, and names no entry.
func WorkspaceFolderNames(hubPath string) map[string]string {
	tasks, err := ReadTasks(fabriclayout.BoardDir(hubPath))
	if err != nil {
		logger.Warn("board: could not read the board for the workspace folders' project handles; naming them by slug", "cause", err)
		return nil
	}
	handles := make(map[string]string, len(tasks))
	for _, task := range tasks {
		handles[task.Slug] = task.Handle
	}
	names := map[string]string{}
	for _, task := range tasks {
		if handle := handles[task.Project]; task.Project != "" && handle != "" {
			names[task.Slug] = handle + handleTitleSeparator + task.Slug
		}
	}
	return names
}

// ConsoleWindowTitle returns the console window title of the worktree slug in the hub at hubPath.
// The window is a VS Code window or a desktop terminal window.
// primeName is the slug of the hub's prime.
// The windows of the prime and of a beam open with `ORCH`: the prime's reads `ORCH [<shortname>:P0] root`,
// and a beam's reads `ORCH [<shortname>:<P#>] <slug>`.
// A task's title reads `<T#> [<shortname>:<P#>] <slug>`.
// The shortname is the hub's recorded one, and the handles are those the board holds at the call:
// <P#> is the handle of the nearest open beam above the entry, else of its project, else the root project's `P0`.
// A part the hub or board does not give is left out.
// A board that cannot be read is only logged;
// every worktree but the prime is then titled by its slug alone, after the shortname.
func ConsoleWindowTitle(hubPath, primeName, slug string) string {
	return worktreeWindowTitle(hubPath, primeName, slug, slug, consoletitle.OrchLead)
}

// RecipeWindowTitle returns the status window title for a run of recipe on the worktree slug in the hub at hubPath.
// A task's title reads `<T#> [<shortname>:<P#>] <recipe>`, and a beam's reads `[<shortname>:<P#>] <recipe>`.
// The shortname is the hub's recorded one, and the handles are those the board holds at the call.
// A part the hub or board does not give is left out.
// A board that cannot be read is only logged, and the title then has no handles.
func RecipeWindowTitle(hubPath, slug, recipe string) string {
	return worktreeWindowTitle(hubPath, "", slug, recipe, "")
}

// worktreeWindowTitle returns the console title of the worktree slug, with name where the slug stands.
// It opens the prime's and a beam's title with orchLead, and it names the prime by the root project.
func worktreeWindowTitle(hubPath, primeName, slug, name, orchLead string) string {
	shortname, _ := fabricengine.ReadShortname(fabriclayout.BoltDir(hubPath))
	if primeName != "" && slug == primeName {
		return consoletitle.Title(orchLead, shortname, rootProject.Handle, RootSubject)
	}
	tasks, err := ReadTasks(fabriclayout.BoardDir(hubPath))
	if err != nil {
		logger.Warn("board: could not read the board for a window title's handles; titling without them", "slug", slug, "cause", err)
		return consoletitle.Title("", shortname, "", name)
	}
	bySlug := make(map[string]Task, len(tasks))
	for _, task := range tasks {
		bySlug[task.Slug] = task
	}
	entry, onBoard := bySlug[slug]
	if !onBoard {
		return consoletitle.Title("", shortname, "", name)
	}
	if entry.Kind == KindProject && entry.Beam {
		return consoletitle.Title(orchLead, shortname, entry.Handle, name)
	}
	project := ParentBeam(tasks, slug)
	if project == "" {
		project = entry.Project
	}
	projectHandle := rootProject.Handle
	if project != "" {
		projectHandle = bySlug[project].Handle
	}
	return consoletitle.Title(entry.Handle, shortname, projectHandle, name)
}

// compareHandles orders two handles by letter, then by number.
// An unparsable or empty handle sorts after every parsable one.
func compareHandles(a, b string) int {
	letterA, numberA, okA := ParseHandle(a)
	letterB, numberB, okB := ParseHandle(b)
	switch {
	case okA != okB:
		if okA {
			return -1
		}
		return 1
	case !okA:
		return 0
	}
	if c := strings.Compare(letterA, letterB); c != 0 {
		return c
	}
	return numberA - numberB
}
