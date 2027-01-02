// cli.go builds the cobra command tree of `lym beam`, one constructor per verb.

package beamcli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
	"github.com/Knatte18/loomyard/internal/sandboxhub"
	"github.com/Knatte18/loomyard/internal/specverb"
	"github.com/spf13/cobra"
)

// NoPrimeClaimFlag is the hidden `beam start` flag that leaves a prime with no recorded owner unclaimed.
const NoPrimeClaimFlag = "no-prime-claim"

// Command returns the root cobra command of the beam module, with its verb groups attached.
func Command() *cobra.Command {
	beam := &cobra.Command{
		Use:   "beam",
		Short: "make, describe, flag ready, land, start and stop beams, the long-lived pairs that group board work, file a beam's merge from its parent, and show their dobbies and orchs",
		Long: `A beam is a long-lived pair that groups board work: its tasks fork from the
beam's own branch and land back into it, and it is one unit of two parts, its dobby
and its orch, that run on the machine owning it. The dobby drives the runs of the
beam's tasks, and the orch is the session that works the beam with the operator.
"lym beam start" brings both up and "lym beam stop" takes both down. Create,
start-goal and status run from the hub's prime worktree and from any beam, ready, land,
merge-parent and chase-wait from anywhere in the hub, and all act on the prime's
location.`,
		RunE: clihelp.GroupRunE,
	}
	beam.AddCommand(createCmd(), startGoalCmd(), describeCmd(), prCmd(), readyCmd(), landCmd(), mergeParentCmd(), startCmd(), stopCmd(), rootDriveCmd(), statusCmd(), autonomyCmd(), chaseWaitCmd(), dobbyCmd(), autonomySetCmd(), triageRulesCmd())
	return beam
}

// triageRulesCmd returns the `beam triage-rules` verb, which prints the one triage instruction.
func triageRulesCmd() *cobra.Command {
	return specverb.Command("triage-rules",
		"print the one triage instruction the triage agent and the orch follow to make tasks of a triage line's notes",
		`Can be used to sort a batch of open notes into tasks the same way, whoever does the sorting.

Prints the hub's copy of `+specs.BeamTriageSpecName+`: how the notes of a [dobby triage]
or sweep line become tasks. "lym board entry-types" says what each entry type becomes.
It prints as markdown, not JSON; an error prints as JSON. It runs from any worktree of the hub and writes nothing.

Example:
  lym beam triage-rules`,
		specs.BeamTriageSpecName, specverb.HubOfCwd)
}

// prCmd returns the `beam pr` group, whose verbs act on the pull request from a beam's branch into its parent.
func prCmd() *cobra.Command {
	pr := &cobra.Command{
		Use:   "pr",
		Short: "open, update, check and close the pull request from a beam's branch into its parent",
		Long: `The pull request verbs of a beam. The beam's orch runs them when the operator
says so, so it never runs gh by hand; under autonomy, an instruction in the
run relay's mail is the exception. They act only on the pull request from the
beam's own branch into its parent, read a GitHub token only through lym's own
client, and never merge a pull request: Finalize merges it on GitHub when the beam
lands. All but "status", which starts nothing and changes no beam state, refuse once "lym beam ready" has
flagged the beam.`,
		RunE: clihelp.GroupRunE,
	}
	pr.AddCommand(prOpenCmd(), prUpdateCmd(), prStatusCmd(), prCloseCmd())
	return pr
}

// prOpenCmd returns the `beam pr open` verb.
func prOpenCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "open <slug>",
		Short:       "open the pull request from a beam's branch into its parent and record it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to put a beam's work up for review on GitHub before it merges into its parent.

Pushes the beam <slug>'s branch, then finds the open pull request from it into
its parent or creates one with the title and body of the change description, marks
a draft it finds ready for review without editing its text, and records it in
the beam's landing record. A pull request the record names is checked
instead: one GitHub reports open answers already and commits the record, a closed
one is reopened and a merged one is left as it is. A merge with every beam commit
lands the beam. The orch runs it on the operator's word, and never merges.

It runs anywhere in the hub and refuses, each naming its way forward:
  - an entry that is not an open beam project, or a beam with no pair here
  - a beam, or a beam's parent, that another machine owns
  - a beam with no pawl run, or whose run is not at Beam-Await
  - a beam flagged ready with "lym beam ready <slug>", which is final
  - a beam with no change description recorded, "lym beam describe <slug>" records it
  - with no pull request recorded, a change description that holds a private key
    or a token
  - a beam with no commits beyond its parent
  - an origin that is not on GitHub, or a parent branch with no upstream, or a push skip
  - a beam whose merge task is not done, "lym batten status <task>" follows the task
  - a beam that conflicts with its parent branch, "lym beam merge-parent <slug>" settles it
  - a failed push or GitHub call

The merge task and conflict checks run before any push or reopen;
a beam only behind its parent still opens.

Example:
  lym beam pr open payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := onHubLandDeps(cmd, "lym beam pr open", func(deps landDeps) (map[string]any, error) { return prOpen(cmd.Context(), deps, args[0]) })
			return finishVerb(cmd, result, err)
		},
	}
}

