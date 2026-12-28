// Package operatorcommand holds the commands the operator gives lym inside a conversation with an agent.
// It offers the sign that opens every such command, the closed set of commands, and the one parser of both.
// A text that does not open with the sign is ordinary text, whatever it holds.
package operatorcommand

import "strings"

// Sign opens every command of the operator to lym.
const Sign = "%lym"

// Verb names one command of the closed set.
type Verb string

// The commands the operator gives lym.
const (
	Away   Verb = "away"
	Back   Verb = "back"
	Status Verb = "status"
	// Approve and Revoke concern the Slack app of another machine and are taken in Slack alone.
	Approve Verb = "approve"
	Revoke  Verb = "revoke"
)

// UnknownAnswer answers a text that opens with the sign and is no command.
const UnknownAnswer = "no such command to lym, so nothing was done; the commands are " +
	"`" + Sign + " away`, `" + Sign + " back` and `" + Sign + " status`, and in Slack alone " +
	"`" + Sign + " approve <machine>`, `" + Sign + " approve <machine> <app id>` and `" + Sign + " revoke <machine>`"

// SlackOnlyAnswer answers a command that is taken in Slack alone and was given elsewhere.
const SlackOnlyAnswer = "`" + Sign + " approve` and `" + Sign + " revoke` work in Slack alone, so nothing was done; " +
	"send the command in an orch's Slack channel"

// Command is one command of the operator to lym.
type Command struct {
	Verb Verb
	// Machine is the machine an approve or a revoke names, lower-cased, and empty for every other command.
	Machine string
	// AppID is the Slack app id an approve names, as written, and empty when it names none.
	AppID string
}

// String returns the command as the operator writes it.
func (c Command) String() string {
	return strings.TrimSpace(strings.Join([]string{Sign, string(c.Verb), c.Machine, c.AppID}, " "))
}

// SlackOnly reports whether the command is taken in Slack alone.
func (c Command) SlackOnly() bool { return c.Verb == Approve || c.Verb == Revoke }

// IsAddressed reports whether text opens with the sign, in any letter case and behind any white space.
// Such a text is meant for lym and never for an agent, also when it is no command.
func IsAddressed(text string) bool {
	trimmed := strings.TrimSpace(text)
	return len(trimmed) >= len(Sign) && strings.EqualFold(trimmed[:len(Sign)], Sign)
}

// Parse returns the command text holds, and reports whether text is one command and nothing more.
// The sign, the verb and the machine are read in any letter case.
func Parse(text string) (Command, bool) {
	words := strings.Fields(text)
	if len(words) < 2 || !strings.EqualFold(words[0], Sign) {
		return Command{}, false
	}
	verb, arguments := Verb(strings.ToLower(words[1])), words[2:]
	switch {
	case (verb == Away || verb == Back || verb == Status) && len(arguments) == 0:
		return Command{Verb: verb}, true
	case (verb == Approve || verb == Revoke) && len(arguments) == 1:
		return Command{Verb: verb, Machine: strings.ToLower(arguments[0])}, true
	case verb == Approve && len(arguments) == 2:
		return Command{Verb: verb, Machine: strings.ToLower(arguments[0]), AppID: arguments[1]}, true
	}
	return Command{}, false
}
