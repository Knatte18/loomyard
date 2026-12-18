// subordinatetree_linux.go removes a temp tree owned by a subordinate id, as the root of a user namespace.

package cleanupcli

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"

	"github.com/Knatte18/loomyard/internal/logger"
)

// unshareProgram is util-linux's program that runs a command in new namespaces.
const unshareProgram = "unshare"

// subordinateTreeRemover returns the remover for a temp directory the user is denied removing.
// The remover removes the directory as the root of a user namespace that maps the user's subordinate ids.
// ctx kills a removal when it ends first.
func subordinateTreeRemover(ctx context.Context) func(string) error {
	return func(path string) error {
		return removeSubordinateTree(ctx, path)
	}
}

// removeSubordinateTree removes the tree at path as the root of a user namespace that maps the user's subordinate ids.
// A process the user ran in such a namespace can leave a directory owned by a subordinate id.
// The user's own permissions can neither list nor empty that directory.
// It fails when the host maps the user no subordinate ids or lacks unshare and newuidmap.
// ctx kills the removal when it ends first.
func removeSubordinateTree(ctx context.Context, path string) error {
	cmd := exec.CommandContext(ctx, unshareProgram, "--map-auto", "--map-root-user", "rm", "-rf", "--", path)
	logger.Info("cleanup temp: spawning unshare rm", "path", path)
	out, err := cmd.CombinedOutput()
	logger.Info("cleanup temp: unshare rm ended", "path", path, "error", err)
	if err != nil {
		return fmt.Errorf("remove %s as a user namespace's root: %w: %s", path, err, bytes.TrimSpace(out))
	}
	return nil
}
