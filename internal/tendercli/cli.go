// cli.go builds the tender cobra command with its pause, resume, revive, status, held and reap verbs.
// It also holds the caller rules.

package tendercli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/tenderengine"
	"github.com/spf13/cobra"
)

const (
	// defaultGraceSeconds is how long busy sessions and network operations get to finish before the Esc.
	defaultGraceSeconds = 10
	// maxGraceSeconds is the longest grace a pause accepts.
	maxGraceSeconds = 60
)

// caller says who runs a verb.
type caller struct {
	// orch is true for the hub orchestrator, the prime's orch.
	orch bool
	// beam is the beam whose orch runs the verb, empty for any other caller.
	beam string
	// agent is true for any other strand.
	agent bool
	// piecer is true for an agent of the piecer role, whose slug names the worktree of the dobby that started it.
	piecer bool
	// slug is the pair an agent belongs to, empty for an agent with no pair.
	slug string
}

// callerOf reads the caller from the strand name.
// An empty name is external, the orch role in the prime is the orch, and the orch role of a beam is that beam's orch.
// A name of the piecer role is a piecer started by the dobby of the slug it carries.
// Any other name is an agent of the slug it carries.
func callerOf(strand string) caller {
	if strand == "" {
		return caller{}
	}
	name, err := agentname.Parse(strand)
	if err != nil {
		return caller{agent: true}
	}
	if name.Role == agentname.RoleOrch {
		if name.Slug == "" {
			return caller{orch: true}
		}
		return caller{beam: name.Slug}
	}
	if agentname.MatchesRole(name.Role, agentname.RolePiecer) {
		return caller{agent: true, piecer: true, slug: name.Slug}
	}
	return caller{agent: true, slug: name.Slug}
}

// refuseCaller refuses a pause, resume or revive of slug, empty for the whole hub, by a caller that may not run it.
// The orch and an external caller are never refused, and an agent may act only on its own pair.
// A piecer may act only on the run piecerRun reads for it, from the records of the dobby that started it.
// A beam's orch may act on its beam and on every pair whose beam chain holds the beam.
// That reach exists because the beam's orch is the session that settles those runs' halts.
// A call outside that reach still passes, for any pair or the whole hub,
// when sandbox reports the hub a sandbox the caller's own hub owns, so that trials can be driven there.
// A piecer's call never passes that way.
// underBeam reports whether a pair's chain holds the beam.
func refuseCaller(c caller, slug string, underBeam func(beam, slug string) (bool, error), piecerRun func() (string, bool, error), sandbox func() (bool, error)) error {
	var readErr error
	refusal := refuseOutsideOwnReach(c, slug, func(beam, slug string) (bool, error) {
		under, err := underBeam(beam, slug)
		readErr = err
		return under, err
	}, piecerRun)
	if refusal == nil || c.piecer {
		return refusal
	}
	permitted, err := sandbox()
	if err != nil {
		// The refusal of a failed chain read carries that failure, and the reach itself is then unsettled.
		if readErr != nil {
			return refusal
		}
		return fmt.Errorf(`pause: the call is outside the caller's own reach, and whether the caller's hub owns this hub as a sandbox cannot be settled: %w; way forward: resolve that cause and re-run, or ask your parent session, which runs "lym tender pause", "lym tender resume" or "lym tender revive" for you`, err)
	}
	if permitted {
		return nil
	}
	return refusal
}

