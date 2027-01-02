// setaside.go implements the `set-aside` loom verb: it moves untracked files a run left in its worktree under `.scratch`.
// It also writes and reads the record of the untracked paths that were there when the run started.

package loomcli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/loomcore"
	"github.com/Knatte18/loomyard/internal/loomengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/state"
	"github.com/Knatte18/loomyard/internal/verifytree"
	"github.com/spf13/cobra"
)

// setAsideDirName is the directory under a worktree's `.scratch` that holds the moved files.
const setAsideDirName = "set-aside"

// noStartRecordNote is what the listing says of a worktree with no record of its run's start.
const noStartRecordNote = "no record of the files that were there when a run started, so nothing can be told apart and none is offered; " +
	"way forward: remove your own file by its literal path relative to the working directory, or ask your parent"

// untrackedAtStart is the record of a worktree's untracked paths when its run started.
type untrackedAtStart struct {
	// Paths and Ignored are raw bytes, since JSON text would change a file name that is not UTF-8.
	Paths [][]byte `json:"paths"`
	// Ignored are the paths an ignore rule matched then.
	Ignored [][]byte `json:"ignored"`
}

// setAsidePath is one path in the verb's envelope.
type setAsidePath struct {
	ID   string `json:"id"`
	Path string `json:"path"`
	// MovedTo is the absolute path of the directory the path was moved into, where it keeps its name.
	// It is empty for a path that is only listed.
	MovedTo string `json:"moved_to,omitempty"`
}

// setAsideCmd builds the `set-aside` subcommand.
func (c *loomCLI) setAsideCmd() *cobra.Command {
	return &cobra.Command{
		Use:         verifytree.SetAsideVerb + " [<id>...]",
		Short:       "move untracked files the run left in its worktree under .scratch, by id",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `Can be used to clear a stray file from a run's worktree when its name is one rm is refused for, such as a blank.

Without an id it changes nothing and lists, as "untracked", each untracked
file and directory that came after the run started, with its "id". An empty
directory is listed too, unless it lies below one that was there already.
"from_before" names those that were there already, which it never moves, one
ignored then and no longer ignored included. A file ignored now is in neither
list. A name that is not UTF-8 is printed quoted.

With ids it moves those paths under .scratch/set-aside/, so a wrong move can
be undone. "moved_to" is the directory each went into, where it keeps its
name. Pass only what the run's own agents made: the list also holds new files
of the change that are not committed yet.

It runs from the worktree's anchored directory, any directory below it, or
anywhere in its records sibling. With no record of the files that were there
when a run started, it offers none and says so in "note".

Example:
  lym loom set-aside
  lym loom set-aside 36a9e7f1c95b`,
		Args: cobra.ArbitraryArgs,
		RunE: func(cmd *cobra.Command, ids []string) error {
			out := cmd.OutOrStdout()
			fail := func(err error, fields map[string]any) error {
				clihelp.SetExit(cmd.Context(), output.ErrFields(out, "loom: set-aside: "+err.Error(), fields))
				return nil
			}

			cwd, err := lymcwd.CwdFrom(cmd.Context())
			if err != nil {
				return fail(err, nil)
			}
			location, err := lymcwd.ResolveWithin(cwd)
			if err != nil {
				return fail(err, nil)
			}
			facts, recorded, err := readUntrackedFacts(location)
			if err != nil {
				return fail(err, nil)
			}
			since, before := loomcore.SplitUntracked(facts)
			if len(ids) == 0 {
				listed := make([]setAsidePath, 0, len(since))
				for _, entry := range since {
					listed = append(listed, setAsidePath{ID: entry.ID, Path: printablePath(entry.Path)})
				}
				earlier := make([]string, 0, len(before))
				for _, path := range before {
					earlier = append(earlier, printablePath(path))
				}
				fields := map[string]any{"untracked": listed, "from_before": earlier}
				if !recorded {
					fields["note"] = noStartRecordNote
				}
				clihelp.SetExit(cmd.Context(), output.Ok(out, fields))
				return nil
			}
			picked, err := loomcore.PickUntracked(since, ids)
			if err != nil {
				return fail(err, nil)
			}
			moved := make([]setAsidePath, 0, len(picked))
			for _, entry := range picked {
				holder, err := moveAside(location, entry)
				if err != nil {
					return fail(fmt.Errorf("%w; way forward: fix what the message names, then run the command again for the ids \"moved\" lacks", err), map[string]any{"moved": moved})
				}
				moved = append(moved, setAsidePath{ID: entry.ID, Path: printablePath(entry.Path), MovedTo: holder})
			}
			clihelp.SetExit(cmd.Context(), output.Ok(out, map[string]any{"moved": moved}))
			return nil
		},
	}
}

