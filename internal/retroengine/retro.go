// retro.go chooses the runs a retro covers, finds the last retro, and builds the retro task.

package retroengine

import (
	"fmt"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/audittask"
)

const (
	// ReportDirRel is the worktree-relative directory holding one report directory per retro, named by its slug.
	ReportDirRel = "docs/research/retro"

	// ToolsDirRel is the worktree-relative directory of the retro's own scripts.
	ToolsDirRel = "tools/retro"

	// SlugPrefix opens the slug of every retro task and the name of every retro report directory.
	// In a retro of a window, the UTC end of that window follows it.
	SlugPrefix = "retro-"

	// NamedSlugPrefix opens the slug of a retro of named runs; the UTC landing of the newest one follows it.
	NamedSlugPrefix = SlugPrefix + "named-"

	// StencilName names the stencil the retro task's body renders from.
	StencilName = "retro-template-task"

	// indexSection is the section of the research index that lists the retro reports.
	indexSection = "retro"

	// DefaultMaxRuns is the most runs one retro reads closely when the caller sets no cap.
	DefaultMaxRuns = 10

	// DefaultWindow is how far back a retro reaches when it has no earlier retro and no start of its own.
	DefaultWindow = 7 * 24 * time.Hour

	// NamedLookback is how far back a named run may have landed.
	NamedLookback = 60 * 24 * time.Hour
)

// Run is one landed run: its slug and the time of the commit that landed it on the parent branch.
// An empty slug stands for a landing whose run is unknown.
type Run struct {
	Slug   string
	Landed time.Time
}

// Window says which runs a retro covers: the named runs, or the runs landed in a span of time.
type Window struct {
	// Slugs names the runs to cover; when it holds any, Since and Until are zero.
	Slugs []string

	// Since is the time after which a landed run is covered; zero means after the last retro.
	Since time.Time

	// Until is the time up to which a landed run is covered; zero means Now.
	Until time.Time

	// Now is the time the retro is filed.
	Now time.Time

	// MaxRuns is the most runs the retro reads closely, at least one; it leaves no run uncovered.
	MaxRuns int
}

// Plan is one retro: its slug, the window it covers and the runs in it, oldest first.
type Plan struct {
	Slug  string
	From  time.Time
	Until time.Time
	Runs  []Run

	// CloseRuns is how many of Runs are read closely, from one to all of them.
	CloseRuns int

	// UnknownLandings is how many landings after From and up to Until have an unknown run, so Runs may lack theirs.
	UnknownLandings int
}

// LastRetro returns the newest stamp among names that carry the form of a window's retro, SlugPrefix and then a stamp.
// The name of a retro of named runs does not carry it.
// The bool is false when no name does.
func LastRetro(names []string) (time.Time, bool) {
	var newest time.Time
	found := false
	for _, name := range names {
		rest, ok := strings.CutPrefix(name, SlugPrefix)
		if !ok {
			continue
		}
		stamp, err := time.ParseInLocation(audittask.StampLayout, rest, time.UTC)
		if err != nil {
			continue
		}
		if !found || stamp.After(newest) {
			newest, found = stamp, true
		}
	}
	return newest, found
}

// Start returns the earliest landing time the window can cover, given the last retro's stamp when hasLast holds.
func (w Window) Start(last time.Time, hasLast bool) time.Time {
	switch {
	case len(w.Slugs) > 0:
		return w.Now.Add(-NamedLookback)
	case !w.Since.IsZero():
		return w.Since
	case hasLast:
		return last
	default:
		return w.end().Add(-DefaultWindow)
	}
}

// end returns the time up to which the window covers runs.
func (w Window) end() time.Time {
	if w.Until.IsZero() {
		return w.Now
	}
	return w.Until
}

