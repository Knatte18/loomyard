// inbox.go builds a hub's attention inbox from its runs and implements the panel that lists it.

package hubview

import (
	"cmp"
	"embed"
	"fmt"
	"html/template"
	"io"
	"slices"
	"time"

	"github.com/Knatte18/loomyard/internal/stopclass"
)

const (
	inboxPanelName = "inbox"
	// inboxFilterParam is the page's query parameter that holds the inbox's kind filter; a page without it lists every kind.
	inboxFilterParam = "inbox"
	// askDeadlineNear is how close a parent ask's deadline is when the inbox marks it.
	askDeadlineNear = 10 * time.Minute
)

// InboxKind is one kind of inbox item; its value is the kind's filter in the page's URL.
type InboxKind string

// The inbox kinds.
const (
	// KindOperatorHalt is a halt whose settlement verdict, at the autonomy level of the run's own beam, is the operator's.
	KindOperatorHalt InboxKind = "halts"
	// KindAsk is a parent ask that waits for an answer.
	KindAsk InboxKind = "asks"
	// KindNotice is a dobby notice whose episode still lasts.
	KindNotice InboxKind = "notices"
	// KindPullRequest is a pull request that waits for the operator's word.
	KindPullRequest InboxKind = "pull-requests"
	// KindAsking is a session that asks a question no one has answered.
	KindAsking InboxKind = "asking"
	// KindHeldHalt is a halt the operator does not settle: one the orch or lym holds, or a wait by design.
	KindHeldHalt InboxKind = "held"
)

// inboxKindEntry is one kind with its group's heading.
type inboxKindEntry struct {
	kind  InboxKind
	label string
}

// inboxKinds lists the kinds in the order the inbox groups them.
// A halt another settler holds comes last, under the items the operator settles.
var inboxKinds = []inboxKindEntry{
	{KindOperatorHalt, "Halts you settle"},
	{KindAsk, "Parent asks"},
	{KindNotice, "Dobby notices"},
	{KindPullRequest, "Pull requests"},
	{KindAsking, "Sessions asking"},
	{KindHeldHalt, "Halts others settle"},
}

//go:embed templates/inbox.html
var inboxFiles embed.FS

var inboxTemplate = template.Must(template.ParseFS(inboxFiles, "templates/inbox.html"))

// InboxItem is one item of a hub's attention inbox.
type InboxItem struct {
	Kind InboxKind
	// Slug, Name and Title name the item's run: its slug, its handle or slug, and its board entry's title.
	// The item of a session of the hub's prime has no slug or title, and its name is the session's strand.
	Slug  string
	Name  string
	Title string
	// Since is when the item began, zero when the run's records name no time.
	Since time.Time
	// Detail is the line the item shows after its run.
	Detail string
	// Deadline is a parent ask's deadline, zero for any other kind.
	Deadline time.Time
	// ChaseAfter is how long after it began a halt another settler holds is chased to the operator, zero for any other item.
	ChaseAfter time.Duration
	// URL is a pull request's web address, empty for any other kind.
	URL string
	// Strand is the strand of an asking session, empty for any other kind.
	Strand string
	// Ask is a parent ask's number, 0 for any other kind.
	// Latest reports that it is the run's latest ask, which alone takes an answer.
	Ask    int
	Latest bool
	// Circling names the circling actions open for a halt, and Rows the rows its run can be sent to.
	Circling []string
	Rows     []string
	// Owner is the machine that owns the item's run when that is another machine, and empty otherwise.
	// AdoptSubject and PushedAt are then the run's own, and zero otherwise.
	Owner        string
	AdoptSubject string
	PushedAt     time.Time
}

// ownerRefusal returns why no action on the item runs on this machine, empty when another machine does not own its run.
func (i InboxItem) ownerRefusal() string {
	if i.Owner == "" {
		return ""
	}
	return fmt.Sprintf("%s owns this run; act on it there, or run lym adopt %s here to take it over", i.Owner, i.AdoptSubject)
}

