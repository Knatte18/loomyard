// write.go holds POST /api/write, which takes the page's six operations.
// Each runs through the boardengine write it names, after the checks the page's view makes.
// A refusal changes nothing, and its answer names the way forward.

package boardserve

import (
	"bytes"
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

// writeRequest is the body of POST /api/write: one operation on the entry slug, at the revision the page read.
// Only create carries no revision.
type writeRequest struct {
	Op       string         `json:"op"`
	Slug     string         `json:"slug"`
	Revision string         `json:"revision"`
	Fields   map[string]any `json:"fields"`
}

// The page's operations, the values of writeRequest's op.
const (
	opCreate  = "create"
	opEdit    = "edit"
	opPromote = "promote"
	opRelease = "release"
	opDraft   = "draft"
	opUndraft = "undraft"
)

// opNames lists every operation, in the order a refusal names them.
var opNames = []string{opCreate, opEdit, opPromote, opRelease, opDraft, opUndraft}

// opFields lists the fields each operation takes; an operation absent from it takes none.
var opFields = map[string][]string{
	opCreate: {"kind", "title", "labels", "brief", "body", "project", "depends_on"},
	opEdit:   {"title", "labels", "brief", "body", "project", "depends_on"},
}

// staleRefusal refuses a write whose entry the page's view already judges changed or removed, before any write.
// fresh is the entry as the view holds it now, and nil when the entry is gone.
type staleRefusal struct {
	message string
	fresh   *boardengine.ViewEntry
}

// Error returns the refusal's message, which names the way forward.
func (e *staleRefusal) Error() string {
	return e.message
}

// serveWrite runs one page operation.
// It checks the content type, the origin and the body's size before it reads the body.
func (s *Server) serveWrite(w http.ResponseWriter, r *http.Request) {
	if !requireMethod(w, r, http.MethodPost) {
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, http.StatusUnsupportedMediaType, "a write needs Content-Type application/json")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != s.origin() {
		writeError(w, http.StatusForbidden, "a write must come from the server's own origin")
		return
	}
	// The whole body is read before it is decoded, so one above the cap is refused as too large even when it is not JSON.
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			writeError(w, http.StatusRequestEntityTooLarge, "the write's body is above the size cap")
			return
		}
		writeError(w, http.StatusBadRequest, fmt.Sprintf("the write's body could not be read: %v", err))
		return
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var request writeRequest
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Sprintf("the write's body is not a write request: %v", err))
		return
	}
	status, body := s.applyWrite(request)
	writeJSON(w, status, body)
}

// applyWrite runs request and returns the status and the JSON body that answer it.
// A success answers the entry's fresh projection with 200.
// A stale refusal answers 409 with the fresh entry, or null when the entry is gone; any other refusal answers 422.
func (s *Server) applyWrite(request writeRequest) (int, map[string]any) {
	if !slices.Contains(opNames, request.Op) {
		return http.StatusUnprocessableEntity, errorBody(fmt.Sprintf(
			"unknown op %q: way forward: send one of %s", request.Op, strings.Join(opNames, ", ")))
	}
	if request.Op != opCreate && request.Revision == "" {
		return http.StatusUnprocessableEntity, errorBody(fmt.Sprintf(
			"%s of entry %q carries no revision, so nothing was written: way forward: reload the board and act on what it holds now",
			request.Op, request.Slug))
	}
	if err := checkFields(request); err != nil {
		return http.StatusUnprocessableEntity, errorBody(err.Error())
	}
	if err := s.runOp(request); err != nil {
		return writeFailure(err)
	}
	if err := s.BoardChanged(); err != nil {
		return http.StatusInternalServerError, errorBody(err.Error())
	}
	entry, err := s.freshEntry(request.Slug)
	if err != nil {
		return http.StatusInternalServerError, errorBody(err.Error())
	}
	return http.StatusOK, map[string]any{"ok": true, "entry": entry}
}

// runOp runs the boardengine write of request's operation, after the checks its page view makes.
func (s *Server) runOp(request writeRequest) error {
	switch request.Op {
	case opCreate:
		return s.create(request)
	case opEdit:
		_, err := s.board.Expecting(request.Slug, request.Revision).UpsertTaskReporting(fieldsWithSlug(request))
		return err
	case opPromote:
		return s.promote(request)
	case opRelease:
		return s.setTaskStatus(request, nil)
	case opDraft:
		draft := boardengine.StatusDraft
		return s.setTaskStatus(request, &draft)
	default:
		// The op check in applyWrite leaves opUndraft, and the only one of the six it can be here.
		return s.setTaskStatus(request, nil)
	}
}

// create writes a new entry, refused when the view already holds its slug.
func (s *Server) create(request writeRequest) error {
	view, err := s.board.View()
	if err != nil {
		return err
	}
	if entry := findEntry(view, request.Slug); entry != nil {
		return &staleRefusal{
			message: fmt.Sprintf("entry %q already exists, so nothing was written: way forward: pick another slug, or edit the existing entry",
				request.Slug),
			fresh: entry,
		}
	}
	_, err = s.board.Expecting(request.Slug, "").UpsertTaskReporting(fieldsWithSlug(request))
	return err
}

