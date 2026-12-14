// runrecords.go implements the panel that lists the selected run's tracked records.
// It also serves one written record as a page rendered from its markdown.

package hubview

import (
	"embed"
	"fmt"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"
)

const runRecordsPanelName = "run-records"

//go:embed templates/runrecords.html
var runRecordsFiles embed.FS

var runRecordsTemplate = template.Must(template.ParseFS(runRecordsFiles, "templates/runrecords.html"))

// RunRecord is one tracked record of a run: one it wrote, or one a row of its recipe has yet to write.
type RunRecord struct {
	// Name keys the record within its run's records and ends its URL; it is slash-separated segments.
	Name string
	// Group is the kind of record the panel lists it under, such as the plan or the review findings.
	Group string
	// Label tells the record apart within its group.
	Label string
	// Path is the record's absolute path, empty for a record not written yet.
	Path string
	// Row is the recipe row that writes the record, empty for one any row may write.
	Row string
	// Written is when the record was last written, zero for one not written yet.
	Written time.Time
	// Round is the review round of a review's findings, 0 for any other record.
	Round int
}

// runRecordsPanel lists the tracked records of the run the page's query selects.
type runRecordsPanel struct{}

// recordGroup is one group of a run's records as the panel shows it.
type recordGroup struct {
	Group string
	// URL opens the group's first written record, and is empty while none is written.
	URL string
	// Written is when the group's newest record was written.
	Written string
	// Row is the row that writes a group with no written record.
	Row     string
	Records []recordLink
}

// recordLink is one record of a group: a link to a written one, or the row that writes one not written yet.
type recordLink struct {
	Label string
	URL   string
	Row   string
}

// recordPage is the page of one record rendered from its markdown.
type recordPage struct {
	Title string
	Body  template.HTML
	// DevEvery is how many seconds apart a dev-mode page asks whether its files changed, 0 outside dev mode.
	DevEvery int
}

// Smallest implements Panel.
func (runRecordsPanel) Smallest() Size {
	return Size{Width: 3, Height: 2}
}

// Render implements Panel.
// A tile narrower than four columns shows one line per group, which opens its first written record.
func (runRecordsPanel) Render(w io.Writer, request PanelRequest) error {
	markup, err := request.template("runrecords.html", runRecordsTemplate)
	if err != nil {
		return err
	}
	run, notice := selectedRun(request)
	var groups []recordGroup
	if notice == "" {
		groups, notice = recordGroups(request, run)
	}
	return markup.Execute(w, struct {
		Notice  string
		Compact bool
		Groups  []recordGroup
	}{Notice: notice, Compact: request.Size.Width < 4, Groups: groups})
}

// recordGroups returns the records of run in their groups, in the order the hub's reader lists them.
// When it returns none, the line says why.
func recordGroups(request PanelRequest, run HubRun) ([]recordGroup, string) {
	if run.OwnedElsewhere {
		return nil, fmt.Sprintf("%s owns this run, so its records show on %s.", run.Owner, run.Owner)
	}
	records, err := request.Hub.records(run.Slug)
	if err != nil {
		return nil, "the records of this run cannot be read: " + err.Error()
	}
	if len(records) == 0 {
		return nil, "This run has no records yet."
	}
	var groups []recordGroup
	newest := map[string]time.Time{}
	for _, record := range records {
		if len(groups) == 0 || groups[len(groups)-1].Group != record.Group {
			groups = append(groups, recordGroup{Group: record.Group})
		}
		group := &groups[len(groups)-1]
		link := recordLink{Label: record.Label, Row: record.Row}
		if record.Path != "" {
			link.URL = recordURL(request.Hub.Shortname, run.Slug, record.Name)
			if group.URL == "" {
				group.URL = link.URL
			}
			if record.Written.After(newest[record.Group]) {
				newest[record.Group] = record.Written
				group.Written = record.Written.Local().Format(clockFormat)
			}
		}
		group.Records = append(group.Records, link)
	}
	for index := range groups {
		if groups[index].URL == "" {
			groups[index].Row = groups[index].Records[0].Row
		}
	}
	return groups, ""
}

// recordURL returns the URL of the page of the record of name of the run of slug, in the hub that reads shortname.
func recordURL(shortname, slug, name string) string {
	segments := strings.Split(name, "/")
	for index, segment := range segments {
		segments[index] = url.PathEscape(segment)
	}
	return hubURL(shortname) + "/r/" + url.PathEscape(slug) + "/" + strings.Join(segments, "/")
}

// serveRecord answers the page of one written record of a run of the hub, rendered from its markdown.
// Only a record the hub's reader lists for the run is read, so the URL reaches no other file.
func (s *Server) serveRecord(w http.ResponseWriter, r *http.Request) {
	hub, _, ok := s.lookupHub(w, r)
	if !ok {
		return
	}
	slug, name := r.PathValue("slug"), r.PathValue("record")
	runs, err := hub.runs()
	if err != nil {
		http.Error(w, "the runs of this hub cannot be read: "+err.Error(), http.StatusUnprocessableEntity)
		return
	}
	at := slices.IndexFunc(runs, func(run HubRun) bool { return run.Slug == slug && slug != "" })
	if at < 0 {
		http.Error(w, fmt.Sprintf("this hub has no run %q; the Runs layout lists its runs", slug), http.StatusNotFound)
		return
	}
	run := runs[at]
	if run.OwnedElsewhere {
		http.Error(w, fmt.Sprintf("%s owns the run %s, so its records show on %s", run.Owner, slug, run.Owner),
			http.StatusUnprocessableEntity)
		return
	}
	records, err := hub.records(slug)
	if err != nil {
		http.Error(w, "the records of this run cannot be read: "+err.Error(), http.StatusUnprocessableEntity)
		return
	}
	found := slices.IndexFunc(records, func(record RunRecord) bool { return record.Name == name && record.Path != "" })
	if found < 0 {
		http.Error(w, fmt.Sprintf("the run %s has written no record %q; its run-records panel lists those it has", slug, name),
			http.StatusNotFound)
		return
	}
	record := records[found]
	source, err := os.ReadFile(record.Path)
	if err != nil {
		http.Error(w, "read the record: "+err.Error(), http.StatusUnprocessableEntity)
		return
	}
	body, err := renderMarkdown(source)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	page := recordPage{Title: run.Name() + " · " + record.Group + " · " + record.Label, Body: body}
	if s.dev != nil {
		page.DevEvery = devEvery
	}
	writePage(w, s.dev, http.StatusOK, "record.html", page)
}