// printablePath returns path as it is, or in Go quotes when it is not valid UTF-8, which JSON text cannot hold.
func printablePath(path string) string {
	if utf8.ValidString(path) {
		return path
	}
	return strconv.Quote(path)
}

// moveAside moves entry of the worktree at l into a new directory under `.scratch`, where it keeps its name.
// It returns that directory's absolute path.
func moveAside(l *lymcwd.Location, entry loomcore.UntrackedPath) (string, error) {
	parent := filepath.Join(fabricengine.ScratchLinkPath(l.AnchorPath()), setAsideDirName)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return "", err
	}
	holder := filepath.Join(parent, entry.ID)
	err := os.Mkdir(holder, 0o755)
	for n := 2; errors.Is(err, fs.ErrExist); n++ {
		holder = filepath.Join(parent, fmt.Sprintf("%s-%d", entry.ID, n))
		err = os.Mkdir(holder, 0o755)
	}
	if err != nil {
		return "", err
	}
	rel := strings.TrimSuffix(entry.Path, "/")
	source, target := filepath.Join(l.WorktreePath(), filepath.FromSlash(rel)), filepath.Join(holder, path.Base(rel))
	err = os.Rename(source, target)
	// The two lie on different mounts when each folder is bound on its own, also within one filesystem.
	if errors.Is(err, syscall.EXDEV) {
		err = moveByCopy(source, target, holder)
	}
	if err != nil {
		return "", err
	}
	return holder, nil
}

// moveByCopy moves the file, symbolic link or directory at source to target, a new path in the directory holder.
// A failed copy removes holder and leaves source as it was.
// A failed removal of source keeps the copy.
func moveByCopy(source, target, holder string) error {
	if err := copyEntry(source, target); err != nil {
		return errors.Join(fmt.Errorf("copy %s to %s: %w", source, target, err), removeTree(holder))
	}
	if err := removeTree(source); err != nil {
		return fmt.Errorf("remove %s, which is copied whole to %s: %w", source, target, err)
	}
	return nil
}

// removeTree removes path and all below it, also below a directory of the caller's that refuses writes.
// It follows no link.
func removeTree(path string) error {
	err := filepath.WalkDir(path, func(below string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		// A rename takes such a directory along, but its entries cannot be removed one by one.
		return os.Chmod(below, info.Mode()|0o700)
	})
	if err != nil {
		return err
	}
	return os.RemoveAll(path)
}

// copyEntry copies the file, symbolic link or directory at source to the new path target.
// It keeps each file's and directory's mode, copies a link as a link and follows none.
func copyEntry(source, target string) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	switch mode := info.Mode(); {
	case mode&fs.ModeSymlink != 0:
		destination, err := os.Readlink(source)
		if err != nil {
			return err
		}
		return fslink.CreateFileLink(target, destination)
	case mode.IsDir():
		if err := os.Mkdir(target, 0o700); err != nil {
			return err
		}
		entries, err := os.ReadDir(source)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyEntry(filepath.Join(source, entry.Name()), filepath.Join(target, entry.Name())); err != nil {
				return err
			}
		}
		// The mode comes last, since a directory that refuses writes takes no entries.
		return os.Chmod(target, mode)
	case mode.IsRegular():
		return copyRegularFile(source, target, mode)
	default:
		return fmt.Errorf("%s is no file, link or directory, so it cannot be copied", source)
	}
}

