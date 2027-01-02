// reencode.go declares the "reencode" subcommand, which converts one file of the worktree to UTF-8 without loss.

package quarrycli

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/heddleengine"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/reencode"
	"github.com/Knatte18/loomyard/internal/vscode"
)

// reencodeFromFlag names the flag that takes the file's present encoding.
const reencodeFromFlag = "from"

// gitEntryName is the name of git's own directory, or of the file that stands for it in a linked worktree.
const gitEntryName = ".git"

// newReencodeCmd returns the "reencode" subcommand.
// It calls root, scratchLink and location when the command runs.
// They give the resolved repository root, the path of its scratch link and the location, which is nil outside a hub.
func newReencodeCmd(root, scratchLink func() string, location func() *lymcwd.Location) *cobra.Command {
	var from string
	cmd := &cobra.Command{
		Use:         "reencode <file> --from <encoding>",
		Short:       "convert a file to UTF-8 from the encoding you name, without loss",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `Can be used to edit a file the edit tools refuse for its encoding, without retyping it.

It rewrites one file of the worktree as UTF-8 from its bytes: never write it
again from what you read.

file is a repository-relative path of any kind of text file, also one under the
worktree's .scratch link. Name that one from the repository root too:
sub/.scratch/x.md when the worktree is anchored at sub. --from names the
encoding the file is in now, by a name IANA registers, such as iso-8859-1,
windows-1252, shift_jis, utf-16le or utf-16be. Nothing guesses it: find out what
the file is in first, and read the result afterwards, since a wrong single-byte
encoding or byte order can convert without an error.

Nothing but the encoding changes: line endings, a byte order mark and the file's
permissions stay. The answer's changed is false when the bytes are the same in
both encodings. A second hard-linked name of the file keeps the old bytes.

The file is left as it was, and the call refused, when
  - a byte does not decode in that encoding, or the result does not encode back
    to the same bytes
  - it holds UTF-8 text already, as after an earlier conversion; an all-ASCII
    file converts from UTF-16 only when most of its characters are not NUL and
    have a high byte that is NUL or a control byte other than tab, LF and CR,
    as in English, Russian or Thai text, so mostly Chinese or Devanagari text
    is refused. No all-ASCII file converts from EBCDIC, and none that the
    encoding reads as other ASCII text, as hz-gb-2312 reads ~~
  - --from is utf-16, which names no byte order: give utf-16le or utf-16be
  - it lies outside the worktree and its .scratch, or is one git or lym keeps

Example:
  lym quarry reencode docs/history.md --from windows-1252`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			changed, err := reencodeFile(root(), scratchLink(), location(), args[0], from)
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, fmt.Sprintf("%s: %v", args[0], err)))
				return nil
			}
			output.Ok(out, map[string]any{"file": args[0], "from": from, "changed": changed})
			return nil
		},
	}
	cmd.Flags().StringVar(&from, reencodeFromFlag, "", "encoding the file is in now, by its IANA name")
	_ = cmd.MarkFlagRequired(reencodeFromFlag)
	return cmd
}

// reencodeFile rewrites file, an absolute path or one from repoRoot, from the encoding named from to UTF-8.
// It reports whether the file's bytes changed.
// The file lies under repoRoot or under the target of the link at scratchLink.
// location is the hub worktree at repoRoot, or nil outside a hub.
func reencodeFile(repoRoot, scratchLink string, location *lymcwd.Location, file, from string) (bool, error) {
	dir, name, err := writableFileOf(repoRoot, scratchLink, location, file)
	if err != nil {
		return false, err
	}

	confined, err := os.OpenRoot(dir)
	if err != nil {
		return false, err
	}
	defer confined.Close()

	content, err := confined.ReadFile(name)
	if err != nil {
		return false, err
	}
	converted, err := reencode.ToUTF8(content, from)
	if err != nil {
		return false, err
	}
	if bytes.Equal(converted, content) {
		return false, nil
	}
	return true, replaceFile(confined, name, converted)
}

