// goalevaluation.go has the board file the evaluation an approved goal is due, and tells the orch what it settled.
// It covers the projects whose member tasks this dobby starts.

package dobbyengine

import (
	"context"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/boardengine"
)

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
// What fails is tried again on the next tick, and logged once per episode.
func (d *daemon) tellEvaluations(ctx context.Context, tasks []TaskView) {
	for _, project := range d.evaluatedHere(tasks) {
		if project.Round.Latest == "" {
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
	if d.deps.FileEvaluation == nil {
		return
	}
	for _, project := range d.evaluatedHere(tasks) {
		if !project.Round.Due {
			continue
		}
		key := project.Slug + "|evaluation-filed"
		filed, err := d.deps.FileEvaluation(project.Slug, now)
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
