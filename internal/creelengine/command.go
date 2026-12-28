// command.go declares the closed set of commands a creel inject may carry instead of a text line.
// It also holds the rules that validate one.

package creelengine

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
)

// CommandName names one command of the closed set a command inject carries.
// It is a neutral name, not a provider's spelling.
type CommandName string

const (
	// CommandClear starts a fresh conversation in the receiver's session.
	CommandClear CommandName = "clear"
	// CommandCompact compacts the receiver's conversation, with an optional focus as its argument.
	CommandCompact CommandName = "compact"
	// CommandReloadPlugins reloads the plugins of the receiver's session.
	CommandReloadPlugins CommandName = "reload-plugins"
	// CommandLoadSkills loads the skills its space-separated argument lists into the receiver's session.
	CommandLoadSkills CommandName = "load-skills"
	// CommandRemoteControl turns on remote control in the receiver's session, under the session name its argument holds.
	CommandRemoteControl CommandName = "remote-control"
)

// Command is one command inject: a name from the closed set and the argument that name takes.
type Command struct {
	Name     CommandName
	Argument string
}

// IsZero reports whether the command is unset, which marks a text inject.
func (c Command) IsZero() bool { return c.Name == "" }

// validate returns nil when c names a command of the closed set with the argument that command takes.
// clear and reload-plugins take none;
// compact and remote-control take a non-empty line without control characters;
// load-skills takes a non-empty list of the same kind.
// No argument can so start a line of its own in the session.
func (c Command) validate() error {
	switch c.Name {
	case CommandClear, CommandReloadPlugins:
		if c.Argument != "" {
			return fmt.Errorf("creel: the %s command takes no argument", c.Name)
		}
	case CommandCompact:
		if c.Argument == "" || strings.IndexFunc(c.Argument, unicode.IsControl) >= 0 {
			return errors.New("creel: the compact command takes a focus line without control characters")
		}
	case CommandLoadSkills:
		if c.Argument == "" || strings.IndexFunc(c.Argument, unicode.IsControl) >= 0 {
			return fmt.Errorf("creel: the %s command needs an argument without control characters", c.Name)
		}
	case CommandRemoteControl:
		if c.Argument == "" || strings.IndexFunc(c.Argument, unicode.IsControl) >= 0 {
			return errors.New("creel: the remote-control command takes a session name without control characters")
		}
	default:
		return fmt.Errorf("creel: unknown command %q; the commands are clear, compact, reload-plugins, load-skills and remote-control", c.Name)
	}
	return nil
}