// InboxItems returns the inbox items of runs, grouped by kind in the inbox's order and oldest first within a kind.
// A halted run's halt is the operator's when the settlement table's verdict at the run's own beam's level says so.
// Any other halt is held: another settler's, or a wait by design.
// A run that is not in flight gives no item.
func InboxItems(runs []HubRun) []InboxItem {
	var items []InboxItem
	for _, run := range runs {
		// A run that landed or was cancelled keeps records no one can act on.
		// An entry with no slug is no run: it holds the sessions of the hub's prime.
		if run.Slug != "" && !run.InFlight() {
			continue
		}
		item := func(kind InboxKind, since time.Time, detail string) InboxItem {
			made := InboxItem{Kind: kind, Slug: run.Slug, Name: run.Name(), Title: run.Title, Since: since, Detail: detail}
			if run.OwnedElsewhere {
				made.Owner, made.AdoptSubject, made.PushedAt = run.Owner, run.AdoptSubject, run.PushedAt
			}
			return made
		}
		if run.Halt != nil {
			halt := item(haltKind(*run.Halt), run.Halt.Since, haltDetail(run.Row, *run.Halt))
			// A wait by design has no settler, so nothing is chased.
			if halt.Kind == KindHeldHalt && !run.Halt.waits() {
				halt.ChaseAfter = run.Halt.ChaseAfter
			}
			halt.Circling, halt.Rows = run.Halt.Circling, run.Rows
			items = append(items, halt)
		}
		for _, ask := range run.Asks {
			entry := item(KindAsk, ask.AskedAt, fmt.Sprintf("ask %d of round %d", ask.Number, ask.Round))
			entry.Deadline, entry.Ask, entry.Latest = ask.Deadline, ask.Number, ask.Latest
			items = append(items, entry)
		}
		for _, notice := range run.Notices {
			items = append(items, item(KindNotice, notice.Since, notice.Condition))
		}
		if pr := run.PullRequest; pr != nil {
			entry := item(KindPullRequest, run.RowSince, fmt.Sprintf("pull request #%d waits for your word at %s", pr.Number, run.Row))
			entry.URL = pr.URL
			items = append(items, entry)
		}
		for _, session := range run.Asking {
			entry := item(KindAsking, session.Since, session.Strand+" asks")
			entry.Strand = session.Strand
			if run.Slug == "" {
				entry.Name, entry.Detail = session.Strand, "asks"
			}
			items = append(items, entry)
		}
	}
	slices.SortStableFunc(items, func(a, b InboxItem) int {
		if order := cmp.Compare(kindOrder(a.Kind), kindOrder(b.Kind)); order != 0 {
			return order
		}
		return a.Since.Compare(b.Since)
	})
	return items
}

// OperatorCount returns how many of items the operator settles: every item but a held halt.
func OperatorCount(items []InboxItem) int {
	count := 0
	for _, item := range items {
		if item.Kind != KindHeldHalt {
			count++
		}
	}
	return count
}

// waits reports whether the halt is a wait by design: an awaiting run whose halt records no class.
func (h Halt) waits() bool {
	return h.Awaiting && h.Class == ""
}

// haltKind returns the inbox kind of halt: the operator's or a held one.
// A wait by design is held.
// A halt that records no class, or one this build does not know, reads as the class no other class names.
// lym's settles of the class are taken as none, since the operator's verdict never depends on them.
func haltKind(halt Halt) InboxKind {
	if halt.waits() {
		return KindHeldHalt
	}
	class := halt.Class
	if !stopclass.Known(class) {
		class = stopclass.ClassUnnamed
	}
	if stopclass.Settle(class, halt.Level, halt.HaltsAtRow, 0).Verdict == stopclass.VerdictOperator {
		return KindOperatorHalt
	}
	return KindHeldHalt
}

// haltDetail returns the line a halt shows: its class, row and halt count there, and the row's cause.
// A wait by design shows that the run waits at the row, and any other halt with no class its row alone.
func haltDetail(row string, halt Halt) string {
	var detail string
	switch {
	case halt.waits():
		detail = "waits at " + row
	case halt.Class == "":
		detail = "halt at " + row
	default:
		detail = fmt.Sprintf("%s at %s, halt %d there", halt.Class, row, halt.HaltsAtRow)
	}
	if halt.StuckCause != "" {
		detail += ": " + halt.StuckCause
	}
	return detail
}

// kindOrder returns the place of kind in the inbox's order.
func kindOrder(kind InboxKind) int {
	return slices.IndexFunc(inboxKinds, func(entry inboxKindEntry) bool { return entry.kind == kind })
}

// inboxPanel lists the attention inbox of the page's hub.
type inboxPanel struct{}

// inboxGroup is one kind's items as the panel shows them.
type inboxGroup struct {
	Kind  InboxKind
	Label string
	Muted bool
	Lines []inboxLine
}

// inboxLine is one item as the panel shows it.
type inboxLine struct {
	Kind InboxKind
	Run  string
	// RunURL opens the run on the Runs layout, for a dobby notice or a session asking of a run.
	// It is empty otherwise, and on a hub with no Runs layout.
	RunURL string
	Title  string
	Detail string
	Age    string
	// Due says how long is left to a parent ask's deadline, or how long the ask is overdue.
	// DueNear marks a deadline under ten minutes away or past.
	Due     string
	DueNear bool
	// Chase is how long after it began a halt another settler holds is chased to the operator.
	Chase string
	URL   string
	// OwnedBy names the machine that owns the run and how long ago its records were pushed.
	// OwnerRefusal says why the line's forms are disabled.
	// Both are empty unless another machine owns the run.
	OwnedBy      string
	OwnerRefusal string
	// Open is the inbox filtered to the line's kind, which a line of the smallest tile opens.
	Open string
	// Halt, Answer, PullRequest and OpenPane say which forms the line offers.
	Halt             bool
	Answer           bool
	PullRequest      bool
	OpenPane         bool
	CirclingContinue bool
	CirclingAccept   bool
	Rows             []string
	Slug             string
	Strand           string
	Ask              int
	// Status is the line's latest action, the zero actionStatus when it shows none.
	Status actionStatus
}

