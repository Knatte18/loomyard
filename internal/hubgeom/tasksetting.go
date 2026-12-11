// tasksetting.go tells dobbyengine's per-task lookup the chain of places a task's beam setting is read through:
// the board's project links up from the entry, then the prime.

package hubgeom

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/Knatte18/loomyard/internal/boardengine"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/darnengine"
	"github.com/Knatte18/loomyard/internal/dobbyengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/lymcwd"
)

// TaskSettingChain returns the chain the per-task beam settings of slug are looked up through.
// It builds the chain from one read of the board.
// An empty slug names the prime alone.
// The board's read or the chain's build failing is an error naming slug.
func TaskSettingChain(prime *lymcwd.Location, slug string) (dobbyengine.TaskSettingChain, error) {
	if slug == "" {
		return primeOnlyChain(prime), nil
	}
	tasks, err := boardengine.ReadTasks(fabriclayout.BoardDir(prime.HubPath))
	if err != nil {
		return dobbyengine.TaskSettingChain{}, fmt.Errorf("hubgeom: read the board for the beam settings of %q: %w", slug, err)
	}
	return TaskSettingChainFromBoard(prime, tasks, slug)
}

// TaskSettingChainFromBoard returns the chain the per-task beam settings of slug are looked up through.
// It serves a caller that already read the board's entries, passed as tasks.
// The chain runs up the board's project links, nearest first:
// the entry itself, then its project, then that project's project up to the root, and then the prime.
// A task, note or plain project is a place of its board entry's values, and of its worktree's own files on this machine.
// A beam, open or done, is a place of its worktree's own files, marked absent when its worktree is not on this machine.
// A project link to a slug the board lacks, or a loop among the links, ends the walk at the prime.
// A slug the board lacks keeps the walk through ParentOf, its worktree and each parent's on this machine;
// a worktree absent here is left out of that walk and named in the chain's AbsentParents.
// An empty slug names the prime alone.
// A present worktree whose anchor does not resolve, or a parent that does not read, is an error naming it.
func TaskSettingChainFromBoard(prime *lymcwd.Location, tasks []boardengine.Task, slug string) (dobbyengine.TaskSettingChain, error) {
	if slug == "" {
		return primeOnlyChain(prime), nil
	}
	entries := make(map[string]boardengine.Task, len(tasks))
	for _, task := range tasks {
		entries[task.Slug] = task
	}
	if _, onBoard := entries[slug]; !onBoard {
		return parentOfChain(prime, slug)
	}
	var chain dobbyengine.TaskSettingChain
	seen := map[string]bool{}
	for {
		entry, onBoard := entries[slug]
		if !onBoard || seen[slug] {
			break
		}
		seen[slug] = true
		anchor, present, err := worktreeAnchor(prime, slug)
		if err != nil {
			return dobbyengine.TaskSettingChain{}, err
		}
		place := dobbyengine.TaskSettingPlace{Name: slug, Anchor: anchor}
		if entry.Kind == boardengine.KindProject && entry.Beam {
			place.Absent = !present
		} else {
			place.Entry = true
			place.MergeTask = darnengine.IsMergeTaskSlug(slug)
			place.RunSettings = entry.RunSettings
			place.Account = entry.Account
		}
		chain.Places = append(chain.Places, place)
		slug = entry.Project
	}
	chain.Places = append(chain.Places, primePlace(prime))
	return chain, nil
}

// parentOfChain returns the chain of slug, which the board lacks, walked through ParentOf.
// The head is a place with no entry values, so its worktree's own files never set beam.account,
// and each parent's worktree on this machine follows it, then the prime.
// A cycle among the parents ends the walk at the prime.
func parentOfChain(prime *lymcwd.Location, slug string) (dobbyengine.TaskSettingChain, error) {
	var chain dobbyengine.TaskSettingChain
	seen := map[string]bool{}
	head := true
	for slug != "" && !seen[slug] {
		seen[slug] = true
		anchor, present, err := worktreeAnchor(prime, slug)
		if err != nil {
			return dobbyengine.TaskSettingChain{}, err
		}
		if present || head {
			chain.Places = append(chain.Places, dobbyengine.TaskSettingPlace{Name: slug, Anchor: anchor, Entry: head})
		} else {
			chain.AbsentParents = append(chain.AbsentParents, slug)
		}
		head = false
		if slug, err = ParentOf(prime, slug); err != nil {
			return dobbyengine.TaskSettingChain{}, err
		}
	}
	chain.Places = append(chain.Places, primePlace(prime))
	return chain, nil
}

// worktreeAnchor returns the anchor of the worktree slug on this machine, and whether it is here.
// A worktree with no directory in the hub is absent, with an empty anchor.
// A directory whose anchor does not resolve is an error naming slug.
func worktreeAnchor(prime *lymcwd.Location, slug string) (anchor string, present bool, err error) {
	_, err = os.Stat(fabricengine.WorktreePath(prime, slug))
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", false, nil
	case err != nil:
		return "", false, fmt.Errorf("hubgeom: stat the worktree of %q for its beam settings: %w", slug, err)
	}
	worktree, err := lymcwd.NamedWorktree(prime.HubPath, slug)
	if err != nil {
		return "", false, fmt.Errorf("hubgeom: resolve the worktree of %q for its beam settings: %w", slug, err)
	}
	return worktree.AnchorPath(), true, nil
}

// primeOnlyChain is the chain of the prime alone.
func primeOnlyChain(prime *lymcwd.Location) dobbyengine.TaskSettingChain {
	return dobbyengine.TaskSettingChain{Places: []dobbyengine.TaskSettingPlace{primePlace(prime)}}
}

// primePlace is the prime's place.
// It is read from the Bolt checkout's file, which is the prime's tracked config, and from the prime's local file.
// With no Bolt checkout it reads the prime's worktree file in place of the Bolt file.
func primePlace(prime *lymcwd.Location) dobbyengine.TaskSettingPlace {
	return dobbyengine.TaskSettingPlace{Anchor: prime.AnchorPath(), Board: fabricengine.ConfigDirs(prime).Board}
}

// OwnSettingDirs returns the dirs that name the own setting files of the prime or beam at worktree.
// The prime's are the Bolt checkout's file, which is its tracked config, and its local file;
// a beam's are its worktree file and its local file.
// A read through them never stacks a file of a place above.
func OwnSettingDirs(worktree *lymcwd.Location) configengine.Dirs {
	dirs := fabricengine.ConfigDirs(worktree)
	if !dirs.Prime {
		return configengine.Dirs{Anchor: dirs.Anchor}
	}
	return configengine.Dirs{Anchor: dirs.Anchor, Board: dirs.Board, Prime: true}
}
