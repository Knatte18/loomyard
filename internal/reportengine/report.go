// report.go holds the report's options and result types, and Compute, which builds a report from one source snapshot.

package reportengine

import "time"

// Options sets the run window and the freshness span of a report.
type Options struct {
	// Since is the UTC date before which a finished run is left out.
	Since time.Time

	// FreshDays is how many days a fix may trail the landing it repairs and still count as repairing fresh code.
	FreshDays int

	// HaltChaseMin is the minutes of beam.halt_chase_min: an orch-settled stop that took longer counts as over chase.
	// Zero counts no stop as slow.
	HaltChaseMin int

	// joinOnly leaves every landing's freshness unjudged, so no landing is blamed.
	// It also leaves each run's own records unread past its seed and status.
	// Every mapped landing keeps the kind of no labels,
	// and the board is read only until each time-join window that holds an unclaimed commit has found its close.
	// It serves a caller that reads only which commit landed each run.
	joinOnly bool

	// joinSlug, when set, is the one slug whose landings the caller reads.
	// The time join then maps another slug's window only when it may claim a commit one of that slug's windows claims,
	// so that bound changes none of that slug's landings over its span, and other slugs' landings may be left unmapped.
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
}

// Finding is a record that could not be read: the run's tag, the tree-relative file and the error.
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

	// OrchSettles tallies, per stop class sorted by class, the stops handed back to the orch that a later entry moved on.
	OrchSettles []OrchSettle `json:"orch_settles"`

	// Absent counts, per source, the selected runs lacking it.
	Absent   map[string]int `json:"absent"`
	Findings []Finding      `json:"findings"`

	// inputs holds the data that run selection hands the landing join.
	inputs landingInputs
}

// Compute selects the finished runs of src and reads each run's sources.
// Under Options.joinOnly it reads no run's sources past its seed and status.
// An unreadable record is recorded as a finding, never returned as an error.
// An error means a failed read of the repositories themselves.
func Compute(src Sources, opts Options) (Report, error) {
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
	report.Absent = absentCounts(report.Runs)
	return report, nil
}
