// autorunapprove.go implements the `autorun-approve` loom verb, the operator's approval of a task's autorun files.
// Finalize halts a change that adds or changes a file an editor or direnv runs on open until that approval holds.
// The verb refuses inside a tent and in a lym agent session,
// and the record sits under lym's per-user state directory, which no tent writes.
// The strand name check is a guardrail against a mistaken call, not a barrier.
// It also builds the reader of the approval record that Finalize's wiring takes.

package loomcli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/tenting"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/spf13/cobra"
)

// autorunApproveOperatorWayForward is the way forward of a caller who is not the operator.
const autorunApproveOperatorWayForward = "; way forward: tell the operator the run waits on its autorun files, which they review and approve by running lym loom autorun-approve in the task worktree from a host shell"

// autorunApproveRefusedInTent refuses a call made inside a tent.
const autorunApproveRefusedInTent = "loom: autorun-approve: this call runs inside a tent, and only the operator approves autorun files, from a host shell" + autorunApproveOperatorWayForward

// autorunApproveRefusedInAgentSession refuses a call from the lym agent session it names.
const autorunApproveRefusedInAgentSession = "loom: autorun-approve: this call runs in the lym agent session %s, and only the operator approves autorun files, from their own host shell" + autorunApproveOperatorWayForward

// autorunApproveWayForward is the way forward of a failed read or write the verb can only retry.
const autorunApproveWayForward = "; way forward: fix what the error names, then run lym loom autorun-approve again"

// autorunApprovalRecord returns the autorun approval record of the worktree at l and its lock.
// They sit in the anchor's directory under lym's per-user state directory.
func autorunApprovalRecord(l *lymcwd.Location) (path, lockPath string, err error) {
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", "", err
	}
	anchorHash, err := standalonestate.Hash8(l.AnchorPath())
	if err != nil {
		return "", "", err
	}
	dir := filepath.Join(userStateDir, lymdirs.AutorunApprovalDirName, anchorHash)
	return filepath.Join(dir, lymdirs.AutorunApprovalFileName), filepath.Join(dir, lymdirs.AutorunApprovalLockName), nil
}

// autorunApprovalReader returns the reader of the autorun approval of the worktree at l.
// It resolves the record at each call.
func autorunApprovalReader(l *lymcwd.Location) func() (landingshed.AutorunApproval, bool, error) {
	return func() (landingshed.AutorunApproval, bool, error) {
		path, lockPath, err := autorunApprovalRecord(l)
		if err != nil {
			return landingshed.AutorunApproval{}, false, err
		}
		return landingshed.ReadAutorunApproval(path, lockPath)
	}
}

// autorunApproveSeams are what the verb reads of its process and of the task worktree.
type autorunApproveSeams struct {
	// tented reports that the call runs inside a tent.
	tented bool
	// strand is the caller's agent name as reed exported it, empty for a shell reed did not spawn.
	strand string
	// worktreeRoot is the task worktree, checked out at the task head.
	worktreeRoot string
	// dirty reads the task worktree's uncommitted paths.
	dirty func() ([]string, error)
	// taskHead reads the task head, and branchPoint the task's branch point with its parent.
	taskHead    func() (string, error)
	branchPoint func() (string, error)
	// changed reads the paths that differ between two commits.
	changed func(from, to string) ([]string, error)
	// record resolves the approval record and its lock.
	record func() (path, lockPath string, err error)
}

