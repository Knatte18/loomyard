// goalinterview.go wires a Discussion that is the interview a goal project starts with.
// It reads whether the run is one, finds the project it is held for and fills the lead's prompt with the interview.

package loomcli

import (
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/seatengine"
)

// goalInterviewSeam returns the seam that reports whether the run's Discussion is a goal interview.
// The seam reads the setting through setting on each call.
func goalInterviewSeam(setting func(module, key string) (any, error)) func() (bool, error) {
	return func() (bool, error) {
		name := loomengine.FullKeyName(loomengine.DiscussionGoalInterviewKey)
		value, err := setting(loomengine.MotifModule, loomengine.DiscussionGoalInterviewKey)
		if err != nil {
			return false, fmt.Errorf("read the %s setting: %w", name, err)
		}
		on, isBool := value.(bool)
		if !isBool {
			return false, fmt.Errorf("setting %s holds %v, want true or false; way forward: set %s to one of them in motif.yaml, or in the task's run_settings", name, value, name)
		}
		return on, nil
	}
}

// goalProject returns the project the goal interview at location is held for: the one its task stands in.
func goalProject(location *lymcwd.Location) (boardengine.Task, error) {
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(location.HubPath))
	if err != nil {
		return boardengine.Task{}, fmt.Errorf("read the project of the goal interview: %w", err)
	}
	bySlug := make(map[string]boardengine.Task, len(tasks))
	for _, task := range tasks {
		bySlug[task.Slug] = task
	}
	slug := seedSlug(location.WorktreeName)
	project, found := bySlug[bySlug[slug].Project]
	if !found {
		return boardengine.Task{}, fmt.Errorf("task %q runs a goal interview (%s) and stands in no project; way forward: set the task's project with `lym board upsert '{\"slug\":%q,\"project\":\"<project-slug>\"}'`, then run `lym loom start` again",
			slug, loomengine.FullKeyName(loomengine.DiscussionGoalInterviewKey), slug)
	}
	return project, nil
}

// withDiscussionDirectives fills table's optional directives for the run at location:
// the project records that bind it, and the goal interview when goalInterview is set.
// It reads the board and the records at call time.
func withDiscussionDirectives(table seatengine.Table, location *lymcwd.Location, stencilsDir string, goalInterview bool) (seatengine.Table, error) {
	table, err := withProjectDirective(table, location, stencilsDir)
	if err != nil || !goalInterview {
		return table, err
	}
	project, err := goalProject(location)
	if err != nil {
		return seatengine.Table{}, err
	}
	if !project.GoalApproved.IsZero() {
		return seatengine.Table{}, fmt.Errorf("project %q has had an approved goal since %s, so no interview can set another; way forward: the operator withdraws that approval with `lym board approve-goal --withdraw %s` in a shell outside any lym session, then run `lym loom start` again",
			project.Slug, project.GoalApproved.Format(time.RFC3339), project.Slug)
	}
	directive, err := loomengine.GoalInterviewDirective(stencilsDir, project.Slug)
	if err != nil {
		return seatengine.Table{}, err
	}
	table.Values[loomengine.GoalDirectiveMarker] = directive
	return table, nil
}
