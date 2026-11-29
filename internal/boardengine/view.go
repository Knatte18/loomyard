// view.go builds the view projection of a board, the content of board-data.js, and the revisions it carries.
// The projection reads each entry's placement off the boardView the README renders from,
// so the viewer recomputes nothing.
// An entry's revision is the hex SHA-256 of its stored record, which a write checks under the write lock.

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

// BoardDataFile names the view projection file, which renders beside the README.
const BoardDataFile = "board-data.js"

// boardDataPrefix opens the content of BoardDataFile, which assigns the projection to window.BOARD.
const boardDataPrefix = "window.BOARD = "

// boardDataSuffix closes the content of BoardDataFile.
const boardDataSuffix = ";\n"

// BoardView is the view projection of a board: the data BoardDataFile carries and the viewer reads.
type BoardView struct {
	Rendered   string        `json:"rendered"`
	PrimeOwner string        `json:"prime_owner"`
	Types      []string      `json:"types"`
	Areas      []string      `json:"areas"`
	Sections   []string      `json:"sections"`
	Projects   []ViewProject `json:"projects"`
	Entries    []ViewEntry   `json:"entries"`
}

// ViewProject is one project of a BoardView: the root first, then each open project in README order.
type ViewProject struct {
	Handle     string   `json:"handle"`
	Slug       string   `json:"slug"`
	Title      string   `json:"title"`
	Brief      string   `json:"brief"`
	Labels     []string `json:"labels"`
	Parent     string   `json:"parent"`
	DesignFile string   `json:"design_file"`
}

// ViewEntry is one task or note of a BoardView.
// Revision is the entry's EntryRevision over its stored record.
// WaitsOn holds the handles of the entry's unmet dependencies, the slug of one the board holds no handle for.
// DesignFile and DecisionFile are empty when the file does not exist.
// Created and Revised are omitted while their date is unknown.
type ViewEntry struct {
	Handle       string    `json:"handle"`
	Slug         string    `json:"slug"`
	Title        string    `json:"title"`
	Kind         string    `json:"kind"`
	Types        []string  `json:"types"`
	Areas        []string  `json:"areas"`
	Status       string    `json:"status"`
	Project      string    `json:"project"`
	Section      string    `json:"section"`
	WaitsOn      []string  `json:"waits_on"`
	Brief        string    `json:"brief"`
	Body         string    `json:"body"`
	Owner        string    `json:"owner"`
	Recipe       string    `json:"recipe"`
	Created      time.Time `json:"created,omitzero"`
	Revised      time.Time `json:"revised,omitzero"`
	DesignFile   string    `json:"design_file"`
	DecisionFile string    `json:"decision_file"`
	Revision     string    `json:"revision"`
}

// buildView returns the view projection of a board: the entries as stored, placed as rendered, under primeOwner and out.
// rendered is stored with any discussed flag a missing decision record cleared, so its placements match the README's.
func buildView(stored, rendered []Task, primeOwner string, out Outputs, now time.Time) (BoardView, error) {
	ordered, err := RenderOrder(rendered)
	if err != nil {
		return BoardView{}, err
	}
	return newBoardView(ordered, primeOwner, out, now).projection(stored), nil
}

// projection returns the view projection of the board b renders.
// Each entry's revision is taken over its record in stored.
func (b boardView) projection(stored []Task) BoardView {
	revisions := make(map[string]string, len(stored))
	for _, task := range stored {
		revisions[task.Slug] = EntryRevision(task)
	}
	// An entry with no project carries the root's handle, and a project that is not on the board carries none.
	projectHandles := map[string]string{"": rootProject.Handle}
	for _, twl := range b.ordered {
		if twl.Kind == KindProject {
			projectHandles[twl.Slug] = twl.Handle
		}
	}
	view := BoardView{
		Rendered:   b.now.UTC().Format(time.RFC3339),
		PrimeOwner: b.primeOwner,
		Types:      stringsOrEmpty(b.out.Types),
		Areas:      stringsOrEmpty(b.out.Labels),
		Projects:   b.viewProjects(),
		Entries:    []ViewEntry{},
	}
	present := make(map[string]bool)
	for _, twl := range b.ordered {
		if twl.Kind == KindProject {
			continue
		}
		entry := b.viewEntry(twl, projectHandles, revisions)
		present[entry.Section] = true
		view.Entries = append(view.Entries, entry)
	}
	view.Sections = b.sectionNames(present)
	return view
}

// viewProjects returns the root project and then every open project, each listed under the project it was found under.
// The walk follows childProjects, the README's own nesting.
func (b boardView) viewProjects() []ViewProject {
	projects := []ViewProject{{Handle: rootProject.Handle, Slug: RootSubject, Title: rootProject.Title, Labels: []string{}}}
	var walk func(project Task)
	walk = func(project Task) {
		for _, child := range b.childProjects(project) {
			projects = append(projects, b.viewProject(child, project.Handle))
			walk(child.Task)
		}
	}
	walk(rootProject)
	return projects
}