// prUpdateCmd returns the `beam pr update` verb.
func prUpdateCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "update <slug>",
		Short:       "push a beam's branch and bring its recorded pull request up to date",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to bring what reviewers see on a beam's pull request up to date.

Pushes the beam <slug>'s branch, sets its recorded pull request's title and body
from the change description, marks a draft ready for review and records the
pushed head. "lym beam describe" runs it too. The orch runs it on the operator's
word, and never merges.

From anywhere in the hub, it refuses what "lym beam pr open" refuses of the
entry, the owners, the run and the ready record, a beam with no pull request
recorded, naming "lym beam pr open <slug>", a change description that holds a
private key or a token, an origin a pull request is not possible on, and a
failed push or GitHub call.

Example:
  lym beam pr update payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := onHubLandDeps(cmd, "lym beam pr update", func(deps landDeps) (map[string]any, error) { return prUpdate(cmd.Context(), deps, args[0]) })
			return finishVerb(cmd, result, err)
		},
	}
}

// prStatusCmd returns the `beam pr status` verb.
func prStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "status <slug>",
		Short:       "read whether a beam's recorded pull request can merge now and what stops it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to see what stands between a beam's pull request and its merge.

Prints, for the pull request the beam <slug>'s landing record names, its state,
draft, head, GitHub's mergeable_state, review approval (of an open pull request
alone), each required check of the parent branch with its conclusion, and mergeable_now: whether GitHub would merge
it now with the beam's head, else causes says why. A mergeable_state GitHub has not
computed is read again for up to a minute first. "lym beam ready" judges by it;
nothing changes.

It answers at any row of the beam's run up to Beam-Down. With none
recorded it answers recorded false, naming "lym beam pr open <slug>" while the run
waits at Beam-Await and, at a later row, that Finalize decides the landing's pull
request by the parent's rules. It refuses an entry that is not an open beam
project with a pair here, an origin a pull request is not possible on, and a
failed GitHub call.

Example:
  lym beam pr status payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := onHubLandDeps(cmd, "lym beam pr status", func(deps landDeps) (map[string]any, error) { return prStatus(cmd.Context(), deps, args[0]) })
			return finishVerb(cmd, result, err)
		},
	}
}

// prCloseCmd returns the `beam pr close` verb.
func prCloseCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "close <slug>",
		Short:       "close a beam's recorded pull request so the beam lands without it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used when the operator decides that a beam should land without a pull request.

Closes the pull request the landing record of the beam <slug> names, with one
comment, and drops it from the record. An open pull request is closed; one GitHub
reports closed or merged is only dropped. The comment says the operator chose to
land without one where the parent's rules allow that, else only that it closed; the answer says what follows, naming
"lym beam pr open <slug>" when "lym beam ready <slug>" refuses until one is recorded
again.

Never close one to add work: work lands into the beam while it stays open.

From anywhere in the hub, it refuses what "lym beam pr open" refuses of the
entry, the owners, the run and the ready record, a beam with no pull request
recorded, naming "lym beam pr open <slug>", an origin a pull request is not
possible on, and a failed GitHub call.

Example:
  lym beam pr close payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := onHubLandDeps(cmd, "lym beam pr close", func(deps landDeps) (map[string]any, error) { return prClose(cmd.Context(), deps, args[0]) })
			return finishVerb(cmd, result, err)
		},
	}
}

// describeCmd returns the `beam describe` verb.
func describeCmd() *cobra.Command {
	return describeCmdOver(func(cmd *cobra.Command, slug string, draft bool) (*map[string]any, error) {
		return onHubLandDeps(cmd, "lym beam describe", func(deps landDeps) (map[string]any, error) {
			return describe(cmd.Context(), deps, slug, draft)
		})
	})
}

// describeCmdOver returns the `beam describe` verb, which hands its slug argument and --draft flag to run.
func describeCmdOver(run func(cmd *cobra.Command, slug string, draft bool) (*map[string]any, error)) *cobra.Command {
	var draft bool
	cmd := &cobra.Command{
		Use:         "describe <slug>",
		Short:       "record the change description the orch wrote for a beam, which its pull request carries",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to tell the reviewers of a beam's pull request what the beam ends up changing.

Records the change description of the beam <slug>: summary.md in the beam
worktree's _lym/landing directory, which the beam's orch writes. Under autonomy the
orch runs it as the run relay's mail says. A heading line is
the pull request's title and the text under it its body. The verb validates the
file, stamps the landing record and commits the two together. When a pull request
is recorded it then runs "lym beam pr update <slug>", so the pull request carries
the text. Edit the file and run it again to change it; nothing at or after
landing rewrites it.

With --draft it writes a starting point to summary.md instead and records
nothing: the entry's title and brief, then every commit the beam adds, each member
pull request by its number, title and merge time. The draft ends with a Merge danger
section whose door and blast radius are placeholders; call both before recording.

The description states what the beam ended up with, never the way there or its
decisions, and lists every member pull request.

It runs anywhere in the hub and refuses, each naming its way forward:
  - an entry that is not an open beam project, or a beam with no pair here
  - a beam another machine owns, or whose parent another machine owns
  - a beam with no pawl run, or whose run is not at Beam-Await, in any state
  - a beam flagged ready with "lym beam ready <slug>", which is final
  - a missing description, naming --draft
  - --draft over a description that already stands, naming the file
  - a description that fails validation, naming each finding
  - a failed pull request update, such as over a private key or a token in the
    description, after the description is recorded

Follow it with "lym beam pr open <slug>" when no pull request is recorded.

Examples:
  lym beam describe payments --draft
  lym beam describe payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := run(cmd, args[0], draft)
			return finishVerb(cmd, result, err)
		},
	}
	cmd.Flags().BoolVar(&draft, "draft", false, "write a starting point to summary.md, from the entry and the beam's commits, and record nothing; refused when summary.md exists")
	return cmd
}

