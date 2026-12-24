// boardwrite.go implements the route that writes the board from the Board panel, in the server's own process.
// Each write is one call of the board, run on a board that expects the entry revision the form was opened on,
// so the board's own checks all run: the run lock, labels, parks and task creation.

package hubview

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

const (
	// boardFormParam names the form the panel shows open: newFormName, or <kind>:<slug>.
	boardFormParam = "board-form"
	// maxBoardFormBytes caps the body of a write, which the frame has no 413 to show for.
	maxBoardFormBytes = 1 << 20
	// wasPrefix starts the name of the field that holds the opening digest of the field after it.
	wasPrefix = "was-"
	// parkedField is the board's field of an entry's own park reason.
	parkedField = "parked"
)

// The ops of a board write, the last segment of the route.
const (
	opCreate   = "create"
	opEdit     = "edit"
	opRelease  = "release"
	opDraft    = "draft"
	opPromote  = "promote"
	opQueue    = "queue"
	opPark     = "park"
	opUnpark   = "unpark"
	opPriority = "priority"
	opRemove   = "remove"
)

// boardOps lists the ops in the order refusals name them.
var boardOps = []string{opCreate, opEdit, opRelease, opDraft, opPromote, opQueue, opPark, opUnpark, opPriority, opRemove}

// boardWrite is one write the panel's form asks for, with its slug and revision read.
type boardWrite struct {
	op   string
	slug string
	// revision is the entry revision the form was opened on, empty for a create.
	revision string
	// form holds every field of the posted form.
	form url.Values
}

// boardAnswer is what the panel is drawn with after a write.
type boardAnswer struct {
	op   string
	slug string
	// posted is the form as it was sent.
	posted url.Values
	// formName is the form the write came from, empty for a button.
	formName string
	// landed reports that the write was saved.
	landed  bool
	warning string
	// refusal is the line a write that did not land answers.
	refusal string
	// stale marks a refusal because the entry changed or was removed; taken one because a create's slug is held.
	stale, taken bool
	// noView marks a write refused because the board could not be read.
	noView bool
}

// unknownOp refuses a route whose op is none of boardOps.
type unknownOp struct{ op string }

// Error returns the refusal's message.
func (e *unknownOp) Error() string {
	return fmt.Sprintf("no board write %q: way forward: use one of %s", e.op, strings.Join(boardOps, ", "))
}

// unreadBoard refuses a write because the board could not be read first.
type unreadBoard struct{ cause error }

// Error returns the refusal's message.
func (e *unreadBoard) Error() string {
	return fmt.Sprintf("the board of this hub cannot be read, so nothing was written: %v", e.cause)
}

// Unwrap returns the cause.
func (e *unreadBoard) Unwrap() error { return e.cause }

// staleView is a stale refusal the server derives from its own view of the board, for the ops whose rule reads the entry.
// It answers like the board's own *boardengine.StaleEntryError.
type staleView struct {
	message string
	fresh   *boardengine.ViewEntry
}

// Error returns the refusal's message.
func (e *staleView) Error() string { return e.message }

// staleEntry reports whether err is a stale refusal, and returns the fresh entry it carries, nil when the entry is gone.
func staleEntry(err error) (*boardengine.ViewEntry, bool) {
	var fromBoard *boardengine.StaleEntryError
	if errors.As(err, &fromBoard) {
		return fromBoard.Fresh, true
	}
	var fromView *staleView
	if errors.As(err, &fromView) {
		return fromView.fresh, true
	}
	return nil, false
}

// entryOf returns the entry slug of view and whether the view holds it.
func entryOf(view boardengine.BoardView, slug string) (boardengine.ViewEntry, bool) {
	index := slices.IndexFunc(view.Entries, func(e boardengine.ViewEntry) bool { return e.Slug == slug })
	if index < 0 {
		return boardengine.ViewEntry{}, false
	}
	return view.Entries[index], true
}

// joinWarnings joins the non-empty warnings with newlines.
func joinWarnings(warnings ...string) string {
	nonEmpty := slices.DeleteFunc(warnings, func(warning string) bool { return warning == "" })
	return strings.Join(nonEmpty, "\n")
}

