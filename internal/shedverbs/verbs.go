// verbs.go assembles the five generic verb bodies into one constructor.

package shedverbs

import "github.com/spf13/cobra"

// Verbs returns the five generic subcommands -- run, step, status, pause, goto, in that order -- built
// from texts and armed against spec.
//
// The two arguments carry deliberately different lifetimes.
// Help text must exist at construction time, so texts must be complete at the call,
// while spec's resolved paths and hooks may be filled in place after Verbs returns, before a command runs.
// A hook reaches the caller's own values by closure, since Verbs takes no parameter for them.
//
// Verbs declares no Args constraint.
// A caller that needs one, or more flags, sets it on a returned command before adding that command to its subtree.
func Verbs(texts VerbTexts, spec *Spec) []*cobra.Command {
	return []*cobra.Command{
		runCmd(texts, spec),
		stepCmd(texts, spec),
		statusCmd(texts, spec),
		pauseCmd(texts, spec),
		gotoCmd(texts, spec),
	}
}
