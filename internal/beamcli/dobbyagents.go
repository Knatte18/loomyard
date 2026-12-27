// dobbyagents.go fills the seams of the cold agents a dobby starts besides the board tidy,
// among them a beam's describer, the piecer of a run notice or a chase, and the triage agent of a `[dobby triage]` line.
// It also holds the shuttle those agents start on and the model resolution their specs go through.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"sync"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/modelspec"
	"github.com/Knatte18/loomyard/internal/selfreportconfig"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/summaryparser"
)

// dobbyTriageAgentDeps fills the seams the dobby of worktree concludes its triage agent through.
// The agent, which `lym board triage start` starts, runs in the worktree.
// The seams also read whether the agent's session took its line.
func dobbyTriageAgentDeps(worktree *lymcwd.Location) dobbyengine.TriageAgentDeps {
	shuttle := &runnerAgentShuttle{worktree: worktree}
	return dobbyengine.TriageAgentDeps{Shuttle: shuttle, LineUndelivered: shuttle.LineUndelivered}
}

// LineUndelivered reads whether the start prompt of strand guid has started a turn.
// While it has not, it also reads whether the session is idle or holds a draft in its input box.
// A draft is a line pasted but never submitted, so it counts as idle.
func (s *runnerAgentShuttle) LineUndelivered(guid string) (dobbyengine.TriageLineReading, error) {
	s.once.Do(func() { s.runner, s.err = battencli.ShuttleRunner(s.worktree) })
	if s.err != nil {
		return dobbyengine.TriageLineReading{}, s.err
	}
	taken, err := s.runner.PromptTaken(guid)
	if err != nil {
		return dobbyengine.TriageLineReading{}, err
	}
	if taken {
		return dobbyengine.TriageLineReading{Taken: true}, nil
	}
	probe, err := s.runner.SessionIdle(guid)
	if err != nil {
		return dobbyengine.TriageLineReading{}, err
	}
	return dobbyengine.TriageLineReading{Idle: probe.Idle || probe.Draft}, nil
}

// dobbyFrictionReflectDeps fills the friction reflection step's seams for the dobby of worktree.
// dirs are the worktree's config layers,
// and the agent runs in the worktree.
// The worktree's `loom.friction` settings and the hub's `selfreport.agent_issues` are read at each step,
// and the model-spec is resolved against the hub's registry.
func dobbyFrictionReflectDeps(worktree *lymcwd.Location, dirs configengine.Dirs) dobbyengine.FrictionReflectDeps {
	return dobbyengine.FrictionReflectDeps{
		Shuttle: &runnerAgentShuttle{worktree: worktree},
		Config: func() (dobbyengine.FrictionReflectConfig, error) {
			cfg, err := loomengine.LoadConfig(dirs, "loom")
			if err != nil {
				return dobbyengine.FrictionReflectConfig{}, err
			}
			selfreportCfg, err := selfreportconfig.LoadConfig(dirs)
			if err != nil {
				return dobbyengine.FrictionReflectConfig{}, err
			}
			timeoutMin := cfg.Friction.TimeoutMin
			if timeoutMin == 0 {
				shuttleCfg, err := shuttleengine.LoadConfig(dirs, shuttleengine.ConfigSpec().Name)
				if err != nil {
					return dobbyengine.FrictionReflectConfig{}, err
				}
				timeoutMin = shuttleCfg.RunTimeoutMin
			}
			return dobbyengine.FrictionReflectConfig{
				AgentIssues: selfreportCfg.AgentIssues,
				Model:       cfg.Friction.Model, TimeoutMin: timeoutMin, ReflectEvery: cfg.Friction.ReflectEvery,
			}, nil
		},
		Resolve: func(spec string) (shuttleengine.ModelChoice, error) { return resolveModel(dirs, spec) },
	}
}

// resolveModel resolves the model spec through the hub's model registry.
func resolveModel(dirs configengine.Dirs, spec string) (shuttleengine.ModelChoice, error) {
	parsed, err := modelspec.Parse(spec)
	if err != nil {
		return shuttleengine.ModelChoice{}, err
	}
	registry, err := modelspec.LoadRegistry(dirs)
	if err != nil {
		return shuttleengine.ModelChoice{}, err
	}
	resolved, err := registry.Resolve(parsed)
	if err != nil {
		return shuttleengine.ModelChoice{}, err
	}
	return shuttleengine.NewModelChoice(resolved), nil
}

