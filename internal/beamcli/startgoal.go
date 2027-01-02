// startgoal.go implements `lym beam start-goal`, which makes a project with an approved goal ready to run by itself.
// The project becomes a self-driven beam with a dobby, an orch and the approved level, set on that beam alone.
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
	"github.com/Knatte18/loomyard/internal/creelengine"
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
	"github.com/Knatte18/loomyard/internal/slackcli"
	"github.com/Knatte18/loomyard/internal/slackengine"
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
// MovedOff reports whether a marked beam was moved off level: its own auto or away is another than level has.
// An inherited one that is another counts too, once the level was set on the beam.
// SetAuto and SetAway give a marked beam a value of its own.
// RecordGoalWork records that the work under the goal of a marked beam goes on.
// BringUp starts the dobby and the orch of a marked beam, and leaves those that are live.
type startGoalDeps struct {
	Create         createDeps
	Strand         string
	Now            func() time.Time
	Project        func(slug string) (boardengine.Task, error)
	Marked         func(slug string) (bool, error)
	MovedOff       func(slug string, level stopclass.BeamLevel) (bool, error)
	SetAuto        func(slug string, autonomy stopclass.Level) error
	SetAway        func(slug string, setting slackengine.AwaySetting) error
	RecordGoalWork func(slug string) error
	BringUp        func(slug string) error
}

// startGoalResult is the verb's envelope: what the create steps did, and whether the beam is up at its level.
type startGoalResult struct {
	createResult
	// EndPullRequest reports that the beam lands through a pull request the operator approves.
	EndPullRequest bool `json:"end_pull_request"`
	// Level is the level the operator chose with the approval of the goal.
	Level stopclass.BeamLevel `json:"level"`
	// LevelSet and BroughtUp are false while the beam's run has yet to bring the beam up, which does both.
	LevelSet  bool `json:"level_set"`
	BroughtUp bool `json:"brought_up"`
}

// startGoal makes the project slug, whose goal the operator has approved, a self-driven beam at the approved level.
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
	result.EndPullRequest, result.Level = project.EndPullRequest, project.ApprovedLevel()
	if err := refuseAgentOverMovedBeam(deps, slug, result.Level); err != nil {
		return result, err
	}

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
	if err := deps.SetAuto(slug, result.Level.Autonomy()); err != nil {
		return result, fmt.Errorf("%s: set auto of %s for the level %s: %w; %s", startGoalVerb, slug, result.Level, err, rerun)
	}
	if err := deps.SetAway(slug, slackengine.AwaySettingOf(result.Level.Away())); err != nil {
		return result, fmt.Errorf("%s: set away of %s for the level %s: %w; %s", startGoalVerb, slug, result.Level, err, rerun)
	}
	result.LevelSet = true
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
				"and follow the way forward it gives; the run's Beam-Up row then sets the approved level and starts the beam's dobby and orch", slug, state, slug), nil
		}
	}
	return followRun(slug) + ", which sets the approved level and starts the beam's dobby and orch at its Beam-Up row", nil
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
			"or its checks, or approves the goal afresh with `lym board approve-goal %s --withdraw` and %s, "+
			"in a shell outside any lym session, then run `%s %s` again", startGoalVerb, project.Slug, project.Slug, boardengine.ApproveAtLevelStep(project.Slug), startGoalVerb, project.Slug)
	}
	if reached := boardengine.ReachedLimits(project, now); len(reached) > 0 {
		return fmt.Errorf("%s: the budget of %s has reached its limit: %s; %s; then run `%s %s` again",
			startGoalVerb, project.Slug, boardengine.ReachedText(reached), boardengine.ReachedWayForward(project.Slug, reached), startGoalVerb, project.Slug)
	}
	return nil
}