// autorunApproveVerb records the operator's approval of the autorun files the task's change adds or changes.
// The approval names the task head, so it holds for the files as they stand there.
// It reports a JSON envelope naming the head and the files, and returns the exit code.
// A call inside a tent or in a lym agent session is refused before anything is read.
// A worktree with uncommitted paths is refused:
// the operator reviews the working copy, and the approval covers the committed head.
// A change with no autorun file records nothing.
// A failed read or write is an error envelope naming its way forward.
func autorunApproveVerb(out io.Writer, s autorunApproveSeams) int {
	if s.tented {
		return output.Err(out, autorunApproveRefusedInTent)
	}
	if s.strand != "" {
		return output.Err(out, fmt.Sprintf(autorunApproveRefusedInAgentSession, s.strand))
	}
	dirty, err := s.dirty()
	if err != nil {
		return output.Err(out, "loom: autorun-approve: read the task worktree's uncommitted paths: "+err.Error()+autorunApproveWayForward)
	}
	if len(dirty) > 0 {
		return output.Err(out, "loom: autorun-approve: the task worktree has uncommitted paths: "+strings.Join(dirty, ", ")+", and the approval covers the committed head; way forward: commit or discard them in the task worktree, then run lym loom autorun-approve again")
	}
	head, err := s.taskHead()
	if err != nil {
		return output.Err(out, "loom: autorun-approve: read the task head: "+err.Error()+autorunApproveWayForward)
	}
	base, err := s.branchPoint()
	if err != nil {
		return output.Err(out, "loom: autorun-approve: read the task's branch point: "+err.Error()+autorunApproveWayForward)
	}
	touched, err := landingshed.AutorunFilesChanged(s.worktreeRoot, base, head, s.changed)
	if err != nil {
		return output.Err(out, "loom: autorun-approve: "+err.Error()+autorunApproveWayForward)
	}
	if len(touched) == 0 {
		return output.Ok(out, map[string]any{
			"approved":  false,
			"task_head": head,
			"note":      "the task's change adds or changes no autorun file, so there is nothing to approve",
		})
	}
	path, lockPath, err := s.record()
	if err != nil {
		return output.Err(out, "loom: autorun-approve: resolve the approval record: "+err.Error()+autorunApproveWayForward)
	}
	if err := landingshed.WriteAutorunApproval(path, lockPath, landingshed.AutorunApproval{TaskHead: head, Paths: touched}); err != nil {
		return output.Err(out, "loom: autorun-approve: write the approval record: "+err.Error()+autorunApproveWayForward)
	}
	return output.Ok(out, map[string]any{
		"approved":      true,
		"task_head":     head,
		"autorun_files": touched,
		"note":          "Finalize lands these files as they stand at this head; a later change to any of them needs a new approval, and an approval of a symlink or a nested repository holds at this head alone",
	})
}

// autorunApproveCmd builds the `autorun-approve` subcommand.
func (c *loomCLI) autorunApproveCmd() *cobra.Command {
	return &cobra.Command{
		Use:         "autorun-approve",
		Short:       "approve, from a host shell, the editor and direnv autorun files the task's change lands",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `autorun-approve approves the autorun files the task's change adds or
changes, as they stand at the task head: files an editor or direnv runs on its
own when a directory is opened or entered, such as .vscode/tasks.json,
.vscode/settings.json, .envrc and .idea/. Finalize halts such a change until
the operator approves it, so review each listed file in the task worktree first.

Run it in the task worktree from a host shell, then lym loom resume. It is
refused inside a tent, in a lym agent session and while the worktree has
uncommitted paths. A later change to any autorun file needs a new approval, and
an approval of a symlink or a nested repository holds at its head alone.
It takes no arguments.

Example:
  lym loom autorun-approve`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if clihelp.ShouldAbort(cmd.Context()) {
				return nil
			}
			l := c.location
			code := autorunApproveVerb(cmd.OutOrStdout(), autorunApproveSeams{
				tented:       tenting.Inside(),
				strand:       os.Getenv(agentname.StrandNameEnv),
				worktreeRoot: l.WorktreePath(),
				dirty:        func() ([]string, error) { return verifytree.DirtyPaths(l.WorktreePath()) },
				taskHead: func() (string, error) {
					f, err := fabricengine.Open(l)
					if err != nil {
						return "", err
					}
					return f.HeadSHA()
				},
				branchPoint: pairMergeBase(l),
				changed: func(from, to string) ([]string, error) {
					f, err := fabricengine.Open(l)
					if err != nil {
						return nil, err
					}
					return f.ChangedPaths(from, to)
				},
				record: func() (string, string, error) { return autorunApprovalRecord(l) },
			})
			clihelp.SetExit(cmd.Context(), code)
			return nil
		},
	}
}
