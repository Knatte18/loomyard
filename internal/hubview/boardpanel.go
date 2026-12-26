// boardpanel.go implements the board panel of the Board layout and the route that serves the board's files.
// The panel shows the hub's open projects, each with one table per occupied section, folded and expanded from the query.

package hubview

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
)

const (
	boardPanelName = "board"
	// boardOpenParam holds the slugs of the entries the panel shows expanded, comma-separated.
	boardOpenParam = "board-open"
	// boardFoldParam holds the slugs of the projects the panel shows folded, comma-separated.
	boardFoldParam = "board-fold"
	// boardListSeparator separates the slugs of a list parameter.
	boardListSeparator = ","
	// boardCompactRows is the height below which a tile leaves out its wide columns.
	boardCompactRows = 6
	// runningSection and doneSection are the names of the sections whose columns differ from the rest.
	runningSection = "Running"
	doneSection    = "Done"
	// actionsSection is the name of the section that holds the actions, which stand outside every project.
	actionsSection = "Actions"
)

//go:embed templates/board.html
var boardFiles embed.FS

var boardTemplate = parsedOnce(boardFiles, "templates/board.html")

// boardPanel shows the page hub's open projects and their entries.
type boardPanel struct{}

// boardPage is what the board panel's template renders.
type boardPage struct {
	// Cause is why the board does not read, empty when it does.
	Cause string
	// Warning is what a landed write reported, shown above the projects.
	Warning string
	// Hold is the refusal of a button whose entry shows no row to carry it.
	Hold string
	// NewLink opens the form that creates an entry; it is nil where the panel draws no write control.
	NewLink *panelLink
	// Loose is the open form that has no row of its own: the one that creates an entry, or one whose entry is gone.
	Loose *boardForm
	// Draft is the form of a write refused before the board could be read.
	Draft *boardForm
	// ActionTable holds the hub's actions, with no row when the board holds none.
	ActionTable boardSection
	Projects    []boardProject
}

// boardProject is one open project's heading and its tables.
type boardProject struct {
	// Fold folds or unfolds the project.
	Fold      panelLink
	Folded    bool
	Handle    string
	Title     string
	Open      int
	DesignURL string
	Beam      bool
	Lane      string
	Age       string
	Owner     string
	// Parked is the park reason, empty for a project that is not parked.
	Parked string
	// Goal is nil for a project that is no goal project, and GoalText its goal's text, rendered.
	Goal     *boardengine.GoalView
	GoalText template.HTML
	Brief    string
	Sections []boardSection
}

// boardSection is the table of one section: its column heads and its rows.
type boardSection struct {
	Name  string
	Heads []string
	// Span is the column count, which an expanded row's detail spans.
	Span int
	Rows []boardRow
}

// boardRow is one entry of a section, with its detail when it is expanded.
type boardRow struct {
	Parked bool
	// Written marks the entry a write just changed.
	Written bool
	Cells   []boardCell
	// Actions is nil where the panel draws no write control.
	Actions *boardActions
	// Form is the form open on the entry, and Hold the refusal of a button of its row.
	Form   *boardForm
	Hold   string
	Detail *boardDetail
}

// boardCell is one cell of a row.
type boardCell struct {
	Tags []string
	Text string
	// URL links the text; External opens it in a tab of its own.
	URL      string
	External bool
	// Toggle links the text so that it swaps the panel alone.
	Toggle *panelLink
	// Sketch is the URL of the entry's decision record, empty for none.
	Sketch string
	// Note is a line under the text, such as a park reason.
	Note string
	// Brief is a bullet under the text.
	Brief string
	// Buttons are writes of the cell's own, such as the moves of a queue place.
	Buttons []boardAction
}

// boardDetail is what an expanded entry shows under its row.
type boardDetail struct {
	Brief string
	Facts []string
	Files []boardCell
	Body  template.HTML
}

// panelLink is a link that swaps one panel alone.
type panelLink struct {
	// URL is the page's URL, which the link opens without a script and which the address bar takes.
	URL string
	// PanelURL is the panel's own URL, at the tile's size.
	PanelURL string
}

