// view.go builds the board's view projection, the data the viewer page shows.
// It also computes the revisions that writes from that page are checked against.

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

// BoardDataFile names the render output that hands the view projection to a page opened from disk.
const BoardDataFile = "board-data.js"

// BoardView is the board as the viewer page shows it, so the page recomputes nothing.
type BoardView struct {
	// Rendered is the RFC 3339 UTC time the view was built.
	Rendered   string `json:"rendered"`
	PrimeOwner string `json:"prime_owner"`
	// Types and Areas are the configured type and area labels in configured order.
	Types []string `json:"types"`
	Areas []string `json:"areas"`
	// Sections names the sections the entries sit in, in the README's order.
	Sections []string      `json:"sections"`
	Projects []ViewProject `json:"projects"`
	Entries  []ViewEntry   `json:"entries"`
}

// ViewProject is the root or one open project of a BoardView.
// Parent is the handle of the project it sits under, empty for the root.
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
// Project is its project's handle, WaitsOn the handles of its unmet dependencies,
// and a dependency or project with no handle is named by its slug.
// DesignFile and DecisionFile are empty when the board holds no such file.
// Revision is the revision of the stored entry, which a write of it states as the one it read.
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

// EntryRevision returns the revision of an entry: the hex SHA-256 of its stored encoding, unknown keys included.
// Every stored field counts, the status too.
func EntryRevision(t Task) (string, error) {
	data, err := json.Marshal(t)
	if err != nil {
		return "", fmt.Errorf("encode entry %q: %w", t.Slug, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// BoardRevision returns the hex SHA-256 of the entry store's bytes under boardPath.
// It returns "" when the board has no store yet.
func BoardRevision(boardPath string) (string, error) {
	data, err := os.ReadFile(filepath.Join(boardPath, boardFile))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("read the board revision: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// View returns the view projection of the board as it stands, with the pending load migrations applied.
// It takes no write lock and persists nothing.
func (b *Board) View() (BoardView, error) {
	store, err := b.loadStore()
	if err != nil {
		return BoardView{}, err
	}
	migrateLoaded(store)
	tasks := store.Tasks()
	return buildView(tasks, withMissingRecordsUndiscussed(b.boardPath, tasks), store.primeOwner, b.out, b.now())
}

// migrateLoaded applies, in memory, the migrations a loaded board takes before it is written or shown.
func migrateLoaded(store *Store) {
	migrateDraftStatus(store)
	migrateDiscussedStatus(store)
}

// buildView projects the entries as of now.
// rendered holds the entries as the board files show them.
// stored holds the same entries as the board holds them, and the revisions are taken over these.
func buildView(stored, rendered []Task, primeOwner string, out Outputs, now time.Time) (BoardView, error) {
	ordered, err := RenderOrder(rendered)
	if err != nil {
		return BoardView{}, err
	}
	board := newBoardView(ordered, primeOwner, out, now)

	revisions := make(map[string]string, len(stored))
	for _, t := range stored {
		if revisions[t.Slug], err = EntryRevision(t); err != nil {
			return BoardView{}, err
		}
	}
	handleOf := func(slug string) string {
		if handle := board.bySlug[slug].Handle; handle != "" {
			return handle
		}
		return slug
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
	sectionOf := func(twl TaskWithLayer) string {
		switch {
		case isDone(twl.Task):
			return doneSection.name
		case twl.Kind == KindNote:
			return noteSection(noteType(twl.Task, out.Types))
		case twl.Layer == runningLayer:
			return runningSection.name
		case twl.Layer == readyLayer:
			return readySection.name
		}
		return layerSection(twl.Layer).name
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

	used := map[string]bool{}
	sectionOrder := []string{runningSection.name, readySection.name}
	for _, twl := range ordered {
		if twl.Kind == KindProject {
			continue
		}
		section := sectionOf(twl)
		used[section] = true
		if twl.Kind == KindTask && !isDone(twl.Task) {
			sectionOrder = append(sectionOrder, section)
		}

		entry := ViewEntry{
			Handle:     twl.Handle,
			Slug:       twl.Slug,
			Title:      twl.Title,
			Kind:       twl.Kind,
			Types:      []string{},
			Areas:      []string{},
			Status:     statusText(twl.Status),
			Project:    rootProject.Handle,
			Section:    section,
			WaitsOn:    []string{},
			Brief:      twl.Brief,
			Body:       twl.Body,
			Owner:      board.ownerOf(twl.Slug),
			Created:    twl.Created,
			Revised:    twl.Revised,
			DesignFile: designFile(twl.Task),
			Revision:   revisions[twl.Slug],
		}
		for _, label := range twl.Labels {
			if slices.Contains(out.Types, label) {
				entry.Types = append(entry.Types, label)
			} else {
				entry.Areas = append(entry.Areas, label)
			}
		}
		if twl.Project != "" {
			entry.Project = handleOf(twl.Project)
		}
		for _, dep := range board.unmetDependencies(twl.Task) {
			entry.WaitsOn = append(entry.WaitsOn, handleOf(dep))
		}
		if twl.Kind == KindTask {
			entry.Recipe = out.recipeOf(twl.Task)
		}
		if twl.Discussed {
			entry.DecisionFile = DecisionFileName(twl.Slug)
		}
		view.Entries = append(view.Entries, entry)
	}

	for _, typeLabel := range notesTypeOrder(out.Types) {
		sectionOrder = append(sectionOrder, noteSection(typeLabel))
	}
	for _, section := range append(sectionOrder, doneSection.name) {
		if used[section] {
			view.Sections = append(view.Sections, section)
			delete(used, section)
		}
	}
	return view, nil
}

// boardDataScript is the content of BoardDataFile: a script that assigns the view to window.BOARD.
// The encoding escapes <, > and &, so no field can end the script element that loads it.
func boardDataScript(view BoardView) (string, error) {
	data, err := json.Marshal(view)
	if err != nil {
		return "", fmt.Errorf("encode the board view: %w", err)
	}
	return "window.BOARD = " + string(data) + ";\n", nil
}
