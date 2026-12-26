// startgoal.go implements `lym beam start-goal`, which makes a project with an approved goal ready to run by itself.
// The project becomes a self-driven beam with a dobby, an orch and auto on for that beam alone.
// Each step is skipped when its result stands, so a run that stopped halfway is finished by the next one.

package beamcli

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/selfexec"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/stopclass"
)

const (
	// startGoalVerb is the command line of `lym beam start-goal` without its slug.
	startGoalVerb = "lym beam start-goal"
	// startGoalWhy is the reason the verb's config write records in the hub's event record.
	startGoalWhy = "the operator approved the goal of the beam's project"
)

// startGoalDeps holds the seam of every step of `lym beam start-goal`.
// Strand is the calling session's strand name, empty for the operator's shell.
// Project reads the board entry of a slug.
// Marked reports whether the slug's pair is on this machine and was brought up as a beam.
// SetOff reports whether a marked beam has auto off by its own level, or by an inherited one once its goal was worked.
// TurnAutoOn gives a marked beam auto on as its own level.
// RecordGoalWork records that the work under the goal of a marked beam goes on.
// BringUp starts the dobby and the orch of a marked beam, and leaves those that are live.
type startGoalDeps struct {
	Create         createDeps
	Strand         string
	Now            func() time.Time
	Project        func(slug string) (boardengine.Task, error)
	Marked         func(slug string) (bool, error)
	SetOff         func(slug string) (bool, error)
	TurnAutoOn     func(slug string) error
	RecordGoalWork func(slug string) error
	BringUp        func(slug string) error
}

// startGoalResult is the verb's envelope: what the create steps did, and whether auto is on with the dobby and orch up.
type startGoalResult struct {
	createResult
	// EndPullRequest reports that the beam lands through a pull request the operator approves.
	EndPullRequest bool `json:"end_pull_request"`
	// AutoOn and BroughtUp are false while the beam's run has yet to bring the beam up, which does both.
	AutoOn    bool `json:"auto_on"`
	BroughtUp bool `json:"brought_up"`
}

// startGoal makes the project slug, whose goal the operator has approved, a self-driven beam with auto on.
// A non-empty anchor is the directory the beam's pair takes as its anchor, and an empty one keeps its parent's.
// A refusal of the project or of its goal changes nothing.
func startGoal(deps startGoalDeps, slug, anchor string) (startGoalResult, error) {
	result := startGoalResult{createResult: createResult{Slug: slug, Worktree: deps.Create.WorktreePath(slug)}}
	owners, here, err := judgeCreate(deps.Create, slug)
	if err != nil {
		return result, err
	}
	project, err := deps.Project(slug)
	if err != nil {
		return result, fmt.Errorf("%s: read the project %s: %w", startGoalVerb, slug, err)
	}
	if err := judgeGoal(project, deps.Now()); err != nil {
		return result, err
	}
	if err := refuseAgentOverSetOff(deps, slug); err != nil {
		return result, err
	}
	result.EndPullRequest = project.EndPullRequest

	if err := createSteps(deps.Create, owners, here, slug, anchor, &result.createResult); err != nil {
		return result, err
	}
	rerun := fmt.Sprintf("way forward: fix the cause it names, then run `%s %s` again", startGoalVerb, slug)
	// The mark is read after the board write, and a run reads the board again once it has marked the pair.
	marked, err := deps.Marked(slug)
	if err != nil {
		return result, fmt.Errorf("%s: read whether %s is brought up as a beam: %w; %s", startGoalVerb, slug, err, rerun)
	}
	if !marked {
		result.WayForward, err = unmarkedNextStep(deps, slug, result.RunLive)
		if err != nil {
			return result, fmt.Errorf("%s: read the pawl run of %s: %w; %s", startGoalVerb, slug, err, rerun)
		}
		return result, nil
	}
	if err := deps.TurnAutoOn(slug); err != nil {
		return result, fmt.Errorf("%s: turn auto on for %s: %w; %s", startGoalVerb, slug, err, rerun)
	}
	result.AutoOn = true
	if err := deps.RecordGoalWork(slug); err != nil {
		return result, fmt.Errorf("%s: record that the work under the goal of %s goes on: %w; %s", startGoalVerb, slug, err, rerun)
	}
	if err := deps.BringUp(slug); err != nil {
		return result, fmt.Errorf("%s: bring up the dobby and orch of %s: %w; %s", startGoalVerb, slug, err, rerun)
	}
	result.BroughtUp = true
	result.WayForward = followRun(slug)
	return result, nil
}

