// boardpanel.go implements the board panel of the Board layout and the route that serves the board's files.
// The panel is one table of the hub's open projects and their entries, folded, expanded and filtered from the query.

package hubview

import (
	"cmp"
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
	// boardOpenParam holds the slugs of the entries and projects the panel shows expanded, comma-separated.
	boardOpenParam = "board-open"
	// boardFoldParam holds the slugs of the projects the panel shows folded, comma-separated.
	boardFoldParam = "board-fold"
	// boardListSeparator separates the slugs of a list parameter.
	boardListSeparator = ","
	// doneSection is the name of the section that holds the done entries but the actions.
	doneSection = "Done"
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
	// Warning is what a landed write reported, shown above the table.
	Warning string
	// Hold is the refusal of a button whose entry shows no row to carry it.
	Hold string
	// NewLink opens the form that creates an entry; it is nil where the panel draws no write control.
	NewLink *panelLink
	// Loose is the open form that has no row of its own: the one that creates an entry, or one whose entry is gone.
	Loose *boardForm
	// Draft is the form of a write refused before the board could be read.
	Draft *boardForm
	// Filters are the choices of state and of type above the table.
	Filters  []boardFilterChoices
	Projects []boardProject
	// Narrow marks a tile narrower than the grid.
	Narrow bool
}

// boardProject is one open project's heading row and the rows under it.
type boardProject struct {
	// Fold folds or unfolds the project.
	Fold   panelLink
	Folded bool
	Handle string
	Title  string
	// Open counts the members that are not done, whatever the filter.
	Open int
	Beam bool
	Lane string
	// Parked is the park reason, empty for a project that is not parked.
	Parked string
	// GoalMark is empty for a project that is no goal project.
	GoalMark string
	// Expand opens or closes the project's detail; it is nil for the root, which has none.
	Expand *panelLink
	// Detail is nil while the project is not expanded.
	Detail *projectDetail
	Rows   []boardRow
}

// projectDetail is what an expanded project shows under its heading row.
type projectDetail struct {
	Brief     string
	Facts     []string
	DesignURL string
	// Dossiers links the report of each dossier the project came from.
	Dossiers []boardFile
	// Goal is nil for a project that is no goal project, and GoalText its goal's text, rendered.
	Goal     *boardengine.GoalView
	GoalText template.HTML
}

// panelLink is a link that swaps one panel alone.
type panelLink struct {
	// URL is the page's URL, which the link opens without a script and which the address bar takes.
	URL string
	// PanelURL is the panel's own URL, at the tile's size.
	PanelURL string
}

// boardContext is what the rows of one rendering share.
type boardContext struct {
	request PanelRequest
	// hasRuns reports whether the hub's layouts hold the Runs layout, which a running task's state links to.
	hasRuns bool
	// open holds the slugs of the expanded entries and projects.
	open   []string
	filter boardFilter
	view   boardengine.BoardView
	// writes reports whether the panel draws write controls, which a dev-mode server leaves out.
	writes bool
	// answer is the answer to the write the panel is drawn after, nil for a plain read.
	answer *boardAnswer
	// form is the form the page's query names open, nil when none is.
	form *boardForm
}

// Smallest implements Panel.
func (boardPanel) Smallest() Size {
	return Size{Width: 6, Height: 4}
}

// Render implements Panel.
// Every tile shows the same columns.
// After a write it also shows the write's answer: the warning, the refusal, and the form posted.
func (boardPanel) Render(w io.Writer, request PanelRequest) error {
	answer := request.board
	page := boardPage{Narrow: request.Size.Width < gridColumns}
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
	} else if err := page.show(request, view); err != nil {
		return err
	}
	markup, err := request.template("board.html", boardTemplate())
	if err != nil {
		return err
	}
	return markup.Execute(w, page)
}

// show fills the page with the filters and projects of view, and with the open form or refusal that has no row.
func (p *boardPage) show(request PanelRequest, view boardengine.BoardView) error {
	c := boardContext{
		request: request, hasRuns: hasRunsLayout(request.dev, request.Hub),
		open: splitList(request.Query.Get(boardOpenParam)), filter: boardFilterOf(request.Query),
		view: view, writes: request.dev == nil, answer: request.board,
	}
	if c.writes {
		c.form = boardFormOf(request, view)
	}
	entries := entriesWithDoneProjects(view)
	p.Filters = c.filterChoices(entries)
	var err error
	if p.Projects, err = c.projects(entries); err != nil {
		return err
	}
	if c.form != nil && (c.form.Name == newFormName || !p.anyRow(func(row boardRow) bool { return row.Form != nil })) {
		p.Loose = c.form
	}
	if a := c.answer; a != nil && a.formName == "" && !a.noView && a.refusal != "" &&
		!p.anyRow(func(row boardRow) bool { return row.Hold != "" }) {
		p.Hold = a.refusal
	}
	return nil
}

// anyRow reports whether a row of any project satisfies match.
func (p *boardPage) anyRow(match func(boardRow) bool) bool {
	return slices.ContainsFunc(p.Projects, func(project boardProject) bool { return slices.ContainsFunc(project.Rows, match) })
}