// mergeParentCmd returns the `beam merge-parent` verb.
func mergeParentCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "merge-parent <slug>",
		Short:       "file a task in a beam that merges the beam's parent branch into it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to bring what the parent branch gained into a beam, so that the beam can be landed.

Files a darn task in the project of the beam <slug> whose run merges the beam's
parent branch into the beam: its writer runs "lym fabric merge-in <parent branch>"
in the task's own worktree, settles the conflicts and the gate failures. When the
merge stops on a conflict, the task's Code-Review perch reviews the merge alone;
any other merge, a beam only behind its parent included, has it off.
Its landing brings the merge
into the beam as a true merge, with no pull request, whatever the beam's own
` + pullRequestName() + `, so the beam keeps the parent's commit as an ancestor; its own pull request
reviews the merge again. The beam's dobby starts it as any member. The orch runs
it before "lym beam ready"; Finalize merges the parent in again at landing.

The task's slug is the beam's slug and "-merge-in", numbered from -2 when a board
entry, a batten run directory or a task branch holds that slug, and it carries the
beam's labels.

It runs anywhere in the hub and refuses, each naming its way forward:
  - an entry that is not an open beam project with a pair here
  - a beam another machine owns, or whose parent another machine owns
  - a beam with no pawl run, or whose run is not at Beam-Await
  - a beam flagged ready with "lym beam ready <slug>", since a member filed after
    the flag never starts and its open entry holds the landing
  - a beam whose origin record names no parent branch
  - a beam whose merge task stands open

Example:
  lym beam merge-parent payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := onHubLandDeps(cmd, "lym beam merge-parent", func(deps landDeps) (map[string]any, error) { return mergeParent(deps, args[0]) })
			return finishVerb(cmd, result, err)
		},
	}
}

// startResult is the envelope of `beam start`: the outcome per beam.
type startResult struct {
	Beams []startEntry `json:"beams"`
}

// startEntry is one beam's outcome of `beam start`:
// the dobby's outcome and detail, what the orch start did, and the error that stopped it.
// Reconcile, FailedPushes, OwnerPauses and Mutations hold what the one prepared beam gathered for the hub;
// they are absent on the others.
type startEntry struct {
	Worktree         string                     `json:"worktree"`
	Outcome          string                     `json:"outcome,omitempty"`
	Detail           string                     `json:"detail,omitempty"`
	Action           string                     `json:"action,omitempty"`
	PromptSource     string                     `json:"prompt_source,omitempty"`
	AbandonedSession string                     `json:"abandoned_session,omitempty"`
	Warnings         []string                   `json:"warnings,omitempty"`
	Error            string                     `json:"error,omitempty"`
	Reconcile        *fabriclayout.OriginReport `json:"reconcile,omitempty"`
	FailedPushes     []map[string]any           `json:"failed_pushes,omitempty"`
	OwnerPauses      []map[string]string        `json:"owner_pauses,omitempty"`
	Mutations        []fabriclayout.Mutation    `json:"mutations,omitempty"`
}

