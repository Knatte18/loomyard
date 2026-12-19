// decisioncmd.go builds the command tree of the `decision` loom group: each verb's help text, flags and entry call.

package loomcli

import (
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/spf13/cobra"
)

// decisionCmd builds the `decision` subtree.
func (c *loomCLI) decisionCmd() *cobra.Command {
	st := &decisionState{}

	group := &cobra.Command{
		Use:   decisionGroup,
		Short: "record a design call made after the Discussion",
		Long: `decision holds the verbs through which a design call made after the Discussion
ended is recorded in the decision record. "decision add" records it,
"decision replace" folds, changes or withdraws earlier calls, "decision rule"
records a call made once the task's scope closed, and "decision store"
re-copies the committed record onto the run's board entry.

The verb takes an optional slug naming the task worktree. A task worktree
addresses itself; from the prime the slug is required. On a beam,
"decision add <beam-slug>" or "decision replace <beam-slug>" records a change
of the project's scope in the beam's project record; the orch that drives the
beam runs it, and its notice reaches
the live agents of every member run under the beam. It refuses a task
session's label: a named caller that is no orch on the run's beam chain is
refused, and the operator's own unnamed shell always passes.
The other callers are the run's own arbiter strand, which passes --by arbiter,
and the run relay of an orch on the run's beam chain, which passes --by answerer
for a call its answerer settled from the run's records.
On a sampler run the strand its Sampler-Session row recorded as its session is
also admitted while the run stands at that row, and only with --by operator.
--by is a label that is not verified.

Example:
  lym loom decision add <slug> --by parent --title "..." --decision "..." --rationale "..."
  lym loom decision add <slug> --by parent --from decisions.json`,
		RunE:              clihelp.GroupRunE,
		PersistentPreRunE: st.preRun,
	}

	add := &cobra.Command{
		Use:         "add [<slug>]",
		Short:       "append decisions to the decision record and commit them",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `add appends an entry under an "Added after Discussion" heading, carrying the
--by label and today's date, to the record's Decisions section, re-runs the
discussion check and commits.
Past Discussion approval it also copies the record onto the run's board entry;
a failed copy is "record_store_error" and never fails the verb.
It then notifies the run's other live agents.

--by is parent, operator, arbiter (only from the run's arbiter strand) or
answerer (only from the run relay of an orch on the run's beam chain).
--title, --decision and --rationale are required without --from.
Callers other than an orch on the run's beam chain, the arbiter, the run relay
or the sampler session (--by operator only) are refused, as is any call while Discussion-Write
runs or before a recipe's Record-Write or Record-Seed row has committed the
record.

Record no call, and rule no finding in scope, that asks the run's agents for a
whole run of the tmux tier on a hub under the go scoper: "lym gate test"
refuses a run agent's --tier or --upto call of that tier that names no
package, on the farm too. Ask the operator for that run, or name the package's
or the one test's run that counts as the proof; under autonomy full, always
name that narrower run.

From the first Code-Review round until Finalize only a bug's "No test seam" or
"No bug fixed" entry that changes nothing else is taken: record any other call
with "decision rule", or rule an asked-for finding in with
"lym loom circling continue --in-scope <id>".

--amends-plan also records the title in the plan amendment record; it needs an
approved plan. Then run "lym loom goto --to Plan-Burler-Review", then resume.

--pattern-entry PATTERN-<id>, --pattern-action adds|changes|removes and, for
adds or changes, --pattern-text write a "## PATTERN changes" bullet.
--pattern-action withdraws strikes the declared one and takes no text.

Example:
  lym loom decision add <slug> --by parent --title "T" --decision "D" --rationale "R"`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), decisionVerb(cmd.OutOrStdout(), st.slug, st.deps, st.input))
			return nil
		},
	}
	add.Flags().StringVar(&st.input.by, "by", "", "who made the call: parent, operator, arbiter or answerer")
	add.Flags().StringVar(&st.input.title, "title", "", "the decision's heading title")
	add.Flags().StringVar(&st.input.decision, "decision", "", "what was decided")
	add.Flags().StringVar(&st.input.rationale, "rationale", "", "why it was decided")
	add.Flags().StringVar(&st.input.patternEntry, "pattern-entry", "", "the PATTERN entry the decision adds, changes, removes or withdraws, as PATTERN-<id>")
	add.Flags().StringVar(&st.input.patternAction, "pattern-action", "", "what the decision does to the entry: adds, changes, removes or withdraws")
	add.Flags().StringVar(&st.input.patternText, "pattern-text", "", "the entry's new text, for adds or changes")
	add.Flags().StringVar(&st.input.from, "from", "", "a JSON file of several decisions to record in one call, in place of the per-entry flags")
	add.Flags().StringArrayVar(&st.input.dropsCreate, "drops-create", nil, "a Create target of a plan card the decision drops, as the card spells it; Webster's done-check then skips it")
	add.Flags().BoolVar(&st.input.amendsPlan, "amends-plan", false, "the decision amends the approved plan: also record it in the plan amendment record")

	store := &cobra.Command{
		Use:         "store [<slug>]",
		Short:       "copy the committed decision record onto the run's board entry",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `store copies the decision record as committed at HEAD onto the run's board
entry, the same copy "decision add" makes after its commit. It is idempotent:
a record the entry already holds is not written again. It takes no flags and
changes nothing in the run: no commit, no routing and no notice.

It works once the run is past its Discussion approval, or, on a recipe with
no Discussion approval, when the run's entry carries a stored record. It
refuses a run still inside Discussion-Review, a record HEAD does not hold,
an entry that has landed, which keeps the record it last stored, and a raddle
run whose filing is done. The operator's own unnamed shell, the run's own
arbiter strand and every orch on the run's beam chain may run it.

Example:
  lym loom decision store <slug>`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), decisionStoreVerb(cmd.OutOrStdout(), st.slug, st.deps))
			return nil
		},
	}

	replace := &cobra.Command{
		Use:         "replace [<slug>]",
		Short:       "write a whole checked decision record from a file and commit it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `replace writes the --from file as the run's decision record and commits it
with a Lym-Record-Replaced trailer, from which on the record's dropped-entry
check reads its history. It changes or withdraws an earlier decision, and
folds "Added after Discussion" entries into the main decisions.

--base-sha256 is the sha256 of the record the file was built from; the call
is refused when the record committed at HEAD differs, or the working copy
differs from it. The file must pass the section and decision-id checks, keep
every carry-over block byte for byte, and hold no added entry the record does
not hold, compared without trailing whitespace: it may drop added entries and appended PATTERN
bullets, never insert or rewrite one. A new call is recorded with "add".

The callers are "add"'s. It is refused while Discussion-Write runs, before a
Discussion approval the recipe has, between the plan's approval and the last
Weave row, once the task's scope is closed at its first Code-Review round,
as for "add", and on a raddle run whose filing is done. It refreshes the board
copy as "add" does and tells each live agent to re-read the record whole.

Example:
  lym loom decision replace <slug> --by parent --from record.md --title "Fold the cache calls" --base-sha256 <hex>`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			clihelp.SetExit(cmd.Context(), decisionReplaceVerb(cmd.OutOrStdout(), st.slug, st.deps, st.replace))
			return nil
		},
	}
	replace.Flags().StringVar(&st.replace.by, "by", "", "who made the call: parent, operator or arbiter")
	replace.Flags().StringVar(&st.replace.from, "from", "", "the file whose bytes become the decision record")
	replace.Flags().StringVar(&st.replace.title, "title", "", "a short title of the change, carried by the notice and the commit")
	replace.Flags().StringVar(&st.replace.baseSHA256, "base-sha256", "", "the sha256 of the committed record the file was built from")
	replace.Flags().StringVar(&st.replace.why, whyFlag, "", whyFlagHelp)

	group.AddCommand(add, replace, store, decisionRuleCmd(st))
	return group
}
