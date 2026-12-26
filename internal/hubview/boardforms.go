// boardforms.go builds the Board panel's forms, and the row actions that open a form or write at once.
// A form is drawn from the entry it opens on, or from the text a refused write posted.

package hubview

import (
	"cmp"
	"maps"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

// newFormName is the board-form value of the form that creates an entry.
const newFormName = "new"

// formKind is one kind of entry form: the op it posts to, its label and the fields it shows in order.
type formKind struct {
	op     string
	label  string
	fields []string
}

// formKinds are the kinds of entry form by the kind in the board-form value <kind>:<slug>.
var formKinds = map[string]formKind{
	"edit":     {opEdit, "Edit", []string{"title", "brief", "body"}},
	"labels":   {opEdit, "Labels of", []string{"labels"}},
	"type":     {opEdit, "Type of", []string{"type"}},
	"project":  {opEdit, "Project of", []string{"project"}},
	"after":    {opEdit, "After of", []string{"depends_on"}},
	"park":     {opPark, "Park", []string{"reason", "parking"}},
	"queue":    {opQueue, "Queue", []string{"place", "anchor"}},
	"priority": {opPriority, "Priority of", []string{"priority"}},
}

// fieldLabels are the captions of the form fields.
var fieldLabels = map[string]string{
	"kind": "Kind", "type": "Type", "title": "Title", "slug": "Slug", "project": "Project", "brief": "Brief",
	"labels": "Labels", "body": "Body", "depends_on": "After", "reason": "Reason", "parking": "Or park under",
	"place": "Place", "anchor": "Next to", "priority": "Priority",
}

// digestedFields are the fields whose opening value the form posts a digest of.
var digestedFields = []string{"title", "brief", "body", "project", "depends_on", "labels", "type"}

// boardPair is a hidden field of a button's form.
type boardPair struct{ Name, Value string }

// boardChoice is one option of a select field.
type boardChoice struct{ Value, Text string }

// boardField is one field of a form.
type boardField struct {
	Name, Label string
	// Kind is hidden, text, area, select or labels.
	Kind string
	// Value is the field's canonical text;
	// a labels field's is its checked labels, comma-separated.
	Value string
	// Shown is a text field's value as the operator reads it.
	Shown string
	// Was is the digest of the value the field opened with, empty for a field with none.
	Was string
	// Max is a text field's length cap, 0 for none.
	Max int
	// Follows marks a slug field that follows the title until it is edited.
	Follows bool
	// Detail puts the field in the form's details.
	Detail  bool
	Options []boardChoice
	// Chips are the checked labels of a labels field, and Suggest the labels it offers to add.
	Chips   []string
	Suggest []string
}

// boardForm is the one form the panel shows open.
type boardForm struct {
	// Name is the board-form value that opens the form.
	Name   string
	Title  string
	Action string
	// Slug and Revision are posted hidden;
	// a create has neither.
	Slug, Revision string
	Fields         []boardField
	// Submit labels the send button, empty for a form that offers no save.
	Submit string
	// Cancel closes the form,
	// and CancelText names the link.
	Cancel     panelLink
	CancelText string
	// Refusal is the line over the form of a write that did not land.
	Refusal string
	// Fresh lists the entry as the board holds it now, beside the operator's edit.
	Fresh []string
	// Taken links to the edit form of the entry that holds the slug a create asked for.
	Taken *panelLink
	// Draft marks a form drawn from posted text, which a refresh never replaces.
	Draft bool
}

// HasDetails reports whether a field of the form stands in its details.
func (f boardForm) HasDetails() bool {
	return slices.ContainsFunc(f.Fields, func(field boardField) bool { return field.Detail })
}

// boardAction is one write or form a row offers.
type boardAction struct {
	Label string
	// Open links to the form the action opens;
	// an action with none writes at once.
	Open     *panelLink
	URL      string
	Fields   []boardPair
	Disabled bool
	Tip      string
}

// boardActions are the actions of one row: its next step, and the menu with the rest.
type boardActions struct {
	Slug string
	Next *boardAction
	Menu []boardAction
}

// boardActionURL returns the URL a write of op posts to.
// It carries the panel's own query, so the answer is the panel drawn anew.
func boardActionURL(request PanelRequest, op string) string {
	query := url.Values{
		panelLayoutParam: {request.Layout},
		panelWidthParam:  {strconv.Itoa(request.Size.Width)},
		panelHeightParam: {strconv.Itoa(request.Size.Height)},
	}
	maps.Copy(query, request.Query)
	return hubURL(request.Hub.Shortname) + "/board/" + op + "?" + query.Encode()
}

// closeFormLink returns the link that closes the open form.
func closeFormLink(request PanelRequest) panelLink {
	return linkPanel(request, boardPanelName, map[string]string{boardFormParam: ""})
}

// formBuilder builds one form over the view the panel is drawn from.
type formBuilder struct {
	request PanelRequest
	view    boardengine.BoardView
	// entry is the entry the form opens on, zero for the form that creates one.
	entry boardengine.ViewEntry
	// answer is the answer to this form's own post, nil when it was not posted.
	answer *boardAnswer
	// digest reports whether the form posts the digest of each digested field's opening value.
	digest bool
}

// boardFormOf returns the form the request's query names, nil when it names none.
// An entry form of an entry the view lacks is drawn only from the text a refused write posted, with no save.
func boardFormOf(request PanelRequest, view boardengine.BoardView) *boardForm {
	name := request.Query.Get(boardFormParam)
	b := formBuilder{request: request, view: view}
	if request.board != nil && request.board.formName == name {
		b.answer = request.board
	}
	if name == newFormName {
		return b.newForm()
	}
	kindName, slug, _ := strings.Cut(name, ":")
	kind, known := formKinds[kindName]
	if !known {
		return nil
	}
	entry, found := entryOf(view, slug)
	if !found && b.answer == nil {
		return nil
	}
	b.entry, b.digest = entry, true
	form := &boardForm{
		Name: name, Title: kind.label + " " + slug, Action: boardActionURL(request, kind.op), Slug: slug, Revision: entry.Revision,
		Submit: "Save", Cancel: closeFormLink(request), CancelText: "cancel",
	}
	for _, field := range kind.fields {
		if field == "parking" && entry.Kind == boardengine.KindAction {
			continue
		}
		form.Fields = append(form.Fields, b.field(field, b.opening(field)))
	}
	b.markAnswered(form, found)
	return form
}

// markAnswered shows the answer of the write posted from the form over it.
func (b formBuilder) markAnswered(form *boardForm, entryFound bool) {
	if b.answer == nil {
		return
	}
	form.Refusal, form.Draft = b.answer.refusal, true
	if !b.answer.stale && b.answer.posted.Get("revision") != "" {
		form.Revision = b.answer.posted.Get("revision")
	}
	switch {
	case !entryFound:
		form.Revision, form.Submit, form.CancelText = "", "", "drop my edit"
	case b.answer.stale:
		form.Fresh = freshFacts(b.entry)
		form.Submit, form.CancelText = "save over it", "drop my edit"
	}
}

// newForm returns the form that creates an entry, with a note chosen.
func (b formBuilder) newForm() *boardForm {
	form := &boardForm{
		Name: newFormName, Title: "New entry", Action: boardActionURL(b.request, opCreate), Submit: "Create",
		Cancel: closeFormLink(b.request), CancelText: "cancel",
	}
	for _, field := range []struct {
		name   string
		detail bool
	}{{"kind", false}, {"type", false}, {"title", false}, {"slug", false}, {"project", false}, {"brief", false},
		{"labels", true}, {"body", true}, {"depends_on", true}} {
		built := b.field(field.name, b.opening(field.name))
		built.Detail = field.detail
		form.Fields = append(form.Fields, built)
	}
	if b.answer != nil {
		form.Refusal, form.Draft = b.answer.refusal, true
		if b.answer.taken {
			link := linkPanel(b.request, boardPanelName, map[string]string{boardFormParam: "edit:" + b.answer.slug})
			form.Taken = &link
		}
	}
	return form
}

// draftFormOf returns the form of a write refused before the board could be read.
// It holds the posted text and nothing of the board, and sends it again as it was posted.
func draftFormOf(request PanelRequest, answer *boardAnswer) *boardForm {
	form := &boardForm{
		Name: answer.formName, Title: "Not written", Action: boardActionURL(request, answer.op), Submit: "Send again",
		Cancel: closeFormLink(request), CancelText: "drop it", Refusal: answer.refusal, Draft: true,
	}
	for _, name := range slices.Sorted(maps.Keys(answer.posted)) {
		if name == boardFormParam {
			continue
		}
		for _, value := range answer.posted[name] {
			field := boardField{Name: name, Label: name, Kind: "text", Value: value, Shown: value}
			switch {
			case name == "slug" || name == "revision" || name == "labels" || strings.HasPrefix(name, wasPrefix):
				field.Kind = "hidden"
			case strings.Contains(value, "\n"):
				field.Kind = "area"
			}
			form.Fields = append(form.Fields, field)
		}
	}
	return form
}

// freshFacts lists what an entry holds that a stale edit is compared with.
func freshFacts(entry boardengine.ViewEntry) []string {
	facts := []string{"title: " + entry.Title}
	for _, fact := range []struct{ key, value string }{
		{"brief", entry.Brief}, {"status", entry.Status}, {"labels", strings.Join(slices.Concat(entry.Types, entry.Areas), ", ")},
		{"revised", entry.Revised},
	} {
		if fact.value != "" {
			facts = append(facts, fact.key+": "+fact.value)
		}
	}
	return facts
}

// opening returns the canonical text a field opens with.
// That is the entry's own value, or the default of the form that creates one.
func (b formBuilder) opening(name string) string {
	entry := b.entry
	switch name {
	case "title":
		return entry.Title
	case "brief":
		return entry.Brief
	case "body":
		return entry.Body
	case "labels":
		return strings.Join(entry.Areas, ",")
	case "type":
		if len(entry.Types) > 0 {
			return entry.Types[0]
		}
		if !b.digest {
			// A new entry opens on the first type that is no sketch, since a sketch takes a recipe of its own.
			// It opens on no chore either, which the form does not offer.
			for _, label := range b.view.Types {
				if label != boardengine.ChoreType && !boardengine.IsSketch(boardengine.KindNote, []string{label}) {
					return label
				}
			}
		}
	case "project":
		return projectSlugOf(b.view, entry.Project)
	case "depends_on":
		return strings.Join(entry.DependsOn, ",")
	case "kind":
		return boardengine.KindNote
	case "place":
		return "first"
	case "priority":
		if entry.Priority == "" {
			return boardengine.PriorityNormal
		}
		return entry.Priority
	}
	return ""
}

// projectSlugOf returns the slug of the open project with handle, empty for the root and for none.
func projectSlugOf(view boardengine.BoardView, handle string) string {
	for _, project := range view.Projects {
		if project.Handle == handle && project.Parent != "" {
			return project.Slug
		}
	}
	return ""
}

// value returns the text a field shows and the digest it posts for its opening value.
// With no answer, that is the opening value.
// After a refused write it is the posted text with the posted digest, so a send again changes the same fields.
// After a stale refusal a field the operator changed keeps the posted text and digest,
// and an untouched one takes the fresh entry's value and digest, so a save over it sends only the operator's changes.
func (b formBuilder) value(name, opening string) (value, was string) {
	if b.answer != nil {
		posted, postedWas := postedText(b.answer.posted, name), b.answer.posted.Get(wasPrefix+name)
		if !b.answer.stale || postedWas == "" || openingDigest(posted) != postedWas {
			return posted, postedWas
		}
	}
	if b.digest && slices.Contains(digestedFields, name) {
		was = openingDigest(opening)
	}
	return opening, was
}

// field returns the field name of a form, opened with opening.
func (b formBuilder) field(name, opening string) boardField {
	field := boardField{Name: name, Label: fieldLabels[name], Kind: "text"}
	field.Value, field.Was = b.value(name, opening)
	field.Shown = field.Value
	switch name {
	case "body":
		field.Kind = "area"
	case "depends_on":
		field.Shown = strings.ReplaceAll(field.Value, ",", ", ")
	case "slug":
		field.Max, field.Follows = boardengine.MaxSlugLength, true
	case "labels":
		field.Kind, field.Chips, field.Suggest = "labels", tokens(field.Value), b.view.Areas
	case "kind":
		field.Kind, field.Options = "select", []boardChoice{{boardengine.KindNote, "note"}, {boardengine.KindTask, "task"}}
	case "type":
		types := b.view.Types
		// No form has a recur field, which a chore needs, so only a chore keeps that choice.
		if !slices.Contains(b.entry.Types, boardengine.ChoreType) {
			types = slices.DeleteFunc(slices.Clone(types), func(label string) bool { return label == boardengine.ChoreType })
		}
		field.Kind, field.Options = "select", textChoices(types)
	case "project":
		field.Kind, field.Options = "select", b.projectChoices(false)
	case "parking":
		field.Kind, field.Options = "select", b.projectChoices(true)
	case "place":
		field.Kind, field.Options = "select", []boardChoice{{"first", "first"}, {"last", "last"}, {"before", "before"}, {"after", "after"}}
	case "anchor":
		field.Kind, field.Options = "select", b.anchorChoices()
	case "priority":
		field.Kind = "select"
		field.Options = textChoices([]string{boardengine.PriorityHigh, boardengine.PriorityNormal, boardengine.PriorityLow})
	}
	return field
}

// textChoices returns one option for each text, with the text as its value.
func textChoices(texts []string) []boardChoice {
	choices := make([]boardChoice, len(texts))
	for i, text := range texts {
		choices[i] = boardChoice{text, text}
	}
	return choices
}

// projectChoices returns the open projects an entry can stand under, after the choice of none.
// With parkedOnly it returns the parked ones, which a park moves an entry under.
func (b formBuilder) projectChoices(parkedOnly bool) []boardChoice {
	choices := []boardChoice{{"", "none"}}
	for _, project := range b.view.Projects {
		if project.Done || project.Parent == "" || parkedOnly && project.Parked == "" {
			continue
		}
		choices = append(choices, boardChoice{project.Slug, project.Handle + " " + project.Title})
	}
	return choices
}

// anchorChoices returns the entries of the form's entry's queue, but the entry itself.
func (b formBuilder) anchorChoices() []boardChoice {
	choices := []boardChoice{{"", ""}}
	for _, peer := range queuePeers(b.view, b.entry) {
		if peer.Slug != b.entry.Slug {
			choices = append(choices, boardChoice{peer.Slug, peer.Handle + " " + peer.Title})
		}
	}
	return choices
}

// queuePeers returns the tasks of the release queue entry stands in, front tasks left out, in queue order.
func queuePeers(view boardengine.BoardView, entry boardengine.ViewEntry) []boardengine.ViewEntry {
	peers := slices.DeleteFunc(slices.Clone(view.Entries), func(e boardengine.ViewEntry) bool {
		return e.Kind != boardengine.KindTask || e.Queue == 0 || e.Front || e.ParentBeam != entry.ParentBeam
	})
	slices.SortFunc(peers, func(a, b boardengine.ViewEntry) int { return cmp.Compare(a.Queue, b.Queue) })
	return peers
}

// write returns the action that posts op for e at once, with extra hidden fields.
func (c boardContext) write(label, op string, e boardengine.ViewEntry, extra ...boardPair) boardAction {
	fields := append([]boardPair{{"slug", e.Slug}, {"revision", e.Revision}}, extra...)
	return boardAction{Label: label, URL: boardActionURL(c.request, op), Fields: fields}
}

// formLink returns the action that opens the form of kind on e.
func (c boardContext) formLink(label, kind string, e boardengine.ViewEntry) boardAction {
	link := linkPanel(c.request, boardPanelName, map[string]string{boardFormParam: kind + ":" + e.Slug})
	return boardAction{Label: label, Open: &link}
}

// queueable reports whether e is a released task that is no front task, which takes a move in its queue.
func queueable(e boardengine.ViewEntry) bool {
	return e.Kind == boardengine.KindTask && e.Queue > 0 && !e.Front
}

// rowActions returns the actions of e's row, nil when the panel draws no write control.
// A task a run holds offers its edit and labels, and a done entry nothing but its slug to copy.
// Otherwise the row ends with its next step, the first of unpark, release, draft and promote that fits,
// and the menu holds the forms and the steps left.
func (c boardContext) rowActions(e boardengine.ViewEntry) *boardActions {
	if !c.writes {
		return nil
	}
	if e.Kind == boardengine.KindAction {
		return c.actionRowActions(e)
	}
	actions := &boardActions{Slug: e.Slug}
	status := e.Status
	switch {
	case e.Kind == boardengine.KindProject || e.Section == doneSection:
		return actions
	case boardengine.IsRunStatus(&status):
		actions.Menu = []boardAction{c.formLink("Edit…", "edit", e), c.formLink("Labels…", "labels", e)}
		return actions
	}
	var steps []boardAction
	if e.Parked != "" && e.ParkedBy == "" {
		steps = append(steps, c.write("Unpark", opUnpark, e))
	}
	if e.Kind == boardengine.KindTask && status != "" {
		release := c.write("Release", opRelease, e)
		if e.ParkedBy != "" {
			release.Disabled, release.Tip = true, "parked under "+e.ParkedBy
		}
		steps = append(steps, release)
	}
	if e.Kind == boardengine.KindTask && status == "" {
		steps = append(steps, c.write("Draft", opDraft, e))
	}
	if e.Kind == boardengine.KindNote {
		steps = append(steps, c.write("Promote", opPromote, e))
	}
	if len(steps) > 0 {
		actions.Next, steps = &steps[0], steps[1:]
	}
	actions.Menu = []boardAction{
		c.formLink("Edit…", "edit", e), c.formLink("Labels…", "labels", e), c.formLink("Type…", "type", e),
		c.formLink("Project…", "project", e), c.formLink("After…", "after", e),
	}
	if e.Parked == "" || e.ParkedBy != "" {
		actions.Menu = append(actions.Menu, c.formLink("Park…", "park", e))
	}
	if e.Kind == boardengine.KindNote {
		actions.Menu = append(actions.Menu, c.formLink("Priority…", "priority", e))
	}
	if queueable(e) {
		actions.Menu = append(actions.Menu, c.formLink("Queue before…", "queue", e))
	}
	actions.Menu = append(actions.Menu, steps...)
	return actions
}

// actionRowActions returns the actions of the row of the action e.
// A done action offers nothing but its slug to copy, and one whose script runs its edit alone.
// Otherwise the row ends with its next step, the first of unpark, release and draft that fits,
// and the menu holds the forms, the step left and the removal.
func (c boardContext) actionRowActions(e boardengine.ViewEntry) *boardActions {
	actions := &boardActions{Slug: e.Slug}
	switch e.Status {
	case boardengine.StatusDone:
		return actions
	case boardengine.StatusRunning:
		actions.Menu = []boardAction{c.formLink("Edit…", "edit", e)}
		return actions
	}
	var steps []boardAction
	if e.Parked != "" {
		steps = append(steps, c.write("Unpark", opUnpark, e))
	}
	if e.Status == "" {
		steps = append(steps, c.write("Draft", opDraft, e))
	} else {
		steps = append(steps, c.write("Release", opRelease, e))
	}
	actions.Next = &steps[0]
	actions.Menu = []boardAction{c.formLink("Edit…", "edit", e), c.formLink("After…", "after", e)}
	if e.Parked == "" {
		actions.Menu = append(actions.Menu, c.formLink("Park…", "park", e))
	}
	actions.Menu = append(actions.Menu, steps[1:]...)
	actions.Menu = append(actions.Menu, c.write("Remove", opRemove, e))
	return actions
}

// queueButtons returns the four buttons that move a released task in its queue.
// A button that cannot move the task is disabled.
func (c boardContext) queueButtons(e boardengine.ViewEntry) []boardAction {
	peers := queuePeers(c.view, e)
	at := slices.IndexFunc(peers, func(peer boardengine.ViewEntry) bool { return peer.Slug == e.Slug })
	if at < 0 {
		return nil
	}
	first, last := at == 0, at == len(peers)-1
	move := func(label string, disabled bool, extra ...boardPair) boardAction {
		action := c.write(label, opQueue, e, extra...)
		action.Disabled = disabled
		return action
	}
	buttons := []boardAction{move("first", first, boardPair{"place", "first"})}
	if !first {
		buttons = append(buttons, move("up", false, boardPair{"place", "before"}, boardPair{"anchor", peers[at-1].Slug}))
	} else {
		buttons = append(buttons, move("up", true, boardPair{"place", "first"}))
	}
	if !last {
		buttons = append(buttons, move("down", false, boardPair{"place", "after"}, boardPair{"anchor", peers[at+1].Slug}))
	} else {
		buttons = append(buttons, move("down", true, boardPair{"place", "last"}))
	}
	return append(buttons, move("last", last, boardPair{"place", "last"}))
}
