// view.go builds the board's view projection, the data an interactive viewer reads.
// It also takes the revisions of entries and of board.json.
// The projection comes from the same model the README renders from, so both place an entry alike.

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

	"github.com/Knatte18/loomyard/internal/lock"
)

// BoardDataFile is the name of the rendered file that holds the view projection as a script.
const BoardDataFile = "board-data.js"

// boardDataPrefix opens the script of BoardDataFile, ahead of the projection's JSON.
const boardDataPrefix = "window.BOARD = "

// BoardView is the whole board as a viewer shows it.
// Its slices are never nil, so each encodes as a JSON array.
type BoardView struct {
	// Rendered is the RFC 3339 UTC time the projection was built.
	Rendered   string `json:"rendered"`
	PrimeOwner string `json:"prime_owner"`
	// Types are the configured type labels and Areas the configured area labels, each in configured order.
	Types []string `json:"types"`
	Areas []string `json:"areas"`
	// Sections are the names of the sections that hold an entry, in README order.
	Sections []string `json:"sections"`
	// Projects holds the root first, then every open project in README order.
	Projects []ViewProject `json:"projects"`
	// Entries holds every task and note, done ones included, in render order.
	Entries []ViewEntry `json:"entries"`
}

// ViewProject is one project of a BoardView.
type ViewProject struct {
	Handle string   `json:"handle"`
	Slug   string   `json:"slug"`
	Title  string   `json:"title"`
	Brief  string   `json:"brief"`
	Labels []string `json:"labels"`
	// Parent is the handle of the project this one is nested under, empty for the root.
	Parent string `json:"parent"`
	// DesignFile names the project's design file, empty when it has none.
	DesignFile string `json:"design_file"`
}

// ViewEntry is one task or note of a BoardView.
type ViewEntry struct {
	Handle string `json:"handle"`
	Slug   string `json:"slug"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	// Types are the entry's type labels and Areas its other labels.
	Types  []string `json:"types"`
	Areas  []string `json:"areas"`
	Status string   `json:"status"`
	// Project is the handle of the entry's project, the root's for none.
	Project string `json:"project"`
	// Section is the name of the README section that lists the entry.
	Section string `json:"section"`
	// WaitsOn holds the handles of the unmet dependencies, and the slug of one that has no handle on the board.
	WaitsOn []string `json:"waits_on"`
	Brief   string   `json:"brief"`
	Body    string   `json:"body"`
	// Owner is the effective owner machine, and Recipe the recipe a task runs, empty for a note.
	Owner   string    `json:"owner"`
	Recipe  string    `json:"recipe"`
	Created time.Time `json:"created,omitzero"`
	Revised time.Time `json:"revised,omitzero"`
	// DesignFile and DecisionFile name the entry's files in the board directory, each empty when there is none.
	DesignFile   string `json:"design_file"`
	DecisionFile string `json:"decision_file"`
	// Revision identifies the stored entry this projection was taken from.
	Revision string `json:"revision"`
}

// EntryRevision returns the revision of t: the hex SHA-256 of its JSON encoding, unknown keys included.
// It changes with every stored field, the status included.
func EntryRevision(t Task) (string, error) {
	data, err := json.Marshal(t)
	if err != nil {
		return "", fmt.Errorf("encode entry %q: %w", t.Slug, err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// BoardFileName is the name of the file in a board's data directory that holds its entries.
const BoardFileName = boardFile

// BoardRevision returns the hex SHA-256 of the bytes of board.json under boardPath, or "" when there is no such file.
func BoardRevision(boardPath string) (string, error) {
	path := filepath.Join(boardPath, boardFile)
	// Checked before the lock, so a read never creates a lock file for an absent board.
	if !fileExists(path) {
		return "", nil
	}
	readLock, err := lock.AcquireReadLock(swapLockPath(path))
	switch {
	case err == nil:
		defer readLock.Release()
	case !errors.Is(err, fs.ErrNotExist):
		return "", fmt.Errorf("board revision: acquire read lock: %w", err)
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("board revision: %w", err)
	}
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:]), nil
}

// buildView builds the projection of a board as of now.
// stored holds the entries as the board keeps them, which each entry's revision is taken over.
// rendered holds the same entries as the board files show them, which everything else is read from.
func buildView(stored, rendered []Task, primeOwner string, out Outputs, now time.Time) (BoardView, error) {
	ordered, err := RenderOrder(rendered)
	if err != nil {
		return BoardView{}, err
	}
	board := newBoardView(ordered, primeOwner, out, now)

	revisions := make(map[string]string, len(stored))
	for _, task := range stored {
		if revisions[task.Slug], err = EntryRevision(task); err != nil {
			return BoardView{}, err
		}
	}
	designFile := func(t Task) string {
		if t.Body == "" {
			return ""
		}
		return out.DesignPrefix + t.Slug + ".md"
	}
	noteSectionName := func(typeLabel string) string {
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

	// Open tasks come in section order, while open notes come by handle and are ordered by type afterwards.
	var taskSections []string
	noteSections := map[string]bool{}
	anyDone := false
	for _, twl := range ordered {
		if twl.Kind == KindProject {
			continue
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
			Revision:   revisions[twl.Slug],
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
		if twl.Project != "" {
			entry.Project = board.bySlug[twl.Project].Handle
		}
		for _, dep := range board.unmetDependencies(twl.Task) {
			if handle := board.bySlug[dep].Handle; handle != "" {
				dep = handle
			}
			entry.WaitsOn = append(entry.WaitsOn, dep)
		}
		if twl.Kind == KindTask {
			entry.Recipe = out.recipeOf(twl.Task)
		}
		if twl.Discussed {
			entry.DecisionFile = DecisionFileName(twl.Slug)
		}

		switch {
		case isDone(twl.Task):
			entry.Section = doneSection.name
			anyDone = true
		case twl.Kind == KindNote:
			entry.Section = noteSectionName(noteType(twl.Task, out.Types))
			noteSections[entry.Section] = true
		default:
			switch twl.Layer {
			case runningLayer:
				entry.Section = runningSection.name
			case readyLayer:
				entry.Section = readySection.name
			default:
				entry.Section = layerSection(twl.Layer).name
			}
			if !slices.Contains(taskSections, entry.Section) {
				taskSections = append(taskSections, entry.Section)
			}
		}
		view.Entries = append(view.Entries, entry)
	}

	view.Sections = append(view.Sections, taskSections...)
	for _, typeLabel := range notesTypeOrder(out.Types) {
		if name := noteSectionName(typeLabel); noteSections[name] {
			view.Sections = append(view.Sections, name)
		}
	}
	if anyDone {
		view.Sections = append(view.Sections, doneSection.name)
	}
	return view, nil
}

// boardDataScript returns the content of BoardDataFile for view: a script that assigns the projection to window.BOARD.
// The JSON keeps the default HTML escaping, so no field can end the script element that loads it.
func boardDataScript(view BoardView) (string, error) {
	data, err := json.Marshal(view)
	if err != nil {
		return "", fmt.Errorf("encode the board view: %w", err)
	}
	return boardDataPrefix + string(data) + ";\n", nil
}
