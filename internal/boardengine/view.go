// view.go defines the projection of a whole board, the function that builds it, and the revision of an entry.

package boardengine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
)

// BoardDataFile is the name of the file that holds the view projection as a script.
const BoardDataFile = "board-data.js"

// boardDataPrefix and boardDataSuffix wrap the projection's JSON into a script that assigns it to window.BOARD.
const (
	boardDataPrefix = "window.BOARD = "
	boardDataSuffix = ";\n"
)

// doneHeading is the name of the section that holds the done entries.
const doneHeading = "Done"

// BoardView is the projection of the whole board a viewer reads.
// An open entry's section, owner and unmet dependencies are the ones the markdown board files show.
// An open project's parent is the one the README nests it under.
// An open task or note in a done project stands under that project, which the README leaves out.
// It also holds the done entries, which the README leaves out, under a Done section of their own.
type BoardView struct {
	// Rendered is the time the view was built, in RFC 3339 UTC.
	Rendered   string `json:"rendered"`
	PrimeOwner string `json:"prime_owner"`
	// Types and Areas are the configured type and area labels, in the order the configuration lists them.
	Types []string `json:"types"`
	Areas []string `json:"areas"`
	// Sections are the section names the entries occupy, in a fixed order with Done last.
	Sections []string `json:"sections"`
	// Projects are the root and every open project, each after the project it stands under, then every done project.
	// A done project's entries and done projects stand under it, but an open project in it stands under the root.
	Projects []ViewProject `json:"projects"`
	// Entries are every task and note, done ones included, in render order.
	Entries []ViewEntry `json:"entries"`
}

// ViewProject is one project of a BoardView.
type ViewProject struct {
	Handle string   `json:"handle"`
	Slug   string   `json:"slug"`
	Title  string   `json:"title"`
	Brief  string   `json:"brief"`
	Labels []string `json:"labels"`
	// Parent is the handle of the project this one stands under, empty for the root.
	Parent string `json:"parent"`
	// DesignFile is the name of the project's design file, empty when it has none.
	DesignFile string `json:"design_file"`
	// DossierFiles are the paths, relative to the board directory, of the reports of the dossiers the project came from.
	DossierFiles []string `json:"dossier_files,omitempty"`
	// Done reports whether the project is done.
	Done bool `json:"done"`
	// Owner is the project's effective owner, the prime owner for the root.
	Owner   string `json:"owner"`
	Created string `json:"created"`
	// Beam reports whether the project is a beam.
	Beam bool `json:"beam"`
	// Lane is the lane the project's tasks start in, empty for the plain release queue.
	Lane string `json:"lane"`
	// Parked is the project's own park reason or that of a project above it, empty when none holds it.
	Parked string `json:"parked"`
	// Goal is what a goal project shows of its goal, nil for every other project.
	Goal *GoalView `json:"goal"`
}

