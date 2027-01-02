// dobbyrelay.go wires the run relay into a dobby.
// It builds the relay over the hub.
// It also adapts each seam that posts a line to the orch, so the relay takes the line first.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	"github.com/Knatte18/loomyard/internal/autonomyengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/creelcli"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubevents"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/loomrecipe"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/orchroute"
	"github.com/Knatte18/loomyard/internal/pauserecord"
	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/reedengine"
	"github.com/Knatte18/loomyard/internal/relayengine"
	"github.com/Knatte18/loomyard/internal/shedadapters"
	"github.com/Knatte18/loomyard/internal/shedengine"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/stopclass"
	"github.com/Knatte18/loomyard/internal/tendercli"
	"github.com/Knatte18/loomyard/internal/tenderengine"
)

// dobbyRelay builds the run relay of the dobby of geom, whose worktree is worktree, over the hub of prime.
// The relay signs as the dobby's scoped RELAY program.
// It mails the nearest live orch up the beam chain from worktree.
// autonomy gives the level of a run slug, and the empty slug takes the level of the dobby's own worktree.
// listed holds the runs under the dobby as its tick listed them, and record appends the relay's hub events.
// dirs are the dobby's config layers, which set the model and timeout of the relay's answerers.
func dobbyRelay(prime, worktree *lymcwd.Location, geom dobbyengine.Geometry, dirs configengine.Dirs, autonomy *runAutonomyLevels, record dobbyengine.EventRecorder, listed *tickListing) (*relayengine.Relay, error) {
	client, err := creelcli.NewScopedProgramClient(worktree, geom.Slug, relayengine.ProgramName)
	if err != nil {
		return nil, fmt.Errorf("open the run relay's creel client: %w", err)
	}
	sender, err := relayengine.Sender(client.Shortname(), geom.Slug)
	if err != nil {
		return nil, fmt.Errorf("name the run relay's sender: %w", err)
	}
	var recordFailures logger.EpisodeSet
	return relayengine.New(relayengine.Deps{
		Creel:  client,
		Sender: sender,
		Orch:   nearestLiveOrch(worktree, sender),
		Level: func(slug string) stopclass.Reading {
			if slug == "" {
				reading, _ := hubgeom.AutonomyWithRefusal(worktree, worktree.WorktreeName)
				return reading
			}
			return autonomy.reading(slug)
		},
		Runs:        listed.runs,
		Strands:     creelcli.NewHubDelivery(prime.HubPath, reedengine.Outside{}).Strands,
		StencilsDir: fabriclayout.StencilsDir(prime.HubPath),
		Paths:       relayengine.PathsAt(worktree.AnchorPath()),
		Record: func(draft hubevents.Draft) {
			if err := record(draft); err != nil {
				recordFailures.Fail(sender, "beamcli: a run relay event was not recorded", "sender", sender, "error", err)
				return
			}
			recordFailures.Recover(sender, "beamcli: the run relay's events record again", "sender", sender)
		},
		Hold: func(slug, note string) error {
			err := tendercli.HoldRun(prime, slug, note, pauserecord.HoldLift{Step: "settle the halt the reason names"})
			if errors.Is(err, tenderengine.ErrRunOwnedElsewhere) {
				return fmt.Errorf("%w: %w", relayengine.ErrRunOwnedElsewhere, err)
			}
			return err
		},
		Verb: func(ctx context.Context, envelope any, args ...string) error {
			return runLymVerbAs(ctx, worktree, sender, envelope, args...)
		},
		RunState:    pairRunState(prime),
		GoalProject: hubGoalProject(prime),
		Answerer:    relayAnswererDeps(prime, worktree, dirs),
	}), nil
}

// nearestLiveOrch returns a resolver of the nearest live orch up the beam chain from worktree, for the program sender.
// A resolution that fails answers no strand, logged once per episode.
func nearestLiveOrch(worktree *lymcwd.Location, sender string) func() (string, bool) {
	var failures logger.EpisodeSet
	return func() (string, bool) {
		name, recorded, err := orchroute.From(worktree, orchcli.OrchLive)
		if err != nil {
			failures.Fail(sender, "beamcli: a dobby program's orch does not resolve", "sender", sender, "error", err)
			return "", false
		}
		failures.Recover(sender, "beamcli: a dobby program's orch resolves again", "sender", sender)
		return name, recorded
	}
}

