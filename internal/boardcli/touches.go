// touches.go words the notices on siblings, on directories in touches and on bodies that name a closed entry.
// It also builds `lym board deps`.

package boardcli

import (
	"fmt"
	"io"
	"strings"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/spf13/cobra"
)

// depsGroup is the name of the `lym board deps` group.
const depsGroup = "deps"

// siblingNotice formats siblings as one line per pair, joined by newlines, and is empty when there are none.
// Each line names the written task, the dependencies it newly waits on, and the sibling that waits on them too.
// A pair judged on paths names the shared paths and asks for a chain.
// A pair judged on module labels names the labels and each task with no touches, and asks for touches, not a chain.
func siblingNotice(siblings []boardengine.Sibling) string {
	lines := make([]string, len(siblings))
	for i, sibling := range siblings {
		waits := fmt.Sprintf(`%q now waits on %s, which %q also waits on`, sibling.Task, strings.Join(sibling.Deps, ", "), sibling.Sibling)
		if len(sibling.Paths) > 0 {
			lines[i] = fmt.Sprintf(`%s, and the two are expected to change %s: chain one after the other with "lym board set-deps"`,
				waits, strings.Join(sibling.Paths, ", "))
			continue
		}
		unpathed := make([]string, len(sibling.Unpathed))
		for j, slug := range sibling.Unpathed {
			unpathed[j] = fmt.Sprintf("%q", slug)
		}
		records := "records"
		if len(unpathed) > 1 {
			records = "record"
		}
		lines[i] = fmt.Sprintf(`%s, and the two share module labels %s, but %s %s no %s: set %s with "lym board upsert" and judge the pair by paths, rather than chain on the label alone`,
			waits, strings.Join(sibling.Labels, ", "), strings.Join(unpathed, " and "), records, boardengine.TouchesKey, boardengine.TouchesKey)
	}
	return strings.Join(lines, "\n")
}

// broadTouchNotice formats broad as one line per directory, joined by newlines, and is empty when there are none.
// Each line names the entry, the directory and the files its body names there, and asks for those files instead.
func broadTouchNotice(broad []boardengine.BroadTouch) string {
	lines := make([]string, len(broad))
	for i, touch := range broad {
		lines[i] = fmt.Sprintf(`%q lists the directory %s in %s, and its body names files inside it: %s. A directory overlaps every task that changes a file in it, so set %s to those files with "lym board upsert", unless the change reaches the whole directory`,
			touch.Task, touch.Directory, boardengine.TouchesKey, strings.Join(touch.Files, ", "), boardengine.TouchesKey)
	}
	return strings.Join(lines, "\n")
}

// closedMentionNotice formats mentions as one line per closed entry, joined by newlines, and is empty when none.
// Each line names the closed entry and the open entries whose body names it, and asks for the answer in those bodies.
func closedMentionNotice(mentions []boardengine.ClosedMention) string {
	lines := make([]string, len(mentions))
	for i, mention := range mentions {
		lines[i] = fmt.Sprintf(`%q is closed, and the body of each of these open entries still names it: %s. Where a body waits for its answer, write the answer in with "lym board upsert"`,
			mention.Closed, strings.Join(mention.NamedBy, ", "))
	}
	return strings.Join(lines, "\n")
}

// depsCommand builds the `deps` group, with `audit` beneath it, over the one store board returns.
func depsCommand(board func() *boardengine.Board) *cobra.Command {
	group := &cobra.Command{
		Use:   depsGroup,
		Short: "audit the depends_on links between tasks",
		Long:  `deps reads the depends_on links between the board's tasks. audit lists the links whose two tasks name no file in common.`,
		RunE:  clihelp.GroupRunE,
	}
	audit := &cobra.Command{
		Use:         "audit",
		Short:       "list depends_on links whose two tasks name no file in common",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to find waits between tasks that may hold work back without need.
A listed link joins two open tasks of this board whose expected paths name no file in common.
Where a path of one is still equal to or under a path of the other, the link rests on a directory alone
and carries "by_directory": true. A task's expected paths
are its "` + boardengine.TouchesKey + `", or, once its run has started on this machine, the paths its branch
changed and its plan's cards target, and also its "` + boardengine.TouchesKey + `" while it has no plan or when a
target of the plan names no path. A link where either task has no paths is left out.
Each link carries both tasks' paths. Takes no payload, and writes nothing: a task that builds on another's result
needs its link whatever paths the two share, so drop a listed link with "lym board set-deps"
only when the waiting task needs nothing the other makes.

Example:
  lym board deps audit`,
		Args: cobra.NoArgs,
		RunE: clihelp.WrapRun(func(out io.Writer, args []string) int {
			links, err := board().LooseLinks()
			if err != nil {
				return outputError(out, err.Error())
			}
			return output.Ok(out, map[string]any{"links": links})
		}),
	}
	group.AddCommand(audit)
	return group
}