// startCmd returns the `beam start` verb.
func startCmd() *cobra.Command {
	var all, noPrimeClaim bool
	cmd := &cobra.Command{
		Use:         "start [<slug>]",
		Short:       "bring a beam up: its dobby and its orch",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to get work on a beam going, for the first time or again after it was taken down.

Brings up the beam's dobby, the daemon that starts its released tasks and drives
their batten runs, and its orch, the session that works it with the operator.
With no slug it acts on the worktree it runs in, the prime or a beam; the slug
"root" names the prime, and any other slug names that beam from anywhere in the hub.

The orch resumes the session it recorded, else starts from the last handoff, else
from a fresh prompt. A dobby that is live already is left alone, and so is a live orch
whose account fits its setting, so the verb is idempotent. A live orch whose account no
longer fits is relaunched with a resume on the account the setting resolves to now.
Run from the orch's own pane, that check and relaunch happen in a detached
process once the verb exits.
A verb still running when that process gives up waiting leaves the orch on its old
account, and the watch log says so; run the verb again from outside the orch's pane.
Before anything starts it reconciles the hub's config once after a binary change and the
hub's branches against origin, claims a prime no owner is recorded for, and pauses the
runs another machine owns. A beam another machine owns, or one held by
a run other than its own landing, is refused with its way forward; "lym adopt <beam>"
takes a beam over, and "lym adopt root" the prime. A beam in its own landing gets its
orch back and its dobby stays down, so the operator can follow a halted Finalize with
the orch.

It refuses a task pair, naming the beam it belongs to, and a slug with no pair here.
It refuses during a stop of the hub or the beam.
A dev build refuses every hub that is not its sandbox.
A hub moved or copied by hand, or whose move did not finish, is refused, naming the
"lym hub move" call that mends it.
It prints the outcome per beam and exits non-zero when one failed.

Example:
  lym beam start
  lym beam start payments
  lym beam start --all`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			slug := ""
			if len(args) == 1 {
				slug = args[0]
			}
			if all && slug != "" {
				return finishVerb[startResult](cmd, nil, fmt.Errorf("lym beam start: a slug and --all are exclusive; way forward: drop the slug to start every owned beam, or drop --all to start %s alone", slug))
			}
			result, err := start(cmd, slug, all, noPrimeClaim)
			return finishVerb(cmd, result, err)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "start the prime and every local self-driven beam this machine owns")
	cmd.Flags().BoolVar(&noPrimeClaim, NoPrimeClaimFlag, false, "leave a prime with no recorded owner unclaimed")
	_ = cmd.Flags().MarkHidden(NoPrimeClaimFlag)
	return cmd
}

// start runs `beam start` for slug, or for every owned beam with all.
// A refusal of the target touches no state.
// A nil result is a refusal made before any beam was tried.
// With noPrimeClaim the bring-up claims no prime that has no recorded owner.
func start(cmd *cobra.Command, slug string, all, noPrimeClaim bool) (*startResult, error) {
	location, err := actingLocation(cmd, "start")
	if err != nil {
		// A pair of a moved hub does not resolve, so the hub above it is what tells why.
		if cwd, cwdErr := lymcwd.CwdFrom(cmd.Context()); cwdErr == nil {
			if moved := orchcli.RefuseMovedHubAbove(cwd); moved != nil {
				return nil, fmt.Errorf("lym beam start: %w", moved)
			}
		}
		return nil, err
	}
	if err := sandboxhub.RefuseDevBuild(location.HubPath); err != nil {
		return nil, fmt.Errorf("lym beam start: %w", err)
	}
	if err := orchcli.RefuseMovedHub(location.HubPath); err != nil {
		return nil, fmt.Errorf("lym beam start: %w", err)
	}
	targets, err := startTargets(location, slug, all)
	if err != nil {
		return nil, err
	}
	if len(targets) > 0 {
		if geometry, inHub := hubgeom.ReconcileGeometry(targets[0].Location); inHub {
			if err := hubreconcile.Ensure(geometry, hubreconcile.Options{}); err != nil {
				return nil, fmt.Errorf("lym beam start: %w", err)
			}
		}
	}
	result, err := startBeams(targets, func(target beamTarget, prepare bool) (orchcli.BeamUpReport, error) {
		return orchcli.BeamUp(target.Location, startOptions(target, prepare, noPrimeClaim))
	})
	if all {
		noteUnreadPair(location, &result)
	}
	if err != nil {
		return &result, fmt.Errorf("lym beam start: %w; way forward: fix the cause each names, then run `lym beam start` again", err)
	}
	return &result, nil
}

// noteUnreadPair adds a warning to the first entry of result when a pair of the hub of location does not read.
// A beam behind such a pair is not among the owned ones.
// A result with no entry is left as it is.
func noteUnreadPair(location *lymcwd.Location, result *startResult) {
	if len(result.Beams) == 0 {
		return
	}
	prime, err := hubgeom.PrimeWithoutGit(location)
	if err == nil {
		_, err = hubgeom.LocalBeams(prime)
	}
	if err != nil {
		result.Beams[0].Warnings = append(result.Beams[0].Warnings, fmt.Sprintf("a pair does not read, so a beam behind it was not started (%v); way forward: fix the cause it names, then run `lym beam start --all` again", err))
	}
}

// startOptions returns the bring-up options of `beam start` for target.
// prepare runs the hub-scope steps, and noPrimeClaim leaves the prime claim out of them.
func startOptions(target beamTarget, prepare, noPrimeClaim bool) orchcli.BeamUpOptions {
	return orchcli.BeamUpOptions{Prepare: prepare, NoPrimeClaim: noPrimeClaim, ArchiveOwned: ownerArchiveBeforeRefusal(target)}
}

// startTargets resolves what `beam start` brings up: every beam this machine owns with all, else the one beam slug names.
func startTargets(location *lymcwd.Location, slug string, all bool) ([]beamTarget, error) {
	if !all {
		target, err := resolveBeamTarget(location, slug)
		if err != nil {
			return nil, err
		}
		return []beamTarget{target}, nil
	}
	primeOfHub, err := resolveBeamTarget(location, rootSlug)
	if err != nil {
		return nil, err
	}
	prime := primeOfHub.Location
	owned, err := dobbyengine.OwnedWorktrees(hubgeom.DobbyStart(prime))
	if err != nil {
		return nil, fmt.Errorf("lym beam start: %w", err)
	}
	targets, err := ownedTargets(prime, owned)
	if err != nil {
		return nil, fmt.Errorf("lym beam start: %w", err)
	}
	return targets, nil
}

// stopCmd returns the `beam stop` verb.
func stopCmd() *cobra.Command {
	var all, detached bool
	cmd := &cobra.Command{
		Use:         "stop [<slug>]",
		Short:       "take a beam down: its orch and its dobby; with --all, the whole hub on this machine",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to free the machine of a beam's processes, or of the whole hub's, and resume later.

Takes a beam down: removes its orch strand, ends its dobby, and last ends the orch
session's registered Claude process.
With no slug it acts on the worktree it runs in, the prime or a beam; the slug "root"
names the prime, and any other slug names that beam from anywhere in the hub. Each part
stops only when it is live, so a second call stops nothing, and the next
"lym beam start" resumes the orch's recorded session. The run loops the dobby drove
end with it, and the next dobby of the beam resumes those runs.

It refuses a task pair, naming the beam it belongs to, and a slug with no pair here.
It refuses during another stop of the same beam.
It prints what it stopped.

With --all it takes down the hub, whoever owns each worktree, and writes no
tracked record.
It re-starts itself detached in the prime, printing that pid, so it
outlives the calling session. It shows what it waits for on the hub's
terminals. While a stop runs, a second one only says so, and no orch or dobby starts.
It pauses the hub and waits, as hibernate does, until every session is idle, no
network call is in flight and no land lock is held; past that wait it goes on and
names what was busy. It then downs each task pair's processes and reed session, takes
down the prime's and each beam's orch and dobby, downs the beams' reed sessions, ends
the run processes no run owns, lifts its own pause entry, one a killed stop left
included, and downs the prime's reed session. Last it ends what serves the whole
hub: the Slack relay, the pushers, the creel daemon and, once no gate uses it, the
farm listener. Another caller's hub pause, and a Bolt hold, stay.
A running action's script is left running and named as a failed step;
"lym action stop <slug>" ends it.
Its report goes to lym's log. "lym beam start --all" or "lym s" brings the hub back.

Example:
  lym beam stop
  lym beam stop payments
  lym beam stop --all`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			slug := ""
			if len(args) == 1 {
				slug = args[0]
			}
			if all {
				return stopAll(cmd, slug, detached)
			}
			result, err := stop(cmd, slug)
			return finishVerb(cmd, result, err)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "take down every orch, dobby, run and reed session of the hub on this machine, and the processes that serve the whole hub")
	cmd.Flags().BoolVar(&detached, stopDetachedFlag, false, "run the hub stop's sequence in this process; set on the detached re-start")
	_ = cmd.Flags().MarkHidden(stopDetachedFlag)
	return cmd
}

