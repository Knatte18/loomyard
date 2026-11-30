// write.go holds the write route: decoding one operation on one entry and running it as one board write.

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

// The operations a write request names.
const (
	opCreate  = "create"
	opEdit    = "edit"
	opPromote = "promote"
	opRelease = "release"
	opDraft   = "draft"
	opUndraft = "undraft"
)

// editFields are the entry fields an edit may set.
var editFields = []string{"title", "labels", "brief", "body", "project", "depends_on"}

// opFields maps each operation to the fields it takes.
var opFields = map[string][]string{
	opCreate:  append([]string{"kind"}, editFields...),
	opEdit:    editFields,
	opPromote: nil,
	opRelease: nil,
	opDraft:   nil,
	opUndraft: nil,
}

// requestKeys are the keys a write request's body may hold.
var requestKeys = []string{"op", "slug", "revision", "fields"}

// noEntryRevision is a revision no entry has, so a board expecting it refuses every write.
const noEntryRevision = "-"

// writeRequest is the body of a write: one operation on the entry Slug.
type writeRequest struct {
	Op   string `json:"op"`
	Slug string `json:"slug"`
	// Revision is the entry's revision as the writer read it; a create has none.
	Revision string         `json:"revision"`
	Fields   map[string]any `json:"fields"`
}

// serveWrite checks a write request's headers and body, applies it and answers with the entry it left.
func (s *Server) serveWrite(w http.ResponseWriter, r *http.Request) {
	if mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type")); err != nil || mediaType != "application/json" {
		refuse(w, http.StatusUnsupportedMediaType, "a write takes Content-Type: application/json")
		return
	}
	if origin := r.Header.Get("Origin"); origin != "" && origin != "http://"+hostAddress(s.cfg.Port) {
		refuse(w, http.StatusForbidden, "the write comes from another origin")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		refuse(w, http.StatusRequestEntityTooLarge, fmt.Sprintf("a write takes at most %d bytes", tooLarge.Limit))
		return
	}
	if err != nil {
		refuse(w, http.StatusBadRequest, "unreadable write request: "+err.Error())
		return
	}
	request, err := decodeWriteRequest(body)
	if err != nil {
		refuse(w, http.StatusBadRequest, "unreadable write request: "+err.Error())
		return
	}

	entry, err := s.applyWrite(request)
	var stale *boardengine.StaleEntryError
	switch {
	case errors.As(err, &stale):
		answer(w, http.StatusConflict, map[string]any{"ok": false, "error": stale.Error(), "entry": stale.Fresh})
	case err != nil:
		refuse(w, http.StatusUnprocessableEntity, err.Error())
	default:
		answer(w, http.StatusOK, map[string]any{"ok": true, "entry": entry})
	}
}

// decodeWriteRequest parses body as a write request and refuses a key the request does not take,
// so a misspelled key never writes with its value dropped.
func decodeWriteRequest(body []byte) (writeRequest, error) {
	var keys map[string]json.RawMessage
	if err := json.Unmarshal(body, &keys); err != nil {
		return writeRequest{}, err
	}
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if !slices.Contains(requestKeys, key) {
			return writeRequest{}, fmt.Errorf("unknown key %q: the keys are: %s", key, strings.Join(requestKeys, ", "))
		}
	}
	var request writeRequest
	err := json.Unmarshal(body, &request)
	return request, err
}

// applyWrite runs request's operation as one board write.
// The write goes through only while the entry still has the request's revision.
// It returns the entry as the board then holds it, nil for a project.
// A create goes through only while the board holds no entry of the slug.
// A write refused for its revision returns a *boardengine.StaleEntryError.
func (s *Server) applyWrite(request writeRequest) (*boardengine.ViewEntry, error) {
	allowed, known := opFields[request.Op]
	if !known {
		return nil, fmt.Errorf("unknown op %q: the ops are %s, %s, %s, %s, %s and %s",
			request.Op, opCreate, opEdit, opPromote, opRelease, opDraft, opUndraft)
	}
	for _, name := range slices.Sorted(maps.Keys(request.Fields)) {
		if !slices.Contains(allowed, name) {
			list := "none"
			if len(allowed) > 0 {
				list = strings.Join(allowed, ", ")
			}
			return nil, fmt.Errorf("%s takes no field %q: the fields it takes are: %s", request.Op, name, list)
		}
	}
	if request.Op != opCreate && request.Revision == "" {
		return nil, fmt.Errorf("%s of entry %q carries no revision, so nothing was written: "+
			"way forward: reload the board and act on what it holds now", request.Op, request.Slug)
	}

	var err error
	switch request.Op {
	case opCreate:
		err = s.upsert(request.Slug, "", request.Fields)
	case opEdit:
		err = s.upsert(request.Slug, request.Revision, request.Fields)
	case opPromote:
		err = s.promote(request.Slug, request.Revision)
	default:
		err = s.changeStatus(request)
	}
	if err != nil {
		return nil, err
	}
	view, err := s.cfg.Board.View()
	if err != nil {
		return nil, err
	}
	return findEntry(view, request.Slug), nil
}