// entriesWithDoneProjects returns the entries of view and each done project as a done entry.
// They are in the order the rows of one project take: by section, with every done entry last.
// Each stands under the nearest open project above it, and an action under the root.
func entriesWithDoneProjects(view boardengine.BoardView) []boardengine.ViewEntry {
	byHandle := map[string]boardengine.ViewProject{}
	root := ""
	for _, project := range view.Projects {
		byHandle[project.Handle] = project
		if project.Parent == "" {
			root = project.Handle
		}
	}
	entries := slices.Clone(view.Entries)
	for _, project := range view.Projects {
		if project.Done {
			entries = append(entries, doneProjectEntry(project))
		}
	}
	for i := range entries {
		if entries[i].Kind == boardengine.KindAction {
			entries[i].Project = root
		}
		for byHandle[entries[i].Project].Done {
			entries[i].Project = byHandle[entries[i].Project].Parent
		}
	}
	place := func(e boardengine.ViewEntry) int {
		if isDoneEntry(e) {
			return len(view.Sections)
		}
		return slices.Index(view.Sections, e.Section)
	}
	slices.SortStableFunc(entries, func(a, b boardengine.ViewEntry) int { return cmp.Compare(place(a), place(b)) })
	return entries
}

// doneProjectEntry returns a done project as an entry of the project it stands under.
// The title of a goal project ends in its mark.
func doneProjectEntry(project boardengine.ViewProject) boardengine.ViewEntry {
	title := project.Title
	if project.Goal != nil {
		title += " · " + project.Goal.Mark
	}
	return boardengine.ViewEntry{
		Handle: project.Handle, Slug: project.Slug, Title: title, Kind: boardengine.KindProject, Project: project.Parent,
		Areas: project.Labels, Section: doneSection, Brief: project.Brief, Owner: project.Owner,
		Created: project.Created, DesignFile: project.DesignFile, DossierFiles: project.DossierFiles,
	}
}

// projects returns the board's open projects in README order with the root last, each with its rows among entries.
// The root shows only with a row of its own, and so does every project while the filter picks a type or one state.
func (c boardContext) projects(entries []boardengine.ViewEntry) ([]boardProject, error) {
	var ordered, root []boardengine.ViewProject
	for _, project := range c.view.Projects {
		switch {
		case project.Done:
		case project.Parent == "":
			root = append(root, project)
		default:
			ordered = append(ordered, project)
		}
	}
	var projects []boardProject
	for _, project := range slices.Concat(ordered, root) {
		heading, err := c.heading(project)
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.Project != project.Handle {
				continue
			}
			if !isDoneEntry(entry) {
				heading.Open++
			}
			if !c.shows(entry) {
				continue
			}
			row, err := c.row(entry)
			if err != nil {
				return nil, err
			}
			heading.Rows = append(heading.Rows, row)
		}
		if len(heading.Rows) == 0 && (project.Parent == "" || c.filter.narrows()) {
			continue
		}
		if heading.Folded {
			heading.Rows = nil
		}
		projects = append(projects, heading)
	}
	return projects, nil
}

// heading returns the heading of project with no rows, and with its detail when it is expanded.
func (c boardContext) heading(project boardengine.ViewProject) (boardProject, error) {
	heading := boardProject{
		Fold: c.toggleLink(boardFoldParam, project.Slug), Folded: slices.Contains(splitList(c.request.Query.Get(boardFoldParam)), project.Slug),
		Handle: project.Handle, Title: project.Title, Beam: project.Beam, Lane: project.Lane, Parked: project.Parked,
	}
	if project.Goal != nil {
		heading.GoalMark = project.Goal.Mark
	}
	if project.Parent == "" {
		return heading, nil
	}
	expand := c.toggleLink(boardOpenParam, project.Slug)
	heading.Expand = &expand
	if !slices.Contains(c.open, project.Slug) {
		return heading, nil
	}
	detail := projectDetail{Brief: project.Brief, Goal: project.Goal, Facts: factLines([]boardFact{
		{"slug", project.Slug}, {"labels", strings.Join(project.Labels, ", ")}, {"parked", project.Parked}, {"lane", project.Lane},
		{"owner", project.Owner}, {"age", boardengine.FormatAge(parseStamp(project.Created), c.request.Now)}, {"created", project.Created},
	})}
	if project.Goal != nil {
		text, err := renderMarkdown([]byte(project.Goal.Text))
		if err != nil {
			return boardProject{}, err
		}
		detail.GoalText = text
	}
	if project.DesignFile != "" {
		detail.DesignURL = boardFileURL(c.request.Hub.Shortname, project.DesignFile)
	}
	detail.Dossiers = c.fileLinks(project.DossierFiles...)
	heading.Detail = &detail
	return heading, nil
}

// toggleLink returns the link that adds slug to the list parameter param, or takes it out when it is there.
func (c boardContext) toggleLink(param, slug string) panelLink {
	return linkPanel(c.request, boardPanelName, map[string]string{param: toggled(c.request.Query.Get(param), slug)})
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

// fileLinks returns a link to each board file of names, leaving out an empty name.
func (c boardContext) fileLinks(names ...string) []boardFile {
	var links []boardFile
	for _, name := range names {
		if name != "" {
			links = append(links, boardFile{Name: name, URL: boardFileURL(c.request.Hub.Shortname, name)})
		}
	}
	return links
}

// namesFile reports whether a project or an entry of view lists name as one of its files.
// The files are the design file, the dossier reports and an entry's decision file.
func namesFile(view boardengine.BoardView, name string) bool {
	for _, project := range view.Projects {
		if project.DesignFile == name || slices.Contains(project.DossierFiles, name) {
			return true
		}
	}
	for _, entry := range view.Entries {
		if entry.DesignFile == name || entry.DecisionFile == name || slices.Contains(entry.DossierFiles, name) {
			return true
		}
	}
	return false
}

// serveBoardFile answers the page of one file of the hub's board, rendered from its markdown.
// The file is a design file, a decision record or a dossier report.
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