// boardContext is what the cells of one rendering share.
type boardContext struct {
	request PanelRequest
	compact bool
	// hasRuns reports whether the hub's layouts hold the Runs layout, which a running task's cell links to.
	hasRuns bool
	// open holds the slugs of the expanded entries.
	open []string
	view boardengine.BoardView
	// writes reports whether the panel draws write controls, which a dev-mode server leaves out.
	writes bool
	// answer is the answer to the write the panel is drawn after, nil for a plain read.
	answer *boardAnswer
	// form is the form the page's query names open, nil when none is.
	form *boardForm
}

// boardColumn is one column of a section's table.
type boardColumn struct {
	head string
	// wide marks a column a compact tile leaves out.
	wide bool
	cell func(c boardContext, e boardengine.ViewEntry) boardCell
}

var (
	runningColumns = []boardColumn{
		{"Handle", false, handleCell}, {"Task", false, titleCell}, {"Labels", true, labelsCell}, {"Slug", false, slugCell},
		{"Recipe", true, recipeCell}, {"At", false, atCell}, {"Owner", true, ownerCell}, {"Account", true, accountCell},
		{"Age", true, ageCell}, {"Revised", false, revisedCell},
	}
	queueColumns = []boardColumn{
		{"Handle", false, handleCell}, {"Task", false, titleCell}, {"Labels", true, labelsCell}, {"Slug", false, slugCell},
		{"Recipe", true, recipeCell}, {"After", false, afterCell}, {"Queue", false, queueCell},
		{"Age", true, ageCell}, {"Revised", false, revisedCell},
	}
	noteColumns = []boardColumn{
		{"Handle", false, handleCell}, {"Priority", false, priorityCell}, {"Note", false, titleCell},
		{"Labels", true, labelsCell}, {"Slug", false, slugCell}, {"After", false, afterCell},
		{"Age", true, ageCell}, {"Revised", false, revisedCell},
	}
	choreColumns = []boardColumn{
		{"Handle", false, handleCell}, {"Priority", false, priorityCell}, {"Note", false, titleCell}, {"Files", false, recurrenceCell},
		{"Labels", true, labelsCell}, {"Slug", false, slugCell}, {"After", false, afterCell},
		{"Age", true, ageCell}, {"Revised", false, revisedCell},
	}
	actionColumns = []boardColumn{
		{"Handle", false, handleCell}, {"Action", false, actionTitleCell}, {"Slug", false, slugCell}, {"Script", false, scriptCell},
		{"After", false, afterCell}, {"Waited on by", false, waitedOnByCell}, {"Status", false, actionStatusCell},
		{"Age", true, ageCell}, {"Revised", false, revisedCell},
	}
	doneColumns = []boardColumn{
		{"Handle", false, handleCell}, {"Entry", false, titleCell}, {"Slug", false, slugCell},
		{"Age", true, ageCell}, {"Revised", false, revisedCell},
	}
)

// Smallest implements Panel.
func (boardPanel) Smallest() Size {
	return Size{Width: 6, Height: 4}
}

// Render implements Panel.
// A tile narrower than the grid or lower than six rows leaves out labels, recipe, owner, account, age and briefs.
// After a write it also shows the write's answer: the warning, the refusal, and the form posted.
func (boardPanel) Render(w io.Writer, request PanelRequest) error {
	compact := request.Size.Width < gridColumns || request.Size.Height < boardCompactRows
	answer := request.board
	var page boardPage
	if answer != nil {
		page.Warning = answer.warning
		if answer.noView {
			page.Draft = draftFormOf(request, answer)
		}
	}
	if request.dev == nil {
		link := linkPanel(request, boardPanelName, map[string]string{boardFormParam: newFormName})
		page.NewLink = &link
	}
	if _, view, err := request.Hub.board(); err != nil {
		page.Cause = "the board of this hub cannot be read: " + err.Error()
		if answer != nil && answer.landed {
			page.Cause = fmt.Sprintf("the %s of entry %q landed, but the board cannot be read now: %v: reload the board to see it",
				answer.op, answer.slug, err)
		}
	} else {
		var form *boardForm
		if request.dev == nil {
			form = boardFormOf(request, view)
		}
		c := boardContext{
			request: request, compact: compact, hasRuns: hasRunsLayout(request.dev, request.Hub),
			open: splitList(request.Query.Get(boardOpenParam)),
			view: view, writes: request.dev == nil, answer: answer, form: form,
		}
		if page.ActionTable, err = c.section(actionsSection, view.Entries); err != nil {
			return err
		}
		if page.Projects, err = c.projects(); err != nil {
			return err
		}
		if form != nil && (form.Name == newFormName || !page.anyRow(func(row boardRow) bool { return row.Form != nil })) {
			page.Loose = form
		}
		if answer != nil && answer.formName == "" && !answer.noView && answer.refusal != "" &&
			!page.anyRow(func(row boardRow) bool { return row.Hold != "" }) {
			page.Hold = answer.refusal
		}
	}
	markup, err := request.template("board.html", boardTemplate())
	if err != nil {
		return err
	}
	return markup.Execute(w, page)
}

