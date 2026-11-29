// view.go builds the board's view projection, the content of board-data.js that a board page reads.
// Its entries and projects come from the boardView the README renders from, so a page recomputes no placement.
// It also gives the revision of each entry and of the board, which a write checks against the state a page read.

package boardengine

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// BoardDataFile is the render output that holds the view projection as a script.
const BoardDataFile = "board-data.js"

const (
	// boardDataPrefix opens BoardDataFile: the script assigns the projection to window.BOARD.
	boardDataPrefix = "window.BOARD = "
	// boardDataSuffix closes BoardDataFile after the projection's JSON.
	boardDataSuffix = ";\n"
)

// BoardView is the view projection of a board: everything a board page shows, with its placement already computed.
type BoardView struct {
	// Rendered is the render time, in RFC 3339 and UTC.
	Rendered string `json:"rendered"`
	// PrimeOwner is the machine that owns the hub's prime, empty when none is recorded.
	PrimeOwner string `json:"prime_owner"`
	// Types are the configured type labels in order.
	Types []string `json:"types"`
	// Areas are the configured area labels in board.yaml order.
	Areas []string `json:"areas"`
	// Sections are the names of the README sections the entries sit in, in the README's order.
	Sections []string `json:"sections"`
	// Projects are the root project and every open project, each listed after its parent.
	Projects []ViewProject `json:"projects"`
	// Entries are every task and note, done ones included, in the README's order.
	Entries []ViewEntry `json:"entries"`
}

// ViewProject is one project of a BoardView.
type ViewProject struct {
	Handle string   `json:"handle"`
	Slug   string   `json:"slug"`
	Title  string   `json:"title"`
	Brief  string   `json:"brief"`
	Labels []string `json:"labels"`
	// Parent is the handle of the project this one sits under; the root's direct children name P0.
	Parent string `json:"parent"`
	// DesignFile is the name of the project's design file, empty when it has no body.
	DesignFile string `json:"design_file"`
}

