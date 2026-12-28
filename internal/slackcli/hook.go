// hook.go implements the hidden `hook` verb for an orch session's prompt and turn-end hooks.
// It takes the operator's commands to lym out of the prompts.
// It ends the operator's away on a line they typed at the machine.
// At every other turn's start it tells the orch of an away operator.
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
	// lymLinePrefix opens every line that lym itself types into a pane, other than a mail's line.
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
It reads the named engine's hook input on standard input.

A prompt that opens with %lym is a command to lym: the hook runs %lym away, back
and status, and no other. The rest happens only while the operator is away.

On a prompt the operator typed into the orch's pane, it ends the away and prints
the hook output that says so to the session. An away the beam inherited ends for
that beam alone, until away is next set above it. The away stays on in a beam
that works towards an approved goal at full auto. On any other prompt it prints the
hook output that says the operator is away: a slash command, a prompt the
provider submits by itself, a line of the launch, and a line that opens [creel]
or [lym. A message sent through the provider's remote control is such a prompt
too, since the operator who sends it is not at the machine. So is any message
taken in during a turn while remote control is connected, since the provider
does not tell where it came from. When the session's transcript does not hold
the message yet, the hook leaves the away on and decides at the turn's end, or
at the next prompt when that comes first. Only a
call from the orch's pane decides, and a Slack message the operator writes
meanwhile keeps the away on. An away that ends at the turn's end is told to the
orch by mail.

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
	submitted, origin := machineOrigin, machineOrigin
	if reader, ok := renderer.(shuttleengine.PromptOriginReader); ok {
		submitted = func(promptID string) shuttleengine.PromptOrigin {
			return reader.SubmittedOrigin(payload, promptID, c.getenv)
		}
		origin = func(promptID string) shuttleengine.PromptOrigin {
			return reader.PromptOrigin(payload, promptID, c.getenv)
		}
	}
	switch input.Event {
	case shuttleengine.HookEventPrompt:
		line, err := c.promptLine(input, submitted, origin)
		if err != nil || line == "" {
			return nil, err
		}
		return renderer.HookOutput(shuttleengine.HookEventPrompt, line, "")
	case shuttleengine.HookEventStop:
		return nil, c.replyHook(input.Reply, origin)
	}
	return nil, nil
}

// originReader returns the origin of the prompt with the given id.
type originReader func(promptID string) shuttleengine.PromptOrigin

// machineOrigin gives every prompt the machine as its origin.
func machineOrigin(string) shuttleengine.PromptOrigin { return shuttleengine.PromptOriginMachine }

// promptLine returns the line for the orch as input's prompt is submitted: where the operator is.
// A prompt that opens with the operator's sign is a command, which runs only from the pane of the orch strand,
// and the line tells of it alone.
// When the pane cannot be told, the command does not run and the line says so.
// Such a prompt never ends the away as a typed line does.
// The line is empty while the operator is present, and for a prompt that already carries it.
// A prompt the operator typed at the machine into the orch's pane ends their away, unless the beam's goal keeps it.
// One whose origin is not recorded yet leaves the away on and stays undecided;
// one whose origin is never told leaves it on for good.
// A call from the pane of the orch strand settles an earlier undecided prompt first.
// The origin of input's own prompt is read with submitted, and that of the earlier one with origin.
func (c *slackCLI) promptLine(input shuttleengine.HookInput, submitted, origin originReader) (string, error) {
	prompt := input.Prompt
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
	if !away.On {
		return "", nil
	}
	if away.Undecided != "" && c.runsInPane(strand) {
		if origin(away.Undecided) != shuttleengine.PromptOriginRemote {
			return c.endAway(strand, orch, away)
		}
		if err := c.markUndecided(strand, orch, ""); err != nil {
			return "", err
		}
	}
	if !typedByOperator(prompt) {
		if strings.Contains(prompt, away.Line()) {
			return "", nil
		}
		return away.Line(), nil
	}
	if !c.runsInPane(strand) {
		return "", warnHookFailure("the prompt came from outside the orch's pane; the operator stays away", strand, outsidePaneRefusal(strand))
	}
	switch submitted(input.PromptID) {
	case shuttleengine.PromptOriginRemote, shuttleengine.PromptOriginUntold:
		return away.Line(), nil
	case shuttleengine.PromptOriginPending:
		return away.Line(), c.markUndecided(strand, orch, input.PromptID)
	}
	return c.endAway(strand, orch, away)
}