// promote turns a note into a task, refused for a task the view holds, and carries the page's revision to the write.
func (s *Server) promote(request writeRequest) error {
	view, err := s.board.View()
	if err != nil {
		return err
	}
	if entry := findEntry(view, request.Slug); entry != nil && entry.Kind == boardengine.KindTask {
		return fmt.Errorf("entry %q is a task already, and only a note is promoted: way forward: edit it, or promote a note",
			request.Slug)
	}
	_, err = s.board.Expecting(request.Slug, request.Revision).PromoteTo(request.Slug, "", nil)
	return err
}

// setTaskStatus runs the release, draft or undraft of request's entry, a task at the revision the page read.
// The view must still hold the entry at that revision, and the op's status rule must hold, before status is written.
func (s *Server) setTaskStatus(request writeRequest, status *string) error {
	view, err := s.board.View()
	if err != nil {
		return err
	}
	entry := findEntry(view, request.Slug)
	if entry == nil {
		return &staleRefusal{message: fmt.Sprintf(
			"entry %q was removed since the page read it, so nothing was written: way forward: reload the board and act on what it holds now",
			request.Slug)}
	}
	if entry.Revision != request.Revision {
		return &staleRefusal{
			message: fmt.Sprintf(
				"entry %q changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the change again",
				request.Slug),
			fresh: entry,
		}
	}
	if entry.Kind != boardengine.KindTask {
		return fmt.Errorf("entry %q is a %s, and the page's %s takes a task: way forward: set a note's or project's status with lym board set-status",
			request.Slug, entry.Kind, request.Op)
	}
	if err := statusRule(request.Op, *entry); err != nil {
		return err
	}
	_, err = s.board.Expecting(request.Slug, request.Revision).SetStatusReleasingProject(request.Slug, status)
	return err
}

// statusRule judges the status rule of the page's release, draft or undraft of entry, a task.
func statusRule(op string, entry boardengine.ViewEntry) error {
	var current *string
	if entry.Status != "" {
		current = &entry.Status
	}
	switch op {
	case opRelease:
		if boardengine.IsRunStatus(current) {
			return fmt.Errorf("entry %q is held by a run (status %q), and a release from the page would let its parent's dobby start it while the run holds its pair: way forward: release it with lym board set-status",
				entry.Slug, entry.Status)
		}
	case opDraft:
		if entry.Status != "" {
			return fmt.Errorf("draft takes a task with no status; entry %q has status %q: way forward: release it first, or leave it",
				entry.Slug, entry.Status)
		}
	case opUndraft:
		switch {
		case entry.Status == "":
			return fmt.Errorf("entry %q has no status, so it is released already and nothing was written", entry.Slug)
		case boardengine.IsRunStatus(current):
			return fmt.Errorf("entry %q is held by a run (status %q): way forward: clear it with lym board set-status",
				entry.Slug, entry.Status)
		case entry.Status != boardengine.StatusDraft:
			return fmt.Errorf("undraft takes a draft task; entry %q has status %q: way forward: release it with the page's release",
				entry.Slug, entry.Status)
		}
	}
	return nil
}

// findEntry returns the view's entry of slug, and nil when the view holds none.
func findEntry(view boardengine.BoardView, slug string) *boardengine.ViewEntry {
	for i := range view.Entries {
		if view.Entries[i].Slug == slug {
			return &view.Entries[i]
		}
	}
	return nil
}

// freshEntry returns the entry of slug as a fresh view shows it after a write.
func (s *Server) freshEntry(slug string) (*boardengine.ViewEntry, error) {
	view, err := s.board.View()
	if err != nil {
		return nil, err
	}
	return findEntry(view, slug), nil
}

// writeFailure answers a failed write: a stale refusal with 409 and the fresh entry, any other with 422.
func writeFailure(err error) (int, map[string]any) {
	var stale *staleRefusal
	if errors.As(err, &stale) {
		return http.StatusConflict, staleBody(stale.message, stale.fresh)
	}
	var boardStale *boardengine.StaleEntryError
	if errors.As(err, &boardStale) {
		return http.StatusConflict, staleBody(boardStale.Error(), boardStale.Fresh)
	}
	return http.StatusUnprocessableEntity, errorBody(err.Error())
}

// staleBody is the JSON envelope of a stale refusal, which names the fresh entry or null.
func staleBody(message string, fresh *boardengine.ViewEntry) map[string]any {
	return map[string]any{"ok": false, "error": message, "entry": fresh}
}

// checkFields refuses a field the operation does not take, naming the fields it takes.
func checkFields(request writeRequest) error {
	allowed := opFields[request.Op]
	for _, name := range slices.Sorted(maps.Keys(request.Fields)) {
		if slices.Contains(allowed, name) {
			continue
		}
		takes := "send no fields"
		if len(allowed) > 0 {
			takes = "send only " + strings.Join(allowed, ", ")
		}
		return fmt.Errorf("field %q is not one %s takes: way forward: %s", name, request.Op, takes)
	}
	return nil
}

// fieldsWithSlug returns request's fields with its slug, the map the boardengine upsert takes.
func fieldsWithSlug(request writeRequest) map[string]any {
	fields := make(map[string]any, len(request.Fields)+1)
	maps.Copy(fields, request.Fields)
	fields["slug"] = request.Slug
	return fields
}
