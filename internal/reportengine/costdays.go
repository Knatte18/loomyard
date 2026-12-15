// costdays.go adds a cost report's per-day aggregate: what every session cost on each UTC day, split by model.
// It also reads the usage of the runs still in flight, whose records branch holds their sessions so far.

package reportengine

import (
	"slices"
	"sort"
	"time"

	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// costDayLayout is the layout of a CostDay's date.
const costDayLayout = "2006-01-02"

// CostDayModel is what one model cost on one day: the sum of its known session costs.
type CostDayModel struct {
	Model   string  `json:"model"`
	CostUSD float64 `json:"cost_usd"`
}

// CostDay is the spend of one UTC day, Date as YYYY-MM-DD.
// CostUSD sums the known session costs of the day.
// Models holds one entry per model with a known cost that day, highest cost first and then by model name.
// UnpricedSessions counts the day's sessions with any model of unknown cost; such a model adds no dollars.
type CostDay struct {
	Date             string         `json:"date"`
	CostUSD          float64        `json:"cost_usd"`
	Models           []CostDayModel `json:"models"`
	UnpricedSessions int            `json:"unpriced_sessions"`
}

// UnpricedSession is a session of unknown cost: the run's slug, the day it falls on and its usage record.
// A view lists it by the record's engine and model.
type UnpricedSession struct {
	Slug    string                     `json:"slug"`
	Day     string                     `json:"day"`
	Session shedrun.SessionUsageRecord `json:"session"`
}

// costDayTally accumulates one day's known cost, its cost per model and its unpriced sessions.
type costDayTally struct {
	costUSD  float64
	models   map[string]float64
	unpriced int
}

// costDays accumulates the sessions of every run read, by the UTC day each falls on.
type costDays struct {
	since    time.Time
	seen     map[string]bool
	byDate   map[string]*costDayTally
	unpriced []UnpricedSession
}

// newCostDays returns an empty aggregate that leaves out the sessions dated before since.
func newCostDays(since time.Time) *costDays {
	return &costDays{
		since:    since,
		seen:     map[string]bool{},
		byDate:   map[string]*costDayTally{},
		unpriced: []UnpricedSession{},
	}
}

// addRun adds the sessions of the run slug and returns how many of them carry neither an end nor a start stamp.
// A session falls on the day it ended, or started when its record has no end.
// A session whose id was already added is skipped, so a record both a branch and a tag hold counts once.
// A dated session before the window opens is left out.
func (d *costDays) addRun(slug string, sessions []shedrun.SessionUsageRecord) (undated int) {
	for _, session := range sessions {
		if d.seen[session.SessionID] {
			continue
		}
		d.seen[session.SessionID] = true
		when, dated := sessionTime(session)
		if !dated {
			undated++
			continue
		}
		if when.Before(d.since) {
			continue
		}
		date := when.Format(costDayLayout)
		tally := d.byDate[date]
		if tally == nil {
			tally = &costDayTally{models: map[string]float64{}}
			d.byDate[date] = tally
		}
		priced := true
		for _, model := range sessionModels(session) {
			if model.CostUSD == nil {
				priced = false
				continue
			}
			tally.costUSD += *model.CostUSD
			tally.models[model.Model] += *model.CostUSD
		}
		if !priced {
			tally.unpriced++
			d.unpriced = append(d.unpriced, UnpricedSession{Slug: slug, Day: date, Session: session})
		}
	}
	return undated
}

// days returns the aggregate's days, oldest first; a day with no session is absent.
func (d *costDays) days() []CostDay {
	dates := make([]string, 0, len(d.byDate))
	for date := range d.byDate {
		dates = append(dates, date)
	}
	sort.Strings(dates)
	days := make([]CostDay, 0, len(dates))
	for _, date := range dates {
		tally := d.byDate[date]
		models := make([]CostDayModel, 0, len(tally.models))
		for model, costUSD := range tally.models {
			models = append(models, CostDayModel{Model: model, CostUSD: costUSD})
		}
		sort.Slice(models, func(i, j int) bool {
			if models[i].CostUSD != models[j].CostUSD {
				return models[i].CostUSD > models[j].CostUSD
			}
			return models[i].Model < models[j].Model
		})
		days = append(days, CostDay{Date: date, CostUSD: tally.costUSD, Models: models, UnpricedSessions: tally.unpriced})
	}
	return days
}

// sessionTime returns the instant a session falls on, in UTC: its end, else its start.
// It reports false when neither stamp is a valid RFC 3339 time.
func sessionTime(session shedrun.SessionUsageRecord) (time.Time, bool) {
	for _, stamp := range []string{session.Ended, session.Started} {
		if when, err := time.Parse(time.RFC3339, stamp); err == nil {
			return when.UTC(), true
		}
	}
	return time.Time{}, false
}

// liveRun is a run still in flight and the usage its records branch holds.
// usage is empty when the branch is absent or holds no usage directory or no run record.
type liveRun struct {
	slug  string
	usage shedrun.RunUsage
}

// liveRuns returns one liveRun per slug of live, in order, reading the usage at the tip of its records branch in src.
// A slug with no branch in src, or whose branch holds no usage directory or no run record, comes back with empty usage.
// A usage directory that does not decode is a finding and leaves that run's usage empty.
func liveRuns(src Sources, live []string) ([]liveRun, []Finding, error) {
	runs := make([]liveRun, 0, len(live))
	var findings []Finding
	for _, slug := range live {
		usage, finding, err := liveUsage(src, slug)
		if err != nil {
			return nil, nil, err
		}
		if finding != nil {
			findings = append(findings, *finding)
		}
		runs = append(runs, liveRun{slug: slug, usage: usage})
	}
	return runs, findings, nil
}

// liveUsage reads the usage at the tip of the records branch of slug in src.
// It returns empty usage when the branch is absent or holds no run record.
// It returns a finding when the directory does not decode.
func liveUsage(src Sources, slug string) (shedrun.RunUsage, *Finding, error) {
	name := fabriclayout.RecordsBranchName(slug)
	at := slices.IndexFunc(src.Branches, func(branch gitrepo.BranchRef) bool { return branch.Name == name })
	if at < 0 {
		return shedrun.RunUsage{}, nil, nil
	}
	files, err := readUsageFiles(src.Records, gitrepo.TagRef{Name: name, Commit: src.Branches[at].Commit})
	if err != nil {
		return shedrun.RunUsage{}, nil, err
	}
	usage, err := shedrun.ParseRunUsage(files)
	if err != nil {
		return shedrun.RunUsage{}, &Finding{Tag: name, File: usageDirectory(), Error: err.Error()}, nil
	}
	if !usage.RunFound {
		return shedrun.RunUsage{}, nil, nil
	}
	return usage, nil, nil
}