// readBoardWrite returns the write of op over the posted form.
// It refuses an op that is none of boardOps with an *unknownOp, a missing revision and a revision on a create.
func readBoardWrite(op string, form url.Values) (boardWrite, error) {
	if !slices.Contains(boardOps, op) {
		return boardWrite{}, &unknownOp{op: op}
	}
	write := boardWrite{op: op, slug: strings.TrimSpace(form.Get("slug")), revision: form.Get("revision"), form: form}
	switch {
	case op == opCreate && write.revision != "":
		return boardWrite{}, fmt.Errorf("create of entry %q carries a revision, so nothing was written: way forward: send a create with no revision", write.slug)
	case op != opCreate && write.revision == "":
		return boardWrite{}, fmt.Errorf("%s of entry %q carries no revision, so nothing was written: way forward: reload the board and act on what it holds now", op, write.slug)
	}
	return write, nil
}

// normalizeNewlines turns the line ends a browser posts for a text area into the stored ones.
func normalizeNewlines(text string) string {
	return strings.ReplaceAll(text, "\r\n", "\n")
}

// openingDigest returns the digest of the value a field opened with, which the form posts beside the field.
// The digest of the stored value and of the value a browser posts for it agree whatever line ends the browser used.
func openingDigest(value string) string {
	sum := sha256.Sum256([]byte(normalizeNewlines(value)))
	return hex.EncodeToString(sum[:8])
}

