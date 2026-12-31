// autorunapprove.go implements the `autorun-approve` loom verb and the reader of the approval record it writes.
// The verb records the operator's approval of a task's autorun files.
// An editor, direnv, Claude Code or Codex runs such a file on its own.
// Its refusal in a lym agent session is a guardrail against a mistaken call, not a barrier.

package loomcli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/agentname"
	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/landingshed"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/movedpath"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/standalonestate"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/spf13/cobra"
)

// autorunApproveOperatorWayForward is the way forward of a caller who is not the operator.
const autorunApproveOperatorWayForward = "; way forward: tell the operator the run waits on its autorun files, which they review and approve by running lym loom autorun-approve in the task worktree from a host shell"

// autorunApproveRefusedInAgentSession refuses a call from the lym agent session it names.
const autorunApproveRefusedInAgentSession = "loom: autorun-approve: this call runs in the lym agent session %s, and only the operator approves autorun files, from their own host shell" + autorunApproveOperatorWayForward

// autorunApproveWayForward is the way forward of a failed read or write the verb can only retry.
const autorunApproveWayForward = "; way forward: fix what the error names, then run lym loom autorun-approve again"

// MoveAutorunApproval takes the autorun approval of the worktree anchored at anchorPath along with its moved hub.
// It reports whether an approval was moved.
// An approval already given at the present path is kept, and the one of the former path is then deleted.
func MoveAutorunApproval(move movedpath.Move, anchorPath string) (bool, error) {
	present, _, err := autorunApprovalRecord(anchorPath)
	if err != nil {
		return false, fmt.Errorf("resolve the autorun approval of %s: %w", anchorPath, err)
	}
	moved := false
	for _, formerAnchor := range move.Former(anchorPath) {
		former, _, err := autorunApprovalRecord(formerAnchor)
		if err != nil {
			return moved, fmt.Errorf("resolve the autorun approval of %s: %w", formerAnchor, err)
		}
		if _, err := os.Lstat(former); errors.Is(err, fs.ErrNotExist) || former == present {
			continue
		} else if err != nil {
			return moved, fmt.Errorf("read the autorun approval %s: %w", former, err)
		}
		switch _, err := os.Lstat(present); {
		case errors.Is(err, fs.ErrNotExist):
			if err := os.MkdirAll(filepath.Dir(present), 0o755); err != nil {
				return moved, fmt.Errorf("make the directory of an autorun approval: %w", err)
			}
			if err := os.Rename(former, present); err != nil {
				return moved, fmt.Errorf("move an autorun approval: %w", err)
			}
			moved = true
		case err != nil:
			// The former approval may be the only one, so it stays.
			return moved, fmt.Errorf("read the autorun approval %s: %w", present, err)
		}
		if err := os.RemoveAll(filepath.Dir(former)); err != nil {
			return moved, fmt.Errorf("delete the former directory of an autorun approval: %w", err)
		}
	}
	return moved, nil
}

// autorunApprovalRecord returns the autorun approval record of the worktree anchored at anchorPath and its lock.
// They sit in the anchor's directory under lym's per-user state directory.
func autorunApprovalRecord(anchorPath string) (path, lockPath string, err error) {
	userStateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", "", err
	}
	anchorHash, err := standalonestate.Hash8(anchorPath)
	if err != nil {
		return "", "", err
	}
	dir := filepath.Join(userStateDir, lymdirs.AutorunApprovalDirName, anchorHash)
	return filepath.Join(dir, lymdirs.AutorunApprovalFileName), filepath.Join(dir, lymdirs.AutorunApprovalLockName), nil
}

// autorunApprovalReader returns the reader of the autorun approval of the worktree at l.
// Each call of the reader reads the record as it stands then.
func autorunApprovalReader(l *lymcwd.Location) func() (landingshed.AutorunApproval, bool, error) {
	return func() (landingshed.AutorunApproval, bool, error) {
		path, lockPath, err := autorunApprovalRecord(l.AnchorPath())
		if err != nil {
			return landingshed.AutorunApproval{}, false, err
		}
		return landingshed.ReadAutorunApproval(path, lockPath)
	}
}

// autorunApproveSeams are what the verb reads of its process and of the task worktree.
type autorunApproveSeams struct {
	// strand is the caller's agent name, empty for a shell reed did not spawn.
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
// A change with no autorun file records nothing.
func autorunApproveVerb(out io.Writer, s autorunApproveSeams) int {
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
		Short:       "approve, from a host shell, the autorun files, such as editor tasks and agent hooks, the task's change lands",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceOperator},
		Long: `Can be used to let a change that adds files which run on their own land, after a person has read them.

It approves, as they stand at the task head, the files the change adds or changes
that an editor, direnv, Claude Code or Codex runs on its own, such as
.vscode/tasks.json, .envrc, .claude/settings.json, .mcp.json and
.codex/config.toml. A skill, agent or command file counts by its content.
Finalize halts such a change until the operator approves it, so review each
file its halt names in the task worktree first.

Run it in the task worktree, then lym loom resume. It is
refused in a lym agent session and while the worktree has uncommitted paths.
A later change to any autorun file needs a new approval, and an approval of a
symlink or a nested repository holds at its head alone.

Example:
  lym loom autorun-approve`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			l := c.location
			code := autorunApproveVerb(cmd.OutOrStdout(), autorunApproveSeams{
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
				record: func() (string, string, error) { return autorunApprovalRecord(l.AnchorPath()) },
			})
			clihelp.SetExit(cmd.Context(), code)
			return nil
		},
	}
}
