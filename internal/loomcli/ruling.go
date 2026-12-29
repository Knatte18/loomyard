// ruling.go implements `lym loom decision rule`, which records a ruling on how a run goes on.
// It also holds the recorder of an arbiter's rulings, and the landing's section that lists the rulings.
// Every write goes into the decision record's `## Rulings` section under the run's decision lock.
// A `decision rule` call also records a hub event and copies the committed record onto the run's board entry.
// It sends the run's live agents a notice quoting the ruling, except at the Describe row.

package loomcli

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/discussionparser"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/shedengine"
)

// rulingInput holds the flag values of one `decision rule` call.
// noChange says the call asks for no change to the work.
// why is the reason recorded with the call's event.
type rulingInput struct {
	by       string
	call     string
	finding  string
	followUp string
	noChange bool
	why      string
}

// decisionWayRuleOpenScope is the way forward of a ruling on a run whose scope is still open.
const decisionWayRuleOpenScope = `way forward: record the call with "lym loom decision add", which the run's agents act on as a decision; nothing was written`

// decisionWayRuleWrite is the way forward of a ruling the record's Rulings section refused to take.
const decisionWayRuleWrite = `way forward: the ruling was not recorded; restore the record's "## Rulings" section from its committed copy so its markers are well-formed, then re-run "lym loom decision rule"`

// decisionRuleNoticeOpening opens every notice of a `rule` call.
// Its wording is fixed: by these words a spawned role admits the notice as its parent's.
const decisionRuleNoticeOpening = "Parent ruling recorded with lym loom decision rule"

// decisionWayRuleTooLong is the way forward of a ruling whose notice would not fit one creel delivery.
const decisionWayRuleTooLong = `way forward: shorten --call, then re-run "lym loom decision rule"; nothing was written`

// decisionRuleNoticeLine returns the notice a live agent of the run gets once ruling is in the record at recordPath.
// It quotes the whole ruling on one line, so an agent that reads no record still gets it.
func decisionRuleNoticeLine(recordPath string, ruling discussionparser.Ruling) string {
	text := strings.Join(strings.Fields(discussionparser.RulingText(ruling)), " ")
	return fmt.Sprintf("%s, in the decision record %s: %q. Act on it as your parent's instruction.",
		decisionRuleNoticeOpening, recordPath, strings.TrimPrefix(text, "- "))
}

// errRulingCommit marks an error of the commit that follows the ruling writes, as against an error of a write.
var errRulingCommit = errors.New("commit the decision record")

// writeRulings writes each of rulings into the decision record at recordPath, then runs commit.
// An error of commit wraps errRulingCommit; a write error does not.
// The caller must hold the run's decision lock across both.
func writeRulings(recordPath string, rulings []discussionparser.Ruling, commit func() error) error {
	for _, ruling := range rulings {
		if err := discussionparser.WriteRuling(recordPath, ruling); err != nil {
			return err
		}
	}
	if err := commit(); err != nil {
		return fmt.Errorf("%w: %w", errRulingCommit, err)
	}
	return nil
}

// recordCommitWayForward returns the way forward of a decision call whose record is written but not committed.
// Where the run standing at currentRow has a board copy of the record to refresh, it names that step too.
func recordCommitWayForward(deps decisionDeps, currentRow string) string {
	if due, _ := boardCopyDue(deps, currentRow); due {
		return decisionWayFabricCommit + `, then "lym loom decision store" once "lym fabric commit" has landed the record`
	}
	return decisionWayFabricCommit
}

// arbiterRulingRecorder returns the recorder of an arbiter's rulings in record, the decision record of location's run.
// It holds the run's decision lock across the writes and the commit of the record alone.
func arbiterRulingRecorder(location *lymcwd.Location, record runRecord) func([]discussionparser.Ruling) error {
	return func(rulings []discussionparser.Ruling) error {
		release, err := holdDecisionLock(record.path)
		if err != nil {
			return err
		}
		defer func() { _ = release() }()
		return writeRulings(record.path, rulings, func() error {
			message := fmt.Sprintf("loom: arbiter rulings for %s", seedSlug(location.WorktreeName))
			_, _, err := fabricengine.CommitAnchoredPaths(fabricengine.NewMutations(""), location, []string{record.rel}, message, fabricengine.EnvSyncOptions())
			return err
		})
	}
}

