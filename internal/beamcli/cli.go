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
	"time"

	"github.com/Knatte18/loomyard/internal/adoptcli"
	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/battencli"
	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/hubgeom"
	"github.com/Knatte18/loomyard/internal/hubreconcile"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/machinename"
	"github.com/Knatte18/loomyard/internal/orchcli"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/proc"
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
"lym beam start" brings both up and "lym beam stop" takes both down. Create and
status run from the hub's prime worktree and from any beam, ready, land and
merge-parent from anywhere in the hub, and all act on the prime's location.`,
		RunE: clihelp.GroupRunE,
	}
	beam.AddCommand(createCmd(), describeCmd(), prCmd(), readyCmd(), landCmd(), mergeParentCmd(), startCmd(), stopCmd(), statusCmd(), dobbyCmd(), autonomyBarCmd(), autonomyStepCmd())
	return beam
}

// prCmd returns the `beam pr` group, whose verbs act on the pull request from a beam's branch into its parent.
func prCmd() *cobra.Command {
	pr := &cobra.Command{
		Use:   "pr",
		Short: "open, update, check and close the pull request from a beam's branch into its parent",
		Long: `The pull request verbs of a beam. The beam's orch runs them when the operator
says so, so it never runs gh by hand; under autonomy, the steps of role-autonomy.md
beside the orch's role are the exception. They act only on the pull request from the
beam's own branch into its parent, read a GitHub token only through lym's own
client, and never merge a pull request: Finalize merges it on GitHub when the beam
lands. All but "status", which starts nothing and changes no beam state, refuse once "lym beam ready" has
flagged the beam.`,
		RunE: clihelp.GroupRunE,
	}
	pr.AddCommand(prOpenCmd(), prUpdateCmd(), prStatusCmd(), prCloseCmd())
	return pr
}

func prOpenCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "open <slug>",
		Short:       "open the pull request from a beam's branch into its parent and record it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Pushes the beam <slug>'s branch, then finds the open pull request from it into
its parent or creates one with the title and body of the change description, marks
a draft it finds ready for review without editing its text, and records the pull
request in the beam's landing record. A pull request the record names is checked
instead: one GitHub reports open answers already and commits the record, a closed
one is reopened and a merged one is left for "lym beam ready <slug>", after which
Finalize lands the beam. The orch runs it when the operator says so, and never
merges the pull request.

It runs anywhere in the hub and refuses, each naming its way forward:
  - an entry that is not an open beam project, or a beam with no pair here
  - a beam, or a beam's parent, that another machine owns
  - a beam with no pawl run, or whose run is not at Beam-Await
  - a beam flagged ready with "lym beam ready <slug>", which is final
  - a beam with no change description recorded, "lym beam describe <slug>" records it
  - a beam with no commits beyond its parent
  - an origin that is not on GitHub, or a parent branch with no upstream, or a push skip
  - a beam whose merge task is not done, "lym batten status <task>" follows the task
  - a beam that conflicts with its parent branch, "lym beam merge-parent <slug>" settles it
  - a failed push or GitHub call, which names its cause

Both the merge task and the conflict are checked before a push or a reopen,
and a beam only behind its parent still opens.

Example:
  lym beam pr open payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			result, err := onHubLandDeps(cmd, "lym beam pr open", func(deps landDeps) (map[string]any, error) { return prOpen(cmd.Context(), deps, args[0]) })
			return finishVerb(cmd, result, err)
		},
	}
}

func prUpdateCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "update <slug>",
		Short:       "push a beam's branch and bring its recorded pull request up to date",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Pushes the beam <slug>'s branch, sets the title and body of its recorded pull
request from the change description, marks a draft ready for review and records
the pushed head. "lym beam describe <slug>" runs this update itself after it
records a changed description. The orch runs it when the operator says so, and
never merges the pull request.

It runs anywhere in the hub and refuses what "lym beam pr open" refuses of the
entry, the owners, the run and the ready record, a beam with no pull request
recorded, naming "lym beam pr open <slug>", an origin a pull request is not
possible on, and a failed push or GitHub call.

Example:
  lym beam pr update payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			result, err := onHubLandDeps(cmd, "lym beam pr update", func(deps landDeps) (map[string]any, error) { return prUpdate(cmd.Context(), deps, args[0]) })
			return finishVerb(cmd, result, err)
		},
	}
}

func prStatusCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "status <slug>",
		Short:       "read whether a beam's recorded pull request can merge now and what stops it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Reads the pull request the landing record of the beam <slug> names and prints
