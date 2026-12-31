// landed.go implements the `report landed` verb.
// It lists the archived runs with the kept records each holds, and extracts one run's kept records into a directory.

package reportcli

import (
	"fmt"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reportengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/spf13/cobra"
)

// The states a listed run reports.
const (
	landedStateIndexed   = "indexed"
	landedStateDerived   = "derived"
	landedStateNotLanded = "not landed"
)

// landedLine is one run of the landed listing.
// Row is the full index row and is set only when the verb is given a slug.
type landedLine struct {
	Slug          string            `json:"slug"`
	Tag           string            `json:"tag"`
	TipTime       string            `json:"tip_time"`
	State         string            `json:"state"`
	LandingTime   string            `json:"landing_time,omitempty"`
	LandingCommit string            `json:"landing_commit,omitempty"`
	Reason        string            `json:"reason,omitempty"`
	KeptRecords   []string          `json:"kept_records"`
	Row           *shedrun.IndexRow `json:"row,omitempty"`
}

// landedLineOf renders run as a listing line, with its full index row when withRow is set.
func landedLineOf(run reportengine.LandedRun, withRow bool) landedLine {
	line := landedLine{
		Slug:        run.Slug,
		Tag:         run.Tag,
		TipTime:     run.TagTime.Format(time.RFC3339),
		Reason:      run.Reason,
		KeptRecords: run.KeptRecords,
	}
	if line.KeptRecords == nil {
		line.KeptRecords = []string{}
	}
	switch {
	case run.Row != nil:
		line.State = landedStateIndexed
		line.LandingTime, line.LandingCommit = run.Row.LandingTime, run.Row.LandingCommit
		if line.Reason == "" {
			line.Reason = run.Row.NoLanding
		}
		if withRow {
			line.Row = run.Row
		}
	case run.Derived:
		line.State = landedStateDerived
		line.LandingCommit = run.Commit
		if !run.Landed.IsZero() {
			line.LandingTime = run.Landed.Format(time.RFC3339)
		}
	default:
		line.State = landedStateNotLanded
	}
	return line
}

// landedCommand returns the `report landed` verb.
func landedCommand() *cobra.Command {
	var slug, tag, extract, since string
	cmd := &cobra.Command{
		Use:         "landed",
		Short:       "list the archived runs with their kept records, and extract one run's kept records into a directory",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to look into how an earlier run was decided, planned and reviewed.

landed lists the archived runs of the hub's records repository whose tag's time
is on or after --since, a run with an index row first and then newest tag first.
Without --since it lists the last seven days, or with --slug every run of the
slug. A line shows the slug, the tag, the
tag's time, the landing time and commit from the index row or its reason, and
which kept records the run holds. A tag with no row whose history ended
Finalize as Done is marked derived, and any other is marked not landed.

  --extract <dir>     with --slug, write the first run, or the --tag run, into
                      <dir>: its decision record, plan, reviews, landing, drift
                      and kept records at their _lym-relative paths

An extract refuses a directory that is not new or empty, a symlink, the current
directory or one that holds it. It reads the archive tags the records repository
or its origin holds, fetching the commits only origin holds, and writes files
only under <dir> and its .extract sibling.

It runs from the hub's prime worktree only.

Example:
  lym report landed --slug my-task --extract /tmp/my-task-records`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}

			if slug == "" && (extract != "" || tag != "") {
				return fail(fmt.Errorf("report: --extract and --tag need a slug: pass --slug <slug>"))
			}
			options, err := parseLandedOptions(slug, since, time.Now().UTC())
			if err != nil {
				return fail(err)
			}
			location, err := resolvePrime(ctx, "landed")
			if err != nil {
				return fail(err)
			}
			geometry, err := PrimeGeometry(location)
			if err != nil {
				return fail(err)
			}
			sources, err := reportengine.Open(geometry)
			if err != nil {
				return fail(err)
			}
			runs, err := reportengine.ListLanded(sources, options)
			if err != nil {
				return fail(err)
			}

			if slug == "" {
				clihelp.SetExit(ctx, output.Ok(out, map[string]any{"since": options.Since, "runs": landedLines(runs, false)}))
				return nil
			}
			chosen, err := runsOfSlug(runs, slug, tag)
			if err != nil {
				return fail(err)
			}
			if extract == "" {
				clihelp.SetExit(ctx, output.Ok(out, map[string]any{"runs": landedLines(chosen, true)}))
				return nil
			}

			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				return fail(err)
			}
			tree := fabricengine.NewAnchoredRecords(geometry.RecordsRepo, geometry.RecordsAnchor)
			result, err := reportengine.ExtractLanded(tree, chosen[0], extract, cwd)
			if err != nil {
				return fail(err)
			}
			written, skipped := result.Written, result.Skipped
			if written == nil {
				written = []string{}
			}
			if skipped == nil {
				skipped = []string{}
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{
				"run":     landedLineOf(chosen[0], true),
				"extract": extract,
				"written": written,
				"skipped": skipped,
			}))
			return nil
		},
	}
	cmd.Flags().StringVar(&slug, "slug", "", "list the runs of this slug with their full index rows")
	cmd.Flags().StringVar(&tag, "tag", "", "with --slug, the one archive tag of the slug to list or extract")
	cmd.Flags().StringVar(&extract, "extract", "", "with --slug, the directory to write the run's records into")
	cmd.Flags().StringVar(&since, "since", "", "UTC date (YYYY-MM-DD) before which a run is left out (default: seven days ago, or none with --slug)")
	return cmd
}

// parseLandedOptions returns the listing's limits for the flags slug and since.
// An empty since opens the listing seven days before now's UTC date, or lists every run of slug when that is set.
func parseLandedOptions(slug, since string, now time.Time) (reportengine.LandedOptions, error) {
	if slug != "" && since == "" {
		return reportengine.LandedOptions{Slug: slug}, nil
	}
	windowed, err := parseCostOptions(since, formatJSON, now)
	if err != nil {
		return reportengine.LandedOptions{}, err
	}
	return reportengine.LandedOptions{Slug: slug, Since: windowed.Since}, nil
}

// landedLines renders every run as a listing line.
func landedLines(runs []reportengine.LandedRun, withRow bool) []landedLine {
	lines := make([]landedLine, len(runs))
	for i, run := range runs {
		lines[i] = landedLineOf(run, withRow)
	}
	return lines
}

// runsOfSlug returns the runs of slug in listing order, or only the run of tag when tag is not empty.
func runsOfSlug(runs []reportengine.LandedRun, slug, tag string) ([]reportengine.LandedRun, error) {
	var ofSlug []reportengine.LandedRun
	for _, run := range runs {
		if run.Slug == slug {
			ofSlug = append(ofSlug, run)
		}
	}
	if len(ofSlug) == 0 {
		return nil, fmt.Errorf("report: the slug %q has no archive tag in the listing: `lym report landed --since <YYYY-MM-DD>` lists the slugs with one from that date on", slug)
	}
	if tag == "" {
		return ofSlug, nil
	}
	for _, run := range ofSlug {
		if run.Tag == tag {
			return []reportengine.LandedRun{run}, nil
		}
	}
	tags := make([]string, len(ofSlug))
	for i, run := range ofSlug {
		tags[i] = run.Tag
	}
	return nil, fmt.Errorf("report: --tag %q is not among the listed archive tags of the slug %q (%s): `lym report landed --slug %s` lists every tag of the slug", tag, slug, strings.Join(tags, ", "), slug)
}
