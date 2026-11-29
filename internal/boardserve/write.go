// write.go implements the page's writes: the checks on a write request and the board write each op runs.

package boardserve

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"mime"
	"net/http"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// The ops a write request names.
const (
	opCreate  = "create"
	opEdit    = "edit"
	opRelease = "release"
	opPromote = "promote"
	opDraft   = "draft"
	opUndraft = "undraft"
)

// opFields lists the entry fields each op takes.
var opFields = map[string][]string{
	opCreate:  {"kind", "title", "labels", "brief", "body", "project", "depends_on"},
	opEdit:    {"title", "labels", "brief", "body", "project", "depends_on"},
	opRelease: nil,
	opPromote: nil,
	opDraft:   nil,
	opUndraft: nil,
}

// writeRequest is the body of a write.
// Revision is the revision of the entry Slug as the page read it, and is not read by a create.
type writeRequest struct {
	Op       string         `json:"op"`
	Slug     string         `json:"slug"`
	Revision string         `json:"revision"`
	Fields   map[string]any `json:"fields"`
}

// writeKeys are the keys a write request may carry.
var writeKeys = []string{"op", "slug", "revision", "fields"}

// decodeWrite decodes the body of a write, and refuses a key a write does not carry.
// The page's request is no stored record, so a key the server would ignore is a write it does not understand.
func decodeWrite(body []byte) (writeRequest, error) {
	var request writeRequest
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(body, &keys); err != nil {
		return request, err
	}
	for key := range keys {
		if !slices.Contains(writeKeys, key) {
			return request, fmt.Errorf("unknown key %q", key)
		}
	}
	err := json.Unmarshal(body, &request)
	return request, err
}

// serveWrite checks the transport of a write, applies it and answers the entry as the board then holds it.
func (s *Server) serveWrite(w http.ResponseWriter, r *http.Request) {
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		refuse(w, http.StatusUnsupportedMediaType, "a write is sent as application/json")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+s.address() {
		refuse(w, http.StatusForbidden, "the write comes from another origin")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		refuse(w, http.StatusRequestEntityTooLarge, "the write is too large")
		return
	}
	if err != nil {
		refuse(w, http.StatusBadRequest, err.Error())
		return
	}

	request, err := decodeWrite(body)
	if err != nil {
		refuse(w, http.StatusUnprocessableEntity, fmt.Sprintf("invalid write: %v", err))
		return
	}

	warning, err := s.applyWrite(request)
	var stale *boardengine.StaleEntryError
	if errors.As(err, &stale) {
		respond(w, http.StatusConflict, map[string]any{"ok": false, "error": stale.Error(), "entry": stale.Fresh})
		return
	}
	if err != nil {
		refuse(w, http.StatusUnprocessableEntity, err.Error())
		return
	}
	view, err := s.config.Board.View()
	if err != nil {
		refuse(w, http.StatusInternalServerError, err.Error())
		return
	}
	answer := map[string]any{"ok": true, "entry": findEntry(view, request.Slug)}
	if warning != "" {
		answer["warning"] = warning
	}
	respond(w, http.StatusOK, answer)
}

// findEntry returns the task or note slug of view, or nil when it holds none.
func findEntry(view boardengine.BoardView, slug string) *boardengine.ViewEntry {
	index := slices.IndexFunc(view.Entries, func(entry boardengine.ViewEntry) bool { return entry.Slug == slug })
	if index < 0 {
		return nil
	}
	return &view.Entries[index]
}

