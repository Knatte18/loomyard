// versions.go names the versions a run's sessions ran on and groups a convergence report's runs by them.

package reportengine

import (
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/shedrun"
)

// The versions a report can group runs by.
const (
	// GroupByEngineVersion groups by the version of the engine's program, such as Claude Code's.
	GroupByEngineVersion = "engine-version"
	// GroupByLymBuild groups by the lym build that recorded the sessions.
	GroupByLymBuild = "lym-build"
)

// VersionUnknown is the version of a run none of whose sessions' records names one.
const VersionUnknown = "unknown"

// versionSeparator joins the versions of a run whose sessions ran on several.
const versionSeparator = " + "

// VersionGroup is the figures of the runs of one version and of the landings those runs made.
type VersionGroup struct {
	Version string `json:"version"`
	Figures
}

// runVersion returns the version that the sessions of one run ran on, of the kind by names.
// An engine's version is led by the engine's name.
// Several versions are sorted and joined, and a session that names none adds nothing.
func runVersion(sessions []shedrun.SessionUsageRecord, by string) string {
	var versions []string
	for _, session := range sessions {
		switch {
		case by == GroupByLymBuild && session.LymBuild != "":
			versions = append(versions, session.LymBuild)
		case by == GroupByEngineVersion && session.EngineVersion != "":
			versions = append(versions, session.Engine+" "+session.EngineVersion)
		}
	}
	if len(versions) == 0 {
		return VersionUnknown
	}
	slices.Sort(versions)
	return strings.Join(slices.Compact(versions), versionSeparator)
}

// readRunVersions sets the version of each run of report from the usage records at the run's tag.
// A usage directory that does not decode gives a finding and the unknown version.
func readRunVersions(src Sources, by string, report *Report) error {
	for i := range report.Runs {
		run := &report.Runs[i]
		files, err := readUsageFiles(src.Records, gitrepo.TagRef{Name: run.Tag, Commit: run.Commit})
		if err != nil {
			return err
		}
		usage, err := shedrun.ParseRunUsage(files)
		if err != nil {
			report.Findings = append(report.Findings, Finding{Tag: run.Tag, File: usageDirectory(), Error: err.Error()})
		}
		run.Version = runVersion(usage.Sessions, by)
	}
	return nil
}

// computeVersions returns one VersionGroup per version the runs of report ran on, in the order the versions first ran.
// A landing counts with the run that made it.
// A landing of no run of report, and one elsewhere, enters no group.
func computeVersions(report Report) []VersionGroup {
	runs := slices.Clone(report.Runs)
	slices.SortStableFunc(runs, func(a, b RunRow) int { return a.Committed.Compare(b.Committed) })
	var order []string
	runsOf := map[string][]RunRow{}
	versionOf := map[string]string{}
	for _, run := range runs {
		if runsOf[run.Version] == nil {
			order = append(order, run.Version)
		}
		runsOf[run.Version] = append(runsOf[run.Version], run)
		versionOf[run.Tag] = run.Version
	}
	landingsOf := map[string][]Landing{}
	for _, landing := range report.Landings {
		if version, selected := versionOf[landing.Tag]; selected && !landing.Elsewhere {
			landingsOf[version] = append(landingsOf[version], landing)
		}
	}
	groups := make([]VersionGroup, 0, len(order))
	for _, version := range order {
		groups = append(groups, VersionGroup{Version: version, Figures: computeFigures(runsOf[version], landingsOf[version])})
	}
	return groups
}
