// goalevaluation.go has the board file the evaluation an approved goal is due, and tells the orch what it settled.
// It covers the projects whose member tasks this dobby starts.

package dobbyengine

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/pauserecord"
)

// GoalDeps are the seams through which the dobby works on the approved goals of the projects whose tasks it starts.
type GoalDeps struct {
	// FileEvaluation has the board file the evaluation of the goal of the project slug, "" when none is due.
	// Nil files none.
	FileEvaluation func(slug string, now time.Time) (filed string, err error)
	// RecordIdle has the board record whether nothing can work towards the goal of the project slug at now.
	// sleeps are the machine sleeps known.
	// Nil records none.
	RecordIdle func(slug string, now time.Time, idle bool, sleeps []pauserecord.Interval) error
	// ProjectOf reads the nearest project above run whose approved goal stands, "" when it is under none.
	// Nil reads none.
	ProjectOf func(run string) (project string, err error)
	// ParentMoved reads whether the parent branch of the beam slug holds work the beam does not.
	// Nil reads none, and no goal that waits for its parent branch is then settled.
	ParentMoved func(slug string) (bool, error)
	// RecordParentIn has the board record that the parent branch was in the project slug's branch at evaluation.
	RecordParentIn func(slug, evaluation string) error
	// RestartOrch starts the orch of the dobby's own worktree anew.
	// Nil starts none.
	RestartOrch func() error
}

// goalMemory is what the dobby keeps in memory only for the goals it works on.
type goalMemory struct {
	// limitedRuns holds the runs whose agents the last probe tick found waiting for a usage limit.
	limitedRuns map[string]bool
}

// evaluatedHere returns the projects of tasks with a standing approved goal whose member tasks this dobby starts.
// A project another machine owns is left out.
func (d *daemon) evaluatedHere(tasks []TaskView) []TaskView {
	var projects []TaskView
	for _, task := range tasks {
		if task.Kind == boardengine.KindProject && task.GoalStands && task.GoalBeam == d.geom.Slug && !task.OwnedElsewhere {
			projects = append(projects, task)
		}
	}
	return projects
}

// tellEvaluations tells the orch once what the latest evaluation of each goal settled.
// Where only the parent branch keeps the goal from being reached, the result waits to learn whether that branch moved.
// What fails is tried again on the next tick, and logged once per episode.
func (d *daemon) tellEvaluations(ctx context.Context, tasks []TaskView) {
	for _, project := range d.evaluatedHere(tasks) {
		if project.Round.Latest == "" || project.Round.ParentDue {
			continue
		}
		key := project.Slug + "|evaluation-told"
		if err := d.tellEvaluation(ctx, project); err != nil {
			d.waitFailures.Fail(key, "dobbyengine: an evaluation's result was not told; the next tick tries again", "project", project.Slug, "error", err)
			continue
		}
		d.waitFailures.Recover(key, "dobbyengine: the evaluation's result is told", "project", project.Slug)
	}
}

// tellEvaluation tells the orch what the latest evaluation of project's goal settled, unless it was told.
func (d *daemon) tellEvaluation(ctx context.Context, project TaskView) error {
	current, _, err := ReadState(d.geom.StatePath)
	if err != nil {
		return fmt.Errorf("read the state record: %w", err)
	}
	answers := project.Round.Latest + " " + project.Round.AnsweredAt.UTC().Format(time.RFC3339)
	if current.EvaluationsTold[project.Slug] == answers {
		return nil
	}
	line := fmt.Sprintf("the evaluation %s of project %s is in: %s; `lym board goal %s` shows the answers, and `lym board policy goal` what you do on them",
		project.Round.Latest, project.Slug, project.Round.Result, project.Slug)
	if err := d.deps.Notice(ctx, line); err != nil {
		return err
	}
	return UpdateState(d.geom.StatePath, func(s *State) error {
		if s.EvaluationsTold == nil {
			s.EvaluationsTold = map[string]string{}
		}
		s.EvaluationsTold[project.Slug] = answers
		return nil
	})
}

// fileEvaluations has the board file and release the evaluation of each goal that is due one, at every autonomy level.
// It logs one dobby line for each task filed.
// What fails is tried again on the next tick, and logged once per episode.
func (d *daemon) fileEvaluations(now time.Time, tasks []TaskView) {
	if d.deps.Goals.FileEvaluation == nil {
		return
	}
	for _, project := range d.evaluatedHere(tasks) {
		if !project.Round.Due {
			continue
		}
		key := project.Slug + "|evaluation-filed"
		filed, err := d.deps.Goals.FileEvaluation(project.Slug, now)
		if err != nil {
			d.waitFailures.Fail(key, "dobbyengine: the evaluation of a goal was not filed; the next tick tries again", "project", project.Slug, "error", err)
			continue
		}
		d.waitFailures.Recover(key, "dobbyengine: the evaluation of the goal is filed", "project", project.Slug)
		if filed != "" {
			d.logLine(now, "evaluation "+filed+" filed")
		}
	}
}
