// Package hindsightengine plans a hindsight: the board task that audits what a hub did in one stretch of time.
//
// A hindsight is one darn task.
// Its writer computes the figures of the stretch, reads what they point at and writes a report of proposals.
// The task's slug and the report's directory share one name, the slug prefix and the UTC end of the stretch.
package hindsightengine

import (
	"fmt"
	"path"
	"time"

	"github.com/Knatte18/loomyard/internal/audittask"
	"github.com/Knatte18/loomyard/internal/reportengine"
)

const (
	// ReportDirRel is the worktree-relative directory holding one report directory per hindsight, named by its slug.
	ReportDirRel = "docs/research/hindsight"

	// SlugPrefix opens the slug of every hindsight task; the UTC end of its stretch follows it.
	SlugPrefix = "hindsight-"

	// StencilName names the stencil the task's body renders from.
	StencilName = "hindsight-template-task"

	// indexSection is the section of the research index that lists the hindsight reports.
	indexSection = "hindsight"
)

// Slug returns the slug of the hindsight over stretch.
func Slug(stretch reportengine.Interval) string {
	return audittask.Slug(SlugPrefix, stretch.To)
}

// ReportDir returns the worktree-relative directory the report of the hindsight over stretch goes in.
func ReportDir(stretch reportengine.Interval) string {
	return path.Join(ReportDirRel, Slug(stretch))
}

// Task returns the task of the hindsight over stretch, its body rendered from the hindsight stencil under stencilsDir.
func Task(stretch reportengine.Interval, stencilsDir string) (audittask.Task, error) {
	from, until := stretch.From.UTC().Format(time.RFC3339), stretch.To.UTC().Format(time.RFC3339)
	body, err := audittask.Body(stencilsDir, StencilName, indexSection, audittask.ReadCap, map[string]string{
		"from":       from,
		"until":      until,
		"report_dir": ReportDir(stretch),
	})
	if err != nil {
		return audittask.Task{}, fmt.Errorf("hindsight: %w", err)
	}
	return audittask.Task{
		Slug:  Slug(stretch),
		Title: fmt.Sprintf("Hindsight from %s to %s", from, until),
		Brief: "Audit what the hub did in the stretch, in and between its runs, and propose fixes, most severe first",
		Body:  body,
	}, nil
}
