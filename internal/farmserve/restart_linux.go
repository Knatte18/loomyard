// restart_linux.go replaces the server's process with a start of the binary an update put in place.

package farmserve

import (
	"fmt"
	"os"
	"syscall"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/logger"
)

// restartAs replaces this process with binary's serve mode, started with args and the swapped flag.
// The process keeps its pid, its namespaces and its RAM root; every descriptor Go opened closes.
// It returns only when the exec fails.
func restartAs(binary string, args []string) error {
	// Bare, with no `farm` word, so a restored binary of the separate lymfarm program that lym replaced restarts too.
	argv := append(append([]string{binary, farmwire.ServeMode}, withoutFlag(args, farmwire.SwappedFlag)...), farmwire.SwappedFlag)
	logger.Info("farmserve: restarting as the binary an update put in place", "binary", binary)
	return fmt.Errorf("farmserve: restart as %s: %w", binary, syscall.Exec(binary, argv, os.Environ()))
}
