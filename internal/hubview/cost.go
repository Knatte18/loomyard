// cost.go implements the cost-daily and cost-live panels of the Cost layout.
// It also holds the cost facts they draw, which the CLI layer reads from the hub's cost report.

package hubview

import (
	"embed"
	"errors"
	"fmt"
	"html/template"
	"io"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	costDailyPanelName = "cost-daily"
	costLivePanelName  = "cost-live"
	// costDaysParam is the page's query parameter that picks the window of the cost panels, in days.
	costDaysParam = "cost-days"
	// costDayParam is the page's query parameter that selects one UTC day, as YYYY-MM-DD.
	costDayParam = "cost-day"
	// costUnknownParam is the page's query parameter that opens the sessions of unknown cost of one engine and model.
	costUnknownParam = "cost-unknown"
	// costUnknownSeparator joins the engine and the model in the value of costUnknownParam.
	costUnknownSeparator = "/"
	// costDefaultDays is the window of a page that picks none, or picks one the panels do not offer.
	costDefaultDays = 14
	// costDateLayout is the layout of a cost day's date.
	costDateLayout = "2006-01-02"
	// costFullWidth and costFullHeight are the tile extent below which the daily panel leaves out its totals and legend.
	costFullWidth  = 8
	costFullHeight = 3
	// costLiveFullWidth and costLiveFullHeight are the tile extent below which the live panel shows a count alone.
	costLiveFullWidth  = 4
	costLiveFullHeight = 3
	// costPalette is the number of colour classes a model's bar segments cycle through.
	costPalette = 6
	// The daily chart's geometry in its view box's units.
	// The names are a day's pitch, its bar's width, the chart's height, and the height the tallest bar takes.
	// The last leaves room above the tallest bar for the total.
	dayPitch       = 20
	dayBarWidth    = 16
	dayChartHeight = 110
	dayBarRoom     = 96
	// The live panel's bar geometry: the longest bar's width and every bar's height.
	liveBarWidth  = 100
	liveBarHeight = 8
)

// costWindows are the windows in days the daily panel offers, in the order of its chips.
var costWindows = []int{7, 14, 30, 90}

//go:embed templates/costdaily.html templates/costlive.html
var costFiles embed.FS

var (
	costDailyTemplate = template.Must(template.ParseFS(costFiles, "templates/costdaily.html"))
	costLiveTemplate  = template.Must(template.ParseFS(costFiles, "templates/costlive.html"))
)

// CostFacts is what the cost panels draw: the window's spend by UTC day and the sessions whose cost is unknown.
// Costs are API list prices.
type CostFacts struct {
	// Days are the days of the window that hold a session, oldest first.
	Days []CostDay
	// Unknown lists each session of unknown cost in the window.
	Unknown []UnknownCost
	// Undated counts the sessions with no day.
	Undated int
	// Live are the runs in flight whose sessions so far are not yet landed, with their known cost.
	Live []LiveCost
	// Landed are the runs landed in the window, newest first.
	Landed []LandedCost
}

// CostDay is the spend of one UTC day.
type CostDay struct {
	// Date is the day as YYYY-MM-DD.
	Date string
	// USD sums the day's known costs.
	USD float64
	// Models is the day's known cost per model, highest first.
	Models []ModelCost
	// Unknown counts the day's sessions of unknown cost.
	Unknown int
}

// ModelCost is what one model cost.
type ModelCost struct {
	Model string
	USD   float64
}

// UnknownCost is one session whose cost is unknown, with the reason it is.
type UnknownCost struct {
	Run    string
	Row    string
	Role   string
	Engine string
	Model  string
	Day    string
	// Reason says why the cost is unknown.
	Reason string
}

// LiveCost is the known cost so far of one run in flight.
type LiveCost struct {
	Slug string
	USD  float64
}

// costDailyPanel draws the window's cost per day as stacked bars.
type costDailyPanel struct{}

// costLivePanel draws the cost so far of each live run, and the sessions of unknown cost.
type costLivePanel struct{}