// ViewEntry is one task or note of a BoardView.
type ViewEntry struct {
	Handle string `json:"handle"`
	Slug   string `json:"slug"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	// Types and Areas split the entry's labels by the configured type labels.
	Types []string `json:"types"`
	Areas []string `json:"areas"`
	// Status is empty for an entry with none.
	// It is done for an action whose script has succeeded, also while the action still holds what waits on it.
	Status string `json:"status"`
	// Project is the handle of the entry's project, the root's for none, and empty for an action, which stands under none.
	Project string `json:"project"`
	// Section is the section an open entry stands under, and Done for a done one.
	// Every action, done or not, stands under Actions.
	Section string `json:"section"`
	// WaitsOn lists the handles of the entry's unmet dependencies, the slug for one the board holds no handle for.
	WaitsOn []string `json:"waits_on"`
	// Queue is a released task's 1-based place in its parent's release queue, 0 for every other entry.
	Queue int    `json:"queue"`
	Brief string `json:"brief"`
	Body  string `json:"body"`
	// Owner is the entry's effective owner.
	Owner string `json:"owner"`
	// Recipe is a task's recipe with the default applied, empty for a note.
	Recipe string `json:"recipe"`
	// Account is the account a running task runs on, in plain text, such as A [1].
	// It is empty for every other entry, and when the view was built with no account settings.
	Account string `json:"account"`
	Created string `json:"created"`
	Revised string `json:"revised"`
	// DesignFile and DecisionFile are the file names that exist for the entry, empty when it has none.
	DesignFile   string `json:"design_file"`
	DecisionFile string `json:"decision_file"`
	// DossierFiles are the paths, relative to the board directory, of the reports of the dossiers the entry came from.
	DossierFiles []string `json:"dossier_files,omitempty"`
	// Revision is EntryRevision of the stored entry.
	Revision string `json:"revision"`
	// Priority is the stored priority, empty for normal.
	Priority string `json:"priority"`
	// Profile is the task's run profile, empty for none.
	Profile string `json:"profile"`
	// At is where the run of an entry in the Running section stands, in plain text.
	// It is empty for every other entry.
	At string `json:"at"`
	// Parked is the reason of the park the entry stands under, empty when none holds it or the entry is done.
	Parked string `json:"parked"`
	// ParkedBy is the handle of the project whose park it is, empty for the entry's own park.
	ParkedBy string `json:"parked_by"`
	// DependsOn lists every stored dependency slug, met or not.
	DependsOn []string `json:"depends_on"`
	// ParentBeam is the slug of the beam the entry belongs to, empty for the prime.
	// Entries with the same value share one release queue.
	ParentBeam string `json:"parent_beam"`
	// Front is the stored front flag, since a front task takes no queue move.
	Front bool `json:"front"`
	// Script is the name of the script an action runs, empty for every other entry.
	Script string `json:"script"`
	// WaitedOnBy lists the handles of the entries that wait on an action, none for every other entry.
	// The handle of a task whose landing the action holds is followed by a mark, as in `T4 (held)`.
	WaitedOnBy []string `json:"waited_on_by"`
	// Settled is how the last run of an action's script ended, in plain text: its commit, its time and its failure.
	// It is empty for an action whose last run has not ended since its last release, and for every other entry.
	Settled string `json:"settled"`
	// Failure is what failed in the last settled run of an action's script.
	// It is empty when nothing did, and for every other entry.
	Failure string `json:"failure"`
	// Recurrence is the text of a chore's Recurrence, empty for every other entry.
	Recurrence string `json:"recurrence"`
	// NextFiling is the NextText of a chore's Recurrence, empty for every other entry.
	NextFiling string `json:"next_filing"`
	// Chore is the slug of the chore that filed the task, empty for every other entry.
	Chore string `json:"chore"`
}

// EntryRevision returns the revision of t: the lowercase hex SHA-256 of its JSON encoding.
// The encoding holds every stored field and the unknown keys, so any change to the stored entry changes the revision.
func EntryRevision(t Task) string {
	// A Task always encodes, so the error is unreachable.
	data, _ := json.Marshal(t)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// buildView projects the board.
// Every entry's revision is taken over its stored copy in stored, while its decision file follows the copy in rendered.
// modes holds the settings that give each running task's account; nil leaves every entry's account empty.
func buildView(stored, rendered []Task, primeOwner string, out Outputs, now time.Time, modes *BeamModes) (BoardView, error) {
	ordered, err := RenderOrder(rendered, out.Foreign)
	if err != nil {
		return BoardView{}, err
	}
	board := newBoardView(ordered, primeOwner, out, now)
	board.modes = modes
	storedBySlug := make(map[string]Task, len(stored))
	for _, task := range stored {
		storedBySlug[task.Slug] = task
	}

	renderedTasks := make([]Task, len(ordered))
	for i, twl := range ordered {
		renderedTasks[i] = twl.Task
	}
	entries := []ViewEntry{}
	for _, twl := range ordered {
		if twl.Kind == KindProject {
			continue
		}
		entry := board.viewEntry(twl, storedBySlug[twl.Slug])
		entry.ParentBeam = ParentBeam(renderedTasks, twl.Slug)
		entries = append(entries, entry)
	}
	return BoardView{
		Rendered:   now.UTC().Format(time.RFC3339),
		PrimeOwner: primeOwner,
		Types:      nonNil(out.Types),
		Areas:      nonNil(out.Labels),
		Sections:   board.sectionsOccupiedBy(entries),
		Projects:   board.viewProjects(),
		Entries:    entries,
	}, nil
}

// boardDataScript returns the script that assigns view as JSON to window.BOARD.
// The JSON keeps Go's HTML escaping, so a closing script tag in a body cannot end the script early.
func boardDataScript(view BoardView) (string, error) {
	data, err := json.Marshal(view)
	if err != nil {
		return "", fmt.Errorf("encode the board view: %w", err)
	}
	return boardDataPrefix + string(data) + boardDataSuffix, nil
}

// nonNil returns values, or an empty slice when values is nil, so a list encodes as [] and never null.
func nonNil(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// viewProjects lists the root, then every open project in tree order, then every done project in board order.
// Every project but the root carries the handle of the project it stands under.
// That is the project it belongs to, but the root for an open project that belongs to a done one.
func (b boardView) viewProjects() []ViewProject {
	projects := []ViewProject{{
		Handle: rootProject.Handle, Slug: RootSubject, Title: rootProject.Title, Labels: []string{}, Owner: b.primeOwner,
	}}
	add := func(project Task, parentHandle string, done bool) {
		parked, _ := b.parks.Of(project.Slug)
		projects = append(projects, ViewProject{
			Handle:       project.Handle,
			Slug:         project.Slug,
			Title:        project.Title,
			Brief:        project.Brief,
			Labels:       nonNil(project.Labels),
			Parent:       parentHandle,
			DesignFile:   b.designFile(project),
			DossierFiles: dossierFiles(project),
			Done:         done,
			Owner:        b.ownerOf(project.Slug),
			Created:      timeText(project.Created),
			Beam:         project.Beam,
			Lane:         project.Lane,
			Parked:       parked,
			Goal:         goalViewOf(project, b.parks, b.goals, b.now),
		})
	}
	var walk func(parent Task)
	walk = func(parent Task) {
		for _, child := range b.childProjects(parent) {
			add(child.Task, parent.Handle, false)
			walk(child.Task)
		}
	}
	walk(rootProject)
	for _, twl := range b.ordered {
		if twl.Kind == KindProject && isDone(twl.Task) {
			add(twl.Task, b.projectHandle(twl.Task), true)
		}
	}
	return projects
}

// viewEntry projects one task, note or action.
// storedEntry is the entry as stored, which its revision covers.
func (b boardView) viewEntry(twl TaskWithLayer, storedEntry Task) ViewEntry {
	recurrence := recurrenceOf(twl.Task, b.parks, b.goals, b.now)
	entry := ViewEntry{
		Handle:     twl.Handle,
		Slug:       twl.Slug,
		Title:      twl.Title,
		Kind:       twl.Kind,
		Types:      []string{},
		Areas:      []string{},
		Project:    b.projectHandle(twl.Task),
		Section:    b.sectionOf(twl),
		WaitsOn:    []string{},
		Queue:      b.queue[twl.Slug],
		Brief:      twl.Brief,
		Body:       twl.Body,
		Owner:      b.ownerOf(twl.Slug),
		Account:    b.accountText(twl.Task),
		Created:    timeText(twl.Created),
		Revised:    timeText(twl.Revised),
		DesignFile: b.designFile(twl.Task),
		Revision:   EntryRevision(storedEntry),
		Priority:   twl.Priority,
		Profile:    twl.Profile,
		DependsOn:  append([]string{}, twl.DependsOn...),
		Front:      twl.Front,
		Script:     twl.Script,
		WaitedOnBy: []string{},
		Settled:    actionSettledText(twl.Task),
		Failure:    twl.ActionFailure,
		Recurrence: recurrence.Text,
		NextFiling: recurrence.NextText,
		Chore:      twl.Chore,
	}
	if entry.Section == runningHeading && twl.Status != nil {
		entry.At = atText(twl.Task)
	}
	if !isDone(twl.Task) {
		reason, parkedBy := b.parks.Of(twl.Slug)
		entry.Parked = reason
		if parkedBy != twl.Slug {
			entry.ParkedBy = b.projectHandleOf(parkedBy)
		}
	}
	for _, label := range twl.Labels {
		if slices.Contains(b.out.Types, label) {
			entry.Types = append(entry.Types, label)
		} else {
			entry.Areas = append(entry.Areas, label)
		}
	}
	if status := shownStatus(twl.Task); status != nil {
		entry.Status = *status
	}
	if twl.Kind == KindTask {
		entry.Recipe = b.out.recipeOf(twl.Task)
	}
	if twl.Kind == KindAction {
		entry.Project = ""
		for _, waiting := range b.waitedOnBy(twl.Task) {
			name, _ := b.waitName(waiting)
			entry.WaitedOnBy = append(entry.WaitedOnBy, name+heldMark(twl.Task, waiting))
		}
	}
	if twl.Discussed {
		entry.DecisionFile = DecisionFileName(twl.Slug)
	}
	entry.DossierFiles = dossierFiles(twl.Task)
	for _, dep := range b.unmetDependencies(twl.Task) {
		name, _ := b.waitName(dep)
		entry.WaitsOn = append(entry.WaitsOn, name)
	}
	return entry
}

// projectHandle is the handle of the project t belongs to, the root's for none or for one the board does not hold.
func (b boardView) projectHandle(t Task) string {
	if project, found := b.bySlug[t.Project]; found && project.Handle != "" {
		return project.Handle
	}
	return rootProject.Handle
}

// projectHandleOf is the handle of the project slug names, empty for none or for one the board does not hold.
func (b boardView) projectHandleOf(slug string) string {
	return b.bySlug[slug].Handle
}

// atText is where t's run stands: the producer alone while it is running, else the whole run status.
// The plan-ahead text follows it when t has any.
// t must carry a status.
func atText(t Task) string {
	text := *t.Status
	if state, producer, _ := strings.Cut(text, runStatusSeparator); state == runningState {
		text = producer
	}
	if ahead := aheadText(t); ahead != "" {
		text += aheadSeparator + ahead
	}
	return text
}

// designFile is the name of t's design file, empty when t has no body and so no file.
func (b boardView) designFile(t Task) string {
	if t.Body == "" {
		return ""
	}
	return b.out.DesignPrefix + t.Slug + designFileSuffix
}

// timeText is t in RFC 3339 UTC, empty when t is unknown.
func timeText(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

// sectionOf is the name of the section twl stands under:
// Actions for an action, Done for any other done entry, else the section of its layer or note type.
func (b boardView) sectionOf(twl TaskWithLayer) string {
	switch {
	case twl.Kind == KindAction:
		return actionsHeading
	case isDone(twl.Task):
		return doneHeading
	case twl.Kind == KindNote:
		return noteSectionName(noteType(twl.Task, b.out.Types))
	case twl.Layer == runningLayer:
		return runningHeading
	case twl.Layer == readyLayer:
		return readyHeading
	}
	return layerHeading(twl.Layer)
}

// noteSectionName is the section heading of a note type label, Other for none.
func noteSectionName(typeLabel string) string {
	if typeLabel == "" {
		return otherNotesHeading
	}
	return typeHeading(typeLabel)
}

// sectionsOccupiedBy lists the section names entries stand under, in the order below.
// Actions, Running, Ready, the dependency layers, Independent, Draft, the note sections, Done.
func (b boardView) sectionsOccupiedBy(entries []ViewEntry) []string {
	order := []string{actionsHeading, runningHeading, readyHeading}
	for letter := 'A'; letter <= 'Y'; letter++ {
		order = append(order, layerHeading(string(letter)))
	}
	order = append(order, layerHeading(isolatedLayer), layerHeading(draftLayer))
	for _, typeLabel := range notesTypeOrder(b.out.Types) {
		order = append(order, noteSectionName(typeLabel))
	}
	order = append(order, doneHeading)

	occupied := make(map[string]bool, len(entries))
	for _, entry := range entries {
		occupied[entry.Section] = true
	}
	sections := []string{}
	for _, name := range order {
		if occupied[name] {
			sections = append(sections, name)
			// A name is listed once, whichever slot of the order it fills.
			occupied[name] = false
		}
	}
	return sections
}
