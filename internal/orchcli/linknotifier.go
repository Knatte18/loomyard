// linknotifier.go installs the route of a changed account link's notice for every runner that has no notifier of its own.

package orchcli

import (
	"github.com/Knatte18/loomyard/internal/creelengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shuttleengine"
)

// tenterProgram signs the notice of an account link a session inside tenter changed.
const tenterProgram = "TENTER"

// InstallLinkNotifier sends the notice of a changed account link to the orch the agents of the session's worktree reach.
// The mail names no run, so no run's teardown drops it unread.
func InstallLinkNotifier() {
	shuttleengine.InstallLinkNotifier(func(anchorPath, line string) error {
		location, err := lymcwd.Resolve(anchorPath)
		if err != nil {
			return err
		}
		return postLinkNotice(location, line)
	})
}

// postLinkNotice posts line as the program first: a remover of its own strand still carries that strand's name,
// and a post claiming a strand no longer listed reaches the orch from an external sender.
// Creel refuses the program from the pane of a strand that is no orch's, and the post then claims that strand.
func postLinkNotice(location *lymcwd.Location, line string) error {
	receiver, recorded, err := askerOrchStrand(location, OrchLive)
	if err != nil {
		return err
	}
	if recorded && PostAsProgram(location, receiver, tenterProgram, line, creelengine.PostTags{}) == nil {
		return nil
	}
	_, err = NotifyAsker(location, "", tenterProgram, line)
	return err
}
