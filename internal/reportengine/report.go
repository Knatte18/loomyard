// report.go holds the report's options and result types, and Compute, which builds a report from one source snapshot.

package reportengine

import "time"

// Options sets the run window and the freshness span of a report.
type Options struct {
	// Since is the UTC date before which a finished run is left out.
	Since time.Time

	// FreshDays is how many days a fix may trail the landing it repairs and still count as repairing fresh code.
	FreshDays int

	// SkipFreshness leaves every landing's freshness unjudged, which spares the blame of each fix.
	SkipFreshness bool

	// HaltChaseMin is the minutes beyond which an orch-settled stop counts as over chase.
	// Zero counts no stop as slow.
	HaltChaseMin int

	// By is the version the report also groups its runs by, GroupByEngineVersion or GroupByLymBuild, empty for none.
	By string

	// joinOnly leaves every landing's freshness unjudged, so no landing is blamed.
	// It also leaves each run's own records unread past its seed, status and index row.
	// Every mapped landing keeps the kind of no labels,
	// and the board is read only until each time-join window that holds an unclaimed commit has closed.
	// It is for learning only which commit landed each run.
	joinOnly bool

	// joinSlug, when set, is the one slug whose landings are read.
	// Another slug's window is mapped only when it may claim a commit that one of this slug's windows claims.
	// That bound changes none of this slug's landings over its span;
	// other slugs' landings may be left unmapped.
	joinSlug string
}

// Selection records which branches, tips and window a report was computed over.
type Selection struct {
	ParentBranch  string    `json:"parent_branch"`
	RecordsBranch string    `json:"records_branch"`
	BoardBranch   string    `json:"board_branch"`
	ParentTip     string    `json:"parent_tip"`
	RecordsTip    string    `json:"records_tip"`
	BoardTip      string    `json:"board_tip"`
	Since         time.Time `json:"since"`
	FreshDays     int       `json:"fresh_days"`
	By            string    `json:"by,omitempty"`
}

// Finding is one record that could not be read, identified by its run's tag and anchor-relative file, with the error.
type Finding struct {
	Tag   string `json:"tag"`
	File  string `json:"file"`
	Error string `json:"error"`
}

// Report holds the runs, partial runs, landings and weeks of one report, with the selection they came from.
// A figure for a source a run or week lacks is absent, never zero.
type Report struct {
	Selection Selection    `json:"selection"`
	Runs      []RunRow     `json:"runs"`
	Partial   []PartialRun `json:"partial"`
	Landings  []Landing    `json:"landings"`
	Weeks     []Week       `json:"weeks"`

	// Versions holds the runs grouped by version, in the order the versions first ran, and is nil without Options.By.
	Versions []VersionGroup `json:"versions,omitempty"`

	// OrchSettles tallies, per stop class sorted by class, the stops handed back to the orch that a later entry moved on.
	OrchSettles []OrchSettle `json:"orch_settles"`

	// Absent counts, per source, the selected runs lacking it.
	Absent   map[string]int `json:"absent"`
	Findings []Finding      `json:"findings"`

	// inputs holds the data the landing join reads.
	inputs landingInputs
}

// Compute returns a report of the finished runs of src, with each run's sources read.
// Under Options.joinOnly it reads no run's sources past its seed, status and index row.
// A record that does not decode is listed in Findings, not returned as an error.
// A failed read of the repositories themselves is returned as the error.
func Compute(src Sources, opts Options) (Report, error) {
	defer src.keepReads()
	report := Report{
		Selection: Selection{
			ParentBranch:  src.ParentBranch,
			RecordsBranch: src.RecordsBranch,
			BoardBranch:   src.BoardBranch,
			ParentTip:     src.ParentTip,
			RecordsTip:    src.RecordsTip,
			BoardTip:      src.BoardTip,
			Since:         opts.Since,
			FreshDays:     opts.FreshDays,
			By:            opts.By,
		},
		Runs:     []RunRow{},
		Partial:  []PartialRun{},
		Landings: []Landing{},
		Findings: []Finding{},

		OrchSettles: []OrchSettle{},
	}
	var batten *battenIndex
	if !opts.joinOnly {
		var err error
		if batten, err = newBattenIndex(src, landingWalkStart(opts)); err != nil {
			return Report{}, err
		}
	}
	if err := selectRuns(src, opts, &report, batten); err != nil {
		return Report{}, err
	}
	markAbsentSegments(report.Runs)
	if err := readLandings(src, opts, &report); err != nil {
		return Report{}, err
	}
	report.OrchSettles = computeOrchSettles(report.Runs, opts.HaltChaseMin)
	report.Weeks = computeWeeks(report)
	if opts.By != "" {
		if err := readRunVersions(src, opts.By, &report); err != nil {
			return Report{}, err
		}
		report.Versions = computeVersions(report)
	}
	report.Absent = absentCounts(report.Runs)
	return report, nil
}