// stop runs `beam stop` for slug.
// A nil result is a refusal made before anything was stopped.
func stop(cmd *cobra.Command, slug string) (*orchcli.BeamDownReport, error) {
	location, err := actingLocation(cmd, "stop")
	if err != nil {
		return nil, err
	}
	target, err := resolveBeamTarget(location, slug)
	if err != nil {
		return nil, err
	}
	holder, underWay, err := orchcli.BeamStopUnderWay(target.Location)
	if err != nil {
		return nil, fmt.Errorf("lym beam stop: read whether a stop is under way: %w", err)
	}
	if underWay {
		return nil, fmt.Errorf("lym beam stop: a stop of %s is already under way (%s); way forward: let it end", target.Label, holder)
	}
	report, err := orchcli.BeamDown(target.Location)
	if err != nil {
		return &report, fmt.Errorf("lym beam stop: %w", err)
	}
	return &report, nil
}

// actingLocation resolves the worktree the command runs in.
// A refusal carries the resolver's error and where to run the verb.
func actingLocation(cmd *cobra.Command, verb string) (*lymcwd.Location, error) {
	cwd, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return nil, fmt.Errorf("lym beam %s: %w", verb, err)
	}
	location, err := lymcwd.Resolve(cwd)
	if err != nil {
		return nil, fmt.Errorf("lym beam %s: %w; way forward: run it from the hub's prime worktree or from a beam", verb, err)
	}
	return location, nil
}

// finishVerb prints a verb's result in the standard envelope and records its exit.
// A nil result is a refusal made before the verb did anything, and prints no result.
func finishVerb[T any](cmd *cobra.Command, result *T, err error) error {
	ctx := cmd.Context()
	out := cmd.OutOrStdout()
	switch {
	case err != nil && result == nil:
		clihelp.SetExit(ctx, output.Err(out, err.Error()))
	case err != nil:
		clihelp.SetExit(ctx, output.ErrFields(out, err.Error(), map[string]any{"result": result}))
	default:
		clihelp.SetExit(ctx, output.Ok(out, map[string]any{"result": result}))
	}
	return nil
}