// writableFileOf returns the one of repoRoot and scratchLink that holds file, and file's link-free path inside it.
// It refuses a file neither holds, and one git or lym keeps.
// file is absolute or a path from repoRoot, and need not exist.
// location is the hub worktree at repoRoot, or nil outside a hub.
func writableFileOf(repoRoot, scratchLink string, location *lymcwd.Location, file string) (dir, name string, err error) {
	dir, name, err = confiningDirOf(repoRoot, scratchLink, file)
	if err != nil {
		return "", "", err
	}
	if err := checkNotGitOwned(name); err != nil {
		return "", "", err
	}
	if dir == repoRoot {
		if err := checkUnmanaged(location, name); err != nil {
			return "", "", err
		}
	}
	return dir, name, nil
}

// linkFreePath returns the absolute path with every link of its existing part followed.
// A path that is or passes through a link to a missing file or directory is an error.
func linkFreePath(path string) (string, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if !errors.Is(err, fs.ErrNotExist) || filepath.Dir(path) == path {
		return resolved, err
	}
	if info, lstatErr := os.Lstat(path); lstatErr == nil && info.Mode()&fs.ModeSymlink != 0 {
		return "", fmt.Errorf("%s is a link to a missing file or directory; give a path without that link", path)
	}
	parent, err := linkFreePath(filepath.Dir(path))
	if err != nil {
		return "", err
	}
	return filepath.Join(parent, filepath.Base(path)), nil
}

// confiningDirOf returns the one of repoRoot and scratchLink that holds file, and file's link-free path inside it.
// Where file lies is judged with every link followed.
// file is absolute or a path from repoRoot, and need not exist.
// A file in neither is refused, and scratchLink need not exist.
func confiningDirOf(repoRoot, scratchLink, file string) (dir, name string, err error) {
	if !filepath.IsAbs(file) {
		file = filepath.Join(repoRoot, file)
	}
	resolved, err := linkFreePath(file)
	if err != nil {
		return "", "", err
	}

	for _, dir := range []string{repoRoot, scratchLink} {
		target, err := filepath.EvalSymlinks(dir)
		if dir == scratchLink && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", "", err
		}
		name, err := filepath.Rel(target, resolved)
		if err != nil {
			return "", "", err
		}
		if filepath.IsLocal(name) {
			return dir, name, nil
		}
	}
	return "", "", fmt.Errorf("it lies outside the worktree %s; only a file of your own worktree, or under its %s, is rewritten",
		repoRoot, filepath.Base(scratchLink))
}

// checkNotGitOwned returns an error when name, a link-free path, is a file git keeps.
func checkNotGitOwned(name string) error {
	if slices.Contains(strings.Split(filepath.ToSlash(name), "/"), gitEntryName) {
		return fmt.Errorf("it lies in git's own %s, which only git writes", gitEntryName)
	}
	return nil
}

// checkUnmanaged returns an error when name, a link-free path from the worktree's root, is a file lym keeps.
// location is the hub worktree the path lies in, or nil outside a hub.
func checkUnmanaged(location *lymcwd.Location, name string) error {
	anchorRel := "."
	if location != nil {
		if location.WorktreeName == lymcwd.BoltDirName || lymcwd.IsRecordsSibling(location.HubPath, location.WorktreeName) {
			return fmt.Errorf("the worktree %s holds lym's own records, which only lym writes", location.WorktreePath())
		}
		anchorRel = location.AnchorRel
	}

	fromAnchor, err := filepath.Rel(anchorRel, name)
	if err != nil {
		return err
	}
	fromAnchor = filepath.ToSlash(fromAnchor)
	for _, managed := range managedPaths() {
		if fromAnchor == managed || strings.HasPrefix(fromAnchor, managed+"/") {
			return fmt.Errorf("lym keeps %s, and only lym writes it", managed)
		}
	}
	return nil
}

// managedPaths returns the slash-separated paths from a worktree's anchor of the files and directories lym keeps there.
func managedPaths() []string {
	paths := append(fabriclayout.StructuralCommittedDirs(), fabriclayout.StructuralNeverCommittedDirs()...)
	for _, target := range heddleengine.TargetNames() {
		paths = append(paths, heddleengine.TargetFiles(target)...)
	}
	return append(paths,
		vscode.ConfigDirName+"/"+vscode.SettingsFileName,
		vscode.ConfigDirName+"/"+vscode.TasksFileName)
}