// ViewEntry is one task or note of a BoardView.
type ViewEntry struct {
	Handle string `json:"handle"`
	Slug   string `json:"slug"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	// Types are the entry's labels that are configured type labels.
	Types []string `json:"types"`
	// Areas are the entry's other labels.
	Areas []string `json:"areas"`
	// Status is empty when the entry has none.
	Status string `json:"status"`
	// Project is the handle of the entry's project, P0 for none.
	Project string `json:"project"`
	// Section is the name of the README section the entry sits in.
	Section string `json:"section"`
	// DependsOn holds the slug of every dependency, met or not.
	DependsOn []string `json:"depends_on"`
	// WaitsOn holds the handle of each unmet dependency, or its slug where the board holds no handle for it.
	WaitsOn    []string  `json:"waits_on"`
	Brief      string    `json:"brief"`
	Body       string    `json:"body"`
	Owner      string    `json:"owner"`
	Recipe     string    `json:"recipe"`
	Created    time.Time `json:"created,omitzero"`
	Revised    time.Time `json:"revised,omitzero"`
	DesignFile string    `json:"design_file"`
	// DecisionFile is the name of the decision record, empty when the entry has none.
	DecisionFile string `json:"decision_file"`
	// Revision is the entry's revision, as EntryRevision gives it over the stored entry.
	Revision string `json:"revision"`
}

// EntryRevision returns the revision of the entry t: the hex SHA-256 of its JSON encoding.
// The encoding covers every stored field, status included; nothing is stored for it, so it is derived on read.
func EntryRevision(t Task) (string, error) {
	data, err := json.Marshal(t)
	if err != nil {
		return "", fmt.Errorf("encode entry %q for its revision: %w", t.Slug, err)
	}
	return hexSHA256(data), nil
}

// BoardRevision returns the hex SHA-256 of board.json's bytes under boardPath, or "" when the file is absent.
func BoardRevision(boardPath string) (string, error) {
	data, err := os.ReadFile(filepath.Join(boardPath, boardFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read %s for its revision: %w", boardFile, err)
	}
	return hexSHA256(data), nil
}

// View returns the board's view projection, the state a board page reads.
// It loads the store and runs the load migrations on it without saving,
// so the revisions it gives are the ones a write section checks.
func (b *Board) View() (BoardView, error) {
	store, err := b.loadStore()
	if err != nil {
		return BoardView{}, err
	}
	migrateLoaded(store)
	stored := store.Tasks()
	ordered, err := RenderOrder(withMissingRecordsUndiscussed(b.boardPath, stored))
	if err != nil {
		return BoardView{}, err
	}
	return buildView(stored, newBoardView(ordered, store.primeOwner, b.out, b.now()))
}

// migrateLoaded runs the load migrations on a store that a write section or a view has just loaded, in place.
// A write section saves the store afterwards; a view never saves it.
func migrateLoaded(store *Store) {
	migrateDraftStatus(store)
	migrateDiscussedStatus(store)
}

// buildView builds the projection of board.
// Each entry's revision is taken over its copy in stored, the entries as the board stores them.
// Its decision-file name follows the copy board renders.
func buildView(stored []Task, board boardView) (BoardView, error) {
	storedBySlug := make(map[string]Task, len(stored))
	for _, t := range stored {
		storedBySlug[t.Slug] = t
	}
	entries := []ViewEntry{}
	for _, twl := range board.ordered {
		if twl.Kind == KindProject {
			continue
		}
		entry, err := board.viewEntry(twl, storedBySlug[twl.Slug])
		if err != nil {
			return BoardView{}, err
		}
		entries = append(entries, entry)
	}
	return BoardView{
		Rendered:   board.now.UTC().Format(time.RFC3339),
		PrimeOwner: board.primeOwner,
		Types:      append([]string{}, board.out.Types...),
		Areas:      append([]string{}, board.out.Labels...),
		Sections:   board.viewSections(),
		Projects:   board.viewProjects(),
		Entries:    entries,
	}, nil
}

// boardDataScript returns the content of BoardDataFile for view.
// json.Marshal escapes <, > and & in every value, so no value can end the script early.
func boardDataScript(view BoardView) (string, error) {
	data, err := json.Marshal(view)
	if err != nil {
		return "", fmt.Errorf("encode the board view: %w", err)
	}
	return boardDataPrefix + string(data) + boardDataSuffix, nil
}

// viewEntry returns the projection of the entry twl.
// The revision is taken over stored, the entry's copy as the board stores it.
func (b boardView) viewEntry(twl TaskWithLayer, stored Task) (ViewEntry, error) {
	t := twl.Task
	revision, err := EntryRevision(stored)
	if err != nil {
		return ViewEntry{}, err
	}
	types, areas := splitLabels(t.Labels, b.out.Types)
	status := ""
	if t.Status != nil {
		status = *t.Status
	}
	recipe := ""
	if t.Kind == KindTask {
		recipe = b.out.recipeOf(t)
	}
	decisionFile := ""
	if t.Discussed {
		decisionFile = DecisionFileName(t.Slug)
	}
	return ViewEntry{
		Handle:       t.Handle,
		Slug:         t.Slug,
		Title:        t.Title,
		Kind:         t.Kind,
		Types:        types,
		Areas:        areas,
		Status:       status,
		Project:      b.projectHandle(t.Project),
		Section:      b.entrySection(twl),
		DependsOn:    append([]string{}, t.DependsOn...),
		WaitsOn:      b.waitingOn(t),
		Brief:        t.Brief,
		Body:         t.Body,
		Owner:        b.ownerOf(t.Slug),
		Recipe:       recipe,
		Created:      t.Created,
		Revised:      t.Revised,
		DesignFile:   b.designFile(t),
		DecisionFile: decisionFile,
		Revision:     revision,
	}, nil
}

// entrySection returns the name of the README section twl sits in.
func (b boardView) entrySection(twl TaskWithLayer) string {
	switch {
	case isDone(twl.Task):
		return doneSection.name
	case twl.Kind == KindNote:
		return noteSectionName(noteType(twl.Task, b.out.Types))
	case twl.Layer == runningLayer:
		return runningSection.name
	case twl.Layer == readyLayer:
		return readySection.name
	}
	return layerSection(twl.Layer).name
}

// projectHandle returns the handle of the project slug names, P0 for none, and "" for a project the board does not hold.
func (b boardView) projectHandle(slug string) string {
	if slug == "" {
		return rootProject.Handle
	}
	return b.bySlug[slug].Handle
}

// waitingOn returns the handle of each unmet dependency of t, or its slug where the board holds no handle for it.
func (b boardView) waitingOn(t Task) []string {
	waits := []string{}
	for _, dep := range b.unmetDependencies(t) {
		if handle := b.bySlug[dep].Handle; handle != "" {
			waits = append(waits, handle)
		} else {
			waits = append(waits, dep)
		}
	}
	return waits
}

// designFile returns the name of t's design file, or "" when it has none, since a design file exists only for a body.
func (b boardView) designFile(t Task) string {
	if t.Body == "" {
		return ""
	}
	return b.out.DesignPrefix + t.Slug + ".md"
}

// viewProject returns the projection of the open project t, listed under the project whose handle is parent.
func (b boardView) viewProject(t Task, parent string) ViewProject {
	return ViewProject{
		Handle:     t.Handle,
		Slug:       t.Slug,
		Title:      t.Title,
		Brief:      t.Brief,
		Labels:     append([]string{}, t.Labels...),
		Parent:     parent,
		DesignFile: b.designFile(t),
	}
}

// viewProjects lists the root project, then every open project in README order, each after its parent.
func (b boardView) viewProjects() []ViewProject {
	projects := []ViewProject{{Handle: rootProject.Handle, Slug: RootSubject, Title: rootProject.Title, Labels: []string{}}}
	var walk func(project Task)
	walk = func(project Task) {
		for _, child := range b.childProjects(project) {
			projects = append(projects, b.viewProject(child.Task, project.Handle))
			walk(child.Task)
		}
	}
	walk(rootProject)
	return projects
}

// viewSections lists the README sections the entries sit in, in the README's order.
// Running, present when a task runs, comes first.
// Ready, the dependency layers, Independent and Draft follow it.
// The Notes subsections come next by type with Other last, and Done, present when an entry is done, closes the list.
func (b boardView) viewSections() []string {
	sections := []string{}
	add := func(name string) {
		if !slices.Contains(sections, name) {
			sections = append(sections, name)
		}
	}
	for _, twl := range b.ordered {
		if twl.Kind == KindTask && twl.Layer == runningLayer && !isDone(twl.Task) {
			add(runningSection.name)
			break
		}
	}
	add(readySection.name)
	for _, twl := range b.ordered {
		if twl.Kind == KindTask && !isDone(twl.Task) {
			add(b.entrySection(twl))
		}
	}
	for _, typeLabel := range notesTypeOrder(b.out.Types) {
		for _, twl := range b.ordered {
			if twl.Kind == KindNote && !isDone(twl.Task) && noteType(twl.Task, b.out.Types) == typeLabel {
				add(noteSectionName(typeLabel))
				break
			}
		}
	}
	for _, twl := range b.ordered {
		if twl.Kind != KindProject && isDone(twl.Task) {
			add(doneSection.name)
			break
		}
	}
	return sections
}

// splitLabels divides labels into the configured type labels and the rest, each in label order.
func splitLabels(labels, types []string) (typeLabels, areaLabels []string) {
	typeLabels, areaLabels = []string{}, []string{}
	for _, label := range labels {
		if slices.Contains(types, label) {
			typeLabels = append(typeLabels, label)
		} else {
			areaLabels = append(areaLabels, label)
		}
	}
	return typeLabels, areaLabels
}

// hexSHA256 returns the lowercase hex SHA-256 of data.
func hexSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
