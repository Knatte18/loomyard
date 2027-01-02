// decisioncmd.go builds the command tree of the `decision` loom group: each verb's help text, flags and entry call.
// It also holds the types the flags are read into, and the read of a call's entries from them.

package loomcli

import (
	"io"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/loomcore"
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
records a ruling on how the run goes on, and "decision store" re-copies the
committed record onto the run's board entry.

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
		Long: `Can be used to record a call made after the Discussion, so that agents and reviewers hold the run to it.

add appends an entry under an "Added after Discussion" heading, carrying the
--by label and today's date, to the record's Decisions section, re-runs the
discussion check and commits.
Past Discussion approval it also copies the record onto the run's board entry;
a failed copy is "record_store_error" and never fails the verb.
It then notifies the run's other live agents.

--by arbiter is only for the run's arbiter strand, answerer for the run relay.
--title, --decision and --rationale are required without --from.
Callers other than an orch on the run's beam chain, the arbiter, the run relay
or the sampler session (--by operator only) are refused, as is any call while Discussion-Write
runs or before a recipe's Record-Write or Record-Seed row has committed the
record.

Record no call, and rule no finding in scope, that asks the run's agents for a
whole run of a tier that sets gate.tiers.<tier>.tmux: "lym gate test"
refuses it, on the farm too. Ask the operator for it, or name one package or
test as the proof; with auto on, always name one.
The same holds for several tier3 tests on a hub that sets
gate.tiers.tier3.billed to false: run them yourself, or name one test.

From the first Code-Review round until Finalize only a bug's "No test seam" or
"No bug fixed" entry that changes nothing else is taken: record any other call
with "decision rule" (at Describe only with --no-change), or rule an asked-for
finding in with "lym loom circling continue --in-scope <id>".

--amends-plan needs an approved plan.
Then run "lym loom goto --to Plan-Burler-Review", then resume.

The --pattern-* flags write a "## PATTERN changes" bullet: --pattern-text is
the whole new rule line, and action background edits the background alone.
Action withdraws strikes the entry's bullets.

Example:
  lym loom decision add <slug> --by parent --title "T" --decision "D" --rationale "R"`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			st.input.stdin = cmd.InOrStdin()
			clihelp.SetExit(cmd.Context(), decisionVerb(cmd.OutOrStdout(), st.slug, st.deps, st.input))
			return nil
		},
	}
	add.Flags().StringVar(&st.input.by, "by", "", "who made the call: parent, operator, arbiter or answerer")
	add.Flags().StringVar(&st.input.title, "title", "", "the decision's heading title")
	add.Flags().StringVar(&st.input.decision, "decision", "", "what was decided")
	add.Flags().StringVar(&st.input.rationale, "rationale", "", "why it was decided")
	add.Flags().StringVar(&st.input.patternEntry, "pattern-entry", "", "the PATTERN entry the decision adds, changes, removes or withdraws, as PATTERN-<id>")
	add.Flags().StringVar(&st.input.patternAction, "pattern-action", "", "what the decision does to the entry: adds, changes (its rule line), background (one place in a local entry's background), removes or withdraws")
	add.Flags().StringVar(&st.input.patternText, "pattern-text", "", "the entry's whole new rule line, for adds or changes; it replaces the old line as it stands, so never describe a change in it")
	add.Flags().StringVar(&st.input.patternOld, "pattern-old", "", "the text to replace in the entry's background, for background: word for word, and found there once")
	add.Flags().StringVar(&st.input.patternNew, "pattern-new", "", "the text that takes the place of --pattern-old")
	add.Flags().StringVar(&st.input.from, "from", "", `a JSON file of several decisions to record in one call, or "-" for stdin, in place of the per-entry flags`)
	add.Flags().StringArrayVar(&st.input.dropsCreate, "drops-create", nil, "a Create target of a plan card the decision drops, as the card spells it; Weaver's done-check then skips it")
	add.Flags().BoolVar(&st.input.amendsPlan, "amends-plan", false, "the decision amends the approved plan: also record it in the plan amendment record")

	store := &cobra.Command{
		Use:         "store [<slug>]",
		Short:       "copy the committed decision record onto the run's board entry",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to bring the board entry's copy of the decision record up to date, such as after a copy failed.

It copies the record committed at HEAD, as "decision add" does after its
commit. A record the entry already holds is not written again. It changes
nothing in the run: no commit, no routing and no notice.

It works once the run is past its Discussion approval, or, on a recipe with
no Discussion approval, when the run's entry carries a stored record. It
refuses a run still inside Discussion-Review, a record HEAD does not hold,
a landed entry, which keeps its stored record, and a raddle
run whose filing is done. The operator's own unnamed shell, the run's own
arbiter strand and every orch on the run's beam chain may run it.

Example:
  lym loom decision store <slug>`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clihelp.SetExit(cmd.Context(), decisionStoreVerb(cmd.OutOrStdout(), st.slug, st.deps))
			return nil
		},
	}

	replace := &cobra.Command{
		Use:         "replace [<slug>]",
		Short:       "write a whole checked decision record from a file and commit it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to change, withdraw or tidy up earlier decisions in the record itself.

replace writes the --from file as the run's decision record and commits it
with a Lym-Record-Replaced trailer, from which on the record's dropped-entry
check reads its history.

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
			st.replace.stdin = cmd.InOrStdin()
			clihelp.SetExit(cmd.Context(), decisionReplaceVerb(cmd.OutOrStdout(), st.slug, st.deps, st.replace))
			return nil
		},
	}
	replace.Flags().StringVar(&st.replace.by, "by", "", "who made the call: parent, operator or arbiter")
	replace.Flags().StringVar(&st.replace.from, "from", "", `the file whose bytes become the decision record, or "-" for stdin`)
	replace.Flags().StringVar(&st.replace.title, "title", "", "a short title of the change, carried by the notice and the commit")
	replace.Flags().StringVar(&st.replace.baseSHA256, "base-sha256", "", "the sha256 of the committed record the file was built from")
	replace.Flags().StringVar(&st.replace.why, whyFlag, "", whyFlagHelp)

	group.AddCommand(add, replace, store, decisionRuleCmd(st))
	return group
}

// decisionInput holds the flag values of one `decision add` call.
// The pattern fields are the optional PATTERN-change form and are all empty without it.
// from names the batch file whose entries replace the per-entry fields, and is empty for a one-entry call.
// A from of "-" stands for stdin.
// amendsPlan marks a decision that amends the approved plan.
// dropsCreate lists the Create targets of plan cards the call's one entry drops.
// aheadAlign holds the entries of an in-process re-align call, the one call the ahead-align label is admitted to.
// It is nil for every call made through the verb's flags.
type decisionInput struct {
	by, title, decision, rationale           string
	patternEntry, patternAction, patternText string
	patternOld, patternNew                   string
	from                                     string
	stdin                                    io.Reader
	amendsPlan                               bool
	dropsCreate                              []string
	aheadAlign                               []loomcore.DecisionEntry
}

// replaceInput holds the flag values of one `decision replace` call.
// from names the file whose bytes become the record, and baseSHA256 the hex sha256 of the record the caller read.
// A from of "-" stands for stdin.
type replaceInput struct {
	by, from, title, baseSHA256, why string
	stdin                            io.Reader
}

// decisionEntries returns the entries input carries, or the refusal text when they are not a well-formed set.
// The entries in input.aheadAlign must already be checked, and are returned as they are.
func decisionEntries(input decisionInput) ([]loomcore.DecisionEntry, string) {
	if input.aheadAlign != nil {
		return input.aheadAlign, ""
	}
	facts := loomcore.DecisionEntryFacts{
		Flags: loomcore.DecisionEntry{
			Title: input.title, Decision: input.decision, Rationale: input.rationale,
			PatternEntry: input.patternEntry, PatternAction: input.patternAction, PatternText: input.patternText,
			PatternOld: input.patternOld, PatternNew: input.patternNew,
		},
		From:             input.from,
		WithdrawsAction:  discussionparser.PatternActionWithdraws,
		BackgroundAction: discussionparser.PatternActionBackground,
	}
	if facts.ReadsFrom() {
		facts.Data, facts.ReadErr = clihelp.ReadFileOrInput(input.from, input.stdin)
	}
	return loomcore.DecisionEntries(facts)
}
