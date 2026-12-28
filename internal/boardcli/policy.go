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
	// purpose is the sentence the verb's long help opens with: what the topic's rules can be used for.
	purpose string
	// spec is the registered name of the topic's spec.
	spec string
}

// boardPolicyTopics lists the board policy's topics, one verb each, in the order the group's help lists them.
var boardPolicyTopics = []boardPolicyTopic{
	{"notes", "filing, writing and curating a note, and what any entry's labels, waits and body hold",
		"Can be used to file or curate a note the way whoever keeps the board for the operator should.", specs.BoardPolicyNotesSpecName},
	{"tasks", "making, promoting, bundling and releasing a task",
		"Can be used to learn when a note may become a task and a task be released, before doing either.", specs.BoardPolicyTasksSpecName},
	{"benches", "the entry of a bench, spike, trial or measurement",
		"Can be used to write the entry of a measurement so that its run knows what to do and where to stop.", specs.BoardPolicyBenchesSpecName},
	{"operator-word", "what counts as the operator's go-ahead, and where a decision made in chat is written",
		"Can be used to tell whether the operator has said yes to a step, and to record what they decided.", specs.BoardPolicyOperatorWordSpecName},
	{"goal", "a project's goal, its checks and its budget, and who may change them",
		"Can be used to write a project's goal in the form lym reads, without overstepping who may change it.", specs.BoardPolicyGoalSpecName},
	{"levels", "the levels manual, auto and full auto of a beam, and how a goal takes one",
		"Can be used to learn what may be decided without the operator, before choosing or working at a level.", specs.BoardPolicyLevelsSpecName},
	{"evaluation", "the run that evaluates a project's approved goal",
		"Can be used to judge a project's result against the checks of its goal, by one who did not build it.", specs.BoardPolicyEvaluationSpecName},
	{"session", "a session the prime's board status-bar button opens",
		"Can be used to work through board cases with the operator in a session opened for that.", specs.BoardPolicySessionSpecName},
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
		long := fmt.Sprintf(`%s
Prints the hub's spec %s, read at call time.
It prints as markdown, not JSON; an error prints as JSON. Takes no payload.

Example:
  lym board policy %s`, topic.purpose, topic.spec, topic.use)
		cmd.AddCommand(specverb.Command(topic.use, short, long, topic.spec, specHubOf(location)))
	}
	return cmd
}

// withIntakeRules adds the `rules` verb, which prints the intake rule set, to the intake group and returns the group.
// `location` may return nil under --board-path.
func withIntakeRules(intake *cobra.Command, location func() *lymcwd.Location) *cobra.Command {
	intake.AddCommand(specverb.Command("rules",
		"print which issues intake takes in, who runs it, and how an untrusted account's issue is vetted",
		`Can be used to learn how GitHub issues are to be taken in, before taking part in it.
The rule set has a section for the orch and one for the intake agent.
It is the spec `+specs.BoardIntakeSpecName+`, read from the hub's specs directory at call time.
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