its state, whether it is a draft, its head, GitHub's mergeable_state, whether a
review approves it, each required check of the parent branch with its conclusion
and mergeable_now: whether GitHub would merge it now with the beam's head. When it
would not, causes names each reason. A mergeable_state GitHub has not yet computed
is read again for up to a minute first. It is the read "lym beam ready <slug>"
judges by, and it changes nothing.

It answers at any row of the beam's run up to Beam-Down. With no pull request
recorded it answers recorded false, naming "lym beam pr open <slug>" while the run
waits at Beam-Await and, at a later row, that Finalize decides the landing's pull
request by the parent's rules. It refuses an entry that is not an open beam
project with a pair here, an origin a pull request is not possible on, and a
failed GitHub call.

Example:
  lym beam pr status payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			result, err := onHubLandDeps(cmd, "lym beam pr status", func(deps landDeps) (map[string]any, error) { return prStatus(cmd.Context(), deps, args[0]) })
			return finishVerb(cmd, result, err)
		},
	}
}

func prCloseCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "close <slug>",
		Short:       "close a beam's recorded pull request so the beam lands without it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Closes the pull request the landing record of the beam <slug> names, with one
comment, and drops it from the record. An open pull request is closed; one GitHub
reports closed or merged is only dropped. The comment says the operator chose to
land without a pull request when the parent's rules let the beam land without one,
and otherwise only that it was closed; the answer says what follows, naming
"lym beam pr open <slug>" when "lym beam ready <slug>" refuses until one is recorded
again.

The orch closes a pull request only to land without one, never to add work, since
work lands into the beam while the pull request stays open.

It runs anywhere in the hub and refuses what "lym beam pr open" refuses of the
entry, the owners, the run and the ready record, a beam with no pull request
recorded, naming "lym beam pr open <slug>", an origin a pull request is not
possible on, and a failed GitHub call.

Example:
  lym beam pr close payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			result, err := onHubLandDeps(cmd, "lym beam pr close", func(deps landDeps) (map[string]any, error) { return prClose(cmd.Context(), deps, args[0]) })
			return finishVerb(cmd, result, err)
		},
	}
}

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
		Long: `Records the change description of the beam <slug>: summary.md in the beam
worktree's _lym/landing directory, which the beam's orch writes. Under autonomy the
orch runs it as role-autonomy.md says. A heading line is
the pull request's title and the text under it its body. The verb validates the
file, stamps the landing record and commits the two together. When a pull request
is recorded it then runs "lym beam pr update <slug>", so the pull request carries
the text. The orch and the operator change the text at any time by editing the file
and running the verb again; nothing at or after landing rewrites it.

With --draft it writes a starting point to summary.md instead and records
nothing: the entry's title and brief, then every commit the beam adds, each member
pull request by its number, title and merge time. The draft ends with a Merge danger
section whose door and blast radius are placeholders; call both before recording.
Edit the draft before recording. It refuses when summary.md already stands; delete the file to get a fresh draft.

The description states what the beam ended up with, never the way there, and lists
every member pull request so a reader can follow each step to that result. It
never lists the decisions made along the way.

It runs anywhere in the hub and refuses, each naming its way forward:
  - an entry that is not an open beam project, or a beam with no pair here
  - a beam with no pawl run, or whose run is not at Beam-Await, in any state
  - a beam flagged ready with "lym beam ready <slug>", which is final
  - a missing description, naming --draft
  - --draft over a description that already stands, naming the file
  - a description that fails validation, naming each finding
  - a failed pull request update, after the description is recorded

Follow it with "lym beam pr open <slug>" when no pull request is recorded.

Examples:
  lym beam describe payments --draft
  lym beam describe payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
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
		Long: `Files a darn task in the project of the beam <slug> whose run merges the beam's
parent branch into the beam: its writer runs "lym fabric merge-in <parent branch>"
in the task's own worktree, settles the conflicts and the gate failures, and its
Code-Review perch, turned on through the task's run_settings, reviews the merge
alone. Its landing brings the merge into the beam as a true merge, with no pull
request, whatever the beam's own ` + pullRequestName() + `, so the beam keeps the parent's
commit as an ancestor; the beam's own pull request reviews the merge again. The
beam's dobby starts it as any member, at any time. The orch runs it before
"lym beam ready", which refuses while the parent holds commits the beam lacks;
Finalize merges the parent in again at landing.