// refuseOutsideOwnReach refuses a pause, resume or revive of slug that lies outside the caller's reach in its own hub.
// An agent's reach is its own pair, and a beam's orch's is its beam and the pairs under it.
// A piecer's reach is the one run piecerRun finds for it; with none found it reaches nothing.
// The orch and an external caller reach the whole hub.
func refuseOutsideOwnReach(c caller, slug string, underBeam func(beam, slug string) (bool, error), piecerRun func() (string, bool, error)) error {
	switch {
	case c.piecer:
		run, found, err := piecerRun()
		if err != nil {
			return fmt.Errorf("pause: read the run this piecer was started for: %w; way forward: re-run the verb", err)
		}
		if found && slug != "" && slug == run {
			return nil
		}
		return errors.New(`pause: a piecer may pause, resume or revive only the run it was started for; way forward: write an escalate verdict, which hands the stop on to the orch`)
	case c.agent:
		if slug != "" && slug == c.slug {
			return nil
		}
		return errors.New(`pause: an agent may pause, resume or revive only its own pair; way forward: ask your parent session, which runs "lym tender pause", "lym tender resume" or "lym tender revive" for you`)
	case c.beam != "":
		if slug != "" {
			under, err := underBeam(c.beam, slug)
			if err != nil {
				return fmt.Errorf("pause: read whether %q works under the beam %q: %w; way forward: re-run the verb", slug, c.beam, err)
			}
			if under {
				return nil
			}
		}
		return errors.New(`pause: a beam's orch may pause, resume or revive only its beam and the pairs under it; way forward: ask your parent session, which runs "lym tender pause", "lym tender resume" or "lym tender revive" for you`)
	}
	return nil
}

// pairUnderBeam reports whether the beam chain of the pair slug in the hub of location holds beam.
// The chain includes the pair itself.
// A pair not present here is under no beam.
func pairUnderBeam(location *lymcwd.Location, beam, slug string) (bool, error) {
	root := fabricengine.WorktreePath(location, slug)
	if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	pair, err := lymcwd.ResolveWorktree(root)
	if err != nil {
		return false, err
	}
	chain, err := hubgeom.OrchChain(pair)
	if err != nil {
		return false, err
	}
	return slices.ContainsFunc(chain, func(orch hubgeom.Parent) bool { return orch.Worktree == beam }), nil
}

// refuseCallerIn refuses a pause, resume or revive of slug in the hub of location
// by a calling strand that may not run it.
func refuseCallerIn(location *lymcwd.Location, slug string) error {
	strandName := os.Getenv(agentname.StrandNameEnv)
	c := callerOf(strandName)
	underBeam := func(beam, slug string) (bool, error) {
		return pairUnderBeam(location, beam, slug)
	}
	piecerRun := func() (string, bool, error) {
		statePath, err := hubgeom.DobbyStatePath(location, c.slug)
		if err != nil {
			return "", false, err
		}
		return dobbyengine.PiecerRun(statePath, strandName)
	}
	sandbox := func() (bool, error) {
		return sandboxhub.RunMayWrite(strandName, location.HubPath)
	}
	return refuseCaller(c, slug, underBeam, piecerRun, sandbox)
}

// refuseReapCaller refuses a reap, which ends orphaned processes, by any caller but the orch and an external caller.
func refuseReapCaller(c caller) error {
	if !c.agent && c.beam == "" {
		return nil
	}
	return errors.New(`reap: only the hub's orch ends orphaned processes; way forward: ask your parent session, which runs "lym tender reap" for you`)
}

// Command returns the cobra command for `lym tender`, with its pause, resume, revive, status, held and reap verbs.
func Command() *cobra.Command {
	tender := &cobra.Command{
		Use:   "tender",
		Short: "hub-wide control over what runs: pause, resume, revive, status and reap",
		Long: `tender holds the hub-wide verbs over the agent and network work that runs:
pause holds it, resume lifts the hold, revive gives a carry-on line to sessions
stalled on an API error, status shows the live entries, the holds and what
runs, and reap ends the run processes no run owns any more.
"lym p" and "lym r" are shortcuts for the first two.`,
		RunE: clihelp.GroupRunE,
	}
	tender.AddCommand(pauseCmd(), resumeCmd(), reviveCmd(), statusCmd(), heldCmd(), reapCmd())
	return tender
}

