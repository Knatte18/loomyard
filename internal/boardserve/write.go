// write.go decodes a write request of the viewer page and applies it to the board.

package boardserve

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// The writes the page makes.
const (
	opCreate  = "create"
	opEdit    = "edit"
	opRelease = "release"
	opPromote = "promote"
	opDraft   = "draft"
	opUndraft = "undraft"
)

// opFields lists the fields each op takes; an op that lists none takes none.
var opFields = map[string][]string{
	opCreate:  {"kind", "title", "labels", "brief", "body", "project", "depends_on"},
	opEdit:    {"title", "labels", "brief", "body", "project", "depends_on"},
	opRelease: nil,
	opPromote: nil,
	opDraft:   nil,
	opUndraft: nil,
}

// writeRequestKeys are the keys a write request may hold.
var writeRequestKeys = []string{"op", "slug", "revision", "fields"}

// writeRequest is one write of the page.
// It holds the op, the entry it names, the revision the page read it at and the fields it sets.
type writeRequest struct {
	Op       string         `json:"op"`
	Slug     string         `json:"slug"`
	Revision string         `json:"revision"`
	Fields   map[string]any `json:"fields"`
}

// decodeWriteRequest decodes body as a write request, refusing a key a write request does not hold.
func decodeWriteRequest(body []byte) (writeRequest, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(body, &keys); err != nil {
		return writeRequest{}, fmt.Errorf("invalid write request: %w", err)
	}
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if !slices.Contains(writeRequestKeys, key) {
			return writeRequest{}, fmt.Errorf("invalid write request: unknown key %q", key)
		}
	}
	var request writeRequest
	if err := json.Unmarshal(body, &request); err != nil {
		return writeRequest{}, fmt.Errorf("invalid write request: %w", err)
	}
	return request, nil
}

// applyWrite makes the one board write the request's op names, expecting the entry at the request's revision.
// It returns the warning of a saved write that left a stored decision record behind the body, empty for none.
// A stale request returns a *boardengine.StaleEntryError, and every refused request leaves the board as it was.
func (s *Server) applyWrite(request writeRequest) (string, error) {
	allowed, known := opFields[request.Op]
	if !known {
		return "", fmt.Errorf("unknown op %q: way forward: send one of %s, %s, %s, %s, %s or %s",
			request.Op, opCreate, opEdit, opRelease, opPromote, opDraft, opUndraft)
	}
	for _, field := range slices.Sorted(maps.Keys(request.Fields)) {
		if slices.Contains(allowed, field) {
			continue
		}
		list := "no fields"
		if len(allowed) > 0 {
			list = "the fields " + strings.Join(allowed, ", ")
		}
		return "", fmt.Errorf("%s takes no field %q: way forward: send %s", request.Op, field, list)
	}
	if request.Op != opCreate && request.Revision == "" {
		return "", fmt.Errorf("%s of entry %q carries no revision, so nothing was written: way forward: reload the board and act on what it holds now",
			request.Op, request.Slug)
	}

	fields := maps.Clone(request.Fields)
	if fields == nil {
		fields = map[string]any{}
	}
	fields["slug"] = request.Slug

	switch request.Op {
	case opCreate:
		if fields["kind"] == boardengine.KindProject {
			return "", fmt.Errorf("the page creates a task or a note, not a project: way forward: create a project with lym board upsert")
		}
		// No revision expects no entry of the slug.
		result, err := s.config.Board.Expecting(request.Slug, "").UpsertTaskReporting(fields)
		return result.RecordWarning, err
	case opEdit:
		result, err := s.config.Board.Expecting(request.Slug, request.Revision).UpsertTaskReporting(fields)
		return result.RecordWarning, err
	case opPromote:
		return s.promote(request)
	default:
		return "", s.changeTaskStatus(request)
	}
}

// promote makes the note the request names a task, and returns the write's warning.
// An entry that is a task already is refused, since the board would answer it with success and no write.
func (s *Server) promote(request writeRequest) (string, error) {
	view, err := s.config.Board.View()
	if err != nil {
		return "", err
	}
	if entry := entryOf(view, request.Slug); entry != nil && entry.Kind == boardengine.KindTask {
		return "", fmt.Errorf("entry %q is a task already, and only a note is promoted: way forward: edit it, or promote a note", request.Slug)
	}
	result, err := s.config.Board.Expecting(request.Slug, request.Revision).PromoteTo(request.Slug, "", nil)
	return result.RecordWarning, err
}

// changeTaskStatus applies a release, draft or undraft, whose rules read the entry's kind and status.
// The rules are judged on the entry at the request's revision, which the write then expects again.
func (s *Server) changeTaskStatus(request writeRequest) error {
	view, err := s.config.Board.View()
	if err != nil {
		return err
	}
	expecting := s.config.Board.Expecting(request.Slug, request.Revision)

	entry := entryOf(view, request.Slug)
	if entry == nil {
		// The view lists no project among its entries.
		stored, found, err := s.config.Board.GetTask(request.Slug)
		if err != nil {
			return err
		}
		if found && stored.Kind == boardengine.KindProject {
			return notATaskRefusal(request, stored.Kind)
		}
		// The write section refuses an entry the board no longer holds, so this writes nothing.
		_, err = expecting.SetStatusReleasingProject(request.Slug, nil)
		return err
	}
	if entry.Revision != request.Revision {
		return &boardengine.StaleEntryError{Slug: request.Slug, Fresh: entry}
	}
	if entry.Kind != boardengine.KindTask {
		return notATaskRefusal(request, entry.Kind)
	}

	var status *string
	held := boardengine.IsRunStatus(&entry.Status)
	switch request.Op {
	case opRelease:
		if held {
			return fmt.Errorf("entry %q is held by a run (status %q), and a release from the page would let its parent's dobby start it while the run holds its pair: way forward: release it with lym board set-status",
				request.Slug, entry.Status)
		}
	case opDraft:
		if entry.Status != "" {
			return fmt.Errorf("draft takes a task with no status; entry %q has status %q: way forward: release it first, or leave it",
				request.Slug, entry.Status)
		}
		draft := boardengine.StatusDraft
		status = &draft
	case opUndraft:
		switch {
		case entry.Status == "":
			return fmt.Errorf("entry %q has no status, so it is released already and nothing was written", request.Slug)
		case held:
			return fmt.Errorf("entry %q is held by a run (status %q): way forward: clear it with lym board set-status",
				request.Slug, entry.Status)
		case entry.Status != boardengine.StatusDraft:
			return fmt.Errorf("undraft takes a draft task; entry %q has status %q: way forward: release it with the page's release",
				request.Slug, entry.Status)
		}
	}
	_, err = expecting.SetStatusReleasingProject(request.Slug, status)
	return err
}

// notATaskRefusal refuses an op that takes a task on an entry of another kind.
func notATaskRefusal(request writeRequest, kind string) error {
	return fmt.Errorf("entry %q is a %s, and the page's %s takes a task: way forward: set a note's or project's status with lym board set-status",
		request.Slug, kind, request.Op)
}

// entryOf returns the task or note of view that slug names, or nil when view lists none.
func entryOf(view boardengine.BoardView, slug string) *boardengine.ViewEntry {
	for i := range view.Entries {
		if view.Entries[i].Slug == slug {
			return &view.Entries[i]
		}
	}
	return nil
}
