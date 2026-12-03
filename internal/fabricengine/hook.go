// hook.go installs the embedded post-checkout drift-warning hook into the repo's hooks directory.
// The install is idempotent, guarded by a sentinel, and chains an existing user hook instead of clobbering it.

package fabricengine

import (
	_ "embed"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// postCheckoutScript is the embedded POSIX sh post-checkout hook body.
//
//go:embed post-checkout.sh
var postCheckoutScript string

// hookSentinel is the unique marker written into every fabric-managed hook file.
// Its presence on any line means the file already contains the fabric hook body, so re-installation is idempotent.
const hookSentinel = "FABRIC_SENTINEL: post-checkout drift warning"

// chainedHookPreamble is prepended when chaining around an existing user hook.
// It runs the prior hook first, then the fabric check, whatever the user hook's outcome.
// The fabric body always ends in exit 0, because a drift warning must never hard-block a checkout.
// The executable test keeps the operator's own enable or disable decision:
// a hook disabled with chmod -x must stay disabled once fabric moves it aside.
// The wrapper finds its own directory by parameter expansion on $0, so a checkout spawns no dirname process.
const chainedHookPreamble = `#!/bin/sh
# post-checkout — user hook chain wrapper written by fabric.
# The original hook was moved to post-checkout.user and is invoked first.

case "$0" in
    */*) SCRIPT_DIR="${0%/*}" ;;
    *) SCRIPT_DIR=. ;;
esac
if [ -x "$SCRIPT_DIR/post-checkout.user" ]; then
    "$SCRIPT_DIR/post-checkout.user" "$@"
fi

`

// InstallPostCheckoutHook installs the embedded post-checkout drift-warning hook into the repo's hooks directory.
// It is idempotent once the hook is installed, and it chains around an existing hook without clobbering it.
func InstallPostCheckoutHook(l *lymcwd.Location) error {
	// Composing <git-common-dir>/hooks would ignore core.hooksPath, so the hook would land where git does not look.
	hooksDir, err := newSnapshotReader(l.HubPath, nil).repo(l.WorktreePath()).HooksDir()
	if err != nil {
		return fmt.Errorf("resolve git hooks dir: %w", err)
	}
	hookPath := filepath.Join(hooksDir, "post-checkout")

	if err := os.MkdirAll(filepath.Dir(hookPath), 0o755); err != nil {
		return fmt.Errorf("mkdir hooks dir: %w", err)
	}

	existing, readErr := os.ReadFile(hookPath)
	if readErr == nil && strings.Contains(string(existing), hookSentinel) {
		return nil
	}

	if readErr != nil && !os.IsNotExist(readErr) {
		return fmt.Errorf("read existing hook: %w", readErr)
	}

	if readErr == nil {
		if err := chainUserHook(hookPath, existing, existingMode(hookPath)); err != nil {
			return fmt.Errorf("chain existing post-checkout hook: %w", err)
		}
		return nil
	}

	if err := writeHookFile(hookPath, postCheckoutScript); err != nil {
		return fmt.Errorf("write post-checkout hook: %w", err)
	}

	return nil
}

// existingMode returns the file mode already on path, or 0o755 when it cannot be read.
// Chaining preserves it on the backup rather than promoting it.
func existingMode(path string) os.FileMode {
	info, err := os.Stat(path)
	if err != nil {
		return 0o755
	}
	return info.Mode().Perm()
}

// chainUserHook backs up the existing hook to post-checkout.user and writes a wrapper that invokes both hooks.
// If writing the wrapper fails, the original is restored.
// originalMode is the mode the existing hook carried, preserved on the backup.
func chainUserHook(hookPath string, original []byte, originalMode os.FileMode) error {
	userHookPath := hookPath + ".user"

	// A previous chaining attempt may have left a backup, which must not be clobbered.
	if _, statErr := os.Lstat(userHookPath); statErr == nil {
		return fmt.Errorf("cannot chain: backup file already exists at %s", userHookPath)
	}

	if err := os.WriteFile(userHookPath, original, originalMode); err != nil {
		return fmt.Errorf("write user hook backup: %w", err)
	}
	if err := os.Chmod(userHookPath, originalMode); err != nil {
		return fmt.Errorf("preserve user hook mode on backup: %w", err)
	}

	chainContent := chainedHookPreamble + postCheckoutScript

	if err := writeHookFile(hookPath, chainContent); err != nil {
		_ = os.WriteFile(hookPath, original, originalMode)
		_ = os.Remove(userHookPath)
		return fmt.Errorf("write chained hook: %w", err)
	}

	return nil
}

// writeHookFile writes content to path and marks it executable.
// The explicit Chmod enforces the mode, because os.WriteFile applies its perm argument only when it creates the file.
func writeHookFile(path, content string) error {
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		return fmt.Errorf("write hook file %s: %w", path, err)
	}
	if err := os.Chmod(path, 0o755); err != nil {
		return fmt.Errorf("mark hook file %s executable: %w", path, err)
	}
	return nil
}