// tokens splits a list the operator typed on commas and white space, dropping empty ones.
func tokens(list string) []string {
	return strings.FieldsFunc(list, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
}

// postedText returns the canonical text of the field name of a posted form:
// a list field's values joined by commas, any other field's text with stored line ends.
func postedText(form url.Values, name string) string {
	switch name {
	case "labels":
		var labels []string
		for _, label := range form[name] {
			labels = append(labels, tokens(label)...)
		}
		return strings.Join(labels, ",")
	case "depends_on":
		return strings.Join(tokens(form.Get(name)), ",")
	}
	return normalizeNewlines(form.Get(name))
}

// applyBoardWrite runs the one board write of write.op and returns the warnings it reported, joined by newlines.
// The write runs on a board that expects write.revision, so its write section refuses a stale revision under the lock.
// A stale refusal is a *boardengine.StaleEntryError or a *staleView; any other error is the board's own refusal.
func applyBoardWrite(board *boardengine.Board, write boardWrite) (warning string, err error) {
	view, err := board.View()
	if err != nil {
		return "", &unreadBoard{cause: err}
	}
	expecting := board.Expecting(write.slug, write.revision)
	switch write.op {
	case opPromote:
		return promoteNote(board, expecting, view, write)
	case opRelease, opDraft:
		return setEntryStatus(expecting, view, write)
	case opRemove:
		return removeAction(expecting, view, write)
	case opQueue:
		place, err := queuePlaceOf(write.form)
		if err != nil {
			return "", err
		}
		_, renderWarning, err := expecting.MoveInQueue(write.slug, place)
		return renderWarning, err
	}
	fields, err := upsertFields(view, write)
	if err != nil {
		return "", err
	}
	result, err := expecting.UpsertTaskReporting(fields)
	if err != nil {
		return "", err
	}
	return joinWarnings(result.RecordWarning, result.StepsWarning, result.RenderWarning), nil
}

// editNames are the fields of a create or an edit that hold what the operator typed or picked.
var editNames = []string{"title", "brief", "body", "project", "depends_on", "labels", "type"}

// upsertFields returns the fields the board's upsert takes for a create, edit, park, unpark or priority write.
// An edit sends only the fields the operator changed since the form opened.
// Those are the ones whose posted text no longer digests to the opening digest the form posted beside it.
// The view's current value is never the baseline, since after a stale refusal it holds another session's change.
// A field absent from the form is not sent, and a field present and empty clears it.
// It refuses an edit that changes no field.
func upsertFields(view boardengine.BoardView, write boardWrite) (map[string]any, error) {
	fields := map[string]any{"slug": write.slug}
	switch write.op {
	case opUnpark:
		fields[parkedField] = ""
	case opPriority:
		fields["priority"] = write.form.Get("priority")
	case opPark:
		if err := parkFields(view, write, fields); err != nil {
			return nil, err
		}
	default:
		if err := editFields(view, write, fields); err != nil {
			return nil, err
		}
	}
	return fields, nil
}

// parkFields sets the park of write's entry: its own reason, or the parked project it is moved under.
func parkFields(view boardengine.BoardView, write boardWrite, fields map[string]any) error {
	reason, parking := strings.TrimSpace(write.form.Get("reason")), write.form.Get("parking")
	const ways = "way forward: send reason to park the entry itself, or parking with the slug of a parked project to park it under that project"
	switch {
	case (reason == "") == (parking == ""):
		return fmt.Errorf("park of entry %q takes a reason or a parking project, and exactly one, so nothing was written: %s", write.slug, ways)
	case reason != "":
		fields[parkedField] = reason
	case !slices.ContainsFunc(view.Projects, func(p boardengine.ViewProject) bool { return p.Slug == parking && p.Parked != "" }):
		return fmt.Errorf("project %q is not a parked project, so nothing was written: %s", parking, ways)
	default:
		fields["project"] = parking
	}
	return nil
}

// editFields sets the fields of a create or an edit that the operator changed.
func editFields(view boardengine.BoardView, write boardWrite, fields map[string]any) error {
	names := slices.Clone(editNames)
	if write.op == opCreate {
		names = append(names, "kind")
	} else {
		names = append(names, "priority")
	}
	sent := map[string]string{}
	for _, name := range names {
		if _, present := write.form[name]; !present {
			continue
		}
		text := postedText(write.form, name)
		if opened, digested := write.form[wasPrefix+name]; digested && openingDigest(text) == opened[0] {
			continue
		}
		if write.op == opCreate && text == "" {
			continue
		}
		sent[name] = text
	}
	for name, text := range sent {
		switch name {
		case "labels", "type":
		case "depends_on":
			fields[name] = anyList(tokens(text))
		default:
			fields[name] = text
		}
	}
	_, labelsSent := sent["labels"]
	_, typeSent := sent["type"]
	if labelsSent || typeSent {
		entry, _ := entryOf(view, write.slug)
		types, areas := entry.Types, entry.Areas
		if typeSent {
			types = nil
			if sent["type"] != "" {
				types = []string{sent["type"]}
			}
		}
		if labelsSent {
			areas = tokens(sent["labels"])
		}
		fields["labels"] = anyList(slices.Concat(types, areas))
	}
	if write.op == opEdit && len(fields) == 1 {
		return fmt.Errorf("edit of entry %q changes no field, so nothing was written: way forward: change a field first, or close the form", write.slug)
	}
	return nil
}

// anyList returns values as the list the board's upsert reads.
func anyList(values []string) []any {
	list := make([]any, len(values))
	for i, value := range values {
		list[i] = value
	}
	return list
}

// promoteNote makes the note write.slug a task and returns the warnings the promote reported, joined by newlines.
// A task is refused before the write; the write section decides a stale revision and refuses a project.
// board reads the decision record, and expecting runs the write.
func promoteNote(board, expecting *boardengine.Board, view boardengine.BoardView, write boardWrite) (string, error) {
	entry, found := entryOf(view, write.slug)
	if found && entry.Kind == boardengine.KindTask {
		return "", fmt.Errorf("entry %q is a task already, and only a note is promoted: way forward: edit it, or promote a note", write.slug)
	}
	// A discussed note with its record stored or the sketch label becomes a raddle task.
	// A raddle task takes no depends_on, so the note's own is dropped.
	var dependsOn []string
	if found && entry.DecisionFile != "" {
		_, recordStored, err := board.DecisionRecord(write.slug)
		if err != nil {
			return "", fmt.Errorf("read the decision record: %w", err)
		}
		if recordStored || boardengine.IsSketch(entry.Kind, entry.Types) {
			dependsOn = []string{}
		}
	}
	result, err := expecting.PromoteTo(write.slug, "", "", dependsOn)
	if err != nil {
		return "", err
	}
	return joinWarnings(result.RecordWarning, result.StepsWarning, result.RenderWarning), nil
}

// currentEntry returns the entry of view that write names, as the page that sent the write read it.
// An entry removed or changed since then is a *staleView.
func currentEntry(view boardengine.BoardView, write boardWrite) (boardengine.ViewEntry, error) {
	entry, found := entryOf(view, write.slug)
	if !found {
		return boardengine.ViewEntry{}, &staleView{message: fmt.Sprintf("entry %q was removed since the page read it, so nothing was written: way forward: reload the board and act on what it holds now", write.slug)}
	}
	if entry.Revision != write.revision {
		return boardengine.ViewEntry{}, &staleView{
			message: fmt.Sprintf("entry %q changed since the page read it, so nothing was written: way forward: compare the fresh entry and send the edit again", write.slug),
			fresh:   &entry,
		}
	}
	return entry, nil
}

// removeAction removes the action write.slug, and refuses an entry of another kind.
// It returns the warning of a render that failed after the save, empty when the render wrote the files.
func removeAction(expecting *boardengine.Board, view boardengine.BoardView, write boardWrite) (string, error) {
	entry, err := currentEntry(view, write)
	if err != nil {
		return "", err
	}
	if entry.Kind != boardengine.KindAction {
		return "", fmt.Errorf("entry %q is a %s, and the panel removes an action alone: way forward: remove it with lym board remove", write.slug, entry.Kind)
	}
	return expecting.RemoveTaskReporting(write.slug)
}

// setEntryStatus runs release or draft of the task or action write.slug.
// Their rule reads the entry's kind and status, so it reads them from view,
// and the write section re-checks the revision of the entry the rule judged.
// It returns the warning of a render that failed after the save, empty when the render wrote the files.
func setEntryStatus(expecting *boardengine.Board, view boardengine.BoardView, write boardWrite) (string, error) {
	entry, err := currentEntry(view, write)
	if err != nil {
		return "", err
	}
	if entry.Kind != boardengine.KindTask && entry.Kind != boardengine.KindAction {
		return "", fmt.Errorf("entry %q is a %s, and the panel's %s takes a task or an action: way forward: set a note's or project's status with lym board set-status", write.slug, entry.Kind, write.op)
	}
	status := entry.Status
	var target *string
	switch write.op {
	case opRelease:
		switch {
		case boardengine.IsRunStatus(&status):
			return "", fmt.Errorf("entry %q is held by a run (status %q), and a release from the panel would let its parent's dobby start it while the run holds its pair: way forward: release it with lym board set-status", write.slug, status)
		case status == "":
			return "", fmt.Errorf("entry %q has no status, so it is released already and nothing was released", write.slug)
		}
	case opDraft:
		if status != "" {
			return "", fmt.Errorf("draft takes a task or an action with no status; entry %q has status %q: way forward: release it first, or leave it", write.slug, status)
		}
		draft := boardengine.StatusDraft
		target = &draft
	}
	_, renderWarning, err := expecting.SetStatusReleasingProject(write.slug, target)
	return renderWarning, err
}

// queuePlaceOf returns the place of a queue write: first or last, or before or after the anchor entry.
func queuePlaceOf(form url.Values) (boardengine.QueuePlace, error) {
	anchor := strings.TrimSpace(form.Get("anchor"))
	switch place := form.Get("place"); place {
	case "first":
		return boardengine.QueuePlace{}, nil
	case "last":
		return boardengine.QueuePlace{After: true}, nil
	case "before", "after":
		if anchor == "" {
			return boardengine.QueuePlace{}, fmt.Errorf("a move %s an entry names no anchor, so nothing was written: way forward: pick the entry to move next to", place)
		}
		return boardengine.QueuePlace{Anchor: anchor, After: place == "after"}, nil
	default:
		return boardengine.QueuePlace{}, fmt.Errorf("place %q is none of first, last, before, after, so nothing was written: way forward: pick one of them", place)
	}
}

// refuse records that err kept the write from landing and returns the status that answers it.
func (a *boardAnswer) refuse(err error) int {
	a.refusal = err.Error()
	var unread *unreadBoard
	switch _, stale := staleEntry(err); {
	case errors.As(err, &unread):
		a.noView = true
	case stale:
		a.stale, a.taken = a.op != opCreate, a.op == opCreate
		return http.StatusConflict
	}
	return refusalStatus(err)
}

// boardWriteKey returns the key under which one write is in flight, so that two writes never refuse each other.
func (s *Server) boardWriteKey() string {
	return "board/" + strconv.FormatUint(s.boardWrites.Add(1), 10)
}

// runBoardWrite runs write on the hub's board between the lifecycle's begin and its end.
// No restart, idle exit or stop cuts it.
func (s *Server) runBoardWrite(hub Hub, write boardWrite) (string, error) {
	end, err := s.life.begin(s.boardWriteKey(), func() string {
		return fmt.Sprintf("board %s of %s, which ends by itself", write.op, write.slug)
	})
	if err != nil {
		return "", err
	}
	defer end()
	board, _, err := hub.board()
	if err != nil {
		return "", &unreadBoard{cause: err}
	}
	return applyBoardWrite(board, write)
}

// serveBoardWrite writes the board and answers the Board panel drawn anew.
// The query is the panel's own, so the answer is the panel as the page shows it.
// The board is opened once for the write and anew for the answer.
func (s *Server) serveBoardWrite(w http.ResponseWriter, r *http.Request) {
	hub, hubs, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBoardFormBytes)
	if err := r.ParseForm(); err != nil {
		var tooBig *http.MaxBytesError
		if !errors.As(err, &tooBig) {
			http.Error(w, fmt.Sprintf("read the form: %v", err), http.StatusBadRequest)
			return
		}
		w.Header().Set("HX-Retarget", ".board-form .form-message")
		w.Header().Set("HX-Reswap", "innerHTML")
		http.Error(w, fmt.Sprintf("the form is over %d bytes, so nothing was written: way forward: send a shorter text", maxBoardFormBytes),
			http.StatusUnprocessableEntity)
		return
	}
	request := s.panelRequest(hub, hubs, r.URL.Query())
	if refuseSmallPanel(w, boardPanelName, boardPanel{}, request.Size) {
		return
	}
	op := r.PathValue("op")
	answer := &boardAnswer{op: op, slug: strings.TrimSpace(r.PostForm.Get("slug")), posted: r.PostForm, formName: r.PostForm.Get(boardFormParam)}
	write, err := readBoardWrite(op, r.PostForm)
	var unknown *unknownOp
	if errors.As(err, &unknown) {
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	}
	var warning string
	if err == nil {
		warning, err = s.runBoardWrite(hub, write)
	}
	if err != nil {
		status := answer.refuse(err)
		if answer.formName != "" {
			request.Query.Set(boardFormParam, answer.formName)
		}
		s.answerBoard(w, request, status, answer)
		return
	}
	answer.landed, answer.warning = true, warning
	if answer.formName != "" {
		request.Query.Del(boardFormParam)
	}
	if op == opCreate && !slices.Contains(splitList(request.Query.Get(boardOpenParam)), write.slug) {
		request.Query.Set(boardOpenParam, toggled(request.Query.Get(boardOpenParam), write.slug))
	}
	w.Header().Set("HX-Push-Url", filterURL(request, nil))
	s.answerBoard(w, request, http.StatusOK, answer)
}

// answerBoard answers status with the Board panel drawn for request after answer.
func (s *Server) answerBoard(w http.ResponseWriter, request PanelRequest, status int, answer *boardAnswer) {
	request.board = answer
	var markup strings.Builder
	if err := (boardPanel{}).Render(&markup, request); err != nil {
		http.Error(w, fmt.Sprintf("render panel %q: %v", boardPanelName, err), http.StatusInternalServerError)
		return
	}
	writeHTML(w, status, []byte(markup.String()))
}
