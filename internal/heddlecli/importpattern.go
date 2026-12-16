// importpattern.go holds the import-pattern verb, which copies a committed PATTERN's entries into the store.

package heddlecli

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/pattern"
	"github.com/spf13/cobra"
)

// errNoCommittedPattern refuses an import from a worktree that holds no committed PATTERN entry.
var errNoCommittedPattern = errors.New("heddle: the worktree holds no PATTERN.md with an entry to import; way forward: run the verb in a worktree that holds one, or add an entry with `lym heddle set <slug> --targets " + heddleengine.PatternFileTarget + "`")

// importPatternCmd returns the `heddle import-pattern` verb.
func (c *heddleCLI) importPatternCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "import-pattern",
		Short:       "copy PATTERN.md and its background files into heddle, for a PATTERN kept out of git",
		Annotations: operatorAnnotation,
		Long: `Copies every entry of the current worktree's PATTERN.md, with its topic and its
background file under pattern/, into the repository's store, aimed at
` + heddleengine.PatternFileTarget + `. The entries render into ` + heddleengine.PatternLocalFile + ` at every worktree's anchor,
which git excludes. An entry heddle already holds takes the imported text.
Prose outside the entry lines is not copied.

The verb changes no file of the repository. Remove PATTERN.md and pattern/ in a
commit of your own afterwards; until a worktree holds that commit, its
committed entries are the ones agents read.

Example:
  lym heddle import-pattern`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			entries, err := pattern.CommittedEntries(c.location.AnchorPath(), c.location.WorktreePath())
			if err != nil {
				return c.fail(cmd, fmt.Errorf("heddle: %w", err))
			}
			if len(entries) == 0 {
				return c.fail(cmd, errNoCommittedPattern)
			}
			ids := make([]string, 0, len(entries))
			for _, entry := range entries {
				ids = append(ids, entry.ID)
			}
			return c.finishWrite(cmd, map[string]any{"imported": ids}, c.repositoryFile(), true, func(store *heddleengine.Store) error {
				return store.ImportPatternEntries(entries)
			})
		},
	}
}
