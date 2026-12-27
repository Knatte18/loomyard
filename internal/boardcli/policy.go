// policy.go builds the verbs that print the board's rule texts as markdown:
// the `policy` group, one verb per topic of the board policy, and `intake rules`.

package boardcli

import (
	"context"
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/contracts/specs"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/specverb"
	"github.com/spf13/cobra"
)

// boardPolicyTopic is one verb of the policy group, which prints the spec of one topic.
type boardPolicyTopic struct {
	// use is the verb's name.
	use string
	// covers finishes the sentence "print the board policy's rules for ...".
	covers string
	// spec is the registered name of the topic's spec.
	spec string
}

// boardPolicyTopics lists the board policy's topics, one verb each, in the order the group's help lists them.
var boardPolicyTopics = []boardPolicyTopic{
	{"notes", "filing, writing and curating a note, and what any entry's labels, waits and body hold", specs.BoardPolicyNotesSpecName},
	{"tasks", "making, promoting, bundling and releasing a task", specs.BoardPolicyTasksSpecName},
	{"benches", "the entry of a bench, spike, trial or measurement", specs.BoardPolicyBenchesSpecName},
	{"operator-word", "what counts as the operator's go-ahead, and where a decision made in chat is written", specs.BoardPolicyOperatorWordSpecName},
	{"goal", "a project's goal, its checks and its budget, and who may change them", specs.BoardPolicyGoalSpecName},
	{"levels", "the levels manual, auto and full auto of a beam, and how a goal takes one", specs.BoardPolicyLevelsSpecName},
	{"evaluation", "the run that evaluates a project's approved goal", specs.BoardPolicyEvaluationSpecName},
	{"session", "a session the prime's board status-bar button opens", specs.BoardPolicySessionSpecName},
}

// policyCommand builds the `policy` verb group.
// `location` may return nil under --board-path.
func policyCommand(location func() *lymcwd.Location) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "policy",
		Short: "print one topic of the board policy, the rules for keeping the board on the operator's behalf",
		Long: `policy prints one topic of the board policy: the rules a session keeping the board for the operator
follows at one kind of step. Each topic is a spec read at call time from the hub's specs directory,
so a skill, a stencil and the orch read the same text. Run the topic's verb before the step it covers.`,
		RunE: clihelp.GroupRunE,
	}
	for _, topic := range boardPolicyTopics {
		short := "print the board policy's rules for " + topic.covers
		long := fmt.Sprintf(`Print the hub's copy of the board policy's rules for %s.
The rules are the spec %s, read at call time from the hub's specs directory.
It prints as markdown, not JSON; an error prints as JSON. Takes no payload.

Example:
  lym board policy %s`, topic.covers, topic.spec, topic.use)
		cmd.AddCommand(specverb.Command(topic.use, short, long, topic.spec, specHubOf(location)))
	}
	return cmd
}

// withIntakeRules adds the `rules` verb, which prints the intake rule set, to the intake group and returns the group.
// `location` may return nil under --board-path.
func withIntakeRules(intake *cobra.Command, location func() *lymcwd.Location) *cobra.Command {
	intake.AddCommand(specverb.Command("rules",
		"print which issues intake takes in, who runs it, and how an untrusted account's issue is vetted",
		`Print the hub's copy of the intake rule set: which issues intake takes in, who runs it,
and how an issue from an account the hub does not trust is vetted, with a section for the orch
and one for the intake agent.
The rule set is the spec `+specs.BoardIntakeSpecName+`, read at call time from the hub's specs directory.
It prints as markdown, not JSON; an error prints as JSON. Takes no payload.

Example:
  lym board intake rules`,
		specs.BoardIntakeSpecName, specHubOf(location)))
	return intake
}

// specHubOf returns the hub resolver of a verb that prints a spec: the hub of the worktree location returns.
// `location` may return nil under --board-path.
func specHubOf(location func() *lymcwd.Location) func(context.Context) (string, error) {
	return func(context.Context) (string, error) {
		resolved := location()
		if resolved == nil {
			return "", errors.New("the rules are read only from a hub worktree, not under --board-path: run the verb from a worktree of the hub")
		}
		return resolved.HubPath, nil
	}
}
