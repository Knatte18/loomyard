// worktreelist.go holds Worktrees, the read of the worktrees git registers for a repository.

package gitrepo

import (
	"fmt"
	"strings"
)

// Worktree is one worktree git registers for a repository.
type Worktree struct {
	// Path is the worktree's absolute path as git records it.
	Path string

	// Head is the commit checked out, empty in a worktree whose branch has no commit yet.
	Head string

	// Branch is the short name of the branch checked out, empty when HEAD is detached.
	Branch string

	Detached bool

	// Main marks the repository's main worktree, which git lists first.
	Main bool

	// Bare marks a main worktree that is a bare repository.
	Bare bool

	// Prunable marks a worktree whose directory is gone, which `git worktree prune` would drop.
	Prunable bool
}

// Worktrees lists the worktrees git registers for the repository, the main worktree first.
func (r *Repo) Worktrees() ([]Worktree, error) {
	stdout, err := r.runChecked("worktree", "list", "--porcelain", "-z")
	if err != nil {
		return nil, fmt.Errorf("gitrepo: list the worktrees of %s: %w", r.path, err)
	}

	var worktrees []Worktree
	var current *Worktree
	for _, field := range strings.Split(stdout, "\x00") {
		label, value, _ := strings.Cut(field, " ")
		switch {
		case field == "":
			// An empty field ends a worktree's block.
			current = nil
		case label == "worktree":
			worktrees = append(worktrees, Worktree{Path: value, Main: len(worktrees) == 0})
			current = &worktrees[len(worktrees)-1]
		case current == nil:
		case label == "HEAD":
			current.Head = value
		case label == "branch":
			current.Branch = strings.TrimPrefix(value, "refs/heads/")
		case label == "detached":
			current.Detached = true
		case label == "bare":
			current.Bare = true
		case label == "prunable":
			current.Prunable = true
		}
	}
	return worktrees, nil
}