// costWindow returns the number of days the page's cost panels cover and the UTC instant the window opens at.
// The window ends with today, so it opens at midnight UTC days-1 days back.
// A page that picks no window, or one the panels do not offer, gets costDefaultDays.
func costWindow(request PanelRequest) (days int, since time.Time) {
	days = costDefaultDays
	if chosen, err := strconv.Atoi(request.Query.Get(costDaysParam)); err == nil && slices.Contains(costWindows, chosen) {
		days = chosen
	}
	now := request.Now.UTC()
	today := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, time.UTC)
	return days, today.AddDate(0, 0, 1-days)
}

// readCosts reads the hub's costs over the page's window, and the hub's runs beside them.
// The runs in flight that this machine owns are the live ones.
func readCosts(request PanelRequest) (CostFacts, []HubRun, error) {
	hub := request.Hub
	if hub.ReadCosts == nil {
		return CostFacts{}, nil, errors.New("this hub's costs are not read here")
	}
	runs, err := hub.runs()
	if err != nil {
		return CostFacts{}, nil, fmt.Errorf("the runs of this hub cannot be read: %w", err)
	}
	var live []string
	for _, run := range runs {
		if run.Slug != "" && run.InFlight() && !run.OwnedElsewhere {
			live = append(live, run.Slug)
		}
	}
	_, since := costWindow(request)
	facts, err := hub.ReadCosts(since, live)
	if err != nil {
		return CostFacts{}, nil, err
	}
	return facts, runs, nil
}

// costCause is the line a cost panel shows in place of its chart when the costs do not read.
func costCause(err error) string {
	return fmt.Sprintf("the costs cannot be read: %v; they are read again within seconds, "+
		"and `lym report cost` from the prime shows the same cause", err)
}

// formatUSD returns usd as dollars and cents.
func formatUSD(usd float64) string {
	return fmt.Sprintf("$%.2f", usd)
}

// countSessions returns n with the noun, such as "1 session" or "3 sessions".
func countSessions(n int) string {
	if n == 1 {
		return "1 session"
	}
	return strconv.Itoa(n) + " sessions"
}

// costDailyPage is what the daily panel's template renders.
type costDailyPage struct {
	// Cause is why the costs do not read, empty when they do.
	Cause string
	// Compact leaves out the totals over the bars and the legend.
	Compact  bool
	Chips    []runsLink
	Subtitle string
	Chart    dayChart
	// UnknownLabel and UndatedLabel are the legend's counts of sessions the bars do not draw.
	UnknownLabel string
	UndatedLabel string
}

// dayChart is the daily chart as SVG: one bar for each day of the window that holds a session.
type dayChart struct {
	// Width and Height are the view box's extent, and BarWidth the width of each bar.
	Width    int
	Height   int
	BarWidth int
	Bars     []dayBar
	// Models are the models of the bars, each with its colour class.
	Models []modelKey
}

// dayBar is one day's stacked bar with its tooltip, link and total.
type dayBar struct {
	X        int
	Date     string
	Title    string
	URL      string
	Today    bool
	Selected bool
	Segments []daySegment
	Total    string
	TotalX   int
	TotalY   int
}

// daySegment is one model's part of a day's bar.
type daySegment struct {
	Class  string
	Y      int
	Height int
}

// modelKey is a model's name and the colour class of its segments.
type modelKey struct {
	Name  string
	Class string
}

// Smallest implements Panel.
func (costDailyPanel) Smallest() Size {
	return Size{Width: 4, Height: 2}
}

// Render implements Panel.
// A tile narrower than eight columns or lower than three rows leaves out the totals over the bars and the legend.
func (costDailyPanel) Render(w io.Writer, request PanelRequest) error {
	window, since := costWindow(request)
	page := costDailyPage{Compact: request.Size.Width < costFullWidth || request.Size.Height < costFullHeight}
	for _, days := range costWindows {
		page.Chips = append(page.Chips, runsLink{
			Label: fmt.Sprintf("%d days", days), Current: days == window,
			URL: filterURL(request, map[string]string{costDaysParam: strconv.Itoa(days)}),
		})
	}
	facts, _, err := readCosts(request)
	if err != nil {
		page.Cause = costCause(err)
	} else {
		total, unknown := 0.0, 0
		for _, day := range facts.Days {
			total += day.USD
			unknown += day.Unknown
		}
		page.Subtitle = fmt.Sprintf("%s over %d days · costs are API list prices", formatUSD(total), window)
		page.Chart = drawDays(request, facts.Days, window, since)
		page.UnknownLabel = countSessions(unknown) + " of unknown cost, not drawn"
		if facts.Undated > 0 {
			page.UndatedLabel = countSessions(facts.Undated) + " with no day"
		}
	}
	markup, err := request.template("costdaily.html", costDailyTemplate)
	if err != nil {
		return err
	}
	return markup.Execute(w, page)
}

