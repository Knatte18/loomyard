// view.go builds the board's view projection, the model of the board that the rendered data script carries,
// and the revisions of one entry and of the stored board.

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

// BoardDataFile is the name of the rendered script that assigns the board's view to window.BOARD.
const BoardDataFile = "board-data.js"

// BoardView is the whole board as a viewer shows it, with every layer, handle, section and project already resolved.
type BoardView struct {
	// Rendered is the RFC 3339 UTC time the view was built.
	Rendered   string `json:"rendered"`
	PrimeOwner string `json:"prime_owner"`
	// Types and Areas are the configured type and area labels in order.
	Types []string `json:"types"`
	Areas []string `json:"areas"`
	// Sections names the sections the entries sit in, in the order a viewer lists them.
	Sections []string `json:"sections"`
	// Projects holds the root project first, then every open project, each after the project it sits under.
	Projects []ViewProject `json:"projects"`
	// Entries holds every task and note, done ones included.
	Entries []ViewEntry `json:"entries"`
}

// ViewProject is one project of a BoardView.
type ViewProject struct {
	Handle string   `json:"handle"`
	Slug   string   `json:"slug"`
	Title  string   `json:"title"`
	Brief  string   `json:"brief"`
	Labels []string `json:"labels"`
	// Parent is the handle of the project this one is shown under, empty for the root.
	Parent string `json:"parent"`
	// DesignFile is empty when the project has no design file.
	DesignFile string `json:"design_file"`
}

// ViewEntry is one task or note of a BoardView.
type ViewEntry struct {
	Handle string   `json:"handle"`
	Slug   string   `json:"slug"`
	Title  string   `json:"title"`
	Kind   string   `json:"kind"`
	Types  []string `json:"types"`
	Areas  []string `json:"areas"`
	// Status is empty when the entry has none.
	Status string `json:"status"`
	// Project is the handle of the entry's project, the root's for an entry under none.
	Project string `json:"project"`
	Section string `json:"section"`
	// WaitsOn holds the handle of each unmet dependency, or its slug when the board holds no handle for it.
	WaitsOn []string `json:"waits_on"`
	Brief   string   `json:"brief"`
	Body    string   `json:"body"`
	// Owner is the effective owner machine.
	Owner string `json:"owner"`
	// Recipe is the recipe a task runs, empty for a note.
	Recipe  string    `json:"recipe"`
	Created time.Time `json:"created,omitzero"`
	Revised time.Time `json:"revised,omitzero"`
	// DesignFile and DecisionFile are empty when the file does not exist.
	DesignFile   string `json:"design_file"`
	DecisionFile string `json:"decision_file"`
	// Revision is the revision of the stored entry.
	Revision string `json:"revision"`
}