The task's slug is the beam's slug and "-merge-in", numbered from -2 when a board
entry, a batten run directory or a task branch holds that slug, and it carries the
beam's labels.

It runs anywhere in the hub and refuses, each naming its way forward, an entry
that is not an open beam project with a pair here, a beam whose origin record
names no parent branch, and a beam whose merge task stands open.

Example:
  lym beam merge-parent payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			result, err := onHubLandDeps(cmd, "lym beam merge-parent", func(deps landDeps) (map[string]any, error) { return mergeParent(deps, args[0]) })
			return finishVerb(cmd, result, err)
		},
	}
}

// statusResult is the envelope of `beam status`:
// one entry per local beam, the prime's first, one adopt check item per subject the hub holds a record of,
// and the adopt hold the hub's Bolt records, if there is one.
// It also carries machine_refused, the refusal that keeps every dobby of this machine from starting, when there is one,
// and the account block a beam's window draws, absent when no engine keeps accounts.
type statusResult struct {
	Dobbies        []statusEntry        `json:"dobbies"`
	Accounts       []string             `json:"accounts,omitempty"`
	AdoptChecks    []adoptcli.CheckView `json:"adopt_checks,omitempty"`
	Adopt          *adoptSection        `json:"adopt,omitempty"`
	MachineRefused string               `json:"machine_refused,omitempty"`
}

// statusEntry is one beam's view in `beam status`:
// the dobby's structured view and the lines its window draws for it, and the orch's view, or why either did not read.
type statusEntry struct {
	Worktree  string            `json:"worktree"`
	View      *dobbyengine.View `json:"view,omitempty"`
	Lines     []string          `json:"lines"`
	Error     string            `json:"error,omitempty"`
	Orch      *orchView         `json:"orch,omitempty"`
	OrchError string            `json:"orch_error,omitempty"`
}

// statusCmd returns the `beam status` verb.
func statusCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "status",
		Short:       "show the dobby and the orch of the prime and of every local beam",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Prints, once, what a beam's window draws for a dobby, for the hub's prime and
for every local beam: whether the dobby is alive with its ` + maxRunsName() + ` and ` + hubMaxRunsName() + `, each run it
drives with its state, stage, time in the stage, last pass and whether it owes a
landing notice, and under a run at the implementer row its batches: how many are done and left, then each batch
with its state, its time and its cards, and each released task it has not
started with what the task waits on -- open dependencies (unless it may start
ahead of them), another machine's ownership, a pause, a start batten refuses,
a refused start and its retry, ` + maxRunsName() + `, runs ahead of their
dependencies at ` + maxRunsName() + ` or ` + hubMaxRunsName() + `.
A ready task shows its last refused start when one is recorded. A task starting
ahead of its dependencies shows them on its ready line. Each entry
carries the structured view and its rendered lines, and the beam's orch: whether its
strand is live, whether its watcher is live and the session id it recorded.
The accounts section holds the lines a beam's window draws for the hub's Claude
accounts on this machine: each account's windows with their forecasts.
The adopt_checks section holds one item per subject a lym adopt check started, and the
adopt section the adopt hold the hub's Bolt records; each is absent when the hub holds
no such record.
The machine_refused field holds the refusal that keeps every dobby of this machine from starting,
because no directory holds this machine's file; it names the variable to set and the restart, and is absent
when the directory resolves.
It starts nothing; it writes only the empty orch directory its watcher probe creates, and what reading the accounts writes:
the account registry's one-time seed and a usage record's one-time take of the hubs' reading.

It runs from the prime and from any beam.