// anyRow reports whether an action's row or a row of any project's section satisfies match.
func (p boardPage) anyRow(match func(boardRow) bool) bool {
	if slices.ContainsFunc(p.ActionTable.Rows, match) {
		return true
	}
	for _, project := range p.Projects {
		for _, section := range project.Sections {
			if slices.ContainsFunc(section.Rows, match) {
				return true
			}
		}
	}
	return false
}

// projects returns the board's open projects in README order, each with the sections that hold entries.
// The root's own entries come last, and an action stands under none.
// An entry of a done project, and a done project itself, stands under the nearest open project above it.
func (c boardContext) projects() ([]boardProject, error) {
	request, view := c.request, c.view
	folded := splitList(request.Query.Get(boardFoldParam))
	byHandle := map[string]boardengine.ViewProject{}
	for _, project := range view.Projects {
		byHandle[project.Handle] = project
	}
	home := func(handle string) string {
		for byHandle[handle].Done {
			handle = byHandle[handle].Parent
		}
		return handle
	}
	members := map[string][]boardengine.ViewEntry{}
	for _, entry := range view.Entries {
		if entry.Kind != boardengine.KindAction {
			members[home(entry.Project)] = append(members[home(entry.Project)], entry)
		}
	}
	for _, project := range view.Projects {
		if project.Done {
			members[home(project.Parent)] = append(members[home(project.Parent)], doneProjectEntry(project))
		}
	}
	sections := slices.Clone(view.Sections)
	if !slices.Contains(sections, doneSection) {
		sections = append(sections, doneSection)
	}

	var open, root []boardengine.ViewProject
	for _, project := range view.Projects {
		switch {
		case project.Done:
		case project.Parent == "":
			root = append(root, project)
		default:
			open = append(open, project)
		}
	}
	var projects []boardProject
	for _, project := range slices.Concat(open, root) {
		heading := boardProject{
			Fold:   linkPanel(request, boardPanelName, map[string]string{boardFoldParam: toggled(request.Query.Get(boardFoldParam), project.Slug)}),
			Folded: slices.Contains(folded, project.Slug), Handle: project.Handle, Title: project.Title, Beam: project.Beam,
			Lane: project.Lane, Parked: project.Parked, Goal: project.Goal,
		}
		if project.Goal != nil {
			text, err := renderMarkdown([]byte(project.Goal.Text))
			if err != nil {
				return nil, err
			}
			heading.GoalText = text
		}
		if project.DesignFile != "" {
			heading.DesignURL = boardFileURL(request.Hub.Shortname, project.DesignFile)
		}
		if !c.compact {
			heading.Age = boardengine.FormatAge(parseStamp(project.Created), request.Now)
			heading.Owner, heading.Brief = project.Owner, project.Brief
		}
		for _, entry := range members[project.Handle] {
			if entry.Section != doneSection {
				heading.Open++
			}
		}
		if len(members[project.Handle]) == 0 && project.Parent == "" {
			continue
		}
		if !heading.Folded {
			for _, name := range sections {
				section, err := c.section(name, members[project.Handle])
				if err != nil {
					return nil, err
				}
				if len(section.Rows) > 0 {
					heading.Sections = append(heading.Sections, section)
				}
			}
		}
		projects = append(projects, heading)
	}
	return projects, nil
}

