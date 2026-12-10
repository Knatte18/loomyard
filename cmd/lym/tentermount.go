// tentermount.go mounts the tenter module's own command under the lym root as `lym tenter`.
// It also tells a command of that subtree from lym's own.

package main

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	tentercli "github.com/Knatte18/tenter/cli"

	"github.com/Knatte18/loomyard/internal/clihelp"
)

// tenterMountAnnotation marks the command the tenter module defines, mounted with tenter's verbs and flags.
// The root's hook, its JSON error envelope and its exit sweep leave that command's subtree alone.
// tenter's hidden roles run before the confinement and take their arguments unparsed.
const tenterMountAnnotation = "lym.tenter-mount"

// newTenterCommand answers the tenter module's own command, marked as the tenter mount.
func newTenterCommand() *cobra.Command {
	command := tentercli.Command()
	command.Annotations = map[string]string{tenterMountAnnotation: clihelp.AnnotationEnabled}
	return command
}

// inTenterMount reports whether cmd is the tenter mount or lies below it.
func inTenterMount(cmd *cobra.Command) bool {
	for ; cmd != nil; cmd = cmd.Parent() {
		if cmd.Annotations[tenterMountAnnotation] == clihelp.AnnotationEnabled {
			return true
		}
	}
	return false
}

// runTenterMount executes root, whose arguments reach the tenter mount.
// It answers the exit status tenter's own binary exits with, and prints what that binary prints:
// nothing beyond the subtree's own line for an *ExitError, and one `lym tenter: <err>` line for any other error.
func runTenterMount(root *cobra.Command) int {
	err := root.Execute()
	var exit *tentercli.ExitError
	if err != nil && !errors.As(err, &exit) {
		fmt.Fprintf(root.ErrOrStderr(), "lym tenter: %s\n", err)
	}
	return tentercli.ExitStatus(err)
}