Example:
  lym beam status`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runVerb(cmd, func(_ context.Context, _ string, prime *lymcwd.Location) (any, error) {
				return dobbyStatus(prime, time.Now())
			})
		},
	}
}

// dobbyStatus reads the dobby and orch views of the prime and of every local beam at the given time.
// A view that does not read is reported in its entry and joins the returned error, and the others still read.
// The refusal of a machine whose identity does not resolve is read first, so it shows while no dobby runs.
func dobbyStatus(prime *lymcwd.Location, now time.Time) (statusResult, error) {
	var machineRefused string
	if refusal := boardengine.IdentityRefusal(); refusal != nil {
		machineRefused = refusal.Error()
	}
	beams, err := hubgeom.DobbyStart(prime).Beams()
	if err != nil {
		return statusResult{MachineRefused: machineRefused}, fmt.Errorf("lym beam status: list the local beams: %w", err)
	}
	pause, err := hubgeom.PauseGeometry(prime)
	if err != nil {
		return statusResult{MachineRefused: machineRefused}, fmt.Errorf("lym beam status: locate the pause record: %w", err)
	}
	cells := battencli.NewDobbyRunCells(prime, pause.RecordPath)
	worktrees := []string{prime.WorktreeName}
	for _, beam := range beams {
		worktrees = append(worktrees, beam.Slug)
	}
	result := statusResult{Dobbies: make([]statusEntry, 0, len(worktrees)), MachineRefused: machineRefused}
	var failures []error
	for _, worktree := range worktrees {
		label := worktree
		if worktree == prime.WorktreeName {
			label = dobbyengine.PrimeLabel
		}
		entry := statusEntry{Worktree: label, Lines: []string{}}
		view, err := readDobbyView(prime, worktree, now)
		if err != nil {
			entry.Error = err.Error()
			failures = append(failures, fmt.Errorf("%s: %w", label, err))
		} else {
			entry.View = &view
			entry.Lines = battencli.DobbyLines(label, view, cells.Of(view.Runs, now), now)
		}
		orch, err := readOrchView(prime, worktree)
		if err != nil {
			entry.OrchError = err.Error()
			failures = append(failures, fmt.Errorf("%s: orch: %w", label, err))
		} else {
			entry.Orch = &orch
		}
		result.Dobbies = append(result.Dobbies, entry)
	}
	overview, kept, err := hubgeom.ReadAccountOverview(prime)
	switch {
	case err != nil:
		failures = append(failures, fmt.Errorf("accounts: %w", err))
	case kept:
		result.Accounts = battencli.AccountLines(overview, now)
	}
	checks, err := adoptcli.ReadCheckViews(prime.HubPath)
	if err != nil {
		failures = append(failures, fmt.Errorf("adopt checks: %w", err))
	}
	result.AdoptChecks = checks
	owners, err := boardengine.ReadOwners(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		failures = append(failures, fmt.Errorf("adopt hold: %w", err))
	} else if len(owners.Holds) > 0 {
		here, err := machinename.ReadIdentity()
		if err != nil {
			failures = append(failures, fmt.Errorf("adopt hold: read this machine's name: %w", err))
		} else {
			result.Adopt = adoptSectionOf(owners.Holds[0], owners.Registry.ReadsAsHere(owners.Holds[0].Machine, here))
		}
	}
	if err := errors.Join(failures...); err != nil {
		return result, fmt.Errorf("lym beam status: %w; way forward: fix the cause each names, then run `lym beam status` again", err)
	}
	return result, nil
}

// readDobbyView reads the view of the dobby of the worktree named worktree at now.
func readDobbyView(prime *lymcwd.Location, worktree string, now time.Time) (dobbyengine.View, error) {
	reader, err := battencli.NewDobbyViewReader(prime, worktree)
	if err != nil {
		return dobbyengine.View{}, err
	}
	return reader.Read(now)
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
		Long: `Brings a beam up: its dobby, the daemon that starts the beam's released tasks and
drives their batten runs, and its orch, the session that works the beam with the
operator. With no slug it acts on the worktree it runs in, the prime or a beam; the slug
"root" names the prime, and any other slug names that beam from anywhere in the hub.
With --all it acts on the prime and on every local beam this machine owns.

The orch resumes the session it recorded, else starts from the last handoff note, else
from a fresh prompt. A dobby that is live already is left alone, and so is a live orch
whose account fits its setting, so the verb is idempotent. A live orch whose account no
longer fits is relaunched with a resume on the account the setting resolves to now.
Before anything starts it reconciles the hub's config once after a binary change and the
hub's branches against origin, claims a prime no owner is recorded for, and pauses the
runs another machine owns. A beam another machine owns, or one held by
a run other than its own landing, is refused with its way forward; "lym adopt <beam>"
takes a beam over, and "lym adopt root" the prime. A beam in its own landing gets its
orch back and its dobby stays down, so the operator can follow a halted Finalize with
the orch.

It refuses a task pair, naming the beam it belongs to, and a slug with no pair here.
It prints the outcome per beam and exits non-zero when any beam failed to come up.