// doneProjectEntry returns a done project as the entry of the Done section it is listed in.
// The title of a goal project ends in its mark.
func doneProjectEntry(project boardengine.ViewProject) boardengine.ViewEntry {
	title := project.Title
	if project.Goal != nil {
		title += " · " + project.Goal.Mark
	}
	return boardengine.ViewEntry{
		Handle: project.Handle, Slug: project.Slug, Title: title, Kind: boardengine.KindProject,
		Areas: project.Labels, Section: doneSection, Brief: project.Brief, Owner: project.Owner,
		Created: project.Created, DesignFile: project.DesignFile,
	}
}

// section returns the table of the entries of name among entries, with no row when none stands under name.
func (c boardContext) section(name string, entries []boardengine.ViewEntry) (boardSection, error) {
	var inSection []boardengine.ViewEntry
	for _, entry := range entries {
		if entry.Section == name {
			inSection = append(inSection, entry)
		}
	}
	section := boardSection{Name: name}
	if len(inSection) == 0 {
		return section, nil
	}
	columns := queueColumns
	switch {
	case name == runningSection:
		columns = runningColumns
	case name == doneSection:
		columns = doneColumns
	case name == actionsSection:
		columns = actionColumns
	case boardengine.IsChore(inSection[0].Kind, inSection[0].Types):
		columns = choreColumns
	case inSection[0].Kind == boardengine.KindNote:
		columns = noteColumns
	}
	columns = slices.DeleteFunc(slices.Clone(columns), func(column boardColumn) bool { return c.compact && column.wide })
	for _, column := range columns {
		section.Heads = append(section.Heads, column.head)
	}
	section.Span = len(columns)
	if c.writes {
		section.Span++
	}
	for _, entry := range inSection {
		row := boardRow{Parked: entry.Parked != "", Actions: c.rowActions(entry)}
		if a := c.answer; a != nil && a.slug == entry.Slug {
			row.Written = a.landed
			if a.formName == "" {
				row.Hold = a.refusal
			}
		}
		if c.form != nil && c.form.Slug == entry.Slug {
			row.Form = c.form
		}
		for _, column := range columns {
			row.Cells = append(row.Cells, column.cell(c, entry))
		}
		if slices.Contains(c.open, entry.Slug) {
			detail, err := c.detail(entry)
			if err != nil {
				return boardSection{}, err
			}
			row.Detail = &detail
		}
		section.Rows = append(section.Rows, row)
	}
	return section, nil
}

// detail returns what an expanded entry shows: its brief, facts, file links and body.
func (c boardContext) detail(entry boardengine.ViewEntry) (boardDetail, error) {
	detail := boardDetail{Brief: entry.Brief}
	status := entry.Status
	if entry.Kind == boardengine.KindAction {
		status = boardengine.ActionStatusText(&status)
	}
	for _, fact := range []struct{ key, value string }{
		{"status", status}, {"script", entry.Script}, {"waited on by", strings.Join(entry.WaitedOnBy, ", ")}, {"recipe", entry.Recipe}, {"profile", entry.Profile}, {"account", entry.Account},
		{"files", entry.Recurrence}, {"chore", entry.Chore},
		{"owner", entry.Owner}, {"waits on", strings.Join(entry.WaitsOn, ", ")},
		{"depends on", strings.Join(entry.DependsOn, ", ")}, {"beam", entry.ParentBeam},
		{"created", entry.Created}, {"revised", entry.Revised},
	} {
		if fact.value != "" {
			detail.Facts = append(detail.Facts, fact.key+": "+fact.value)
		}
	}
	shortname := c.request.Hub.Shortname
	if entry.DesignFile != "" {
		detail.Files = append(detail.Files, boardCell{Text: entry.DesignFile, URL: boardFileURL(shortname, entry.DesignFile), External: true})
	}
	if entry.DecisionFile != "" {
		detail.Files = append(detail.Files, boardCell{Text: entry.DecisionFile, URL: boardFileURL(shortname, entry.DecisionFile), External: true})
	}
	if entry.Body != "" {
		body, err := renderMarkdown([]byte(entry.Body))
		if err != nil {
			return boardDetail{}, err
		}
		detail.Body = body
	}
	return detail, nil
}