// rulingID returns the ID of a ruling by on finding with call.
// A second call with the same three rewrites the first one's block.
func rulingID(by, finding, call string) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%s\x00%s", finding, call))
	return fmt.Sprintf("%s-%x", by, sum[:3])
}

// decisionRuleVerb runs `lym loom decision rule` over deps and prints its envelope to out, returning the exit code.
// It records in.call as the parent's or the operator's ruling in the run's decision record and commits the record.
// It then records a hub event of the call and copies the committed record onto the run's board entry when a copy is due.
// A failed copy is reported on the envelope and never fails the verb.
// It sends the run's live agents a notice quoting the ruling, and reports who got it on the envelope.
// At the Describe row, a call with in.noChange is recorded without a notice.
func decisionRuleVerb(out io.Writer, slug string, deps decisionDeps, in rulingInput) int {
	refuse := func(format string, args ...any) int {
		return output.Err(out, fmt.Sprintf("loom: %s rule: ", decisionGroup)+fmt.Sprintf(format, args...))
	}
	if in.by != decisionByParent && in.by != decisionByOperator {
		return refuse("--by is %q; way forward: pass --by %s or --by %s; an arbiter lists its rulings in its verdict", in.by, decisionByParent, decisionByOperator)
	}
	call := strings.Join(strings.Fields(in.call), " ")
	if call == "" {
		return refuse("--call is empty; way forward: pass the ruling in one line with --call")
	}
	if refusal := decisionCallerRefusal(deps, in.by); refusal != "" {
		return refuse("%s", refusal)
	}

	release, err := deps.lockRecord()
	if err != nil {
		return refuse("%s; %s", err, decisionWayLock)
	}
	defer func() { _ = release() }()

	st, found, err := deps.readStatus()
	if err != nil {
		return refuse("read the run status: %s; %s", err, decisionWayLock)
	}
	currentRow := ""
	if found {
		currentRow = st.CurrentProducer
	}
	row := loomcore.JudgeRulingRow(currentRow, loomshed.NameDescribe, in.noChange)
	if row.Refusal != "" {
		return refuse("%s", row.Refusal)
	}
	closed, err := deps.scopeClosed(currentRow)
	if err != nil {
		return refuse("read where the run's scope closes: %s; %s", err, decisionWayLock)
	}
	if !closed && row.Notify {
		return refuse("the run stands at %s, where the task's scope is open; %s", cmp.Or(currentRow, "no row"), decisionWayRuleOpenScope)
	}

	finding := strings.TrimSpace(in.finding)
	ruling := discussionparser.Ruling{
		ID:       rulingID(in.by, finding, call),
		By:       in.by,
		Date:     deps.now(),
		Finding:  finding,
		Call:     call,
		FollowUp: strings.TrimSpace(in.followUp),
	}
	line := decisionRuleNoticeLine(deps.recordPath, ruling)
	if row.Notify && !noticeFits(deps, line) {
		return refuse("the ruling notice would pass the line creel delivers in one hook field; %s", decisionWayRuleTooLong)
	}
	if err := writeRulings(deps.recordPath, []discussionparser.Ruling{ruling}, deps.commit); err != nil {
		switch {
		case errors.Is(err, errRulingCommit):
			return refuse("%s; %s", err, recordCommitWayForward(deps, currentRow))
		case errors.Is(err, fs.ErrNotExist):
			return refuse("the run has no decision record at %s; %s", deps.recordPath, decisionWayNoRecord)
		}
		return refuse("%s; %s", err, decisionWayRuleWrite)
	}
	deps.recordEvent.settle(slug, "decision rule: "+call, in.why)
	recordStoreError := copyRecordToBoard(deps, currentRow)
	notified, heldBack, noticeErrors := []string{}, []decisionNoticeHeldBack{}, []decisionNoticeError{}
	if row.Notify {
		var halted shedengine.State
		if found && st.State != shedengine.StateRunning {
			halted = st.State
		}
		notified, heldBack, noticeErrors = notifyLiveRuns(deps, halted, nil, func(string) []string { return []string{line} })
		// The shared reasons promise that a re-entry delivers added entries, which no re-entry does for a ruling.
		for i := range heldBack {
			heldBack[i].Reason = fmt.Sprintf("the run is %s, so this strand's run has ended and waking it would start work no run owns", halted)
		}
	}
	return output.Ok(out, noticeOutcome(map[string]any{
		"slug":          slug,
		"record":        deps.recordPath,
		"ruling":        ruling.ID,
		"notified":      notified,
		"notice_errors": noticeErrors,
	}, heldBack, recordStoreError))
}

