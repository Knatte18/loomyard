// hook.go installs the embedded post-checkout drift-warning hook into lym's own git hooks directory.
// Every git lym starts runs its hooks from there.
// The install rewrites the hook only when it differs from the embedded one.
// It replaces the hook by a rename, so a checkout running meanwhile runs the old script or the new one whole.

package fabricengine

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// postCheckoutScript is the embedded POSIX sh post-checkout hook body.
//
//go:embed post-checkout.sh
var postCheckoutScript string

// postCheckoutHookName is the name git runs a hook by after a checkout.
const postCheckoutHookName = "post-checkout"

// InstallPostCheckoutHook installs the embedded post-checkout drift-warning hook into lym's own git hooks directory.
// A hook that already holds the embedded script and is executable is left as it is.
// It fails when the hooks directory cannot be resolved or the hook cannot be written.
func InstallPostCheckoutHook() error {
	hooksDir, err := gitexec.HooksDir()
	if err != nil {
		return err
	}
	hookPath := filepath.Join(hooksDir, postCheckoutHookName)
	existing, readErr := os.ReadFile(hookPath)
	if readErr == nil && string(existing) == postCheckoutScript {
		if info, statErr := os.Stat(hookPath); statErr == nil && info.Mode().Perm()&0o111 != 0 {
			return nil
		}
	}
	if err := os.MkdirAll(hooksDir, 0o755); err != nil {
		return fmt.Errorf("create lym's git hooks directory %s: %w", hooksDir, err)
	}
	if err := writeFileAtomically(hookPath, []byte(postCheckoutScript), 0o755); err != nil {
		return fmt.Errorf("write the post-checkout hook %s: %w", hookPath, err)
	}
	return nil
}