// pauseCmd returns the `tender pause` verb.
func pauseCmd() *cobra.Command {
	var grace int
	var hold, why string
	var liftFlags holdLiftFlags
	cmd := &cobra.Command{
		Use:         "pause [<slug>]",
		Short:       "pause the hub or one pair: hold agent and network work and interrupt running turns",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to halt work that should not go on for now, and take it up later where it stopped.

pause records a pause, waits a short grace for busy agent sessions and network
operations to finish, interrupts every covered session still in a running turn
with Esc, and holds every path that would start agent or network work until
"lym tender resume".

A second Esc goes only after the provider's settle time, and only into a pane
still showing a running turn. A session whose turn ended with background work
is sent no Esc and is reported under "background". A session whose pane shows no
turn though its state says one runs gets no further Esc and is under "turn_not_shown":
its turn may go on. A pair with no reed session, as after a crash, has no running
turn: it is reported under "skipped" and the pause goes on.

With no slug it covers the whole hub; with a slug it covers that pair. A repeated
pause adds no entry and interrupts only the sessions in a running turn now. A
hub pause asked for while one stands becomes the caller's, so a hibernate
request or hub stop that added it no longer lifts it. The orchestrator is
interrupted by its own watcher at the grace end, not by pause.

--hold <reason> makes a slug's pause a hold: the entry carries the reason, a
resume with no slug leaves it standing, and the dobby never resumes the run when
it lifts. A slug that already has an entry gets the reason on that entry.

--until-landed, --until-step or --until names what lifts the hold. The dobby
lifts it by itself once the named entry has landed. It reminds the orchestrator
of a step every four hours, of a time as often once the time has come, and of a
hold that names nothing once a day.

With a slug, the pause is also recorded, with any hold reason, as the run's pause
intent in its batten record, which is committed and pushed with the run's other
records. A run another machine owns is refused, naming that machine.

Example:
  lym tender pause
  lym tender pause my-task --grace 5`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			slug := ""
			if len(args) == 1 {
				slug = args[0]
			}
			if grace < 0 || grace > maxGraceSeconds {
				return fail(fmt.Errorf("pause: --grace %d is outside the range 0 to %d seconds; way forward: pass a --grace within it", grace, maxGraceSeconds))
			}
			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				return fail(err)
			}
			location, err := lymcwd.Resolve(cwd)
			if err != nil {
				return fail(err)
			}
			if err := refuseCallerIn(location, slug); err != nil {
				return fail(err)
			}
			lift, err := liftFlags.read(location, slug, hold, time.Now())
			if err != nil {
				return fail(err)
			}
			deps, slugs, err := HubDeps(location, os.Getenv(agentname.StrandNameEnv))
			if err != nil {
				return fail(err)
			}
			request := tenderengine.PauseRequest{Slug: slug, Grace: time.Duration(grace) * time.Second, HoldReason: hold, HoldLift: lift}
			if slug != "" {
				intents, err := hubRunIntents(location, slug)
				if err != nil {
					return fail(err)
				}
				if !slices.Contains(slugs, slug) {
					// A run another machine owns has no pair here, and is refused naming that machine.
					owner, subject, err := intents.Owner()
					if err != nil {
						return fail(err)
					}
					if owner != "" {
						return fail(tenderengine.OwnerRefusal(slug, owner, subject))
					}
					return fail(fmt.Errorf("pause: %q has no pair in this hub; way forward: name one of the pairs: %s", slug, strings.Join(slugs, ", ")))
				}
				request.Owner, request.Record = intents.Owner, intents.Record
			}
			report, err := tenderengine.Pause(deps, request)
			if err != nil {
				return fail(err)
			}
			if slug != "" && hold != "" {
				recordSettle(location, slug, "hold: "+hold, why)
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{"pause": report}))
			return nil
		},
	}
	cmd.Flags().IntVar(&grace, "grace", defaultGraceSeconds, "seconds busy sessions and network operations get to finish before the Esc, 0 to 60")
	cmd.Flags().StringVar(&hold, "hold", "", "hold the slug's run for this reason, until a resume names the slug or the --until-landed entry lands")
	liftFlags.register(cmd)
	cmd.Flags().StringVar(&why, whyFlag, "", whyFlagHelp)
	return cmd
}

// resumeCmd returns the `tender resume` verb.
func resumeCmd() *cobra.Command {
	var why string
	cmd := &cobra.Command{
		Use:         "resume [<slug>]",
		Short:       "lift a pause and give each interrupted session one line to carry on",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to set paused work going again once the reason for the pause is gone.

It lifts the live pause entries. With no slug it lifts every entry but
the holds "lym tender pause <slug> --hold" set (one that names a board entry also
lifts once that entry lands); with a slug it lifts that pair's
own entry, a hold included. A slug covered only by a hub-wide pause is
refused: run "lym tender resume" to lift the hub pause. A resume with nothing
to lift and no line owed is a no-op.

A resume also clears, commits and pushes the pause intent of each run whose own
entry it lifts. With a slug, a run another machine owns is refused, naming that
machine; with none, its entry is lifted and its intent stays, and an entry whose
intent cannot be cleared stays live, listed under "kept".

While an adopt's hold stands in the board, a slug held only by a bolt-hold entry
is refused, naming the hold's machine, and a resume with no slug leaves every
bolt-hold entry standing; the worktree's dobby lifts them once the hold clears,
except that one carrying a hold reason becomes a hold instead.

Each session the pause interrupted gets one line to carry on, unless its strand
is not live or its guarded send is refused, as for a running turn, a draft, a
dialog on screen or an open rewind picker; those are named with the reason. A
session another live entry still covers moves to that entry with no line. The
orchestrator's line comes from its own watcher.

A resume also sends each line still owed from an earlier resume or lift, with a
slug only those of that pair.

A lift also spawns the background pusher of each pair the lifted entries covered
that holds commits origin lacks, and the prime's records push and the board
sync. A pair a live entry still covers, one another machine owns and one that is
gone is not pushed. The report's "spawned" lists the spawns
and "spawn_failed" the ones that failed; neither fails the resume.

Example:
  lym tender resume
  lym tender resume my-task`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			slug := ""
			if len(args) == 1 {
				slug = args[0]
			}
			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				return fail(err)
			}
			location, err := lymcwd.Resolve(cwd)
			if err != nil {
				return fail(err)
			}
			if err := refuseCallerIn(location, slug); err != nil {
				return fail(err)
			}
			deps, _, err := HubDeps(location, os.Getenv(agentname.StrandNameEnv))
			if err != nil {
				return fail(err)
			}
			request := tenderengine.ResumeRequest{Slug: slug}
			held := false
			if slug != "" {
				intents, err := hubRunIntents(location, slug)
				if err != nil {
					return fail(err)
				}
				request.Verdict, request.Clear = intents.Verdict, intents.Clear
				held = slugHeld(location, slug)
			} else if request.IntentOf, err = hubIntentOf(location); err != nil {
				return fail(err)
			}
			report, err := tenderengine.Resume(deps, request)
			if err != nil {
				return fail(err)
			}
			if held && slices.Contains(report.Resumed, slug) {
				recordSettle(location, slug, "hold lift", why)
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{"resume": report}))
			return nil
		},
	}
	cmd.Flags().StringVar(&why, whyFlag, "", whyFlagHelp)
	return cmd
}