// dobbyCmd returns the hidden `beam dobby` verb, which runs as a detached process.
func dobbyCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "dobby <worktree-root>",
		Short:       "run the dobby daemon of the worktree at <worktree-root>",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal, clihelp.RunProcessAnnotation: clihelp.AnnotationEnabled, clihelp.WaitingProcessAnnotation: clihelp.AnnotationEnabled},
		Long: `Can be used to keep a worktree's released tasks moving unattended.
lym starts it, never you; it runs until signalled
or another machine owns the beam.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			clihelp.SetExit(cmd.Context(), runDobby(ctx, cmd.OutOrStdout(), args[0]))
			return nil
		},
	}
}

// pusherHost makes the pushers this process starts run inside it until ctx ends, and returns the undo.
// It is nil until installed, and each pusher start then spawns a process of its own.
var pusherHost func(ctx context.Context) (uninstall func())

// InstallPusherHost sets the host a dobby runs its pushers in, so that this package links no pusher.
func InstallPusherHost(host func(ctx context.Context) (uninstall func())) {
	pusherHost = host
}

// runDobby places the worktree at root, registers this process as its dobby, and runs it until ctx ends.
// It prints the outcome and returns the exit code.
// When another dobby already runs the worktree, it registers and runs nothing.
// With a pusher host installed, every pusher the dobby starts runs inside this process until ctx ends.
func runDobby(ctx context.Context, out io.Writer, root string) int {
	if pusherHost != nil {
		defer pusherHost(ctx)()
	}
	return runDobbyWith(ctx, out, root, wireDobby, orchcli.NotifyFromScoped, reapInheritedChildren)
}

// wireDobby builds the dependencies of the dobby whose geometry is geom over the hub of prime.
// It reconciles the hub's config before a setting is read, in a dobby re-executed on a new binary too.
func wireDobby(prime *lymcwd.Location, geom dobbyengine.Geometry) (dobbyengine.Deps, error) {
	hubgeom.ReconcileBeforeLoad(prime)
	return hubDobbyDeps(prime, geom)
}

// reapInheritedChildren waits on the batten passes a dobby re-exec'd onto a new binary keeps from its old image.
// Nothing is left waiting on them.
func reapInheritedChildren() {
	if pids, err := proc.ReapInheritedChildren(); err != nil {
		logger.Warn("beamcli: the dobby's inherited children are not reaped", "error", err)
	} else if len(pids) > 0 {
		logger.Info("beamcli: the dobby reaps the children it inherited", "pids", pids)
	}
}

// runDobbyWith places the worktree at root and runs its dobby until ctx ends.
// The wire seam builds the dobby's dependencies over the hub.
// The notify seam posts a notice to the nearest live orch,
// and the reap seam waits on the children the dobby inherited.
// The reap runs once the worktree is placed and before the dobby starts anything,
// so a refused start waits on no child of the process.
// Each exit it takes before dobbyengine.Run leaves a line in the dobby's log, and one after a re-exec also a notice.
// Where selfexec execs, the process moves its standard output and error onto the beam's `dobby.out`.
// It rotates that file once it holds the lock.
func runDobbyWith(
	ctx context.Context, out io.Writer, root string,
	wire func(prime *lymcwd.Location, geom dobbyengine.Geometry) (dobbyengine.Deps, error),
	notify func(from *lymcwd.Location, slug, program, line string) (bool, error),
	reap func(),
) int {
	location, prime, geom, err := placeDobby(root)
	if err != nil {
		if location != nil {
			traceRefusedStart(location, err, notify)
		}
		return output.Err(out, err.Error())
	}
	reap()
	if selfexecs() {
		if err := reopenStdio(geom.OutPath); err != nil {
			logger.Warn("beamcli: the dobby's output was not moved onto its output file", "path", geom.OutPath, "error", err)
		}
	}
	deps, err := wire(prime, geom)
	if err != nil {
		traceFailedWiring(geom, err, notify)
		return output.Err(out, fmt.Sprintf("lym beam dobby: wire the dobby over the hub: %v", err))
	}
	deps.Locked = func() error {
		if err := registerDobby(fabriclayout.RunProcDir(prime.HubPath), geom); err != nil {
			return fmt.Errorf("register the dobby: %w", err)
		}
		// No pass has started in this process image, and a re-exec keeps the pid an earlier image's records name.
		if err := battencli.RemoveEarlierPassRecords(fabriclayout.RunProcDir(prime.HubPath)); err != nil {
			logger.Warn("beamcli: the records of an earlier image's passes were not removed", "error", err)
		}
		if selfexecs() {
			rotateOutput(geom.OutPath)
		}
		return nil
	}
	deps.Confine, deps.OOMKills = dobbyConfine(), proc.OOMKillsInCgroup
	deps.RunWaits = func(slug string) bool { return battencli.RunWaits(prime, slug) }
	switch err := dobbyengine.Run(ctx, geom, deps); {
	case errors.Is(err, dobbyengine.ErrDobbyRunning):
		return output.Ok(out, map[string]any{"already_running": true})
	case err != nil:
		return output.Err(out, fmt.Sprintf("lym beam dobby: %v", err))
	}
	return output.Ok(out, map[string]any{"stopped": true})
}

// placeDobby resolves the worktree at root into its own location, the prime's location and the dobby's geometry.
// Only the prime and a local pair whose origin record carries the beam mark are placed.
// A refusal made once the worktree resolved still returns its location, which is nil for a refusal before that.
func placeDobby(root string) (*lymcwd.Location, *lymcwd.Location, dobbyengine.Geometry, error) {
	refuse := func(format string, args ...any) error {
		return fmt.Errorf("lym beam dobby: "+format+"; way forward: run `lym beam start`, which starts the dobby of the prime and of each beam this machine owns", args...)
	}
	absolute, err := filepath.Abs(root)
	if err != nil {
		return nil, nil, dobbyengine.Geometry{}, refuse("resolve %s: %v", root, err)
	}
	location, err := lymcwd.ResolveWorktree(absolute)
	if err != nil {
		if moved := orchcli.RefuseMovedHubAbove(absolute); moved != nil {
			return nil, nil, dobbyengine.Geometry{}, fmt.Errorf("lym beam dobby: %w", moved)
		}
		return nil, nil, dobbyengine.Geometry{}, refuse("%s is not a worktree of a hub: %v", absolute, err)
	}
	if err := orchcli.RefuseMovedHub(location.HubPath); err != nil {
		return location, nil, dobbyengine.Geometry{}, fmt.Errorf("lym beam dobby: %w", err)
	}
	if err := fabricengine.RequireDrivableWorktree(location); err != nil {
		return location, nil, dobbyengine.Geometry{}, refuse("%s is not a worktree a dobby drives: %v", absolute, err)
	}
	primeName, err := fabricengine.PrimeName(location)
	if err != nil {
		return location, nil, dobbyengine.Geometry{}, refuse("cannot tell the prime of the hub of %s: %v", absolute, err)
	}
	prime := location
	if location.WorktreeName != primeName {
		origin, found, err := fabricengine.ReadOrigin(location)
		if err != nil {
			return location, nil, dobbyengine.Geometry{}, refuse("cannot read the origin record of %s: %v", location.WorktreeName, err)
		}
		if !found || !origin.Beam {
			return location, nil, dobbyengine.Geometry{}, refuse("%s is neither the prime nor a beam", location.WorktreeName)
		}
		if prime, err = lymcwd.ResolveWorktree(fabricengine.WorktreePath(location, primeName)); err != nil {
			return location, nil, dobbyengine.Geometry{}, refuse("resolve the prime of the hub: %v", err)
		}
	}
	geom, err := hubgeom.DobbyGeometry(prime, location.WorktreeName)
	if err != nil {
		return location, nil, dobbyengine.Geometry{}, refuse("%v", err)
	}
	return location, prime, geom, nil
}

// createCmd returns the `beam create` verb.
func createCmd() *cobra.Command {
	var anchor string
	cmd := &cobra.Command{
		Use:         "create <slug>",
		Short:       "make a project entry a beam: record its owner and start its pawl run",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to group a project's tasks on a branch of their own that merges back as one.

Turns the board's project entry <slug> into a beam. Make the
project first with "lym board upsert".

It runs from the beam's parent worktree, the prime or a nested beam's parent beam,
and refuses elsewhere naming that path and the same command there.

A new beam starts with beam.pull_request off, whatever its parent sets, and
inherits beam.autonomy.

Steps, in order, each skipped when its result is there, so a re-run finishes a
stopped create:
  1. claim the root for this machine when the board records no root owner
  2. record this machine as the project's owner with the beam flag and the pawl recipe
  3. start the beam's pawl run, detached, which its parent's dobby drives on: it
     makes the pair and starts a self-driven beam's dobby and orch

Before step 3 it removes a done batten run under the same slug whose pair is gone and
whose child ran motif, reported as "motif_run_cleared". Any other done run is refused,
naming "lym batten cleanup --apply", until the parent's dobby removes it.

A pawl run in flight is reported live and starts nothing. A first pass a covering
pause refused leaves no run, and the same "lym beam create <slug> [--anchor <dir>]"
after the lift starts it. A flagged beam left by a first pass that died takes the same
--anchor again.

With --anchor <dir> the new pair takes <dir> of the code checkout as its anchor
instead of its parent's; the directory must be tracked in the commit the beam forks
from. A pair that already exists keeps its own, which "lym fabric anchor" moves.

The envelope names "lym batten status <slug>", which follows the run. A new beam is
root-driven with no orch of its own, so it also names "lym adopt <slug>" and then
"lym beam start <slug>", or the start alone for a self-driven beam whose orch is down.

Example:
  lym beam create payments
  lym beam create payments --anchor services/payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return runVerb(cmd, func(_ context.Context, acting string, prime *lymcwd.Location) (any, error) {
				deps, err := hubCreateDeps(prime)
				if err != nil {
					return nil, err
				}
				deps.Acting = acting
				return create(deps, args[0], anchor)
			})
		},
	}
	cmd.Flags().StringVar(&anchor, "anchor", "", "a path relative to the code repo root, validated in the commit the beam forks from; without it the beam inherits its parent's anchor")
	return cmd
}

// landCmd returns the `beam land` verb.
func landCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "land <slug>",
		Short:       "merge a beam into its parent now, through its pawl run, ending any wait for review",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to stop waiting for review and merge a ready beam on the operator's say-so.

Asks the pawl run of the beam <slug> to land it, by a land request written into
the beam worktree's .lym/beam directory. The run merges the
beam into its parent worktree's branch, through the beam's recorded pull request
on GitHub when there is one, and removes the beam's pair, whose board entry is
then done. Follow the landing with "lym batten status <slug>".

Under ` + pullRequestName() + ` review the beam's dobby waits for the operator's
approval of the beam's pull request before it asks for the landing; this verb
asks at once, so it ends that review and runs only on the operator's word, from their
shell or an orch; every other lym agent session is refused.

It runs anywhere in the hub, a task pair and the beam itself included, and refuses,
each naming its way forward:
  - an entry that is not an open beam project, or a beam with no pair here
  - a beam with no pawl run, or whose run is not waiting at Beam-Await
  - a beam, or a beam's parent, that another machine owns
  - a beam not flagged ready with "lym beam ready <slug>"
  - work under the beam: an open entry whose parent is the beam, through grouping
    projects, and a local pair forked from the beam
Land or cancel the members first.

Example:
  lym beam land payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := onHubLandDeps(cmd, "lym beam land", func(deps landDeps) (map[string]any, error) {
				return land(deps, os.Getenv(agentname.StrandNameEnv), args[0])
			})
			return finishVerb(cmd, result, err)
		},
	}
}

// readyCmd returns the `beam ready` verb.
func readyCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "ready <slug>",
		Short:       "flag a beam ready to be merged into its parent, so its dobby lands it, under review once the operator approves",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to declare a beam's work finished, so that it gets merged and its pair cleared away.

Writes a ready record for the beam <slug> into its worktree's _lym/landing
directory and commits it.
The flag is final: no verb removes it, and a member filed after it never starts. Once
it is set and nothing works under the beam, the beam's dobby asks its pawl run to
land it; the landing merges the beam and removes its pair.
Without it the dobby lands the beam only once its pull request is merged on
GitHub into its parent with every beam commit, and then sets the flag.

When the landing merges follows the beam's ` + pullRequestName() + `:
  - trail and off: the dobby asks for the landing at once, which merges the
    beam's pull request on GitHub, or merges the beam with no pull request
  - review: the verb first opens the beam's pull request, or brings the recorded
    one to the beam's head, and the dobby then waits until the operator approves
    or merges it on GitHub; "lym beam land <slug>", run on the operator's word,
    ends that wait

The beam's orch runs it, only once the operator is satisfied.
It runs anywhere in the hub and refuses, naming the way forward:
  - an entry that is not an open beam project with a pair here
  - a beam another machine owns, or whose parent it owns, flagged or not
  - a run that is not at Beam-Await
  - open members or child pairs under the beam
  - a parent branch that holds changes the beam lacks, "lym beam merge-parent <slug>"
    brings them in; a pull request merged into it with every beam commit passes
  - a change description that is not written or fails validation
  - a pull request that GitHub's rules demand, with none recorded
  - a recorded pull request that is closed, at another head, in a state that
    cannot merge now, or merged without a beam commit; under review a pull
    request GitHub blocks for the approval it still owes passes

Example:
  lym beam ready payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			result, err := onHubLandDeps(cmd, "lym beam ready", func(deps landDeps) (map[string]any, error) { return markReady(deps, args[0]) })
			return finishVerb(cmd, result, err)
		},
	}
}

// onHubLandDeps runs verb over the land deps of the hub that holds the command's cwd.
// A task pair reaches the verb's own refusals.
// A nil result is a refusal made before the request was written.
func onHubLandDeps(cmd *cobra.Command, verb string, run func(deps landDeps) (map[string]any, error)) (*map[string]any, error) {
	location, err := lymcwd.CwdFrom(cmd.Context())
	if err != nil {
		return nil, fmt.Errorf("%s: %w", verb, err)
	}
	acting, err := lymcwd.Resolve(location)
	if err != nil {
		return nil, fmt.Errorf("%s: %w; way forward: run it inside a worktree of the hub", verb, err)
	}
	primeName, err := fabricengine.PrimeName(acting)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot verify the hub's prime worktree: %w", verb, err)
	}
	prime, err := lymcwd.ResolveWorktree(fabricengine.WorktreePath(acting, primeName))
	if err != nil {
		return nil, fmt.Errorf("%s: resolve the hub's prime worktree: %w", verb, err)
	}
	result, err := run(hubLandDeps(prime))
	if err != nil {
		return nil, err
	}
	return &result, nil
}

// runVerb resolves the prime from the command's cwd and runs the verb over it.
// It prints the verb's result in the standard envelope.
// The verb is told the name of the worktree it was run from beside the prime's location.
// A verb's error is printed with the result it returned beside it.
func runVerb(cmd *cobra.Command, run func(ctx context.Context, acting string, prime *lymcwd.Location) (any, error)) error {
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
	prime, err := battencli.ResolveBattenPrime(location)
	if err != nil {
		return fail(err)
	}
	result, err := run(ctx, location.WorktreeName, prime)
	fields := map[string]any{"result": result}
	if err != nil {
		clihelp.SetExit(ctx, output.ErrFields(out, err.Error(), fields))
		return nil
	}
	clihelp.SetExit(ctx, output.Ok(out, fields))
	return nil
}
