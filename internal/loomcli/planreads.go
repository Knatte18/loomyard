// planreads.go holds the readers of a run's live plan that the loom verbs and the landing are handed as seams.

package loomcli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/runplan"
)

// planApprovedReader returns the seam that reports whether the plan of the worktree anchored at anchorPath is approved.
// An absent overview answers false.
func planApprovedReader(anchorPath string) func() (bool, error) {
	return func() (bool, error) {
		if _, err := os.Stat(planparser.PlanOverview(anchorPath)); errors.Is(err, fs.ErrNotExist) {
			return false, nil
		} else if err != nil {
			return false, err
		}
		// Only the approval is read, which no plan language changes.
		plan, err := planparser.ParsePlan(langtable.HubWithLanguages, planparser.PlanDir(anchorPath))
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			return false, err
		}
		if err != nil {
			return false, fmt.Errorf("%w: %s", errPlanUnparsed, err)
		}
		return plan.Approved, nil
	}
}

// planCreateTargetsReader returns the seam that lists the Create targets of the plan of the worktree at location.
// An absent overview answers found false.
func planCreateTargetsReader(location *lymcwd.Location) func() ([]runplan.CreateTarget, bool, error) {
	return func() ([]runplan.CreateTarget, bool, error) {
		if _, err := os.Stat(planparser.PlanOverview(location.AnchorPath())); errors.Is(err, fs.ErrNotExist) {
			return nil, false, nil
		} else if err != nil {
			return nil, false, err
		}
		planDefault, err := hubgeom.PlanDefault(location)
		if err != nil {
			return nil, false, err
		}
		plan, err := planparser.ParsePlan(planDefault, planparser.PlanDir(location.AnchorPath()))
		var pathErr *fs.PathError
		if errors.As(err, &pathErr) {
			return nil, false, err
		}
		if err != nil {
			return nil, false, fmt.Errorf("%w: %s", errPlanUnparsed, err)
		}
		return runplan.CreateTargets(plan), true, nil
	}
}

// fixerTestFileMatcher returns the test-file predicate of the fixer's kind cap.
// A recipe with no Plan-Write row has no plan and so no language, and the predicate matches a test file of any row.
// On a recipe with one, it judges a source file by its own row and any other by the live plan's, read at call time.
// planDefault says which language a plan that names none is of.
// A plan that does not parse counts every file a test file, so the cap then over-covers.
func fixerTestFileMatcher(recipe string, planDefault langtable.PlanDefault, planDir string) func(path string) bool {
	if !recipeHasEngine(recipe, planWriteEngine) {
		return langtable.Shipped().IsAnyTestFile
	}
	return func(path string) bool {
		plan, err := planparser.ParsePlan(planDefault, planDir)
		return err != nil || plan.IsTestFile(path)
	}
}
