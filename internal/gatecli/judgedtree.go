// judgedtree.go records the tree a `lym gate test` call last judged as a whole.
// It also answers whether HEAD's tree is that one, to other packages and as `lym gate tests-judged`.

package gatecli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/verifytree"
)

// judgedTreeFileName is the judged-tree record's file name in the worktree's gate directory.
const judgedTreeFileName = "judged-tree.json"

// judgedTreeRecord is the content of the judged-tree record.
type judgedTreeRecord struct {
	// Tree and Commit are HEAD's tree and commit the call judged.
	Tree   string `json:"tree"`
	Commit string `json:"commit"`
}

// computesOwnScope reports whether the call as typed leaves its tiers and its scope to the change:
// it names no gate key, tier, card, base, target, directory or tag, and no words after `--`.
func (r testRequest) computesOwnScope() bool {
	return r.gate == "" && len(r.tiers) == 0 && !r.uptoGiven && len(r.cards) == 0 && r.base == "" && !r.all &&
		len(r.targets) == 0 && r.dir == "" && r.tags == "" && len(r.args) == 0 && r.checkoutRoot == ""
}

// recordJudgedTree records start's tree in gateDir as judged when the worktree still holds it unchanged.
// A start with no tree records nothing, and a failed write is only logged.
func recordJudgedTree(gateDir string, start startTree) {
	if start.tree == "" {
		return
	}
	if now, read := readStartTree(start.root, nil); !read || now.tree != start.tree || len(now.dirty) > 0 {
		logger.Info("gate test: the worktree changed during the call, so its tree is not recorded as judged")
		return
	}
	path := filepath.Join(gateDir, judgedTreeFileName)
	record := judgedTreeRecord{Tree: start.tree, Commit: start.commit}
	err := state.WriteJSON(path, path+".lock", record)
	if errors.Is(err, state.ErrDecode) {
		if err = os.Remove(path); err == nil || errors.Is(err, fs.ErrNotExist) {
			err = state.WriteJSON(path, path+".lock", record)
		}
	}
	if err != nil {
		logger.Warn("gate test: could not record the judged tree", "path", path, "cause", err)
	}
}

// TestsJudgedHead reports whether the tests of the change at location's HEAD are settled.
// They are once a `lym gate test` call that computed its own scope judged HEAD's tree.
// Its tests may have passed, failed or been none.
// They are too on a hub that declares no tier0, where no such call runs a test.
// When they are not settled, it also returns the worktree's uncommitted paths, which keep a call from recording its tree.
func TestsJudgedHead(location *lymcwd.Location) (bool, []string, error) {
	root := location.WorktreePath()
	tree, _, err := headIdentity(root)
	if err != nil {
		return false, nil, fmt.Errorf("gate: read HEAD's tree: %w", err)
	}
	path := filepath.Join(gateslot.WaitDir(location.AnchorPath()), judgedTreeFileName)
	record, _, err := state.ReadJSON[judgedTreeRecord](path, path+".lock")
	if err != nil {
		logger.Warn("gate: could not read the judged tree; reading it as none", "path", path, "cause", err)
	} else if record.Tree == tree {
		return true, nil, nil
	}
	_, _, _, cfg, refusal, _ := loadGate(root)
	if _, declared := cfg.Tiers[tierName(0)]; refusal == "" && !declared {
		return true, nil, nil
	}
	uncommitted, err := verifytree.DirtyPaths(root)
	if err != nil {
		return false, nil, fmt.Errorf("gate: read the worktree's uncommitted paths: %w", err)
	}
	return false, uncommitted, nil
}

// testsJudgedCmd builds `lym gate tests-judged`.
func testsJudgedCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "tests-judged",
		Short:       "check that the tests of the committed tree are settled",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `Can be used to find out whether an approval of the change at HEAD would be accepted.
It answers ok once a lym gate test call that named no gate key, tier, card, target or other scope judged HEAD's tree, whether its tests passed, failed or were none.
It answers ok too on a hub that declares no tier0.
Otherwise it exits 1 and names the uncommitted paths of the worktree, if any.
It runs no test and changes nothing.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			clihelp.SetExit(cmd.Context(), runTestsJudged(cmd.Context(), cmd.OutOrStdout()))
			return nil
		},
	}
}

// runTestsJudged writes whether the tests of HEAD's tree are settled in the worktree of the working directory in ctx.
// It returns the verb's exit code.
func runTestsJudged(ctx context.Context, out io.Writer) int {
	cwd, err := lymcwd.CwdFrom(ctx)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate tests-judged: cannot read the working directory: %v; way forward: re-run the same command", err))
	}
	location, inHub, err := resolveHub(cwd)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate tests-judged: %v; way forward: re-run the same command", err))
	}
	if !inHub {
		return output.Err(out, fmt.Sprintf("gate tests-judged: %s is in no hub, and the record stands in a hub's worktree; way forward: run it from a worktree of the hub", cwd))
	}
	settled, uncommitted, err := TestsJudgedHead(location)
	if err != nil {
		return output.Err(out, fmt.Sprintf("gate tests-judged: %v; way forward: re-run the same command", err))
	}
	if settled {
		return output.Ok(out, map[string]any{})
	}
	message := "gate tests-judged: no finished `lym gate test` call judged HEAD's tree"
	if len(uncommitted) > 0 {
		message += ", and none records it while these paths are uncommitted: " + verifytree.NamePaths(uncommitted)
	}
	return output.Err(out, message+"; way forward: run `lym gate test` with no other words in a clean worktree, then run this command again")
}
