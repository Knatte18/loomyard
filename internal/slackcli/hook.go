// hook.go implements the hidden `hook` verb for an orch session's prompt and turn-end hooks.
// It takes the operator's commands to lym out of the prompts.
// At every other prompt it tells the orch of an away operator.
// It also forwards the answer to the operator's Slack message while away.

package slackcli

import (
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/operatorcommand"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
	"github.com/Knatte18/loomyard/internal/shuttleengines"
	"github.com/Knatte18/loomyard/internal/slackengine"
)

const (
	// hookVerb is the hidden verb's name.
	hookVerb = "hook"
	// replyLimit is the most bytes of a reply the hook forwards, under the 8 KiB cap on a message's line.
	replyLimit = 7000
	// replyCutNote closes a reply cut to replyLimit.
	replyCutNote = "\n… (cut here; the whole reply is in the terminal)"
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
		Short:       "tell an orch that the operator is away and forward its Slack answers (run by the hook)",
		Hidden:      true,
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceInternal},
		Long: `Can be used to remind an orch at each prompt that the operator is away, and get its answers into Slack.

An orch session's prompt and turn-end hooks run it, never an operator, with the
engine's hook input on standard input.

A prompt that opens with %lym is a command to lym: the hook runs %lym away, back
and status, and no other. The rest happens only while the operator is away.

On any other prompt, a line the operator typed included, it prints the hook
output that says the operator is away. No such prompt ends the away.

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

// promptLine returns the line for the orch as prompt is submitted: that the operator is away.
// A prompt that opens with the operator's sign is a command, which runs only from the pane of the orch strand,
// and the line tells of it alone.
// When the pane cannot be told, the command does not run and the line says so.
// The line is empty while the operator is present, and for a prompt that already carries it.
// No prompt but a command changes the away.
func (c *slackCLI) promptLine(prompt string) (string, error) {
	strand, orch, err := c.hookOrch()
	if err != nil {
		return "", err
	}
	if operatorcommand.IsAddressed(prompt) {
		pane, unreadable := callerPane(c.pane())
		switch {
		case pane == strand:
			return c.runPaneCommand(prompt), nil
		case unreadable != "":
			// The session gets a line instead of the error, since the hook's error never reaches the operator.
			_ = warnHookFailure("the command was not run, since its pane could not be told", strand, errors.New(unreadable))
			return paneCommandLine("a line that opens with `"+operatorcommand.Sign+"`", "lym ran nothing",
				"lym could not tell whether it came from this orch's pane, since "+unreadable+"; send the command again"), nil
		}
		return "", warnHookFailure("the command came from outside the orch's pane and was not run", strand, outsidePaneRefusal(strand))
	}
	away, err := c.geom.Away.Read(orch)
	if err != nil {
		return "", warnHookFailure("reading the away state failed", strand, err)
	}
	if !away.On || strings.Contains(prompt, away.Line()) {
		return "", nil
	}
	return away.Line(), nil
}

// outsidePaneRefusal returns the refusal of a command handed in from outside the pane of strand.
func outsidePaneRefusal(strand string) error {
	return fmt.Errorf("slack: this runs outside the pane of the strand %s; way forward: none, only that orch session's hooks run `lym slack %s`", strand, hookVerb)
}

// replyHook acts on the end of a turn whose final text is reply.
// A turn end while the operator is away and the slack button is on takes one Slack message of the operator.
// That is the latest one the session has read and no earlier turn end took.
// It posts reply to the relay as the orch, marked as its reply, only when it takes such a message and reply is not empty.
// The message is taken whether or not the reply reaches Slack.
func (c *slackCLI) replyHook(reply string) error {
	strand, orch, err := c.hookOrch()
	if err != nil {
		return err
	}
	away, err := c.geom.Away.Read(orch)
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
	if err := c.geom.Away.MarkAnswered(orch, unanswered); err != nil {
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
// At a turn end the log is the only place the failure shows.
func warnHookFailure(message, strand string, err error) error {
	logger.Warn("slack: hook: "+message, "strand", strand, "error", err)
	return err
}

// hookOrch returns the name of the orch strand the process runs in and the creel name of its orch.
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