// Smallest implements Panel.
func (inboxPanel) Smallest() Size {
	return Size{Width: 4, Height: 2}
}

// Render implements Panel.
// Below a tile of 8×4 it shows one line per item with no group headings.
func (inboxPanel) Render(w io.Writer, request PanelRequest) error {
	runs, err := request.Hub.runs()
	kindURL := func(kind InboxKind) string {
		return filterURL(request, map[string]string{inboxFilterParam: string(kind)})
	}
	filter := InboxKind(request.Query.Get(inboxFilterParam))
	filters := []hubsFilterLink{{Label: "All", URL: kindURL("")}}
	for _, entry := range inboxKinds {
		filters = append(filters, hubsFilterLink{Label: entry.label, URL: kindURL(entry.kind)})
	}
	var groups []inboxGroup
	linksRuns := hasRunsLayout(request.dev, request.Hub)
	for _, item := range InboxItems(runs) {
		if filter != "" && item.Kind != filter {
			continue
		}
		if len(groups) == 0 || groups[len(groups)-1].Kind != item.Kind {
			groups = append(groups, inboxGroup{Kind: item.Kind, Label: inboxKinds[kindOrder(item.Kind)].label, Muted: item.Kind == KindHeldHalt})
		}
		line := inboxLine{
			Kind: item.Kind, Run: item.Name, Title: item.Title, Detail: item.Detail, URL: item.URL, Open: kindURL(item.Kind),
			Halt: item.Kind == KindOperatorHalt, Answer: item.Kind == KindAsk && item.Latest,
			PullRequest:      item.Kind == KindPullRequest,
			OpenPane:         item.Kind == KindAsking,
			CirclingContinue: slices.Contains(item.Circling, ActionCirclingContinue),
			CirclingAccept:   slices.Contains(item.Circling, ActionCirclingAccept),
			Rows:             item.Rows, Slug: item.Slug, Strand: item.Strand, Ask: item.Ask,
			OwnerRefusal: item.ownerRefusal(),
		}
		if linksRuns && (item.Kind == KindNotice || item.Kind == KindAsking) && item.Slug != "" {
			line.RunURL = runsPageURL(request.Hub.Shortname, runParam, item.Slug)
		}
		if item.Owner != "" {
			line.OwnedBy = "owned by " + item.Owner
			if !item.PushedAt.IsZero() {
				line.OwnedBy += ", pushed " + formatSpan(request.Now.Sub(item.PushedAt)) + " ago"
			}
		}
		if request.Flights != nil {
			key := item.key()
			// An action that ended with no refusal shows nothing; its item leaves once its source record changes.
			// A refusal from before the item began answered an earlier item of the same key.
			if run, found := request.Flights(key); found && (!run.done || run.refusal != "" && !run.finished.Before(item.Since)) {
				line.Status = statusOf(run, request.Now, request.Hub.Shortname, key)
			}
		}
		if !item.Since.IsZero() {
			line.Age = formatSpan(request.Now.Sub(item.Since))
		}
		if !item.Deadline.IsZero() {
			left := item.Deadline.Sub(request.Now)
			line.Due, line.DueNear = "due in "+formatSpan(left), left < askDeadlineNear
			if left < 0 {
				line.Due = "overdue " + formatSpan(-left)
			}
		}
		if item.ChaseAfter > 0 {
			line.Chase = formatSpan(item.ChaseAfter)
		}
		groups[len(groups)-1].Lines = append(groups[len(groups)-1].Lines, line)
	}
	cause := ""
	if err != nil {
		cause = "the runs of this hub cannot be read: " + err.Error()
	}
	markup, parseErr := request.template("inbox.html", inboxTemplate)
	if parseErr != nil {
		return parseErr
	}
	return markup.Execute(w, struct {
		Compact    bool
		Filters    []hubsFilterLink
		Groups     []inboxGroup
		Cause      string
		ActionURL  string
		Severities []string
	}{
		Compact:    request.Size.Width < 8 || request.Size.Height < 4,
		Filters:    filters,
		Groups:     groups,
		Cause:      cause,
		ActionURL:  hubURL(request.Hub.Shortname) + "/a",
		Severities: findingSeverities,
	})
}

// formatSpan returns d rounded to the second as Go writes a duration, with a leading minus for a span already past.
func formatSpan(d time.Duration) string {
	return d.Round(time.Second).String()
}