// decisionRuleCmd builds `decision rule`, whose target and side effects st's pre-run resolves.
func decisionRuleCmd(st *decisionState) *cobra.Command {
	var in rulingInput
	cmd := &cobra.Command{
		Use:         "rule [<slug>]",
		Short:       "record a ruling on how the run goes on",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to settle how a run goes on once its scope is closed, without widening the task.

rule records a call such as keeping a change, reverting one or accepting a gap,
once the task's scope closed at its first Code-Review round, or with --no-change
at the Describe row.
It writes the call as a block of the decision record's
"## Rulings" section, which the run's agents and reviewers read, and commits
the record. It copies the record onto the run's board entry as "decision add"
does; a failed copy is "record_store_error" and never fails the verb.
It then sends the run's live agents a notice quoting the ruling,
and refuses a --call too long for that notice.

A ruling sets no scope: work it leaves outside the run is a board note in the
task's project, titled by the work, with the module labels of what it changes.
A second call with the same --by, --finding and --call rewrites the first.

At the Describe row no agent can change the work any more, so the call is
refused: a change to the work is a board note for a new task. With --no-change
it is recorded and no agent is notified. At every other row the flag changes
nothing.

It refuses while the scope is open, where "decision add" records the call,
except at the Describe row, which answers as above whether or not the scope
is open. It takes the callers "add" takes, with --by parent or operator.

Example:
  lym loom decision rule <slug> --by parent --finding D2 --call "keep the guard the diff adds"`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			clihelp.SetExit(cmd.Context(), decisionRuleVerb(cmd.OutOrStdout(), st.slug, st.deps, in))
			return nil
		},
	}
	cmd.Flags().StringVar(&in.by, "by", "", "who ruled: parent or operator")
	cmd.Flags().StringVar(&in.call, "call", "", "the ruling, in one line")
	cmd.Flags().StringVar(&in.finding, "finding", "", "the id of the review finding the ruling settles, when it settles one")
	cmd.Flags().StringVar(&in.followUp, "follow-up", "", "the slug and title of the board note that carries the work the ruling leaves outside the run")
	cmd.Flags().BoolVar(&in.noChange, "no-change", false, "the ruling asks for no change to the work, which the Describe row requires")
	cmd.Flags().StringVar(&in.why, whyFlag, "", whyFlagHelp)
	return cmd
}

// rulingsSection returns the reader of the landing's `## Rulings` section from the decision record at recordPath.
// The section lists every ruling the run received; it is empty when the record holds none or does not exist.
func rulingsSection(recordPath string) func() (string, error) {
	return func() (string, error) {
		data, err := os.ReadFile(recordPath)
		if errors.Is(err, fs.ErrNotExist) {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		lines, err := discussionparser.RulingLines(data)
		if err != nil || len(lines) == 0 {
			return "", err
		}
		return "## Rulings\n\nThe rulings made on the run:\n\n" + strings.Join(lines, "\n"), nil
	}
}
