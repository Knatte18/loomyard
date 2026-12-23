// hook.go implements the hidden `hook` verb that an orch session's prompt and turn-end hooks run.
// It ends the operator's away on a line they typed, and tells the orch of an away operator at every other turn's start.
// It also forwards the answer to the operator's Slack message while away.

package slackcli

import (
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

const (
	// hookVerb is the hidden verb's name, which slackengine.HookCommand spells.
	hookVerb = "hook"
	// replyLimit is the most bytes of a reply the hook forwards, under creel's 8 KiB cap on a message's line.
	replyLimit = 7000
	// replyCutNote closes a reply cut to replyLimit.
	replyCutNote = "\n… (cut here; the whole reply is in the terminal)"
	// lymLinePrefix opens every line lym's own modules type into a pane without creel.
	// The bracket closes after a module's name in some of them, such as `[lym orch]`.
	lymLinePrefix = "[lym"
)

// strandClient is the creel client of the orch strand a hook runs in.
type strandClient interface {
	// PostTagged leaves body as a message for receiver carrying tags and returns its id.
	PostTagged(receiver, body string, tags creelengine.PostTags) (int64, error)
	// Log returns the events of the hub's mail that match filter, oldest first.
	Log(filter creelengine.LogFilter) ([]creelengine.LogEntry, error)
}

// hookCmd returns the hidden `slack hook` verb.
func (c *slackCLI) hookCmd() *cobra.Command {
	return &cobra.Command{
		Use:         hookVerb + " <engine>",
		Short:       "keep an orch's away state in step with its prompts and forward its Slack answers (run by the hook)",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `hook is what an orch session's prompt and turn-end hooks run, never an operator.
It reads the named engine's hook input on standard input. It acts only while the
operator is away from that orch.

On a prompt the operator typed into the orch's pane, it ends the away and prints
the hook output that says so to the session. On any other prompt it prints the
hook output that says the operator is away: a slash command, a prompt the
provider submits by itself, a line of the launch, and a line that opens [creel]
or [lym.

On the end of a turn of the session's main thread, with the orch's slack button
on, it posts the turn's final reply to the relay as the orch, marked as the
hook's reply, when the session has read a Slack message of the operator that no
earlier turn end took. A turn that ends with no text, or whose post fails, takes
the message too, so no later turn's reply answers it. A reply over 7000 bytes is
cut. No other turn's reply is posted.

It runs only in an orch's pane. It prints no envelope: standard output holds the
hook output alone, and an error goes to standard error with exit 1.`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			output, err := c.hook(cmd, args[0])
			if err != nil {
				fmt.Fprintln(cmd.ErrOrStderr(), err)
				clihelp.SetExit(cmd.Context(), 1)
				return nil
			}
			_, err = cmd.OutOrStdout().Write(output)
			return err
		},
	}
}

// hook parses the engine's hook input on the command's standard input and acts on a prompt or a turn end.
// It returns the hook output to print, empty when the session is told nothing.
// A subagent's call and any other event do nothing.
func (c *slackCLI) hook(cmd *cobra.Command, engine string) ([]byte, error) {
	renderer, ok := shuttleengines.ToolBoundaryRenderer(engine)
	if !ok {
		return nil, fmt.Errorf("slack: the engine %q parses no hook input; the registered engines: %s", engine, strings.Join(shuttleengines.Names(), ", "))
	}
	payload, err := io.ReadAll(cmd.InOrStdin())
	if err != nil {
		return nil, fmt.Errorf("slack: read the hook input: %w", err)
	}
	input, err := renderer.HookInput(payload)
	if err != nil {
		return nil, err
	}
	if input.Subagent {
		return nil, nil
	}
	switch input.Event {
	case shuttleengine.HookEventPrompt:
		line, err := c.promptLine(input.Prompt)
		if err != nil || line == "" {
			return nil, err
		}
		return renderer.HookOutput(shuttleengine.HookEventPrompt, line, "")
	case shuttleengine.HookEventStop:
		return nil, c.replyHook(input.Reply)
	}
	return nil, nil
}

// promptLine returns the line that tells the orch where the operator is as the turn of prompt starts.
// The line is empty while the operator is present, and for a prompt that already carries it.
// A prompt the operator typed into the orch's pane ends their away.
// That prompt is refused from a process outside the pane of the orch strand it claims.
func (c *slackCLI) promptLine(prompt string) (string, error) {
	strand, orch, err := c.hookOrch()
	if err != nil {
		return "", err
	}
	away, err := slackengine.ReadAway(c.geom.AwayPath, orch)
	if err != nil {
		return "", warnHookFailure("reading the away state failed", strand, err)
	}
	if !away.On {
		return "", nil
	}
	if !typedByOperator(prompt) {
		if strings.Contains(prompt, away.Line()) {
			return "", nil
		}
		return away.Line(), nil
	}
	// creel places a caller only when the caller calls it, which this path never does.
	if pane, _ := callerPane(c.pane()); pane != strand {
		err := fmt.Errorf("slack: this runs outside the pane of the strand %s; way forward: none, only that orch session's hooks run `lym slack %s`", strand, hookVerb)
		return "", warnHookFailure("the prompt came from outside the orch's pane; the operator stays away", strand, err)
	}
	present, _, err := slackengine.WriteAway(c.geom.AwayPath, orch, false, c.clock.Now())
	if err != nil {
		return "", warnHookFailure("ending the operator's away failed", strand, err)
	}
	return present.Line(), nil
}

