// teardownlock.go words the refusal for a pair's teardown lock that another holder kept.

package fabriccore

import "fmt"

// TeardownLockRefusal words the refusal for a teardown lock of slug that another holder kept.
// With try set it reports the one attempt that was made.
// Otherwise it reports a wait that ran out and names rerun, the re-run of the caller's command.
func TeardownLockRefusal(slug string, try bool, rerun string) string {
	if try {
		return fmt.Sprintf("the teardown lock of the pair %q is held by a push or another removal", slug)
	}
	return fmt.Sprintf("a push or removal of the pair %q is still running or waiting under a pause; %s once it finishes or the pause is resumed, or end the stuck push or teardown child, whose pid `lym tender status` lists under the pair's owner", slug, rerun)
}