// reviveCmd returns the `tender revive` verb.
func reviveCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "revive [<slug>]",
		Short:       "give one carry-on line to each session stalled on an API error",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to get work moving again after a passing fault.

revive types one fixed carry-on line into each session whose last turn stopped
on an API error. A session in any other state is skipped with the state read, and a
session a live pause covers is left to "lym tender resume". A pair with no reed
session, as after a crash, is reported under "skipped" and the revive goes on.

With no slug it covers the whole hub, the orchestrator included: the orch gets
the line as a checked creel inject, reported with its id. With a slug it covers that pair. Every send is refused at once when
the session no longer reads stalled, or when a draft, operator activity or an
open rewind picker holds the pane; none is retried.

A session left stopped, as behind a draft or on an unanswered question, is
listed under "stopped" with the reason and the way out. The orch above its run
is told by creel mail: "parent_told" says whether it was, "not_told" why not.

Example:
  lym tender revive
  lym tender revive my-task`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			slug := ""
			if len(args) == 1 {
				slug = args[0]
			}
			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				return fail(err)
			}
			location, err := lymcwd.Resolve(cwd)
			if err != nil {
				return fail(err)
			}
			if err := refuseCallerIn(location, slug); err != nil {
				return fail(err)
			}
			deps, slugs, err := HubDeps(location, os.Getenv(agentname.StrandNameEnv))
			if err != nil {
				return fail(err)
			}
			if slug != "" && !slices.Contains(slugs, slug) {
				return fail(fmt.Errorf("revive: %q has no pair in this hub; way forward: name one of the pairs: %s", slug, strings.Join(slugs, ", ")))
			}
			report, err := reviveAndTell(location, deps, slug)
			if err != nil {
				return fail(err)
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{"revive": report}))
			return nil
		},
	}
}

// statusCmd returns the `tender status` verb, which any caller may run since it writes nothing.
func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "status",
		Short:       "print the live pause entries, the network operations in flight, the parent locks held, every live session, the processes running a replaced binary, the processes registered to runs and each pair's owner",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to see what is running or held in the hub before acting on it, and what needs a hand.

Each live session is listed with its state, cause and whether a pause entry covers it.
skipped lists each pair, the prime included, with no reed session, whose sessions are not read.
processes lists every live process registered to a run, by owner, with its role,
pid and age and whether it is an orphan: its owner has no pair and no live batten,
and it works outside every registered worktree.
It also lists the lym processes in a deleted hub directory that no record owns.
owners lists each pair of this machine with the machine that owns it, then each
run-held board entry owned by another machine that has no pair here, so a run
owned elsewhere is never read as stalled or landed.
failed_pushes lists every push origin refused that this machine still holds a
record of, each with its way forward.
It changes nothing. Any caller may run it.

Example:
  lym tender status`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				return fail(err)
			}
			location, err := lymcwd.Resolve(cwd)
			if err != nil {
				return fail(err)
			}
			deps, _, err := HubDeps(location, os.Getenv(agentname.StrandNameEnv))
			if err != nil {
				return fail(err)
			}
			report, err := tenderengine.Status(deps)
			if err != nil {
				return fail(err)
			}
			failedPushes, err := fabricengine.FailedPushFields(location.HubPath)
			if err != nil {
				return fail(err)
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{"status": report, "failed_pushes": failedPushes}))
			return nil
		},
	}
}