// EntryRevision returns the lowercase hex SHA-256 of t's JSON encoding, unknown keys included.
// Every stored field is covered, so two reads of an entry give the same revision only while the entry is unchanged.
func EntryRevision(t Task) (string, error) {
	encoded, err := json.Marshal(t)
	if err != nil {
		return "", fmt.Errorf("encode entry %q: %w", t.Slug, err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

// BoardRevision returns the lowercase hex SHA-256 of the bytes of the board.json under boardPath.
// When there is no board.json it returns "" and no error.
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

// View returns the projection of the board as it stands, measured as of now, and persists nothing.
// Entries read as the next write would find them, so a revision it gives is the one that write compares against.
func (b *Board) View() (BoardView, error) {
	store, err := b.loadStore()
	if err != nil {
		return BoardView{}, err
	}
	migrateLoaded(store)
	tasks := store.Tasks()
	return buildView(tasks, withMissingRecordsUndiscussed(b.boardPath, tasks), store.primeOwner, b.out, b.now())
}

// buildView projects the board.
// Placement, handles and file names follow rendered, the entries as the board files show them,
// and each entry's revision is taken over its counterpart in stored.
func buildView(stored, rendered []Task, primeOwner string, out Outputs, now time.Time) (BoardView, error) {
	ordered, err := RenderOrder(rendered)
	if err != nil {
		return BoardView{}, err
	}
	board := newBoardView(ordered, primeOwner, out, now)
	storedBySlug := make(map[string]Task, len(stored))
	for _, task := range stored {
		storedBySlug[task.Slug] = task
	}
	designFile := func(t Task) string {
		if t.Body == "" {
			return ""
		}
		return out.DesignPrefix + t.Slug + designFileSuffix
	}
	noteSection := func(typeLabel string) string {
		if typeLabel == "" {
			return otherNotesHeading
		}
		return typeHeading(typeLabel)
	}

	view := BoardView{
		Rendered:   now.UTC().Format(time.RFC3339),
		PrimeOwner: primeOwner,
		Types:      append([]string{}, out.Types...),
		Areas:      append([]string{}, out.Labels...),
		Sections:   []string{},
		Projects:   []ViewProject{{Handle: rootProject.Handle, Slug: RootSubject, Title: rootProject.Title, Labels: []string{}}},
		Entries:    []ViewEntry{},
	}

	var addProjectsUnder func(parent Task)
	addProjectsUnder = func(parent Task) {
		for _, child := range board.childProjects(parent) {
			view.Projects = append(view.Projects, ViewProject{
				Handle:     child.Handle,
				Slug:       child.Slug,
				Title:      child.Title,
				Brief:      child.Brief,
				Labels:     append([]string{}, child.Labels...),
				Parent:     parent.Handle,
				DesignFile: designFile(child.Task),
			})
			addProjectsUnder(child.Task)
		}
	}
	addProjectsUnder(rootProject)

	// The Ready section is listed even when empty, as every board file writes it.
	occupied := map[string]bool{readySection.name: true}
	for _, twl := range ordered {
		if twl.Kind == KindProject {
			continue
		}
		revision, err := EntryRevision(storedBySlug[twl.Slug])
		if err != nil {
			return BoardView{}, err
		}
		entry := ViewEntry{
			Handle:     twl.Handle,
			Slug:       twl.Slug,
			Title:      twl.Title,
			Kind:       twl.Kind,
			Types:      []string{},
			Areas:      []string{},
			Project:    rootProject.Handle,
			WaitsOn:    []string{},
			Brief:      twl.Brief,
			Body:       twl.Body,
			Owner:      board.ownerOf(twl.Slug),
			Created:    twl.Created,
			Revised:    twl.Revised,
			DesignFile: designFile(twl.Task),
			Revision:   revision,
		}
		for _, label := range twl.Labels {
			if slices.Contains(out.Types, label) {
				entry.Types = append(entry.Types, label)
			} else {
				entry.Areas = append(entry.Areas, label)
			}
		}
		if twl.Status != nil {
			entry.Status = *twl.Status
		}
		if project, found := board.bySlug[twl.Project]; found {
			entry.Project = project.Handle
		}
		switch {
		case isDone(twl.Task):
			entry.Section = doneSection.name
		case twl.Kind == KindNote:
			entry.Section = noteSection(noteType(twl.Task, out.Types))
		case twl.Layer == runningLayer:
			entry.Section = runningSection.name
		case twl.Layer == readyLayer:
			entry.Section = readySection.name
		default:
			entry.Section = layerSection(twl.Layer).name
		}
		occupied[entry.Section] = true
		for _, dep := range board.unmetDependencies(twl.Task) {
			if target, found := board.bySlug[dep]; found && target.Handle != "" {
				dep = target.Handle
			}
			entry.WaitsOn = append(entry.WaitsOn, dep)
		}
		if twl.Kind == KindTask {
			entry.Recipe = out.recipeOf(twl.Task)
		}
		if twl.Discussed {
			entry.DecisionFile = DecisionFileName(twl.Slug)
		}
		view.Entries = append(view.Entries, entry)
	}

	sectionOrder := []string{runningSection.name, readySection.name}
	for letter := 'A'; letter <= 'Y'; letter++ {
		sectionOrder = append(sectionOrder, layerSection(string(letter)).name)
	}
	sectionOrder = append(sectionOrder, layerSection(isolatedLayer).name, layerSection(draftLayer).name)
	for _, typeLabel := range notesTypeOrder(out.Types) {
		sectionOrder = append(sectionOrder, noteSection(typeLabel))
	}
	for _, name := range append(sectionOrder, doneSection.name) {
		if occupied[name] {
			view.Sections = append(view.Sections, name)
			// Two type labels can share a heading, which is listed once.
			occupied[name] = false
		}
	}
	return view, nil
}

// boardDataScript returns the script that assigns view to window.BOARD.
// The JSON keeps HTML escaping on, so no field can close the script element that loads it.
func boardDataScript(view BoardView) (string, error) {
	encoded, err := json.Marshal(view)
	if err != nil {
		return "", fmt.Errorf("encode board view: %w", err)
	}
	return "window.BOARD = " + string(encoded) + ";\n", nil
}
