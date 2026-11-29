// write.go decodes a page's write request and runs the one boardengine write it names.
// A write on an entry carries the revision the page read it at, which the write section checks under the lock.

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

// The operations a write request may name.
const (
	opCreate  = "create"
	opEdit    = "edit"
	opRelease = "release"
	opPromote = "promote"
	opDraft   = "draft"
	opUndraft = "undraft"
)

// writeOps lists every operation, in the order a refusal of an unknown one names them.
var writeOps = []string{opCreate, opEdit, opRelease, opPromote, opDraft, opUndraft}

// writeKeys lists the keys a write request body may hold; a body with any other key is refused.
var writeKeys = []string{"op", "slug", "revision", "fields"}

// opFields lists the fields each operation may set; an operation missing from the map sets none.
var opFields = map[string][]string{
	opCreate: {"kind", "title", "labels", "brief", "body", "project", "depends_on"},
	opEdit:   {"title", "labels", "brief", "body", "project", "depends_on"},
}

// writeRequest is the body of a POST /api/write.
// It names one operation on the entry of its slug, at the revision the page read that entry at.
type writeRequest struct {
	Op       string         `json:"op"`
	Slug     string         `json:"slug"`
	Revision string         `json:"revision"`
	Fields   map[string]any `json:"fields"`
}

// serveWrite answers POST /api/write: it checks the content type, the origin and the size, then runs the write.
func (s *Server) serveWrite(w http.ResponseWriter, r *http.Request) {
	if !isJSON(r.Header.Get("Content-Type")) {
		writeError(w, http.StatusUnsupportedMediaType, "a write must be sent as application/json")
		return
	}
	if len(r.Header.Values("Origin")) > 0 && r.Header.Get("Origin") != s.origin {
		writeError(w, http.StatusForbidden, "a write must name the board server's own origin, not another")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "the write is larger than the board server accepts")
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, fmt.Sprintf("read the write: %v", err))
		return
	}
	request, err := decodeWrite(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	status, answer := s.applyWrite(request)
	writeJSON(w, status, answer)
}

// isJSON reports whether a Content-Type header names the application/json media type, whatever its parameters.
func isJSON(contentType string) bool {
	mediaType, _, err := mime.ParseMediaType(contentType)
	return err == nil && mediaType == "application/json"
}

// decodeWrite decodes a write request body, refusing a body with any key the request does not define.
func decodeWrite(body []byte) (writeRequest, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(body, &keys); err != nil {
		return writeRequest{}, fmt.Errorf("the write is not a JSON object: %v", err)
	}
	for key := range keys {
		if !slices.Contains(writeKeys, key) {
			return writeRequest{}, fmt.Errorf("the write holds the unknown key %q: way forward: send only op, slug, revision and fields", key)
		}
	}
	var request writeRequest
	if err := json.Unmarshal(body, &request); err != nil {
		return writeRequest{}, fmt.Errorf("the write does not decode: %v", err)
	}
	return request, nil
}

// applyWrite runs the write request and returns the status and the envelope the server answers with.
// A success answers the entry's fresh projection, with a warning key when the write returned one;
// a stale revision answers 409 with the fresh entry, or null;
// any other refusal answers 422 with its message.
func (s *Server) applyWrite(request writeRequest) (int, map[string]any) {
	warning, err := s.runWrite(request)
	if err != nil {
		var stale *boardengine.StaleEntryError
		if errors.As(err, &stale) {
			return http.StatusConflict, map[string]any{"ok": false, "error": err.Error(), "entry": stale.Fresh}
		}
		return http.StatusUnprocessableEntity, map[string]any{"ok": false, "error": err.Error()}
	}
	if _, err := s.refreshRevision(); err != nil {
		return http.StatusInternalServerError, map[string]any{"ok": false,
			"error": fmt.Sprintf("the write was saved, but %v", err)}
	}
	entry, found, err := s.viewEntry(request.Slug)
	if err != nil {
		return http.StatusInternalServerError, map[string]any{"ok": false, "error": err.Error()}
	}
	var fresh *boardengine.ViewEntry
	if found {
		fresh = &entry
	}
	answer := map[string]any{"ok": true, "entry": fresh}
	if warning != "" {
		answer["warning"] = warning
	}
	return http.StatusOK, answer
}