// runnerAgentShuttle adapts the shuttle runner over a worktree to dobbyengine.AgentShuttle, for the agents dobby spawns.
// The runner is built on the first start, so a config that does not load fails the agent's step and never the dobby.
type runnerAgentShuttle struct {
	worktree *lymcwd.Location
	// gate builds the gate a started run carries from its spec; nil starts the run ungated.
	gate   func(spec shuttleengine.Spec) shuttleengine.GateSpec
	once   sync.Once
	runner *shuttleengine.Runner
	err    error
}

// Start launches spec in a fresh window and returns its strand's GUID once the agent is running.
func (s *runnerAgentShuttle) Start(spec shuttleengine.Spec) (string, error) {
	guid, _, err := s.StartNamed(spec)
	return guid, err
}

// EngineName names the engine choice launches on under the shuttle's engine set.
func (s *runnerAgentShuttle) EngineName(choice shuttleengine.ModelChoice) (string, error) {
	s.once.Do(func() { s.runner, s.err = battencli.ShuttleRunner(s.worktree) })
	if s.err != nil {
		return "", s.err
	}
	return s.runner.EngineName(choice), nil
}

// StopStrand ends the strand guid names.
func (s *runnerAgentShuttle) StopStrand(guid string) error {
	s.once.Do(func() { s.runner, s.err = battencli.ShuttleRunner(s.worktree) })
	if s.err != nil {
		return s.err
	}
	return s.runner.StopStrand(guid)
}

// CutOffStarts lists the open sessions of roles in the worktree whose start was cut off.
func (s *runnerAgentShuttle) CutOffStarts(roles []string) ([]shuttleengine.CutOffStart, error) {
	s.once.Do(func() { s.runner, s.err = battencli.ShuttleRunner(s.worktree) })
	if s.err != nil {
		return nil, s.err
	}
	return s.runner.CutOffStarts(roles)
}

// UsageLimitWaitWithin reads the usage-limit waits the run of strand guid recorded inside the window from to.
func (s *runnerAgentShuttle) UsageLimitWaitWithin(guid string, from, to time.Time) (time.Duration, error) {
	s.once.Do(func() { s.runner, s.err = battencli.ShuttleRunner(s.worktree) })
	if s.err != nil {
		return 0, s.err
	}
	return s.runner.UsageLimitWaitWithin(guid, from, to)
}

// StartNamed launches spec in a fresh window and returns its strand's GUID and full agent name once the agent is running.
// The run is held to the spec's timeout and gate and is settled in the background.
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
// A piecer runs in the dobby's worktree,
// and its model-spec is resolved against the hub's registry at each start.
func dobbyPiecerDeps(worktree *lymcwd.Location, dirs configengine.Dirs) dobbyengine.PiecerDeps {
	return dobbyengine.PiecerDeps{
		Shuttle:     &runnerAgentShuttle{worktree: worktree},
		Resolve:     func(spec string) (shuttleengine.ModelChoice, error) { return resolveModel(dirs, spec) },
		KeepWarmCap: func(engine string) time.Duration { return piecerKeepWarmCap(worktree, dirs, engine) },
	}
}

// piecerKeepWarmCap resolves the keep-warm cap of a piecer on engine in the hub of worktree.
// dirs are the config layers of worktree.
// A hub with no usable shortname takes the fallback cap.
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
// Its run is gated on its draft passing as a change description, so a draft with a finding re-prompts it.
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

// drivenDescriber returns the seams of the description rewrite of a root-driven beam of the hub of prime.
// The describer agent runs in the beam's worktree on the beam's config.
// It writes its drafts where the beam's own dobby would.
func drivenDescriber(prime *lymcwd.Location) func(slug string) (dobbyengine.DrivenDescribeDeps, error) {
	return func(slug string) (dobbyengine.DrivenDescribeDeps, error) {
		beam, err := lymcwd.NamedWorktreeForWrite(prime.HubPath, slug)
		if err != nil {
			return dobbyengine.DrivenDescribeDeps{}, err
		}
		geometry, err := hubgeom.DobbyGeometry(prime, slug)
		if err != nil {
			return dobbyengine.DrivenDescribeDeps{}, err
		}
		describe, err := beamDescribeDeps(prime, beam, slug, fabricengine.ConfigDirs(beam))
		if err != nil {
			return dobbyengine.DrivenDescribeDeps{}, err
		}
		return dobbyengine.DrivenDescribeDeps{
			Describe:            describe,
			PullRequestRecorded: func() (bool, error) { return beamPullRequestRecorded(beam, slug) },
			DraftDir:            geometry.DescribeDir,
		}, nil
	}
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