// outsidePaneRefusal returns the refusal of a prompt handed in from outside the pane of strand.
func outsidePaneRefusal(strand string) error {
	return fmt.Errorf("slack: this runs outside the pane of the strand %s; way forward: none, only that orch session's hooks run `lym slack %s`", strand, hookVerb)
}

// runsInPane reports whether the process sits in the pane of the strand it claims.
// Another process's transcript does not hold the orch's prompts, so only that pane settles a remembered one.
func (c *slackCLI) runsInPane(strand string) bool {
	// A hook never makes the call that would place it in a pane.
	pane, _ := callerPane(c.pane())
	return pane == strand
}

// endAway ends the operator's away from orch, whose state is away, and returns the line that says where they then are.
// The away stands when the beam's goal keeps it.
// Every other orch the end reaches is told by mail.
func (c *slackCLI) endAway(strand, orch string, away slackengine.Away) (string, error) {
	kept, err := c.awayKeptByGoal(strand, orch)
	if err != nil {
		return "", err
	}
	if kept {
		return away.Line(), c.markUndecided(strand, orch, "")
	}
	present, changes, err := c.geom.Away.Set(orch, slackengine.AwayEnded, c.clock.Now())
	if err != nil {
		return "", warnHookFailure("ending the operator's away failed", strand, err)
	}
	changes.TellOthers(orch, c.postNotice)
	return present.Line(), nil
}

// awayKeptByGoal reports whether the goal of orch's beam keeps the operator's away over a line they type.
func (c *slackCLI) awayKeptByGoal(strand, orch string) (bool, error) {
	kept, err := c.goalKeepsAway(orch)
	if err != nil {
		return false, warnHookFailure("reading whether the beam's goal keeps the operator's away failed", strand, err)
	}
	return kept, nil
}

// markUndecided records promptID as the prompt to orch whose origin is still to be read, or none when it is empty.
func (c *slackCLI) markUndecided(strand, orch, promptID string) error {
	if err := c.geom.Away.MarkUndecided(orch, promptID, c.clock.Now()); err != nil {
		return warnHookFailure("recording the prompt whose origin is unread failed", strand, err)
	}
	return nil
}

// settleAtTurnEnd decides whether the undecided prompt of a finished turn ends the away, and reports whether it did.
// The away stays on for a prompt sent through remote control, and when the beam's goal keeps it.
// Any other prompt ends it, and each orch that reaches gets a mail that says so.
func (c *slackCLI) settleAtTurnEnd(strand, orch string, origin shuttleengine.PromptOrigin) (bool, error) {
	kept := origin == shuttleengine.PromptOriginRemote
	if !kept {
		var err error
		if kept, err = c.awayKeptByGoal(strand, orch); err != nil {
			return false, err
		}
	}
	if kept {
		return false, c.markUndecided(strand, orch, "")
	}
	if _, err := c.setAway(orch, slackengine.AwayEnded); err != nil {
		return false, warnHookFailure("ending the operator's away failed", strand, err)
	}
	return true, nil
}

// typedByOperator reports whether prompt, as a hook input carries it, is a line the operator typed.
// An empty prompt is one the provider or a launch submitted, or a slash command.
func typedByOperator(prompt string) bool {
	return prompt != "" && !strings.HasPrefix(prompt, creelengine.LinePrefix) && !strings.HasPrefix(prompt, lymLinePrefix)
}

// replyHook acts on the end of a turn whose final text is reply.
// A call from the orch's pane settles a prompt whose origin was not recorded as its turn started,
// and nothing is posted when that ends the away.
// A turn end while the operator is away and the slack button is on takes one Slack message of the operator.
// That is the latest one the session has read and no earlier turn end took.
// It posts reply to the relay as the orch, marked as its reply, only when it takes such a message and reply is not empty.
// The message is taken whether or not the reply reaches Slack.
func (c *slackCLI) replyHook(reply string, origin originReader) error {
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
	if away.Undecided != "" && c.runsInPane(strand) {
		if ended, err := c.settleAtTurnEnd(strand, orch, origin(away.Undecided)); err != nil || ended {
			return err
		}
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