// refuseAgentOverMovedBeam refuses a lym session over a beam that was moved off level.
// The operator or the end of the work moved it, so only the operator's shell sets the level again.
func refuseAgentOverMovedBeam(deps startGoalDeps, slug string, level stopclass.BeamLevel) error {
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
	moved, err := deps.MovedOff(slug, level)
	if err != nil {
		return fmt.Errorf("%s: read auto and away of %s: %w; way forward: fix the cause it names, then run `%s %s` again", startGoalVerb, slug, err, startGoalVerb, slug)
	}
	if moved {
		return fmt.Errorf("%s: auto or away of the beam %s was changed from the approved level %s, "+
			"and the session %s cannot set it back, since only the operator does; "+
			"way forward: ask the operator to run `%s %s` in a shell outside any lym session", startGoalVerb, slug, level, deps.Strand, startGoalVerb, slug)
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
		MovedOff: func(slug string, level stopclass.BeamLevel) (bool, error) {
			beam, err := beamOf(slug)
			if err != nil {
				return false, err
			}
			return beamMovedOff(prime, beam, slug, level)
		},
		SetAuto: func(slug string, autonomy stopclass.Level) error {
			beam, err := beamOf(slug)
			if err != nil {
				return err
			}
			// A task session that is no orch may not write the level, so its write goes under the dobby's name.
			// The reason then names the session, which the record would otherwise lose.
			why := startGoalWhy
			var env []string
			strand := os.Getenv(agentname.StrandNameEnv)
			if agentname.TaskSlug(strand) != "" && !creelengine.IsOrchStrand(strand) {
				env = environNamingStrand(dobbyActor(prime.HubPath, slug))
				why += ", written for the session " + strand
			}
			return setBeamAuto(beam, autonomy, why, env)
		},
		SetAway: func(slug string, setting slackengine.AwaySetting) error {
			return slackcli.SetBeamAway(prime, slug, setting)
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

// beamMovedOff reports whether the beam slug at beam sets auto or away to another value than level has.
// Once the level was set on the beam, a value it inherits counts as well.
func beamMovedOff(prime, beam *lymcwd.Location, slug string, level stopclass.BeamLevel) (bool, error) {
	auto, refusal := hubgeom.ReadAutonomyState(beam, slug)
	if !auto.Reading.Read {
		if refusal != nil {
			return false, refusal
		}
		return false, fmt.Errorf("the autonomy level of the beam %s does not read; the lym log of %s names the cause", slug, beam.AnchorPath())
	}
	record, orch, err := hubgeom.OrchAway(prime.HubPath, slug)
	if err != nil {
		return false, err
	}
	away, err := record.Read(orch)
	if err != nil {
		return false, err
	}
	otherAuto, otherAway := !level.MatchesAuto(auto.Reading), away.On != level.Away()
	switch {
	case !otherAuto && !otherAway:
		return false, nil
	case otherAuto && !auto.Inherited(), otherAway && !away.Inherited:
		return true, nil
	}
	geometry, err := hubgeom.DobbyGeometry(prime, slug)
	if err != nil {
		return false, err
	}
	state, _, err := dobbyengine.ReadState(geometry.StatePath)
	return state.GoalWork != "" && !state.GoalOnlyRead, err
}

// setBeamAuto gives the beam at location the autonomy level as its own, recording why, and refreshes the hub's bar.
// The write runs with env as its environment, or this process's when env is nil.
func setBeamAuto(location *lymcwd.Location, level dobbyengine.AutonomyLevel, why string, env []string) error {
	if err := hubgeom.SetAutonomy(location, level, why, selfexec.LymBinary, env, nil); err != nil {
		return err
	}
	reedengine.RequestBarRefresh(location.HubPath)
	return nil
}

// beamAutoAndAwayOff returns the seam that turns auto and away off for the beam slug at worktree, as its own values.
// The write of auto carries the name of the beam's dobby, never that of a session this process was started from.
func beamAutoAndAwayOff(prime, worktree *lymcwd.Location, slug string) func(why string) error {
	return func(why string) error {
		env := environNamingStrand(dobbyActor(prime.HubPath, slug))
		if err := setBeamAuto(worktree, dobbyengine.AutonomyOff, why, env); err != nil {
			return err
		}
		return slackcli.SetBeamAway(prime, slug, slackengine.AwayOff)
	}
}

// environNamingStrand returns this process's environment with name as its strand name.
func environNamingStrand(name string) []string {
	// The last value of a key wins, so this replaces an inherited strand name.
	return append(os.Environ(), agentname.StrandNameEnv+"="+name)
}

// startGoalCmd returns the `beam start-goal` verb.
func startGoalCmd() *cobra.Command {
	var anchor string
	cmd := &cobra.Command{
		Use:         "start-goal <slug>",
		Short:       "make a project with an approved goal ready to run by itself: its own beam, dobby and orch, at the approved level",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to let a project pursue its approved goal by itself, with as much freedom as was granted.

Makes the project <slug>, whose goal the operator has approved, a self-driven beam
with a dobby and an orch, at the level the operator approved the goal at: manual, auto
or full auto. It sets auto and away of that level on the beam itself, so the beam
follows no change above it. "lym board policy levels" explains the levels.

It runs from the beam's parent worktree, as "lym beam create" does, and takes the
same steps, but the beam is self-driven from the start, and a root-driven beam is
made self-driven. The beam's run sets the level and starts them at its Beam-Up
row; for a beam already up, the verb does. A
step whose result stands is skipped, so run it again after a stop halfway.

It refuses, each naming its way forward, what "lym beam create" refuses, and:
  - a dev build in a hub that is not its sandbox
  - a hub whose folder was moved or copied by hand, or whose move did not finish, naming the
    "lym hub move" call that mends it
  - a project whose goal the operator has not approved with "lym board approve-goal"
  - a project whose goal is reached
  - a project whose budget has reached a limit
  - from a lym session, a beam whose auto or away was changed from the approved
    level, on the beam itself or by inheriting another value after the level was
    set: only the operator's shell sets the level again

The beam's dobby turns auto and away off when the goal or a limit of the budget
is reached, or the approval is withdrawn. Once the work may go on, run
the verb again.

The project's "end_pull_request" says whether the beam lands through a pull
request the operator approves. Either way it lands only on the operator's word;
this verb flags nothing.

Example:
  lym beam start-goal payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVerb(cmd, func(_ context.Context, acting string, prime *lymcwd.Location) (any, error) {
				if err := sandboxhub.RefuseDevBuild(prime.HubPath); err != nil {
					return nil, fmt.Errorf("%s: %w", startGoalVerb, err)
				}
				if err := orchcli.RefuseMovedHub(prime.HubPath); err != nil {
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