// findEntry returns the task or note slug names in view, nil when there is none.
func findEntry(view boardengine.BoardView, slug string) *boardengine.ViewEntry {
	index := slices.IndexFunc(view.Entries, func(e boardengine.ViewEntry) bool { return e.Slug == slug })
	if index < 0 {
		return nil
	}
	return &view.Entries[index]
}

// upsert creates or edits the entry slug with fields, expecting revision.
func (s *Server) upsert(slug, revision string, fields map[string]any) error {
	payload := map[string]any{"slug": slug}
	maps.Copy(payload, fields)
	_, err := s.cfg.Board.Expecting(slug, revision).UpsertTaskReporting(payload)
	return err
}

// promote makes the note slug a task, and refuses an entry that is a task before any write.
func (s *Server) promote(slug, revision string) error {
	view, err := s.cfg.Board.View()
	if err != nil {
		return err
	}
	if entry := findEntry(view, slug); entry != nil && entry.Kind == boardengine.KindTask {
		return fmt.Errorf("entry %q is a task already, and only a note is promoted: way forward: edit it, or promote a note", slug)
	}
	_, err = s.cfg.Board.Expecting(slug, revision).PromoteTo(slug, "", nil)
	return err
}

// changeStatus releases, drafts or undrafts a task.
// The operation's rule is judged on the entry at the request's revision, and the write expects that same revision.
func (s *Server) changeStatus(request writeRequest) error {
	view, err := s.cfg.Board.View()
	if err != nil {
		return err
	}
	slug := request.Slug
	entry := findEntry(view, slug)
	if entry == nil {
		if slices.ContainsFunc(view.Projects, func(p boardengine.ViewProject) bool { return p.Slug == slug }) {
			return notATask(slug, boardengine.KindProject, request.Op)
		}
		// The entry is gone: the board words that refusal, and this expectation lets no write through.
		_, err := s.cfg.Board.Expecting(slug, noEntryRevision).SetStatusReleasingProject(slug, nil)
		return err
	}
	if entry.Revision != request.Revision {
		return &boardengine.StaleEntryError{Slug: slug, Fresh: entry}
	}
	if entry.Kind != boardengine.KindTask {
		return notATask(slug, entry.Kind, request.Op)
	}
	status, err := statusAfter(request.Op, slug, entry.Status)
	if err != nil {
		return err
	}
	_, err = s.cfg.Board.Expecting(slug, request.Revision).SetStatusReleasingProject(slug, status)
	return err
}

// notATask is the refusal of a status operation on an entry that is no task.
func notATask(slug, kind, op string) error {
	return fmt.Errorf("entry %q is a %s, and the page's %s takes a task: "+
		"way forward: set a note's or project's status with lym board set-status", slug, kind, op)
}

// statusAfter returns the status the operation op leaves the task slug with, nil for none,
// or the refusal of op on a task whose status is current.
func statusAfter(op, slug, current string) (*string, error) {
	held := boardengine.IsRunStatus(&current)
	switch op {
	case opRelease:
		if held {
			return nil, fmt.Errorf("entry %q is held by a run (status %q), and a release from the page would let its parent's dobby "+
				"start it while the run holds its pair: way forward: release it with lym board set-status", slug, current)
		}
		return nil, nil
	case opDraft:
		if current != "" {
			return nil, fmt.Errorf("draft takes a task with no status; entry %q has status %q: "+
				"way forward: release it first, or leave it", slug, current)
		}
		draft := boardengine.StatusDraft
		return &draft, nil
	}
	switch {
	case current == boardengine.StatusDraft:
		return nil, nil
	case current == "":
		return nil, fmt.Errorf("entry %q has no status, so it is released already and nothing was written", slug)
	case held:
		return nil, fmt.Errorf("entry %q is held by a run (status %q): way forward: clear it with lym board set-status", slug, current)
	}
	return nil, fmt.Errorf("undraft takes a draft task; entry %q has status %q: "+
		"way forward: release it with the page's release", slug, current)
}