// viewProject returns the projection row of the open project, whose parent is the handle given.
func (b boardView) viewProject(project TaskWithLayer, parent string) ViewProject {
	view := ViewProject{
		Handle: project.Handle,
		Slug:   project.Slug,
		Title:  project.Title,
		Brief:  project.Brief,
		Labels: stringsOrEmpty(project.Labels),
		Parent: parent,
	}
	if project.Body != "" {
		view.DesignFile = designFileName(b.out.DesignPrefix, project.Slug)
	}
	return view
}

// viewEntry returns the projection row of the task or note twl.
// projectHandles gives each project's handle by slug, and revisions gives each entry's revision by slug.
func (b boardView) viewEntry(twl TaskWithLayer, projectHandles, revisions map[string]string) ViewEntry {
	types, areas := b.splitLabels(twl.Labels)
	entry := ViewEntry{
		Handle:   twl.Handle,
		Slug:     twl.Slug,
		Title:    twl.Title,
		Kind:     twl.Kind,
		Types:    types,
		Areas:    areas,
		Project:  projectHandles[twl.Project],
		Section:  b.sectionOf(twl),
		WaitsOn:  b.waitsOn(twl.Task),
		Brief:    twl.Brief,
		Body:     twl.Body,
		Owner:    b.ownerOf(twl.Slug),
		Created:  twl.Created,
		Revised:  twl.Revised,
		Revision: revisions[twl.Slug],
	}
	if twl.Status != nil {
		entry.Status = *twl.Status
	}
	if twl.Kind == KindTask {
		entry.Recipe = b.out.recipeOf(twl.Task)
	}
	if twl.Body != "" {
		entry.DesignFile = designFileName(b.out.DesignPrefix, twl.Slug)
	}
	if twl.Discussed {
		entry.DecisionFile = DecisionFileName(twl.Slug)
	}
	return entry
}

// splitLabels divides labels into the type labels and the area labels, by the board's type vocabulary.
func (b boardView) splitLabels(labels []string) (types, areas []string) {
	types, areas = []string{}, []string{}
	for _, label := range labels {
		if slices.Contains(b.out.Types, label) {
			types = append(types, label)
			continue
		}
		areas = append(areas, label)
	}
	return types, areas
}

// waitsOn returns the handles of t's unmet dependencies in depends_on order.
// A dependency the board holds no handle for is named by its slug.
func (b boardView) waitsOn(t Task) []string {
	waits := []string{}
	for _, dep := range b.unmetDependencies(t) {
		if entry, found := b.bySlug[dep]; found && entry.Handle != "" {
			waits = append(waits, entry.Handle)
			continue
		}
		waits = append(waits, dep)
	}
	return waits
}

// sectionOf returns the name of the README section the task or note twl sits in.
// A note sits under its type's Notes heading, whatever its layer.
func (b boardView) sectionOf(twl TaskWithLayer) string {
	switch {
	case isDone(twl.Task):
		return doneSection.name
	case twl.Kind == KindNote:
		if label := noteType(twl.Task, b.out.Types); label != "" {
			return typeHeading(label)
		}
		return otherNotesHeading
	case twl.Layer == runningLayer:
		return runningSection.name
	case twl.Layer == readyLayer:
		return readySection.name
	}
	return layerSection(twl.Layer).name
}

// sectionNames returns the README section names in README order.
// It keeps those present, and it always keeps Ready, which every project section holds.
func (b boardView) sectionNames(present map[string]bool) []string {
	candidates := []string{runningSection.name, readySection.name}
	for letter := 'A'; letter <= 'Y'; letter++ {
		candidates = append(candidates, layerSection(string(letter)).name)
	}
	candidates = append(candidates, layerSection(isolatedLayer).name, layerSection(draftLayer).name)
	for _, typeLabel := range notesTypeOrder(b.out.Types) {
		if typeLabel == "" {
			candidates = append(candidates, otherNotesHeading)
			continue
		}
		candidates = append(candidates, typeHeading(typeLabel))
	}
	candidates = append(candidates, doneSection.name)

	names := []string{}
	for _, name := range candidates {
		if (present[name] || name == readySection.name) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names
}

// stringsOrEmpty returns values, or an empty slice when values is nil, so the projection encodes [] rather than null.
func stringsOrEmpty(values []string) []string {
	if values == nil {
		return []string{}
	}
	return values
}

// boardDataScript returns the content of BoardDataFile: the projection assigned to window.BOARD.
// json.Marshal keeps its default HTML escaping, so no field can end the script element that holds it.
func boardDataScript(view BoardView) (string, error) {
	data, err := json.Marshal(view)
	if err != nil {
		return "", fmt.Errorf("encode board view: %w", err)
	}
	return boardDataPrefix + string(data) + boardDataSuffix, nil
}

// EntryRevision returns the revision of a stored entry: the hex SHA-256 of its JSON encoding.
// The encoding covers every stored field, status included.
// A write compares it with the entry as its write section loads and migrates it, so both read the same bytes.
func EntryRevision(task Task) string {
	// An entry the board holds always encodes, since every field is a value JSON writes.
	data, _ := json.Marshal(task)
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// BoardRevision returns the hex SHA-256 of board.json's bytes under boardPath.
// It returns "" with no error when the file is absent.
func BoardRevision(boardPath string) (string, error) {
	data, err := os.ReadFile(filepath.Join(boardPath, boardFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read board revision: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}