// handleCell shows the entry's handle, which expands and folds the entry.
func handleCell(c boardContext, e boardengine.ViewEntry) boardCell {
	toggle := linkPanel(c.request, boardPanelName, map[string]string{boardOpenParam: toggled(c.request.Query.Get(boardOpenParam), e.Slug)})
	return boardCell{Text: e.Handle, Toggle: &toggle}
}

// titleCell leads the title with its draft and parked tags and shows the park under it.
// A note's brief is a bullet under its title.
func titleCell(c boardContext, e boardengine.ViewEntry) boardCell {
	cell := boardCell{Text: e.Title}
	if e.Status == boardengine.StatusDraft {
		cell.Tags = append(cell.Tags, "draft")
	}
	if e.Parked != "" {
		cell.Tags = append(cell.Tags, "parked")
		cell.Note = e.Parked
		if e.ParkedBy != "" {
			cell.Note = "parked under " + e.ParkedBy
		}
	}
	if e.Kind == boardengine.KindNote && !c.compact {
		cell.Brief = e.Brief
	}
	return cell
}

// actionTitleCell shows an action's title and park, and leaves its draft status to the status cell.
func actionTitleCell(c boardContext, e boardengine.ViewEntry) boardCell {
	e.Status = ""
	return titleCell(c, e)
}

// scriptCell shows the entry's script.
func scriptCell(_ boardContext, e boardengine.ViewEntry) boardCell {
	return boardCell{Text: e.Script}
}

// recurrenceCell shows when a chore files its tasks.
func recurrenceCell(_ boardContext, e boardengine.ViewEntry) boardCell {
	return boardCell{Text: e.Recurrence}
}

// waitedOnByCell shows what waits on the entry.
func waitedOnByCell(_ boardContext, e boardengine.ViewEntry) boardCell {
	return boardCell{Text: strings.Join(e.WaitedOnBy, ", ")}
}

// actionStatusCell shows an action's status, and under it how its last run ended.
func actionStatusCell(_ boardContext, e boardengine.ViewEntry) boardCell {
	return boardCell{Text: boardengine.ActionStatusText(&e.Status), Note: e.Settled}
}

// labelsCell shows the entry's types and areas as one list.
func labelsCell(_ boardContext, e boardengine.ViewEntry) boardCell {
	return boardCell{Text: strings.Join(slices.Concat(e.Types, e.Areas), ", ")}
}

// slugCell links the slug to the entry's design file and adds a link to its decision record.
func slugCell(c boardContext, e boardengine.ViewEntry) boardCell {
	cell := boardCell{Text: e.Slug}
	if e.DesignFile != "" {
		cell.URL, cell.External = boardFileURL(c.request.Hub.Shortname, e.DesignFile), true
	}
	if e.DecisionFile != "" {
		cell.Sketch = boardFileURL(c.request.Hub.Shortname, e.DecisionFile)
	}
	return cell
}

// recipeCell shows the entry's recipe, with its profile in parentheses when it has one.
func recipeCell(_ boardContext, e boardengine.ViewEntry) boardCell {
	text := e.Recipe
	if e.Profile != "" {
		text += " (" + e.Profile + ")"
	}
	return boardCell{Text: text}
}

// atCell shows where a running task stands and links it to the task's run where the Runs layout exists.
func atCell(c boardContext, e boardengine.ViewEntry) boardCell {
	cell := boardCell{Text: e.At}
	status := e.Status
	if c.hasRuns && boardengine.IsRunStatus(&status) {
		cell.URL = runsPageURL(c.request.Hub.Shortname, runParam, e.Slug)
	}
	return cell
}

// ownerCell shows the entry's owner.
func ownerCell(_ boardContext, e boardengine.ViewEntry) boardCell {
	return boardCell{Text: e.Owner}
}

// accountCell shows the entry's account.
func accountCell(_ boardContext, e boardengine.ViewEntry) boardCell {
	return boardCell{Text: e.Account}
}

// afterCell shows what the entry waits on.
func afterCell(_ boardContext, e boardengine.ViewEntry) boardCell {
	return boardCell{Text: strings.Join(e.WaitsOn, ", ")}
}

// queueCell shows a released task's place in its queue, with the buttons that move it where the panel writes.
func queueCell(c boardContext, e boardengine.ViewEntry) boardCell {
	if e.Queue == 0 {
		return boardCell{}
	}
	cell := boardCell{Text: strconv.Itoa(e.Queue)}
	if c.writes && queueable(e) {
		cell.Buttons = c.queueButtons(e)
	}
	return cell
}