// copyRegularFile copies the content of the file at source to the new file target and gives it mode.
func copyRegularFile(source, target string, mode fs.FileMode) (err error) {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Chmod(mode)
}

// readUntrackedFacts reads what git lists in the worktree at l and the record of what was there when its run started.
// recorded reports whether there is such a record.
// Without one, everything listed now counts as there at the start.
func readUntrackedFacts(l *lymcwd.Location) (facts loomcore.UntrackedFacts, recorded bool, err error) {
	recordPath := loomengine.LoomUntrackedAtStart(l)
	record, recorded, err := state.ReadJSON[untrackedAtStart](recordPath, recordPath+".lock")
	if err != nil {
		return loomcore.UntrackedFacts{}, false, fmt.Errorf("read which files were there when the run started: %w; way forward: remove what you made yourself by its literal path relative to the working directory, or ask your parent", err)
	}
	files, collapsed, ignored, err := listUntracked(gitrepo.New(l.WorktreePath()))
	if err != nil {
		return loomcore.UntrackedFacts{}, false, fmt.Errorf("%w; way forward: fix what git reports, then run the command again", err)
	}
	facts = loomcore.UntrackedFacts{Files: files, Collapsed: collapsed, Ignored: ignored}
	if !recorded {
		facts.AtStart = slices.Concat(files, collapsed)
		return facts, false, nil
	}
	for _, raw := range record.Paths {
		facts.AtStart = append(facts.AtStart, string(raw))
	}
	for _, raw := range record.Ignored {
		facts.IgnoredAtStart = append(facts.IgnoredAtStart, string(raw))
	}
	return facts, true, nil
}

// listUntracked returns the untracked paths of repo.
// files names each file no ignore rule matches.
// collapsed names the same with each wholly untracked directory as one path ending in a slash.
// It names empty directories too.
// ignored names those an ignore rule matches, directories collapsed.
func listUntracked(repo *gitrepo.Repo) (files, collapsed, ignored []string, err error) {
	if files, err = repo.UntrackedFiles(); err != nil {
		return nil, nil, nil, err
	}
	if collapsed, err = repo.Files(gitrepo.FileQuery{Untracked: true, CollapseDirs: true}); err != nil {
		return nil, nil, nil, err
	}
	ignored, err = repo.Files(gitrepo.FileQuery{Untracked: true, Ignored: true, CollapseDirs: true})
	return files, collapsed, ignored, err
}

// recordUntrackedAtStart records the untracked paths of the worktree at l as those that were there when its run started.
// firstStart says that the run starts now, so an earlier record is removed; otherwise a record already there is kept.
// A failure is only logged.
func recordUntrackedAtStart(l *lymcwd.Location, firstStart bool) {
	recordPath := loomengine.LoomUntrackedAtStart(l)
	if firstStart {
		if err := os.Remove(recordPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			logger.Warn("loom: could not remove an earlier run's record of untracked files", "path", recordPath, "error", err)
		}
	} else if _, err := os.Stat(recordPath); err == nil {
		return
	}
	files, collapsed, ignored, err := listUntracked(gitrepo.New(l.WorktreePath()))
	if err != nil {
		logger.Warn("loom: could not list the untracked files at the run's start; "+verifytree.SetAsideVerb+" will offer none", "worktree", l.WorktreePath(), "error", err)
		return
	}
	var record untrackedAtStart
	for _, path := range slices.Concat(files, collapsed) {
		record.Paths = append(record.Paths, []byte(path))
	}
	for _, path := range ignored {
		record.Ignored = append(record.Ignored, []byte(path))
	}
	if err := state.WriteJSON(recordPath, recordPath+".lock", record); err != nil {
		logger.Warn("loom: could not record the untracked files at the run's start; "+verifytree.SetAsideVerb+" will offer none", "path", recordPath, "error", err)
	}
}