// applyWrite runs the one board write request names, checked against the entry revision it states.
// It returns the warning the board gives a saved write that a stored decision record does not cover, else "".
func (s *Server) applyWrite(request writeRequest) (string, error) {
	op, slug := request.Op, request.Slug
	allowed, known := opFields[op]
	if !known {
		return "", fmt.Errorf("unknown op %q: the ops are %s, %s, %s, %s, %s and %s", op, opCreate, opEdit, opRelease, opPromote, opDraft, opUndraft)
	}
	for field := range request.Fields {
		if !slices.Contains(allowed, field) {
			if len(allowed) == 0 {
				return "", fmt.Errorf("the page's %s takes no field, and the write carries %q", op, field)
			}
			return "", fmt.Errorf("the page's %s takes no field %q: it takes %s", op, field, strings.Join(allowed, ", "))
		}
	}
	if kind, present := request.Fields["kind"]; present && kind != boardengine.KindTask && kind != boardengine.KindNote {
		return "", fmt.Errorf("the page's %s makes a %s or a %s, and the write carries kind %q: way forward: pick one of the two",
			op, boardengine.KindTask, boardengine.KindNote, kind)
	}
	if op != opCreate && request.Revision == "" {
		return "", fmt.Errorf("%s of entry %q carries no revision, so nothing was written: way forward: reload the board and act on what it holds now", op, slug)
	}

	board := s.config.Board.Expecting(slug, request.Revision)
	if op == opCreate {
		board = s.config.Board.Expecting(slug, "")
	}
	upsert := func() (string, error) {
		fields := maps.Clone(request.Fields)
		if fields == nil {
			fields = map[string]any{}
		}
		fields["slug"] = slug
		result, err := board.UpsertTaskReporting(fields)
		return result.RecordWarning, err
	}
	// An edit is judged by the write section alone.
	if op == opEdit {
		return upsert()
	}

	view, err := s.config.Board.View()
	if err != nil {
		return "", err
	}
	entry := findEntry(view, slug)
	switch op {
	case opCreate:
		if entry != nil {
			return "", &boardengine.StaleEntryError{Slug: slug, Fresh: entry}
		}
		return upsert()
	case opPromote:
		if entry != nil && entry.Kind == boardengine.KindTask {
			return "", fmt.Errorf("entry %q is a task already, and only a note is promoted: way forward: edit it, or promote a note", slug)
		}
		result, err := board.PromoteTo(slug, "", nil)
		return result.RecordWarning, err
	}

	// The rule of a release, draft or undraft reads the entry's kind and status,
	// so it is judged on the entry at the revision the write section then checks.
	isProject := slices.ContainsFunc(view.Projects, func(project boardengine.ViewProject) bool { return project.Slug == slug })
	switch {
	case isProject:
		return "", taskOnlyRefusal(slug, boardengine.KindProject, op)
	case entry == nil:
		return "", &boardengine.StaleEntryError{Slug: slug, Expected: request.Revision, Removed: true}
	case entry.Revision != request.Revision:
		return "", &boardengine.StaleEntryError{Slug: slug, Expected: request.Revision, Fresh: entry}
	case entry.Kind != boardengine.KindTask:
		return "", taskOnlyRefusal(slug, entry.Kind, op)
	}
	status, err := statusAfter(op, slug, entry.Status)
	if err != nil {
		return "", err
	}
	_, err = board.SetStatusReleasingProject(slug, status)
	return "", err
}

// taskOnlyRefusal refuses an op that takes a task on an entry of another kind.
func taskOnlyRefusal(slug, kind, op string) error {
	return fmt.Errorf("entry %q is a %s, and the page's %s takes a task: way forward: set a note's or project's status with lym board set-status", slug, kind, op)
}

// statusAfter returns the status the release, draft or undraft op gives the task slug that stands at status.
// A nil status clears the task's status.
// An op the current status does not allow returns its refusal.
func statusAfter(op, slug, status string) (*string, error) {
	held := boardengine.IsRunStatus(&status)
	draft := boardengine.StatusDraft
	switch op {
	case opRelease:
		if held {
			return nil, fmt.Errorf("entry %q is held by a run (status %q), and a release from the page would let its parent's dobby start it while the run holds its pair: way forward: release it with lym board set-status", slug, status)
		}
		return nil, nil
	case opDraft:
		if status != "" {
			return nil, fmt.Errorf("draft takes a task with no status; entry %q has status %q: way forward: release it first, or leave it", slug, status)
		}
		return &draft, nil
	}
	switch {
	case status == draft:
		return nil, nil
	case status == "":
		return nil, fmt.Errorf("entry %q has no status, so it is released already and nothing was written", slug)
	case held:
		return nil, fmt.Errorf("entry %q is held by a run (status %q): way forward: clear it with lym board set-status", slug, status)
	}
	return nil, fmt.Errorf("undraft takes a draft task; entry %q has status %q: way forward: release it with the page's release", slug, status)
}