// reapCmd returns the `tender reap` verb.
func reapCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "reap",
		Short:       "end the run processes whose run is gone",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to free what processes left by dead or removed runs still take up.

reap ends exactly the orphans a fresh "lym tender status" lists:
every process of an owner with no pair and no
live batten, each by SIGTERM and then SIGKILL, and each lym process in a deleted
directory of the hub that no record owns. A reused pid is left alone.

It never ends a process of the hub owner, of a pair that exists, of a run whose
batten is running, or one working inside a registered worktree; the pair's own
end verbs and "lym batten cancel" end those. A process that survives SIGKILL is
named with its role, and reap exits non-zero: run it again once it is gone.

Only the orch and an external caller may run it; an agent asks its parent session.

Example:
  lym tender reap`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx := cmd.Context()
			out := cmd.OutOrStdout()
			fail := func(err error) error {
				clihelp.SetExit(ctx, output.Err(out, err.Error()))
				return nil
			}
			if err := refuseReapCaller(callerOf(os.Getenv(agentname.StrandNameEnv))); err != nil {
				return fail(err)
			}
			cwd, err := lymcwd.CwdFrom(ctx)
			if err != nil {
				return fail(err)
			}
			location, err := lymcwd.Resolve(cwd)
			if err != nil {
				return fail(err)
			}
			deps, _, err := HubDeps(location, os.Getenv(agentname.StrandNameEnv))
			if err != nil {
				return fail(err)
			}
			report, err := tenderengine.Reap(deps)
			if err != nil {
				clihelp.SetExit(ctx, output.ErrFields(out, err.Error(), map[string]any{"reap": report}))
				return nil
			}
			clihelp.SetExit(ctx, output.Ok(out, map[string]any{"reap": report}))
			return nil
		},
	}
}