// unmarkedNextStep names what brings up the beam slug, whose pair is not yet marked a beam.
// runLive says that the beam's run was there already, and a run that does not run waits before it goes on.
func unmarkedNextStep(deps startGoalDeps, slug string, runLive bool) (string, error) {
	if runLive {
		state, _, err := deps.Create.RunStatus(slug)
		if err != nil {
			return "", err
		}
		if state != shedengine.StateRunning {
			return fmt.Sprintf("the run of %s stands in state %s and brings nothing up until it goes on: run `lym batten status %s` "+
				"and follow the way forward it gives; the run's Beam-Up row then turns auto on and starts the beam's dobby and orch", slug, state, slug), nil
		}
	}
	return followRun(slug) + ", which turns auto on and starts the beam's dobby and orch at its Beam-Up row", nil
}

// judgeGoal refuses project unless the operator has approved its goal.
// It also refuses a goal that is reached, and a budget with a limit reached at now.
func judgeGoal(project boardengine.Task, now time.Time) error {
	if !project.GoalStands() {
		return fmt.Errorf("%s: the operator has not approved the goal of %s; way forward: read it with `lym board goal %s`, "+
			"ask the operator to run `lym board approve-goal %s` in a shell outside any lym session, then run `%s %s` again",
			startGoalVerb, project.Slug, project.Slug, project.Slug, startGoalVerb, project.Slug)
	}
	standing, err := boardengine.StandingOf(project)
	if err != nil {
		return fmt.Errorf("%s: read the goal of %s: %w", startGoalVerb, project.Slug, err)
	}
	if standing.Reached {
		return fmt.Errorf("%s: the goal of %s is reached, so there is nothing to run; way forward: where more is asked, the operator changes the goal "+
			"or its checks, or approves the goal afresh with `lym board approve-goal %s --withdraw` and `lym board approve-goal %s` "+
			"in a shell outside any lym session, then run `%s %s` again", startGoalVerb, project.Slug, project.Slug, project.Slug, startGoalVerb, project.Slug)
	}
	if reached := boardengine.ReachedLimits(project, now); len(reached) > 0 {
		return fmt.Errorf("%s: the budget of %s has reached its limit: %s; %s; then run `%s %s` again",
			startGoalVerb, project.Slug, boardengine.ReachedText(reached), boardengine.ReachedWayForward(project.Slug, reached), startGoalVerb, project.Slug)
	}
	return nil
}

// refuseAgentOverSetOff refuses a lym session over a beam that had auto turned off.
// The operator or the end of the work turned it off, so only the operator's shell turns auto on over that.
func refuseAgentOverSetOff(deps startGoalDeps, slug string) error {
	if deps.Strand == "" {
		return nil
	}
	marked, err := deps.Marked(slug)
	if err != nil {
		return fmt.Errorf("%s: read whether %s is brought up as a beam: %w; way forward: fix the cause it names, then run `%s %s` again", startGoalVerb, slug, err, startGoalVerb, slug)
	}
	if !marked {
		return nil
	}
	off, err := deps.SetOff(slug)
	if err != nil {
		return fmt.Errorf("%s: read the autonomy level of %s: %w; way forward: fix the cause it names, then run `%s %s` again", startGoalVerb, slug, err, startGoalVerb, slug)
	}
	if off {
		return fmt.Errorf("%s: auto is off for the beam %s, and the session %s cannot turn it on again, since only the operator does; "+
			"way forward: ask the operator to run `%s %s` in a shell outside any lym session", startGoalVerb, slug, deps.Strand, startGoalVerb, slug)
	}
	return nil
}