// priorityCell shows a note's priority as the letter H or L, and nothing for normal.
func priorityCell(_ boardContext, e boardengine.ViewEntry) boardCell {
	switch e.Priority {
	case boardengine.PriorityHigh:
		return boardCell{Text: "H"}
	case boardengine.PriorityLow:
		return boardCell{Text: "L"}
	}
	return boardCell{}
}

// ageCell shows how long ago the entry was created.
func ageCell(c boardContext, e boardengine.ViewEntry) boardCell {
	return boardCell{Text: boardengine.FormatAge(parseStamp(e.Created), c.request.Now)}
}

// revisedCell shows how long ago the entry was revised.
func revisedCell(c boardContext, e boardengine.ViewEntry) boardCell {
	return boardCell{Text: boardengine.FormatAge(parseStamp(e.Revised), c.request.Now)}
}

// splitList returns the values of a comma-separated list parameter.
func splitList(list string) []string {
	if list == "" {
		return nil
	}
	return strings.Split(list, boardListSeparator)
}

// toggled returns list without value when it holds it and with value added otherwise.
func toggled(list, value string) string {
	values := splitList(list)
	if slices.Contains(values, value) {
		return strings.Join(slices.DeleteFunc(values, func(other string) bool { return other == value }), boardListSeparator)
	}
	return strings.Join(append(values, value), boardListSeparator)
}

// linkPanel returns the link that sets the query parameters of set and swaps the panel name alone.
// An empty value removes its parameter.
func linkPanel(request PanelRequest, name string, set map[string]string) panelLink {
	page := filterURL(request, set)
	tile := url.Values{
		panelLayoutParam: {request.Layout},
		panelWidthParam:  {strconv.Itoa(request.Size.Width)},
		panelHeightParam: {strconv.Itoa(request.Size.Height)},
	}
	query := url.Values{}
	maps.Copy(query, request.Query)
	for param, value := range set {
		if value == "" {
			query.Del(param)
		} else {
			query.Set(param, value)
		}
	}
	panelURL := hubURL(request.Hub.Shortname) + "/p/" + url.PathEscape(name) + "?" + tile.Encode()
	if encoded := query.Encode(); encoded != "" {
		panelURL += "&" + encoded
	}
	return panelLink{URL: page, PanelURL: panelURL}
}

// boardFileURL returns the URL of the board file of name, of the hub that reads shortname.
func boardFileURL(shortname, name string) string {
	return hubURL(shortname) + "/b/" + url.PathEscape(name)
}

// namesFile reports whether name is the design file of a project or entry of view, or the decision file of an entry.
func namesFile(view boardengine.BoardView, name string) bool {
	for _, project := range view.Projects {
		if project.DesignFile == name {
			return true
		}
	}
	for _, entry := range view.Entries {
		if entry.DesignFile == name || entry.DecisionFile == name {
			return true
		}
	}
	return false
}

// serveBoardFile answers the page of one design file or decision record of the hub's board, rendered from its markdown.
// Only a file the board's current view lists is read, so the URL reaches no other file.
func (s *Server) serveBoardFile(w http.ResponseWriter, r *http.Request) {
	hub, _, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	_, view, err := hub.board()
	if err != nil {
		http.Error(w, "the board of this hub cannot be read: "+err.Error(), http.StatusUnprocessableEntity)
		return
	}
	name := r.PathValue("file")
	if name == "" || !namesFile(view, name) {
		http.Error(w, fmt.Sprintf("the board lists no file %q; the Board layout lists the files of this hub's board", name),
			http.StatusNotFound)
		return
	}
	source, err := os.ReadFile(filepath.Join(fabriclayout.BoardDir(hub.Path), name))
	if err != nil {
		http.Error(w, "read the board file: "+err.Error(), http.StatusUnprocessableEntity)
		return
	}
	body, err := renderMarkdown(source)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	page := recordPage{Title: hub.Shortname + " · " + name, Body: body}
	if s.dev != nil {
		page.DevEvery = devEvery
	}
	writePage(w, s.dev, http.StatusOK, "record.html", page)
}