// Select chooses the runs a retro covers from landed, the runs landed on the parent branch, and names the retro.
// last is the stamp of the newest earlier retro, and hasLast reports whether one exists.
// Named slugs are covered exactly, and the retro's stamp is the newest one's landing;
// its window starts a second before the oldest one's landing, so every named run landed after it.
// Otherwise the retro covers every run landed after the window's start and up to its end.
func Select(landed []Run, last time.Time, hasLast bool, w Window) (Plan, error) {
	newest := map[string]time.Time{}
	for _, run := range landed {
		if run.Slug == "" {
			continue
		}
		if at, ok := newest[run.Slug]; !ok || run.Landed.After(at) {
			newest[run.Slug] = run.Landed
		}
	}

	if len(w.Slugs) > 0 {
		var runs []Run
		for _, slug := range w.Slugs {
			at, ok := newest[slug]
			if !ok {
				start := w.Start(last, hasLast)
				return Plan{}, fmt.Errorf("retro: run %q has no known landing on the parent branch within the last %d days, since %s: "+
					"name only runs landed within them (a misspelt slug and an unlanded run have none, and %d landings of those days have an unknown run), "+
					"or cover an older run with --since and --until",
					slug, int(NamedLookback.Hours()/24), start.UTC().Format(time.RFC3339), unknownLandings(landed, start, w.Now))
			}
			if !slices.ContainsFunc(runs, func(r Run) bool { return r.Slug == slug }) {
				runs = append(runs, Run{Slug: slug, Landed: at})
			}
		}
		sortByLanding(runs)
		from, until := runs[0].Landed.Add(-time.Second), runs[len(runs)-1].Landed
		return Plan{
			Slug: audittask.Slug(NamedSlugPrefix, until), From: from, Until: until,
			Runs: runs, CloseRuns: min(w.MaxRuns, len(runs)), UnknownLandings: unknownLandings(landed, from, until),
		}, nil
	}

	from, until := w.Start(last, hasLast), w.end()
	var runs []Run
	for slug, at := range newest {
		if at.After(from) && !at.After(until) {
			runs = append(runs, Run{Slug: slug, Landed: at})
		}
	}
	if len(runs) == 0 {
		return Plan{}, fmt.Errorf("retro: no run landed after %s and up to %s, and %d landings of that time have an unknown run: "+
			"name the runs to cover, or pass an earlier --since",
			from.UTC().Format(time.RFC3339), until.UTC().Format(time.RFC3339), unknownLandings(landed, from, until))
	}
	sortByLanding(runs)
	return Plan{
		Slug: audittask.Slug(SlugPrefix, until), From: from, Until: until,
		Runs: runs, CloseRuns: min(w.MaxRuns, len(runs)), UnknownLandings: unknownLandings(landed, from, until),
	}, nil
}

// unknownLandings counts the landings after from and up to until whose run is unknown.
func unknownLandings(landed []Run, from, until time.Time) int {
	count := 0
	for _, run := range landed {
		if run.Slug == "" && run.Landed.After(from) && !run.Landed.After(until) {
			count++
		}
	}
	return count
}

// sortByLanding orders runs oldest landing first, and by slug between runs landed at the same time.
func sortByLanding(runs []Run) {
	slices.SortFunc(runs, func(a, b Run) int {
		if c := a.Landed.Compare(b.Landed); c != 0 {
			return c
		}
		return strings.Compare(a.Slug, b.Slug)
	})
}

// ReportDir returns the worktree-relative directory the retro's report goes in.
func (p Plan) ReportDir() string {
	return path.Join(ReportDirRel, p.Slug)
}

// Slugs returns the covered runs' slugs, oldest landing first.
func (p Plan) Slugs() []string {
	slugs := make([]string, len(p.Runs))
	for i, run := range p.Runs {
		slugs[i] = run.Slug
	}
	return slugs
}

// Task returns the retro task, its body rendered from the retro stencil under stencilsDir.
func (p Plan) Task(stencilsDir string) (audittask.Task, error) {
	lines := make([]string, len(p.Runs))
	for i, run := range p.Runs {
		lines[i] = fmt.Sprintf("- `%s`, landed %s", run.Slug, run.Landed.UTC().Format(time.RFC3339))
	}
	// Each run read closely needs a moment of its own.
	readCap := max(audittask.ReadCap, p.CloseRuns)
	body, err := audittask.Body(stencilsDir, StencilName, indexSection, readCap, map[string]string{
		"runs":             strings.Join(lines, "\n"),
		"run_count":        strconv.Itoa(len(p.Runs)),
		"close_runs":       strconv.Itoa(p.CloseRuns),
		"unknown_landings": strconv.Itoa(p.UnknownLandings),
		"from":             p.From.UTC().Format(time.RFC3339),
		"until":            p.Until.UTC().Format(time.RFC3339),
		"report_dir":       p.ReportDir(),
		"tools_dir":        ToolsDirRel,
	})
	if err != nil {
		return audittask.Task{}, fmt.Errorf("retro: %w", err)
	}
	return audittask.Task{
		Slug:  p.Slug,
		Title: fmt.Sprintf("Retro of %d landed runs up to %s", len(p.Runs), p.Until.UTC().Format(time.RFC3339)),
		Brief: "Audit the runs from their records and transcripts, and propose fixes, most severe first",
		Body:  body,
	}, nil
}