// drawDays draws the chart of days over the window of window days opening at since.
// A day of the window with no session is an empty place.
// Each model has a class by its place in the sorted list of the models of days.
// A bar links to the page with the day selected, or with none selected when it already is.
func drawDays(request PanelRequest, days []CostDay, window int, since time.Time) dayChart {
	chart := dayChart{Width: window * dayPitch, Height: dayChartHeight, BarWidth: dayBarWidth}
	byDate := make(map[string]CostDay, len(days))
	var names []string
	most := 0.0
	for _, day := range days {
		byDate[day.Date] = day
		most = max(most, day.USD)
		for _, model := range day.Models {
			if !slices.Contains(names, model.Model) {
				names = append(names, model.Model)
			}
		}
	}
	slices.Sort(names)
	classes := make(map[string]string, len(names))
	for index, name := range names {
		classes[name] = "m" + strconv.Itoa(index%costPalette)
		chart.Models = append(chart.Models, modelKey{Name: name, Class: classes[name]})
	}
	scale := 0.0
	if most > 0 {
		scale = dayBarRoom / most
	}
	today := request.Now.UTC().Format(costDateLayout)
	selected := request.Query.Get(costDayParam)
	for index := range window {
		date := since.AddDate(0, 0, index).Format(costDateLayout)
		day, found := byDate[date]
		if !found {
			continue
		}
		pick := date
		if date == selected {
			pick = ""
		}
		bar := dayBar{
			X: index * dayPitch, Date: date, Title: dayTitle(day), URL: filterURL(request, map[string]string{costDayParam: pick}),
			Today: date == today, Selected: date == selected, Total: formatUSD(day.USD), TotalX: index*dayPitch + dayBarWidth/2,
		}
		top := dayChartHeight
		for _, model := range day.Models {
			height := int(math.Round(model.USD * scale))
			if model.USD > 0 {
				height = max(height, 1)
			}
			top -= height
			bar.Segments = append(bar.Segments, daySegment{Class: classes[model.Model], Y: top, Height: height})
		}
		bar.TotalY = top - 2
		chart.Bars = append(chart.Bars, bar)
	}
	return chart
}

// dayTitle returns the tooltip of a day's bar: its date, its total, its split by model and its unknown sessions.
func dayTitle(day CostDay) string {
	title := day.Date + " · " + formatUSD(day.USD)
	if len(day.Models) > 0 {
		parts := make([]string, 0, len(day.Models))
		for _, model := range day.Models {
			parts = append(parts, model.Model+" "+formatUSD(model.USD))
		}
		title += " · " + strings.Join(parts, ", ")
	}
	if day.Unknown > 0 {
		title += " · " + countSessions(day.Unknown) + " of unknown cost"
	}
	return title
}

// costLivePage is what the live panel's template renders.
type costLivePage struct {
	// Cause is why the costs do not read, empty when they do.
	Cause string
	// Compact shows the count of sessions of unknown cost alone.
	Compact bool
	Runs    []liveLine
	// Count is the count of the window's sessions of unknown cost.
	Count  string
	Groups []unknownGroup
	// Sessions are those of the group the page opens, none when it opens none.
	Sessions []unknownLine
}

// liveLine is one live run: its name, its bar and its known cost.
type liveLine struct {
	Name string
	// Title is the bar's tooltip.
	Title    string
	USD      string
	BarWidth int
	BarBox   int
	BarRows  int
	// Dot says a session of the run still lives, so its cost is not yet recorded.
	Dot bool
}

// unknownGroup is the sessions of unknown cost of one engine and model.
type unknownGroup struct {
	Label   string
	Count   string
	Reason  string
	URL     string
	Current bool
}

