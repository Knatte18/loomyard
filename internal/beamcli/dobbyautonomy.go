// dobbyautonomy.go wires the autonomy module into a dobby.
// It builds the module over the hub.
// It also adapts each seam that posts a line to the orch, so the module takes the line first.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/Knatte18/loomyard/internal/arbiterstop"
	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/tendercli"
	"github.com/Knatte18/loomyard/internal/tenderengine"
)

// dobbyAutonomy builds the autonomy module of the dobby of geom, whose worktree is worktree, over the hub of prime.
// The module signs as the dobby's scoped AUTONOMY program.
// It mails the nearest live orch up the beam chain from worktree.
// It reads the level of a run slug through autonomy, and the level of the dobby's own worktree for the empty slug.
// runs lists the runs under the dobby, and record appends the module's hub events.
// The module's answerers read their model and timeout from the dobby's config layers dirs.
func dobbyAutonomy(prime, worktree *lymcwd.Location, geom dobbyengine.Geometry, dirs configengine.Dirs, autonomy *runAutonomyStamps, record dobbyengine.EventRecorder, runs func() ([]dobbyengine.RunView, error)) (*autonomyengine.Module, error) {
	client, err := creelcli.NewScopedProgramClient(worktree, geom.Slug, autonomyengine.ProgramName)
	if err != nil {
		return nil, fmt.Errorf("open the autonomy module's creel client: %w", err)
	}
	sender, err := autonomyengine.Sender(client.Shortname(), geom.Slug)
	if err != nil {
		return nil, fmt.Errorf("name the autonomy module's sender: %w", err)
	}
	var orchFailures, recordFailures logger.EpisodeSet
	return autonomyengine.New(autonomyengine.Deps{
		Creel:  client,
		Sender: sender,
		Orch: func() (string, bool) {
			name, recorded, err := orchroute.From(worktree, orchcli.OrchLive)
			if err != nil {
				orchFailures.Fail(sender, "beamcli: the autonomy module's orch does not resolve", "sender", sender, "error", err)
				return "", false
			}
			orchFailures.Recover(sender, "beamcli: the autonomy module's orch resolves again", "sender", sender)
			return name, recorded
		},
		Level: func(slug string) (stopclass.Level, bool) {
			if slug == "" {
				level, _, read := hubgeom.AutonomyWithRefusal(worktree, worktree.WorktreeName)
				return level, read
			}
			return autonomy.readLevel(slug)
		},
		Runs:        lastListedRunSlugs(runs),
		StencilsDir: fabriclayout.StencilsDir(prime.HubPath),
		Paths:       autonomyengine.PathsAt(worktree.AnchorPath()),
		Record: func(draft hubevents.Draft) {
			if err := record(draft); err != nil {
				recordFailures.Fail(sender, "beamcli: an autonomy module event was not recorded", "sender", sender, "error", err)
				return
			}
			recordFailures.Recover(sender, "beamcli: the autonomy module's events record again", "sender", sender)
		},
		Board: moduleBoard(prime, worktree, geom.BoardDir, sender),
		Beam:  geom.Slug,
		Hold: func(slug, note string) error {
			err := tendercli.HoldRun(prime, slug, note)
			if errors.Is(err, tenderengine.ErrRunOwnedElsewhere) {
				return fmt.Errorf("%w: %w", autonomyengine.ErrRunOwnedElsewhere, err)
			}
			return err
		},
		Slack:     slackProgramPost(prime, worktree, geom.Slug),
		HeldRound: heldRoundReading(prime, autonomy),
		RunState:  pairRunState(prime),
		Answerer:  moduleAnswererDeps(prime, worktree, dirs),
	}), nil
}

