// leftovers.go clears the task worktree of the files a merge of the parent strands there:
// ignored files in a directory the merge deleted, which no ignore rule names any more.

package landingshed

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/Knatte18/loomyard/internal/fsx"
	"github.com/Knatte18/loomyard/internal/logger"
)

// mergeLeftovers clears the ignored files a move of the task worktree to another commit strands in deleted directories.
// It keeps the commit the move started from in a file, so a later process can finish the clearing.
// The zero value keeps and clears nothing.
type mergeLeftovers struct {
	basePath    string
	removeSince func(base string) ([]string, error)
}

// newMergeLeftovers builds a mergeLeftovers from deps' told values.
func newMergeLeftovers(deps Deps) mergeLeftovers {
	return mergeLeftovers{basePath: deps.MergeInBasePath, removeSince: deps.RemoveLeftovers}
}

// told reports whether both told values are set, without which there is nothing to do.
func (l mergeLeftovers) told() bool {
	return l.basePath != "" && l.removeSince != nil
}

// keepBase writes head, the commit the worktree is about to leave, to the base file for producer.
// A file that already stands is kept, since it names the start of a move whose leftovers are not cleared yet.
func (l mergeLeftovers) keepBase(producer, head string) error {
	if !l.told() {
		return nil
	}
	_, err := os.Stat(l.basePath)
	switch {
	case err == nil:
		return nil
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("landingshed: %s: read the merge-in base file: %w", producer, err)
	}
	if err := fsx.AtomicWriteBytes(l.basePath, []byte(head+"\n")); err != nil {
		return fmt.Errorf("landingshed: %s: write the merge-in base file: %w", producer, err)
	}
	return nil
}

// clear removes, for producer, the ignored files left in the directories deleted since the commit in the base file.
// It then removes the base file, and does nothing while none stands.
func (l mergeLeftovers) clear(producer string) error {
	if !l.told() {
		return nil
	}
	base, err := os.ReadFile(l.basePath)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("landingshed: %s: read the merge-in base file: %w", producer, err)
	}
	removed, err := l.removeSince(strings.TrimSpace(string(base)))
	for _, file := range removed {
		logger.Info("landingshed: removed an ignored leftover of a directory the merge-in deleted", "producer", producer, "path", file)
	}
	if err != nil {
		return fmt.Errorf("landingshed: %s: remove the leftovers of the merge-in: %w", producer, err)
	}
	if err := os.Remove(l.basePath); err != nil {
		return fmt.Errorf("landingshed: %s: remove the merge-in base file: %w", producer, err)
	}
	return nil
}

// dropBase removes, for producer, the base file of a merge that made no merge,
// so a later merge never takes directories deleted since as its own.
// The worktree must not have moved off the commit in the file.
// A failure is logged.
func (l mergeLeftovers) dropBase(producer string) {
	if err := l.clear(producer); err != nil {
		logger.Warn("landingshed: could not drop the merge-in base file of a merge that was not made", "producer", producer, "cause", err)
	}
}

// removeLeftovers clears the leftovers of the latest merge-in or checkout.
// It returns nil on success, and otherwise how the call ends.
func (fz *Finalize) removeLeftovers(ctx context.Context) *ending {
	if err := newMergeLeftovers(fz.deps).clear(finalizeName); err != nil {
		return fail(ctx, finalizeName, err)
	}
	return nil
}