// hubStartGoalDeps fills startGoalDeps over the hub the prime belongs to, for a call from the worktree acting.
func hubStartGoalDeps(prime *lymcwd.Location, acting string) (startGoalDeps, error) {
	createSeams, err := hubCreateDeps(prime)
	if err != nil {
		return startGoalDeps{}, err
	}
	createSeams.Verb, createSeams.SelfDriven, createSeams.Acting = startGoalVerb, true, acting
	beamOf := func(slug string) (*lymcwd.Location, error) {
		return lymcwd.ResolveWorktree(fabricengine.WorktreePath(prime, slug))
	}
	return startGoalDeps{
		Create: createSeams,
		Strand: os.Getenv(agentname.StrandNameEnv),
		Now:    time.Now,
		Project: func(slug string) (boardengine.Task, error) {
			tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
			if err != nil {
				return boardengine.Task{}, err
			}
			for _, task := range tasks {
				if task.Slug == slug {
					return task, nil
				}
			}
			return boardengine.Task{}, boardengine.ErrTaskNotFound
		},
		Marked: func(slug string) (bool, error) {
			if !pairWorktreePresent(prime, slug) {
				return false, nil
			}
			origin, found, err := fabricengine.ReadOriginFor(prime, slug)
			return found && origin.Beam, err
		},
		SetOff: func(slug string) (bool, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return false, err
			}
			state, refusal := hubgeom.ReadAutonomyState(beam, slug)
			switch {
			case !state.Reading.Read && refusal != nil:
				return false, refusal
			case !state.Reading.Read:
				return false, fmt.Errorf("the autonomy level of the beam %s does not read; the lym log of %s names the cause", slug, beam.AnchorPath())
			case stopclass.RunsModule(state.Reading):
				return false, nil
			case !state.Inherited():
				return true, nil
			}
			geometry, err := hubgeom.DobbyGeometry(prime, slug)
			if err != nil {
				return false, err
			}
			record, _, err := dobbyengine.ReadState(geometry.StatePath)
			return record.GoalWork != "", err
		},
		TurnAutoOn: func(slug string) error {
			beam, err := beamOf(slug)
			if err != nil {
				return err
			}
			return setBeamLevel(beam, dobbyengine.AutonomyOn, startGoalWhy)
		},
		RecordGoalWork: func(slug string) error {
			geometry, err := hubgeom.DobbyGeometry(prime, slug)
			if err != nil {
				return err
			}
			return dobbyengine.RecordGoalWorkGoing(geometry.StatePath)
		},
		BringUp: func(slug string) error { return orchcli.BeamUpWorktree(prime, slug) },
	}, nil
}

// setBeamLevel gives the beam at location the autonomy level as its own, recording why, and refreshes the hub's bar.
func setBeamLevel(location *lymcwd.Location, level dobbyengine.AutonomyLevel, why string) error {
	if err := hubgeom.SetAutonomy(location, level, why, selfexec.LymBinary, nil, nil); err != nil {
		return err
	}
	reedengine.RequestBarRefresh(location.HubPath)
	return nil
}

// beamAutoOff returns the seam that gives the beam at worktree a level of its own with auto off.
func beamAutoOff(worktree *lymcwd.Location) func(why string) error {
	return func(why string) error { return setBeamLevel(worktree, dobbyengine.AutonomyOff, why) }
}

// startGoalCmd returns the `beam start-goal` verb.
func startGoalCmd() *cobra.Command {
	var anchor string
	cmd := &cobra.Command{
		Use:         "start-goal <slug>",
		Short:       "make a project with an approved goal ready to run by itself: its own beam, dobby and orch, with auto on",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Makes the project <slug>, whose goal the operator has approved, a self-driven beam
with a dobby, an orch and auto on for that beam alone, whatever the hub has set.

It runs from the beam's parent worktree, as "lym beam create" does, and takes the
same steps, but the beam is self-driven from the start, and a root-driven beam is
made self-driven. The beam's run then turns auto on and starts the dobby and orch
at its Beam-Up row. For a beam already brought up, the verb does both itself. A
step whose result stands is skipped, so run it again after a stop halfway.

It refuses, each naming its way forward, what "lym beam create" refuses, and:
  - a dev build in a hub that is not its sandbox
  - a project whose goal the operator has not approved with "lym board approve-goal"
  - a project whose goal is reached
  - a project whose budget has reached a limit
  - from a lym session, a beam that had auto turned off, by its own level or by
    inheriting one after work under the goal began: only the operator's shell
    turns it on again

The beam's dobby turns auto off when the goal is reached, when a limit of the budget
is reached, and when the approval is withdrawn. Once the work may go on, run the
verb again.

"end_pull_request" on the project says whether the beam lands through a pull request
the operator approves. With it or without, the beam lands only on the operator's
word, through "lym beam ready" or "lym beam land"; this verb flags nothing.

Example:
  lym beam start-goal payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVerb(cmd, func(_ context.Context, acting string, prime *lymcwd.Location) (any, error) {
				if err := sandboxhub.RefuseDevBuild(prime.HubPath); err != nil {
					return nil, fmt.Errorf("%s: %w", startGoalVerb, err)
				}
				deps, err := hubStartGoalDeps(prime, acting)
				if err != nil {
					return nil, err
				}
				return startGoal(deps, args[0], anchor)
			})
		},
	}
	cmd.Flags().StringVar(&anchor, "anchor", "", "a path relative to the code repo root, as for `lym beam create`")
	return cmd
}