Example:
  lym beam start
  lym beam start payments
  lym beam start --all`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			slug := ""
			if len(args) == 1 {
				slug = args[0]
			}
			result, err := start(cmd, slug, all, noPrimeClaim)
			return finishVerb(cmd, result, err)
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "start the prime and every local beam this machine owns")
	cmd.Flags().BoolVar(&noPrimeClaim, NoPrimeClaimFlag, false, "leave a prime with no recorded owner unclaimed")
	_ = cmd.Flags().MarkHidden(NoPrimeClaimFlag)
	return cmd
}

// start runs `beam start` for slug, or for every owned beam with all.
// It resolves its targets before the reconcile, so a refusal of the target touches no state.
// A nil result is a refusal made before any beam was tried.
// With noPrimeClaim the bring-up claims no prime that has no recorded owner.
func start(cmd *cobra.Command, slug string, all, noPrimeClaim bool) (*startResult, error) {
	if all && slug != "" {
		return nil, fmt.Errorf("lym beam start: a slug and --all are exclusive; way forward: drop the slug to start every owned beam, or drop --all to start %s alone", slug)
	}
	location, err := actingLocation(cmd, "start")
	if err != nil {
		return nil, err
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
	if err != nil {
		return &result, fmt.Errorf("lym beam start: %w; way forward: fix the cause each names, then run `lym beam start` again", err)
	}
	return &result, nil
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
		Long: `Takes a beam down: removes its orch strand, after which the orch's watcher exits on
its own, ends its dobby, and last ends the orch session's registered Claude process.
With no slug it acts on the worktree it runs in, the prime or a beam; the slug "root"
names the prime, and any other slug names that beam from anywhere in the hub. Each part
stops only when it is live, so a second call stops nothing, and the next
"lym beam start" resumes the orch's recorded session.

It refuses a task pair, naming the beam it belongs to, and a slug with no pair here.
It prints what it stopped.

With --all it takes down everything of the hub on this machine, whoever owns each
worktree, and writes no tracked record. It re-starts itself detached in the prime and
prints that process's pid, so the end of the session it was run from does not cut it.
The detached process pauses the hub and waits for hibernate's confirmation that every
session is idle, no network call is in flight and no land lock is held; past
hibernate's wait it goes on and names what was still busy. It then downs each task
pair's processes and reed session as "lym reed down" does, takes down the prime's and
each beam's orch and dobby, downs the beams' reed sessions, ends the run processes no
run owns as "lym tender reap" does, lifts the pause entry it added, and downs the
prime's reed session last. A hub pause that stood before it, and a Bolt hold, stay.
Its report goes to lym's log. "lym beam start --all" or "lym s" brings the hub back.

Example:
  lym beam stop
  lym beam stop payments
  lym beam stop --all`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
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
	cmd.Flags().BoolVar(&all, "all", false, "take down every orch, dobby, run and reed session of the hub on this machine")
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

// dobbyCmd returns the hidden `beam dobby` verb, which `lym beam start` launches as a detached process.
func dobbyCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "dobby <worktree-root>",
		Short:       "run the dobby daemon of the worktree at <worktree-root>",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal, clihelp.RunProcessAnnotation: clihelp.AnnotationEnabled},
		Long: `Runs the dobby of the hub's prime or of a local beam until it is signalled or another
machine owns the beam. It is launched by "lym beam start", never by hand.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
			defer stop()
			clihelp.SetExit(cmd.Context(), runDobby(ctx, cmd.OutOrStdout(), args[0]))
			return nil
		},
	}
}

// runDobby places the worktree at root, registers this process as its dobby, and runs it until ctx ends.
// It prints the outcome.
// A worktree that cannot be placed is refused before anything is registered or locked.
// The registration waits for the lock,
// so a dobby that finds another one holding it ends the call with nothing registered.
func runDobby(ctx context.Context, out io.Writer, root string) int {
	return runDobbyWith(ctx, out, root, wireDobby, orchcli.NotifyFromScoped, reapInheritedChildren)
}

// wireDobby builds the dependencies of the dobby whose geometry is geom over the hub of prime.
// The hub's config is reconciled before the dependencies are built,
// so a dobby re-executed on a new binary reconciles before it reads a setting.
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
		if selfexecs() {
			rotateOutput(geom.OutPath)
		}
		return nil
	}
	switch err := dobbyengine.Run(ctx, geom, deps); {
	case errors.Is(err, dobbyengine.ErrDobbyRunning):
		return output.Ok(out, map[string]any{"already_running": true})
	case err != nil:
		return output.Err(out, fmt.Sprintf("lym beam dobby: %v", err))
	}
	return output.Ok(out, map[string]any{"stopped": true})
}