// moduleAnswererDeps fills the answerer's seams for the module of the dobby of worktree, whose config layers are dirs.
// An answerer runs in the dobby's worktree, and its model-spec is resolved against the hub's registry at each start.
// A run's records are read from its task worktree over the hub of prime.
func moduleAnswererDeps(prime, worktree *lymcwd.Location, dirs configengine.Dirs) autonomyengine.AnswererDeps {
	return autonomyengine.AnswererDeps{
		Shuttle:    &runnerAgentShuttle{worktree: worktree},
		Resolve:    func(spec string) (shuttleengine.ModelChoice, error) { return resolveModel(dirs, spec) },
		LoadConfig: func() (dobbyengine.Config, error) { return dobbyengine.LoadConfig(dirs) },
		Run: func(slug string) (autonomyengine.AnswererRun, error) {
			pair, err := pairLocation(prime, slug)
			if err != nil {
				return autonomyengine.AnswererRun{}, err
			}
			return autonomyengine.AnswererRun{
				WorktreeDir:        pair.WorktreePath(),
				DecisionRecordPath: loomengine.DiscussionDecisionRecord(pair),
				PlanDir:            planparser.PlanDir(pair.AnchorPath()),
			}, nil
		},
	}
}

// heldRoundReading returns a read of the review round the run slug's pair awaits at, as arbiterstop.RoundHeld judges it.
// A run not awaiting, or awaiting at no escalated round, reads as not held.
// An escalation record that does not read is an error, so a failed read holds no run.
func heldRoundReading(prime *lymcwd.Location, autonomy *runAutonomyStamps) func(slug string) (string, bool, error) {
	return func(slug string) (string, bool, error) {
		pair, err := pairLocation(prime, slug)
		if err != nil {
			return "", false, err
		}
		status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID))
		if err != nil || !found || status.State != shedengine.StateAwaiting {
			return "", false, err
		}
		facts, found, err := arbiterstop.NewReaders(pair).EscalationFacts(status.CurrentProducer)
		if err != nil || !found {
			return "", false, err
		}
		note, held := arbiterstop.RoundHeld(autonomy.level(slug), facts)
		return note, held, nil
	}
}

// pairRunState returns a read of the run slug's own shed run in its pair over the hub of prime.
// The read gives the run's state and the halt key its newest history entry records, empty where it records none.
// It reports whether the run's status exists.
func pairRunState(prime *lymcwd.Location) func(slug string) (shedengine.State, string, bool, error) {
	return func(slug string) (shedengine.State, string, bool, error) {
		pair, err := pairLocation(prime, slug)
		if err != nil {
			return "", "", false, err
		}
		status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID))
		halt := ""
		if newest := len(status.History) - 1; newest >= 0 {
			halt = status.History[newest].Halt
		}
		return status.State, halt, found, err
	}
}

// moduleBoard returns an opener of the hub's board at boardDir for the autonomy module signed as sender.
// The board config is read from worktree's layers at each open,
// so a changed label vocabulary or bundled-fixes project reaches the next tick.
func moduleBoard(prime, worktree *lymcwd.Location, boardDir, sender string) func() (*boardengine.Board, boardengine.Config, error) {
	return func() (*boardengine.Board, boardengine.Config, error) {
		cfg, err := boardengine.LoadConfig(fabricengine.ConfigDirs(worktree), "board")
		if err != nil {
			return nil, boardengine.Config{}, err
		}
		cfg.Path = boardDir
		cfg.ParentOf = func(slug string) (string, error) { return hubgeom.ParentOf(prime, slug) }
		cfg = boardengine.ApplySkipEnv(cfg)
		cfg.StrandName = sender
		return boardengine.New(cfg), cfg, nil
	}
}

// lastListedRunSlugs returns a lister of the slugs of the runs runs lists.
// A listing that fails answers the last listing that succeeded, since an empty one would read every run as gone.
// Until a listing has succeeded it answers the slugs unknown.
// The module calls it under its own lock, so it holds no lock of its own.
func lastListedRunSlugs(runs func() ([]dobbyengine.RunView, error)) func() ([]string, bool) {
	var last []string
	listedOnce := false
	return func() ([]string, bool) {
		listed, err := runs()
		if err != nil {
			return last, listedOnce
		}
		last = make([]string, len(listed))
		for i, run := range listed {
			last[i] = run.Slug
		}
		listedOnce = true
		return last, true
	}
}