// runWrite checks the request's operation and fields, then runs its one boardengine write.
// It returns the write's warning about the entry's decision record, which is "" for most writes.
func (s *Server) runWrite(request writeRequest) (string, error) {
	if !slices.Contains(writeOps, request.Op) {
		return "", fmt.Errorf("unknown op %q: way forward: send one of %s", request.Op, strings.Join(writeOps, ", "))
	}
	if request.Op != opCreate && request.Revision == "" {
		return "", fmt.Errorf("%s of entry %q carries no revision, so nothing was written: way forward: reload the board and act on what it holds now",
			request.Op, request.Slug)
	}
	if err := checkFields(request); err != nil {
		return "", err
	}
	if err := s.refuseProject(request); err != nil {
		return "", err
	}
	switch request.Op {
	case opCreate:
		return s.upsert(request, "")
	case opEdit:
		return s.upsert(request, request.Revision)
	case opPromote:
		return s.promote(request)
	case opRelease:
		return "", s.statusWrite(request, releaseRule, nil)
	case opDraft:
		draft := boardengine.StatusDraft
		return "", s.statusWrite(request, draftRule, &draft)
	default:
		return "", s.statusWrite(request, undraftRule, nil)
	}
}

// refuseProject refuses a create of any kind other than a task or a note, and an edit of a project.
func (s *Server) refuseProject(request writeRequest) error {
	switch request.Op {
	case opCreate:
		kind, given := request.Fields["kind"]
		if given && kind != boardengine.KindTask && kind != boardengine.KindNote {
			return fmt.Errorf("the page creates a task or a note, not kind %v, so nothing was written: way forward: create a project with lym board upsert", kind)
		}
	case opEdit:
		task, found, err := s.board.GetTask(request.Slug)
		if err != nil {
			return fmt.Errorf("read entry %q: %w", request.Slug, err)
		}
		if found && task.Kind == boardengine.KindProject {
			return fmt.Errorf("entry %q is a project, and the page edits tasks and notes: way forward: edit it with lym board upsert", request.Slug)
		}
	}
	return nil
}

// checkFields refuses a request that sets a field its operation does not take, naming the fields it may set.
func checkFields(request writeRequest) error {
	allowed := opFields[request.Op]
	names := make([]string, 0, len(request.Fields))
	for name := range request.Fields {
		names = append(names, name)
	}
	slices.Sort(names)
	list := strings.Join(allowed, ", ")
	if list == "" {
		list = "none"
	}
	for _, name := range names {
		if !slices.Contains(allowed, name) {
			return fmt.Errorf("field %q is not one of the %s fields (%s), so nothing was written: way forward: send only those fields",
				name, request.Op, list)
		}
	}
	return nil
}

// upsert runs a create or an edit: the request's fields, with its slug, through UpsertTaskReporting.
// expected is the revision the write section checks, and "" expects no entry of the slug.
// It returns the write's warning about the entry's decision record.
func (s *Server) upsert(request writeRequest, expected string) (string, error) {
	fields := maps.Clone(request.Fields)
	if fields == nil {
		fields = map[string]any{}
	}
	fields["slug"] = request.Slug
	result, err := s.board.Expecting(request.Slug, expected).UpsertTaskReporting(fields)
	return result.RecordWarning, err
}

