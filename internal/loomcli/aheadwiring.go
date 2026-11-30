// aheadwiring.go builds the Ahead-Check row's deps for a worktree.
// The deps read the run's dependencies from the board and a dependency's snapshot through fabric.
// They also write the board's plan-ahead mark.

package loomcli

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// aheadCheckDeps returns the Ahead-Check row's deps for the worktree at l.
// Building it opens nothing: the board and fabric are read on each call.
func aheadCheckDeps(l *lymcwd.Location) loomshed.AheadCheckDeps {
	return loomshed.AheadCheckDeps{
		RecordPath:     loomengine.PlanAheadRecordPath(l),
		RecordLockPath: loomengine.PlanAheadRecordLockPath(l),
		SnapshotsDir:   loomengine.AheadSnapshotsDir(l),
		VerdictPath:    loomengine.AheadVerdictPath(l),
		Dependencies:   func() ([]loomshed.AheadDependency, error) { return aheadDependencies(l) },
		Snapshot:       func(slug string) (loomshed.AheadSnapshot, error) { return aheadSnapshot(l, slug) },
		SetAheadOf: func(slugs []string) error {
			board, err := boardengine.OpenHub(l.HubPath)
			if err != nil {
				return fmt.Errorf("open the board: %w", err)
			}
			return board.SetAheadOf(seedSlug(l.WorktreeName), slugs)
		},
	}
}

// aheadDependencies returns the dependencies of the board entry of the run at l, in the entry's order.
// A dependency the board no longer counts as pending has landed; any other is judged by countsAsPlanned.
// A run with no board entry has no dependencies.
func aheadDependencies(l *lymcwd.Location) ([]loomshed.AheadDependency, error) {
	board, err := boardengine.OpenHub(l.HubPath)
	if err != nil {
		return nil, fmt.Errorf("open the board: %w", err)
	}
	entries, err := board.ListTasksFull()
	if err != nil {
		return nil, fmt.Errorf("list the board: %w", err)
	}
	bySlug := make(map[string]boardengine.Task, len(entries))
	for _, entry := range entries {
		bySlug[entry.Slug] = entry
	}
	own, found := bySlug[seedSlug(l.WorktreeName)]
	if !found {
		return nil, nil
	}
	pending := boardengine.NewDependencies(entries).Pending(own)
	dependencies := make([]loomshed.AheadDependency, 0, len(own.DependsOn))
	for _, slug := range own.DependsOn {
		if !slices.Contains(pending, slug) {
			dependencies = append(dependencies, loomshed.AheadDependency{Slug: slug, Landed: true})
			continue
		}
		planned, err := countsAsPlanned(bySlug[slug], board.RecipeOf(bySlug[slug]))
		if err != nil {
			return nil, fmt.Errorf("judge the dependency %q: %w", slug, err)
		}
		dependencies = append(dependencies, loomshed.AheadDependency{Slug: slug, Planned: planned})
	}
	return dependencies, nil
}

// countsAsPlanned reports whether dependency's run stands past its plan's approval with no plan-ahead mark of its own.
// Its status must name a row that recipe, the one the entry runs, reaches from the plan's approval,
// and its entry must carry no ahead_of.
func countsAsPlanned(dependency boardengine.Task, recipe string) (bool, error) {
	if dependency.Kind != boardengine.KindTask || len(dependency.AheadOf) > 0 {
		return false, nil
	}
	producer, ok := boardengine.RunStatusProducer(dependency.Status)
	if !ok {
		return false, nil
	}
	return loomrecipe.PastPlanApproval(recipe, producer)
}

// aheadSnapshot reads the decision record and the top-level plan files of slug's records branch through fabric.
// It reads the local tip while slug's pair stands here and origin's otherwise;
// a tip it cannot read is an error wrapping loomshed.ErrAheadSnapshotUnreadable.
func aheadSnapshot(l *lymcwd.Location, slug string) (loomshed.AheadSnapshot, error) {
	cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(l))
	if err != nil {
		return loomshed.AheadSnapshot{}, fmt.Errorf("load the fabric config: %w", err)
	}
	recordRel := filepath.ToSlash(loomengine.DiscussionDecisionRecordRel())
	planRel := planparser.PlanDirRel()
	read, err := fabricengine.NewTopology(cfg).PairRecordsSnapshot(l, slug, []string{recordRel}, []string{planRel})
	if errors.Is(err, fabricengine.ErrRecordsTipUnreadable) {
		return loomshed.AheadSnapshot{}, fmt.Errorf("%w: %w", loomshed.ErrAheadSnapshotUnreadable, err)
	}
	if err != nil {
		return loomshed.AheadSnapshot{}, err
	}
	plan := map[string][]byte{}
	for rel, data := range read.Files {
		if name, inPlan := strings.CutPrefix(rel, planRel+"/"); inPlan && !strings.Contains(name, "/") {
			plan[name] = data
		}
	}
	return loomshed.AheadSnapshot{Tip: read.Tip, Record: read.Files[recordRel], Plan: plan}, nil
}