// handRunLine adapts a seam that posts one line about a run to the orch, so module takes each line as an item of kind.
// tags gives the creel tags of the seam's own post of a line about slug.
// The module's forward of the line carries them too.
// Nil means the seam's post carries no tags.
// direct is the seam's own post, which the module calls where it does not route the line.
func handRunLine(module *autonomyengine.Module, kind autonomyengine.Kind, tags func(slug string) creelengine.PostTags, direct func(ctx context.Context, slug, line string) error) func(ctx context.Context, slug, line string) error {
	return func(ctx context.Context, slug, line string) error {
		item := autonomyengine.Item{
			Kind:   kind,
			Slug:   slug,
			Line:   line,
			Direct: func() error { return direct(ctx, slug, line) },
		}
		if tags != nil {
			item.Tags = tags(slug)
		}
		return module.Hand(ctx, item)
	}
}

// handDobbyLine adapts a seam that posts one line about no run to the orch, so module takes each line as an item of kind.
// direct is the seam's own post, which the module calls where it does not route the line.
func handDobbyLine(module *autonomyengine.Module, kind autonomyengine.Kind, direct func(ctx context.Context, line string) error) func(ctx context.Context, line string) error {
	return func(ctx context.Context, line string) error {
		return module.Hand(ctx, autonomyengine.Item{
			Kind:   kind,
			Line:   line,
			Direct: func() error { return direct(ctx, line) },
		})
	}
}

// handRunWatchLine adapts the run watch's post, which reports whether a line was posted, so module takes each line.
// A line the module cannot send because no orch strand is recorded answers not posted with no error.
// The post does the same, so the run watch keeps the line owed and counts no failed attempt.
func handRunWatchLine(module *autonomyengine.Module, direct func(ctx context.Context, slug, line string) (bool, error)) func(ctx context.Context, slug, line string) (bool, error) {
	return func(ctx context.Context, slug, line string) (bool, error) {
		directRan, directPosted := false, false
		err := module.Hand(ctx, autonomyengine.Item{
			Kind: autonomyengine.KindRunWatch,
			Slug: slug,
			Line: line,
			Direct: func() error {
				directRan = true
				var err error
				directPosted, err = direct(ctx, slug, line)
				return err
			},
		})
		switch {
		case errors.Is(err, dobbyengine.ErrNoOrchStrand):
			return false, nil
		case err != nil:
			return false, err
		}
		return !directRan || directPosted, nil
	}
}

// handLeveledLine adapts a seam that posts one line with the level it carries.
// The module takes each line as an item of kind.
// orch resolves the orch the line goes to, and nil leaves that to the module.
func handLeveledLine(module *autonomyengine.Module, kind autonomyengine.Kind, orch func() (string, bool), direct func(ctx context.Context, line string, level dobbyengine.AutonomyLevel) error) func(ctx context.Context, line string, level dobbyengine.AutonomyLevel) error {
	return func(ctx context.Context, line string, level dobbyengine.AutonomyLevel) error {
		return module.Hand(ctx, autonomyengine.Item{
			Kind:   kind,
			Line:   line,
			Orch:   orch,
			Direct: func() error { return direct(ctx, line, level) },
		})
	}
}

// ownLiveOrchStrand returns a resolver of the orch strand of worktree itself, with no walk up the beam chain.
// It reports no strand while that orch is not live, since a recorded strand does not say the orch runs.
func ownLiveOrchStrand(worktree *lymcwd.Location) func() (string, bool) {
	return func() (string, bool) {
		live, err := orchcli.OrchLive(worktree)
		if err != nil || !live {
			return "", false
		}
		name, recorded, err := orchcli.OrchStrandOf(worktree)
		return name, recorded && err == nil
	}
}

// tickAutonomy runs one tick of module.
// The module logs a failing step once per episode, so a failure fails no tick of the dobby.
func tickAutonomy(ctx context.Context, module *autonomyengine.Module) {
	_ = module.Tick(ctx, time.Now())
}