// relayAnswererDeps fills the answerer's seams for the relay of the dobby of worktree, whose config layers are dirs.
// An answerer runs in the dobby's worktree,
// and its model-spec is resolved against the hub's registry at each start.
// A run's records are read from its task worktree over the hub of prime.
func relayAnswererDeps(prime, worktree *lymcwd.Location, dirs configengine.Dirs) relayengine.AnswererDeps {
	return relayengine.AnswererDeps{
		Shuttle: &runnerAgentShuttle{worktree: worktree},
		Resolve: func(spec string) (shuttleengine.ModelChoice, error) {
			return shuttleengine.LoadModelChoice(dirs, spec)
		},
		LoadConfig: func() (dobbyengine.Config, error) { return dobbyengine.LoadConfig(dirs) },
		Run: func(slug string) (relayengine.AnswererRun, error) {
			pair, err := pairLocation(prime, slug)
			if err != nil {
				return relayengine.AnswererRun{}, err
			}
			return relayengine.AnswererRun{
				WorktreeDir:        pair.WorktreePath(),
				DecisionRecordPath: loomengine.DiscussionDecisionRecord(pair),
				PlanDir:            planparser.PlanDir(pair.AnchorPath()),
			}, nil
		},
	}
}

// pairRunState returns a read of the run slug's own shed run in its pair over the hub of prime.
// The read gives the run's state, error, row and row exits,
// and the halt key of its newest history entry, empty where that records none.
// For a run awaiting at a review row, it also reads whether that row's escalated round holds a circling decision.
// A recipe or decision that does not read is logged and leaves the round read as undecided.
// It reports whether the run's status exists.
func pairRunState(prime *lymcwd.Location) func(slug string) (relayengine.RunStatus, bool, error) {
	var failures logger.EpisodeSet
	return func(slug string) (relayengine.RunStatus, bool, error) {
		pair, err := pairLocation(prime, slug)
		if err != nil {
			return relayengine.RunStatus{}, false, err
		}
		status, found, err := state.ReadJSON[shedengine.Status](shedrun.StatusFile(pair, shedrun.SelfRunID), shedrun.StatusLock(pair, shedrun.SelfRunID))
		if err != nil || !found {
			return relayengine.RunStatus{}, found, err
		}
		reading := relayengine.RunStatus{State: status.State, Error: status.Error, Row: status.CurrentProducer}
		for _, entry := range status.History {
			switch entry.Outcome {
			case shedengine.Done, shedengine.OutcomeReroute, shedengine.OutcomeSkipped:
				reading.RowExits++
			}
		}
		if newest := len(status.History) - 1; newest >= 0 {
			reading.Halt = status.History[newest].Halt
		}
		if status.State != shedengine.StateAwaiting {
			return reading, true, nil
		}
		subdir, isBouncer, err := loomrecipe.BouncerRunSubdir(status.CurrentProducer)
		if err == nil && isBouncer {
			reading.EscalationDecided, err = shedadapters.DecidedEscalation(filepath.Join(loomengine.LoomReviewsDir(pair), subdir))
		}
		if err != nil {
			failures.Fail(slug, "beamcli: a run's decided escalation does not read, so its state is judged without it", "slug", slug, "error", err)
		} else {
			failures.Recover(slug, "beamcli: a run's decided escalation reads again", "slug", slug)
		}
		return reading, true, nil
	}
}

// tickListing holds the slugs of the runs the tick in flight listed.
// The runs are unknown before the first tick and on a tick that tells no whole listing.
// A listing that lacks a run would read that run as gone.
// It is not safe for concurrent use.
type tickListing struct {
	slugs []string
	known bool
}

// take keeps the listing that input carries, in place of the last tick's.
func (l *tickListing) take(input dobbyengine.TickInput) {
	l.slugs, l.known = input.ListedRuns, input.Listed
}

// runs returns the slugs of the listed runs and reports whether they are known.
func (l *tickListing) runs() (slugs []string, known bool) {
	return l.slugs, l.known
}

// handRunLine returns a post of one line about a run, which relay takes as an item of kind and mails the orch.
// tags gives the creel tags the relay's mail of a line about slug carries.
// Nil means the mail carries its run's tag alone,
// so no mail replaces an unread one,
// and the run's teardown drops it unread.
func handRunLine(relay *relayengine.Relay, kind relayengine.Kind, tags func(slug string) creelengine.PostTags) func(ctx context.Context, slug, line string) error {
	return func(ctx context.Context, slug, line string) error {
		item := relayengine.Item{Kind: kind, Slug: slug, Line: line}
		if tags != nil {
			item.Tags = tags(slug)
		}
		return relay.Hand(ctx, item)
	}
}

