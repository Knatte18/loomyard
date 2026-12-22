// tented.go holds the refusal `lym fabric` gives inside a tent for a verb that would write the code store.

package fabriccli

import (
	"fmt"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/spf13/cobra"
)

// tentedRefusalReason is the clause every refusal of a code-store write inside a tent carries.
const tentedRefusalReason = "inside a tent, where it would write the code store"

// tentedCodeStoreRefusal returns the refusal text for an invocation of cmd that would write the code store from a tent.
// The code store is that of the session's worktree.
// It returns "" when the invocation may go on.
// That is so outside a tent and in any other repository.
// It is also so for a verb that writes no code store.
func tentedCodeStoreRefusal(cmd *cobra.Command) string {
	dir, err := verbTargetDir(cmd)
	if err != nil {
		return ""
	}
	// A clone makes its repository at the destination, so no checkout around it is judged.
	if cmd.Name() != "clone" {
		if root, _, err := dotgit.FindRoot(dir); err == nil {
			dir = worktreeOwningRecordsDir(root)
		}
	}
	// `commit` writes the records store alone.
	if !tenting.InCodeStore(dir) || cmd.Name() == "commit" {
		return ""
	}
	// A --remote sweep fetches into the code store even when it applies nothing.
	remote, _ := cmd.Flags().GetBool("remote")
	if readerVerb(cmd) && !remote {
		return ""
	}
	return fmt.Sprintf("lym fabric %s is refused %s; way forward: the operator runs it from a host shell, "+
		"and a session that needs it stops and reports status: FAILED", cmd.Name(), tentedRefusalReason)
}