// placeDobby resolves the worktree at root into its own location, the prime's location and the dobby's geometry.
// Only the prime and a local pair whose origin record carries the beam mark are placed, as `lym beam start` reads them.
// Any other directory is refused with an error that names that verb.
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
		return nil, nil, dobbyengine.Geometry{}, refuse("%s is not a worktree of a hub: %v", absolute, err)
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
		Long: `Turns the board's project entry <slug> into a beam. The entry's title, brief and
labels are board writing, so the verb makes no entry: make the project first with
"lym board upsert".

It runs from the beam's parent worktree, the prime or the parent beam of a nested
beam, and refuses elsewhere naming that worktree's path and the same command there.

Steps, in order, each skipped when its result is already there, so a re-run
finishes a stopped create:
  1. claim the root for this machine when the board records no root owner
  2. record this machine as the project's owner with the beam flag and the pawl recipe
  3. start the beam's pawl run as a detached first pass, which its parent's dobby
     drives on: its Worktree-Create makes the pair, and its Beam-Up marks it and
     starts the beam's dobby and orch

Before step 3 it removes a done batten run under the same slug whose pair is gone and
whose child ran motif, and the envelope reports it as "motif_run_cleared". Any other done
run is refused, naming "lym batten cleanup --apply", until the parent's dobby removes it
once its landing and run watch are settled.

A pawl run in flight is reported live and starts nothing. A first pass a covering
pause refused leaves no run, and the same "lym beam create <slug> [--anchor <dir>]"
after the lift starts it. A flagged beam left by a first pass that died takes the same
--anchor again, since its anchor reached no run record. Dobby never starts a beam
project, so only this verb or a hand pass starts or resumes its run.

With --anchor <dir> the new pair takes <dir> of the code checkout as its anchor
instead of its parent's; the directory must be tracked in the commit the beam forks
from. It is recorded in the run's seed, and a pair that already exists sits at its
own anchor, which "lym fabric anchor" moves.

The envelope names "lym batten status <slug>" as the way to follow the run.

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
		Long: `Asks the pawl run of the beam <slug> to land it: the verb writes a land request
naming that run into the beam worktree's .lym/beam directory, which the run's
Beam-Await row consumes. The run then lands what the orch described: it merges the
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
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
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
		Long: `Flags the beam <slug> ready to be merged into its parent: the verb writes a
ready record naming the beam into the beam worktree's _lym/landing directory,
beside the beam's change description, and commits it. The flag is final: no verb
removes the record, only Finalize's landing, Beam-Down and the retired-row move
end it, and a member filed after it never starts. Once it is set and nothing
works under the beam, the beam's dobby asks its pawl run to land it, as "lym beam
land" does, and the landing merges the beam into its parent and removes the
beam's pair. Without the flag the dobby never lands the beam.

When the landing merges follows the beam's ` + pullRequestName() + `:
  - trail and off: the dobby asks for the landing at once, which merges the
    beam's pull request on GitHub, or merges the beam with no pull request
  - review: the verb first opens the beam's pull request, or brings the recorded
    one to the beam's head, and the dobby then waits until the operator approves
    or merges it on GitHub; "lym beam land <slug>", run on the operator's word,
    ends that wait. A beam with no commit beyond its parent, or no pull request
    possible on its origin, lands with none

The beam's orch runs it with the operator, only when the operator is satisfied;
dobby never does. It runs anywhere in the hub and refuses, naming the way forward:
  - an entry that is not an open beam project with a pair here
  - a run that is not at Beam-Await
  - open members or child pairs under the beam
  - a parent branch that holds commits the beam lacks, "lym beam merge-parent <slug>"
    brings them in
  - a change description that is not written or fails validation
  - a pull request that GitHub's rules demand, with none recorded
  - a recorded pull request that is closed, at another head, in a state that
    cannot merge now, or merged without a beam commit; under review a pull
    request GitHub blocks for the approval it still owes passes

Example:
  lym beam ready payments`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			result, err := onHubLandDeps(cmd, "lym beam ready", func(deps landDeps) (map[string]any, error) { return markReady(deps, args[0]) })
			return finishVerb(cmd, result, err)
		},
	}
}

// onHubLandDeps runs verb over the land deps of the hub that holds the command's cwd.
// It resolves the hub's prime from the cwd's own worktree, so a task pair reaches the verb's own refusals.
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
	if clihelp.ShouldAbort(cmd.Context()) {
		return nil
	}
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