// typedByOperator reports whether prompt, as a hook input carries it, is a line the operator typed.
// An empty prompt is one the provider or a launch submitted, or a slash command.
func typedByOperator(prompt string) bool {
	return prompt != "" && !strings.HasPrefix(prompt, creelengine.LinePrefix) && !strings.HasPrefix(prompt, lymLinePrefix)
}

// replyHook acts on the end of a turn whose final text is reply.
// A turn end while the operator is away and the slack button is on takes one Slack message of the operator.
// That is the latest one the session has read and no earlier turn end took.
// It posts reply to the relay as the orch, marked as its reply, only when it takes such a message and reply is not empty.
// The message stays taken when the post fails.
func (c *slackCLI) replyHook(reply string) error {
	strand, orch, err := c.hookOrch()
	if err != nil {
		return err
	}
	away, err := slackengine.ReadAway(c.geom.AwayPath, orch)
	if err != nil {
		return warnHookFailure("reading the away state failed", strand, err)
	}
	if !away.On {
		return nil
	}
	on, err := slackengine.ForwardingOn(c.geom.ForwardingPath, orch)
	if err != nil {
		return warnHookFailure("reading the orch's slack button failed", strand, err)
	}
	if !on {
		return nil
	}
	client, err := c.newStrandClient(strand)
	if err != nil {
		return warnHookFailure("finding the orch's creel client failed", strand, err)
	}
	relay, err := agentname.FormatProgram(c.geom.Shortname, slackengine.SlackProgram)
	if err != nil {
		return err
	}
	unanswered, err := latestUnanswered(client, strand, relay, away)
	if err != nil {
		return warnHookFailure("reading which Slack messages the session read failed; the reply is lost to Slack", strand, err)
	}
	if unanswered == 0 {
		return nil
	}
	if err := slackengine.MarkAnswered(c.geom.AwayPath, orch, unanswered); err != nil {
		return warnHookFailure("recording the Slack message this turn answers failed; no reply is posted", strand, err)
	}
	if reply == "" {
		return nil
	}
	if _, err := client.PostTagged(relay, fitReply(reply), creelengine.PostTags{TurnReply: true}); err != nil {
		return warnHookFailure("posting the turn's reply failed; the reply is lost to Slack", strand, fmt.Errorf("slack: post the turn's reply to %s: %w", relay, err))
	}
	return nil
}

// latestUnanswered returns the id of the latest Slack message of the operator that strand has read and no turn end took.
// It counts only a message read since the operator went away.
// It is zero when there is none.
// A notice the relay posts about itself, from the same sender relay, is no message of the operator.
func latestUnanswered(client strandClient, strand, relay string, away slackengine.Away) (int64, error) {
	entries, err := client.Log(creelengine.LogFilter{From: relay, Since: away.Since})
	if err != nil {
		return 0, err
	}
	latest := int64(0)
	for _, entry := range entries {
		if entry.RecordsRead() && entry.By == strand && entry.ID > away.Answered && !strings.HasPrefix(entry.Subject, slackengine.RelayNoticePrefix) {
			latest = max(latest, entry.ID)
		}
	}
	return latest, nil
}

// warnHookFailure logs a hook step's failure and returns err unchanged.
// The turn hook discards the verb's errors, so the log is the only place the failure shows.
func warnHookFailure(message, strand string, err error) error {
	logger.Warn("slack: hook: "+message, "strand", strand, "error", err)
	return err
}

// hookOrch returns the name of the orch strand the process runs in and the creel name of its orch.
// It refuses a process whose strand name names no orch.
func (c *slackCLI) hookOrch() (strand, orch string, err error) {
	strand = c.strandName()
	if !creelengine.IsOrchStrand(strand) {
		return "", "", fmt.Errorf("slack: this runs in no orch's pane (strand %q); way forward: none, only an orch session's hooks run `lym slack %s`", strand, hookVerb)
	}
	orch, err = agentname.Format(c.geom.Shortname, agentname.TaskSlug(strand), agentname.RoleOrch)
	return strand, orch, err
}

// fitReply returns reply whole when it fits replyLimit.
// Otherwise it returns the longest start of reply that fits with replyCutNote after it, cut at a rune's start.
func fitReply(reply string) string {
	if len(reply) <= replyLimit {
		return reply
	}
	cut := replyLimit - len(replyCutNote)
	for cut > 0 && !utf8.RuneStart(reply[cut]) {
		cut--
	}
	return reply[:cut] + replyCutNote
}
