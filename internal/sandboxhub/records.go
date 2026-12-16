// records.go reads a sandbox task's records and logs in process for the records row:
// it lists or prints the files under four roots at the task's anchor in its records worktree, through os.Root.

package sandboxhub

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// recordsRoots are the roots the records row reads, as slash paths under the task's anchor in its records worktree.
var recordsRoots = []string{
	lymdirs.LymDirName,
	lymdirs.DotLymDirName + "/" + lymdirs.LogsDirName,
	lymdirs.DotLymDirName + "/" + lymdirs.LoomDirName,
	lymdirs.DotLymDirName + "/" + lymdirs.ShedDirName,
}

// recordsRootOf answers the root a records path opens with and the path under it.
func recordsRootOf(recordsPath string) (root, rest string, found bool) {
	for _, candidate := range recordsRoots {
		if recordsPath == candidate {
			return candidate, "", true
		}
		if rest, under := strings.CutPrefix(recordsPath, candidate+"/"); under {
			return candidate, rest, true
		}
	}
	return "", "", false
}

// judgeRecordsPath refuses a records row path that opens with none of the roots, or names a root itself.
func judgeRecordsPath(row Row, recordsPath string) error {
	if row.ID != recordsRowID || recordsPath == "" {
		return nil
	}
	root, rest, found := recordsRootOf(recordsPath)
	if !found {
		return fmt.Errorf("sandbox: the records path %q opens with none of %s; way forward: list the files with no path, then name one",
			recordsPath, strings.Join(recordsRoots, ", "))
	}
	if rest == "" {
		return fmt.Errorf("sandbox: the records path %q names the root %s, not a file; way forward: list the files with no path, then name one", recordsPath, root)
	}
	return nil
}

// readRecords writes to w the files of the task slug's records in the hub at hubPath, one slash path a line.
// With recordsPath set it writes that file's bytes instead.
// It reads through an os.Root at the task's records worktree, refusing a root or an anchor step that is a symbolic link,
// and a path that leaves its root.
func readRecords(w io.Writer, hubPath, slug, recordsPath string) error {
	location, err := lymcwd.NamedWorktree(hubPath, slug)
	if err != nil {
		return fmt.Errorf("sandbox: locate the task %s: %w; way forward: re-run once the sandbox's worktrees read", slug, err)
	}
	recordsDir := fabricengine.RecordsWorktreePath(location, slug)
	top, err := os.OpenRoot(recordsDir)
	if err != nil {
		return fmt.Errorf("sandbox: open the records worktree of the task %s: %w; way forward: re-run once the task's records worktree exists", slug, err)
	}
	defer top.Close()
	roots, err := openRecordsRoots(top, filepath.ToSlash(location.AnchorRel), slug)
	if err != nil {
		return err
	}
	defer func() {
		for _, root := range roots {
			_ = root.Close()
		}
	}()
	if recordsPath == "" {
		return listRecords(w, roots)
	}
	return printRecord(w, roots, recordsPath)
}

// openRecordsRoots opens under top each records root that exists at the anchor.
// The steps it checks are those of the anchor, the anchor's _lym and .lym, and the roots under .lym.
// It refuses one that is a symbolic link or no directory, since opening a FIFO there would wait for a writer.
func openRecordsRoots(top *os.Root, anchor, slug string) (map[string]*os.Root, error) {
	var checked []string
	if anchor != "." && anchor != "" {
		steps := strings.Split(anchor, "/")
		for i := range steps {
			checked = append(checked, strings.Join(steps[:i+1], "/"))
		}
	}
	at := func(name string) string { return path.Join(anchor, name) }
	checked = append(checked, at(lymdirs.LymDirName), at(lymdirs.DotLymDirName))
	for _, root := range recordsRoots[1:] {
		checked = append(checked, at(root))
	}
	present := map[string]bool{}
	for _, step := range checked {
		info, err := top.Lstat(step)
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("sandbox: read %s in the records of the task %s: %w; way forward: re-run", step, slug, err)
		}
		if info.Mode()&fs.ModeSymlink != 0 {
			return nil, fmt.Errorf("sandbox: %s in the records of the task %s is a symbolic link, which the records row never follows; way forward: ask the sandbox's orch or the operator to restore it as a directory", step, slug)
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("sandbox: %s in the records of the task %s is no directory; way forward: ask the sandbox's orch or the operator to restore it as a directory", step, slug)
		}
		present[step] = true
	}
	roots := map[string]*os.Root{}
	for _, name := range recordsRoots {
		if !present[at(name)] {
			continue
		}
		root, err := top.OpenRoot(at(name))
		if err != nil {
			for _, opened := range roots {
				_ = opened.Close()
			}
			return nil, fmt.Errorf("sandbox: open %s in the records of the task %s: %w; way forward: re-run", name, slug, err)
		}
		roots[name] = root
	}
	return roots, nil
}

// listRecords writes the slash path of every regular file under each open root, a root's files in walk order.
func listRecords(w io.Writer, roots map[string]*os.Root) error {
	for _, name := range recordsRoots {
		root, open := roots[name]
		if !open {
			continue
		}
		err := fs.WalkDir(root.FS(), ".", func(rel string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.Type().IsRegular() {
				_, err = fmt.Fprintln(w, name+"/"+rel)
			}
			return err
		})
		if err != nil {
			return fmt.Errorf("sandbox: list %s: %w; way forward: re-run", name, err)
		}
	}
	return nil
}

// printRecord copies to w the regular file recordsPath names under its root.
func printRecord(w io.Writer, roots map[string]*os.Root, recordsPath string) error {
	name, rest, _ := recordsRootOf(recordsPath)
	root, open := roots[name]
	if !open {
		return fmt.Errorf("sandbox: %s holds no files, so %s is not found; way forward: list the files with no path, then name one", name, recordsPath)
	}
	notRegular := fmt.Errorf("sandbox: %s is no regular file; way forward: list the files with no path, then name one", recordsPath)
	// Checked before the open too, since opening a FIFO waits for a writer.
	if info, err := root.Stat(rest); err == nil && !info.Mode().IsRegular() {
		return notRegular
	}
	file, err := root.Open(rest)
	if err != nil {
		return fmt.Errorf("sandbox: open %s: %w; way forward: list the files with no path, then name one", recordsPath, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("sandbox: read %s: %w; way forward: re-run", recordsPath, err)
	}
	if !info.Mode().IsRegular() {
		return notRegular
	}
	if _, err := io.Copy(w, file); err != nil {
		return fmt.Errorf("sandbox: read %s: %w; way forward: re-run", recordsPath, err)
	}
	return nil
}