// unknownLine is one session of unknown cost, listed under its group.
type unknownLine struct {
	Run  string
	Row  string
	Role string
	Day  string
}

// Smallest implements Panel.
func (costLivePanel) Smallest() Size {
	return Size{Width: 3, Height: 2}
}

// Render implements Panel.
// A tile narrower than four columns or lower than three rows shows the count of sessions of unknown cost alone.
func (costLivePanel) Render(w io.Writer, request PanelRequest) error {
	page := costLivePage{Compact: request.Size.Width < costLiveFullWidth || request.Size.Height < costLiveFullHeight}
	facts, runs, err := readCosts(request)
	if err != nil {
		page.Cause = costCause(err)
	} else {
		page.Runs = liveLines(facts.Live, runs)
		page.Count = countSessions(len(facts.Unknown)) + " of unknown cost"
		page.Groups, page.Sessions = unknownGroups(request, facts.Unknown)
	}
	markup, err := request.template("costlive.html", costLiveTemplate)
	if err != nil {
		return err
	}
	return markup.Execute(w, page)
}

// liveLines returns one line for each live run, the highest known cost first.
// A run named in runs shows its name, and its dot when a session of it lives.
func liveLines(live []LiveCost, runs []HubRun) []liveLine {
	ordered := slices.Clone(live)
	sort.SliceStable(ordered, func(i, j int) bool {
		if ordered[i].USD != ordered[j].USD {
			return ordered[i].USD > ordered[j].USD
		}
		return ordered[i].Slug < ordered[j].Slug
	})
	most := 0.0
	for _, run := range ordered {
		most = max(most, run.USD)
	}
	lines := make([]liveLine, 0, len(ordered))
	for _, run := range ordered {
		line := liveLine{Name: run.Slug, USD: formatUSD(run.USD), BarBox: liveBarWidth, BarRows: liveBarHeight}
		if at := slices.IndexFunc(runs, func(r HubRun) bool { return r.Slug == run.Slug }); at >= 0 {
			line.Name, line.Dot = runs[at].Name(), runs[at].LiveSession
		}
		line.Title = line.Name + " · " + line.USD
		if most > 0 {
			line.BarWidth = int(math.Round(run.USD / most * liveBarWidth))
			if run.USD > 0 {
				line.BarWidth = max(line.BarWidth, 1)
			}
		}
		lines = append(lines, line)
	}
	return lines
}

// unknownGroups groups the sessions of unknown cost by engine and model, and lists those of the group the page opens.
// A group's link opens it, or closes it when it is the open one.
func unknownGroups(request PanelRequest, unknown []UnknownCost) (groups []unknownGroup, sessions []unknownLine) {
	type group struct {
		engine, model, reason string
		count                 int
	}
	var found []*group
	for _, session := range unknown {
		at := slices.IndexFunc(found, func(g *group) bool { return g.engine == session.Engine && g.model == session.Model })
		if at < 0 {
			found = append(found, &group{engine: session.Engine, model: session.Model, reason: session.Reason})
			at = len(found) - 1
		}
		found[at].count++
	}
	slices.SortFunc(found, func(a, b *group) int {
		return strings.Compare(a.engine+costUnknownSeparator+a.model, b.engine+costUnknownSeparator+b.model)
	})
	selected := request.Query.Get(costUnknownParam)
	open := false
	for _, g := range found {
		key := g.engine + costUnknownSeparator + g.model
		pick := key
		if key == selected {
			pick = ""
			open = true
		}
		groups = append(groups, unknownGroup{
			Label: strings.TrimSpace(g.engine + " " + g.model), Count: countSessions(g.count), Reason: g.reason,
			URL: filterURL(request, map[string]string{costUnknownParam: pick}), Current: key == selected,
		})
	}
	engine, model, _ := strings.Cut(selected, costUnknownSeparator)
	if open {
		for _, session := range unknown {
			if session.Engine == engine && session.Model == model {
				sessions = append(sessions, unknownLine{Run: session.Run, Row: session.Row, Role: session.Role, Day: session.Day})
			}
		}
	}
	return groups, sessions
}