// handDobbyLine returns a post of one line about no run, which relay takes as an item of kind and mails the orch.
func handDobbyLine(relay *relayengine.Relay, kind relayengine.Kind) func(ctx context.Context, line string) error {
	return func(ctx context.Context, line string) error {
		return relay.Hand(ctx, relayengine.Item{Kind: kind, Line: line})
	}
}

// handRunWatchLine returns a post of one line about a run, which relay takes as a run-watch item and mails the orch.
// The post reports whether the line was posted.
// A line the relay cannot send because no orch strand is recorded answers not posted with no error,
// so the line stays owed and counts as no failed attempt.
func handRunWatchLine(relay *relayengine.Relay) func(ctx context.Context, slug, line string) (bool, error) {
	return func(ctx context.Context, slug, line string) (bool, error) {
		err := relay.Hand(ctx, relayengine.Item{Kind: relayengine.KindRunWatch, Slug: slug, Line: line})
		if errors.Is(err, dobbyengine.ErrNoOrchStrand) {
			return false, nil
		}
		return err == nil, err
	}
}

// handLeveledLine returns a post of one line drawn at a level, which relay takes as an item of kind and mails the orch.
// The mail does not carry the level.
// orch resolves the orch the line goes to,
// and nil leaves that to the relay.
func handLeveledLine(relay *relayengine.Relay, kind relayengine.Kind, orch func() (string, bool)) func(ctx context.Context, line string, level dobbyengine.AutonomyLevel) error {
	return func(ctx context.Context, line string, _ dobbyengine.AutonomyLevel) error {
		return relay.Hand(ctx, relayengine.Item{Kind: kind, Line: line, Orch: orch})
	}
}

// ownLiveOrchStrand returns a resolver of the orch strand of worktree itself.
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

// dobbyPrograms are the run relay and the autonomy module of one dobby.
type dobbyPrograms struct {
	relay  *relayengine.Relay
	module *autonomyengine.Module
	// listed gives the relay the runs of the tick in flight.
	listed *tickListing
}

// newDobbyPrograms builds the run relay and the autonomy module of the dobby of geom, whose worktree is worktree,
// over the hub of prime.
func newDobbyPrograms(prime, worktree *lymcwd.Location, geom dobbyengine.Geometry, dirs configengine.Dirs, autonomy *runAutonomyLevels, record dobbyengine.EventRecorder) (dobbyPrograms, error) {
	autonomyClient, err := creelcli.NewScopedProgramClient(worktree, geom.Slug, autonomyengine.ProgramName)
	if err != nil {
		return dobbyPrograms{}, fmt.Errorf("open the autonomy module's creel client: %w", err)
	}
	listed := &tickListing{}
	relay, err := dobbyRelay(prime, worktree, geom, dirs, autonomy, record, listed)
	if err != nil {
		return dobbyPrograms{}, err
	}
	module, err := dobbyAutonomyModule(prime, worktree, geom, autonomyClient, record)
	if err != nil {
		return dobbyPrograms{}, err
	}
	return dobbyPrograms{relay: relay, module: module, listed: listed}, nil
}

// tick runs one tick of the relay over the runs that input lists.
// A failing step is only logged, once per episode, so it fails no tick of the dobby.
func (p dobbyPrograms) tick(ctx context.Context, input dobbyengine.TickInput) {
	p.listed.take(input)
	_ = p.relay.Tick(ctx, time.Now())
}

// wireOperatorSteps gives deps the seams that hold a run over an operator's step and put a step on the board.
func (p dobbyPrograms) wireOperatorSteps(deps *dobbyengine.Deps) {
	deps.KnockOff.HoldOperatorStep = p.relay.HoldOperatorStep
	deps.WaitReminders.FileNote, deps.WaitReminders.CloseNote = p.relay.FileUserNote, p.relay.CloseUserNote
}

// moduleDeps returns the dobby's seams of the autonomy module.
func (p dobbyPrograms) moduleDeps() dobbyengine.ModuleDeps {
	return dobbyengine.ModuleDeps{Runs: p.module.Runs, Hand: p.module.Hand, Tick: p.module.Tick, TriageSettled: p.module.TriageSettled}
}
