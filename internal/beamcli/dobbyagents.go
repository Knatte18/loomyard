// dobbyagents.go fills the seams of the cold agents a dobby starts besides the board tidy.
// A beam's describer agent runs after a member landing, and the piecer takes a run notice or a chase.
// The triage agent takes a `[dobby triage]` line.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// dobbyTriageAgentDeps fills the triage agent's seams for the dobby of worktree, whose config layers are dirs.
// A triage agent runs in the dobby's worktree, and its model-spec is resolved against the hub's registry at each start.
func dobbyTriageAgentDeps(worktree *lymcwd.Location, dirs configengine.Dirs) dobbyengine.TriageAgentDeps {
	return dobbyengine.TriageAgentDeps{
		Shuttle: &runnerAgentShuttle{worktree: worktree},
		Resolve: func(spec string) (shuttleengine.ModelChoice, error) { return resolveModel(dirs, spec) },
	}
}

// StartNamed launches spec in a fresh window and returns its strand's GUID and full agent name once the agent is running.
// The run is waited on in the background, so shuttle enforces the spec's timeout and gate and settles the run.
func (s *runnerAgentShuttle) StartNamed(spec shuttleengine.Spec) (guid, name string, err error) {
	s.once.Do(func() { s.runner, s.err = battencli.ShuttleRunner(s.worktree) })
	if s.err != nil {
		return "", "", s.err
	}
	var gate shuttleengine.GateSpec
	if s.gate != nil {
		gate = s.gate(spec)
	}
	run, err := s.runner.StartGated(spec, gate)
	if err != nil {
		return "", "", err
	}
	go func() {
		result, err := run.Wait()
		logger.Debug("beamcli: a dobby agent's run ended", "role", spec.Role, "outcome", result.Outcome, "error", err)
	}()
	return run.StrandGUID(), run.StrandName(), nil
}

// dobbyPiecerDeps fills the piecer's seams for the dobby of worktree, whose config layers are dirs.
// A piecer runs in the dobby's worktree, and its model-spec is resolved against the hub's registry at each start.
// autonomy reads each run's beam.autonomy level from the tick's board reading.
func dobbyPiecerDeps(worktree *lymcwd.Location, dirs configengine.Dirs, autonomy *runAutonomyStamps) dobbyengine.PiecerDeps {
	return dobbyengine.PiecerDeps{
		Shuttle:     &runnerAgentShuttle{worktree: worktree},
		Resolve:     func(spec string) (shuttleengine.ModelChoice, error) { return resolveModel(dirs, spec) },
		Level:       autonomy.readLevelOrError,
		KeepWarmCap: func(engine string) time.Duration { return piecerKeepWarmCap(worktree, dirs, engine) },
	}
}

// piecerKeepWarmCap resolves the keep-warm cap of a piecer on engine in the hub of worktree.
// dirs are the config layers of worktree.
// A hub with no usable shortname takes the resolver's fallback cap.
func piecerKeepWarmCap(worktree *lymcwd.Location, dirs configengine.Dirs, engine string) time.Duration {
	shortname, _ := fabricengine.ReadShortname(fabriclayout.BoltDir(worktree.HubPath))
	// The cap goes by role alone, so the name carries no run slug.
	strand := agentname.Name{Shortname: shortname, Role: agentname.RolePiecer}.String()
	answer := shuttleengines.KeepWarmOn(dirs, strand, engine)
	if answer.Fallback != nil {
		logger.Debug("beamcli: the piecer's keep-warm cap is the fallback", "error", answer.Fallback)
	}
	return answer.Cap
}

// beamDescribeDeps fills the description rewrite's seams for the beam slug over the hub of prime.
// beam is the beam's worktree.
// The describer agent runs on the landing.describe model for its landing.describe_timeout_min.
// Its shuttle run is gated on its draft passing as a change description, so a draft with a finding re-prompts it.
func beamDescribeDeps(prime, beam *lymcwd.Location, slug string, dirs configengine.Dirs) (dobbyengine.BeamDescribeDeps, error) {
	cfg, err := landingshed.LoadConfig(dirs, "landing")
	if err != nil {
		return dobbyengine.BeamDescribeDeps{}, err
	}
	choice, err := resolveModel(dirs, cfg.Describe)
	if err != nil {
		return dobbyengine.BeamDescribeDeps{}, err
	}
	return dobbyengine.BeamDescribeDeps{
		Shuttle:  &runnerAgentShuttle{worktree: beam, gate: describeGate(cfg.ForbiddenTerms())},
		Model:    choice,
		Timeout:  time.Duration(cfg.DescribeTimeoutMin) * time.Minute,
		Facts:    func() (dobbyengine.BeamDescribeFacts, error) { return beamDescribeFacts(prime, beam, slug) },
		Findings: func(path string) ([]string, error) { return descriptionFindings(path, cfg.ForbiddenTerms()) },
		Record: func(ctx context.Context, draftPath string) (bool, error) {
			_, err := rewriteDescription(ctx, hubLandDeps(prime), slug, draftPath)
			var afterRecord afterRecordError
			return errors.As(err, &afterRecord), err
		},
	}, nil
}

// beamDescribeFacts reads what the describer agent's prompt names about the beam slug, whose worktree is beam:
// its recorded description, its branch, its parent branch and the commits on its line that the parent lacks.
// The commits leave out the records-only ones, as the beam's draft does.
func beamDescribeFacts(prime, beam *lymcwd.Location, slug string) (dobbyengine.BeamDescribeFacts, error) {
	origin, found, err := fabricengine.ReadOriginFor(prime, slug)
	if err != nil {
		return dobbyengine.BeamDescribeFacts{}, err
	}
	if !found {
		return dobbyengine.BeamDescribeFacts{}, fmt.Errorf("the pair of the beam %s has no readable origin record; way forward: run `lym fabric reconcile` to restore its records worktree", slug)
	}
	pair, err := fabricengine.Open(beam)
	if err != nil {
		return dobbyengine.BeamDescribeFacts{}, err
	}
	branch, err := pair.CurrentBranch()
	if err != nil {
		return dobbyengine.BeamDescribeFacts{}, err
	}
	commits, err := beamDraftDeps(beam, slug, origin.ParentBranch).Commits()
	if err != nil {
		return dobbyengine.BeamDescribeFacts{}, err
	}
	return dobbyengine.BeamDescribeFacts{
		DescriptionPath: summaryparser.Path(loomengine.LandingDir(beam)),
		Branch:          branch,
		ParentBranch:    origin.ParentBranch,
		Changes:         landingshed.RenderBeamChanges(commits),
	}, nil
}

// describeGate returns the gate builder of the describer agent's run, over its one output file, the draft.
// The gate refuses a line of the draft that one of forbidden matches.
func describeGate(forbidden []*regexp.Regexp) func(spec shuttleengine.Spec) shuttleengine.GateSpec {
	return func(spec shuttleengine.Spec) shuttleengine.GateSpec {
		return shuttleengine.GateSpec{{Name: describeGateName, Gate: landingshed.NewDescriptionGate(spec.OutputFiles[0], forbidden), Attempts: describeGateAttempts}}
	}
}