// promote runs a promote and returns its warning about the entry's decision record.
// A task is refused by its kind in the current view; the write section then checks the revision and promotes.
func (s *Server) promote(request writeRequest) (string, error) {
	entry, found, err := s.viewEntry(request.Slug)
	if err != nil {
		return "", err
	}
	if found && entry.Kind == boardengine.KindTask {
		return "", fmt.Errorf("entry %q is a task already, and only a note is promoted: way forward: edit it, or promote a note", request.Slug)
	}
	result, err := s.board.Expecting(request.Slug, request.Revision).PromoteTo(request.Slug, "", nil)
	return result.RecordWarning, err
}

// statusWrite runs a release, a draft or an undraft.
// The view judges the entry first.
// An entry it does not hold at the page's revision is refused as stale, with no write.
// An entry it holds at that revision is judged by rule, and the status is then set.
// The write that sets it checks the revision again under the write lock.
func (s *Server) statusWrite(request writeRequest, rule func(boardengine.ViewEntry) error, status *string) error {
	entry, found, err := s.viewEntry(request.Slug)
	if err != nil {
		return err
	}
	if !found {
		return boardengine.NewStaleEntryError(request.Slug, nil)
	}
	if entry.Revision != request.Revision {
		return boardengine.NewStaleEntryError(request.Slug, &entry)
	}
	if err := rule(entry); err != nil {
		return err
	}
	_, err = s.board.Expecting(request.Slug, request.Revision).SetStatusReleasingProject(request.Slug, status)
	return err
}

// releaseRule refuses a release of an entry that is not a task, and a release of a task a run holds.
func releaseRule(entry boardengine.ViewEntry) error {
	if err := taskOnly(entry, opRelease); err != nil {
		return err
	}
	if boardengine.IsRunStatus(&entry.Status) {
		return fmt.Errorf("entry %q is held by a run (status %q), and a release from the page would let its parent's dobby start it "+
			"while the run holds its pair: way forward: release it with lym board set-status", entry.Slug, entry.Status)
	}
	return nil
}

// draftRule refuses a draft of an entry that is not a task, and a draft of a task that has a status.
func draftRule(entry boardengine.ViewEntry) error {
	if err := taskOnly(entry, opDraft); err != nil {
		return err
	}
	if entry.Status != "" {
		return fmt.Errorf("draft takes a task with no status; entry %q has status %q: way forward: release it first, or leave it",
			entry.Slug, entry.Status)
	}
	return nil
}

// undraftRule refuses an undraft of an entry that is not a task, and of a task whose status is not draft.
func undraftRule(entry boardengine.ViewEntry) error {
	if err := taskOnly(entry, opUndraft); err != nil {
		return err
	}
	switch {
	case entry.Status == "":
		return fmt.Errorf("entry %q has no status, so it is released already and nothing was written", entry.Slug)
	case boardengine.IsRunStatus(&entry.Status):
		return fmt.Errorf("entry %q is held by a run (status %q): way forward: clear it with lym board set-status", entry.Slug, entry.Status)
	case entry.Status != boardengine.StatusDraft:
		return fmt.Errorf("undraft takes a draft task; entry %q has status %q: way forward: release it with the page's release",
			entry.Slug, entry.Status)
	}
	return nil
}

// taskOnly refuses an entry that is not a task, for the operation op.
func taskOnly(entry boardengine.ViewEntry, op string) error {
	if entry.Kind == boardengine.KindTask {
		return nil
	}
	return fmt.Errorf("entry %q is a %s, and the page's %s takes a task: way forward: set a note's or project's status with lym board set-status",
		entry.Slug, entry.Kind, op)
}

// viewEntry returns the entry slug names in the board's current view, and whether the view holds it.
func (s *Server) viewEntry(slug string) (boardengine.ViewEntry, bool, error) {
	view, err := s.board.View()
	if err != nil {
		return boardengine.ViewEntry{}, false, fmt.Errorf("read the board: %w", err)
	}
	for _, entry := range view.Entries {
		if entry.Slug == slug {
			return entry, true, nil
		}
	}
	return boardengine.ViewEntry{}, false, nil
}
