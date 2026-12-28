// runcommand.go renders the commands that way-forward texts name, each addressing one run.

package shedengine

import "fmt"

// defaultCommands is the command group that serves a run whose own group was not told.
const defaultCommands = "lym loom"

// RunCommand returns the command that runs verb on the run runID, such as `lym loom step some-slug`.
// commands is the command group whose verbs act on the run, and an empty one reads as `lym loom`.
// An empty runID is left out.
func RunCommand(commands, verb, runID string) string {
	if commands == "" {
		commands = defaultCommands
	}
	command := commands + " " + verb
	if runID == "" {
		return command
	}
	return command + " " + runID
}

// runAddress is how a way-forward text addresses a run: the command group whose verbs act on it, and its run-id there.
type runAddress struct {
	commands string
	runID    string
}

// verb returns the quoted command that runs the named verb on the run.
func (a runAddress) verb(name string) string {
	return fmt.Sprintf("%q", RunCommand(a.commands, name, a.runID))
}

// gotoRow returns the quoted command that moves the run onto the row target.
func (a runAddress) gotoRow(target string) string {
	return fmt.Sprintf("%q", RunCommand(a.commands, "goto", a.runID)+" --to "+target)
}

// pauseAfter returns the command that stops the run once producer has returned.
// It is the told command when one is set, and an empty producer reads `<current_producer>`.
func (a runAddress) pauseAfter(told, producer string) string {
	if told != "" {
		return told
	}
	if producer == "" {
		producer = "<current_producer>"
	}
	return RunCommand(a.commands, "pause", a.runID) + " --after " + producer
}
