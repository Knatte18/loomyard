// move.go declares the "move" subcommand, which moves a declaration or a span of lines byte for byte,
// to another file or within one, without retyping it.

package quarrycli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Knatte18/quarry/quarry"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/linemove"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/output"
	"github.com/Knatte18/loomyard/internal/planglyph"
)

// moveLineSeparator parts a file path from the line or line span after it in a move's source and destination.
const moveLineSeparator = ":"

// moveSpanSeparator parts the first line of a source span from its last.
const moveSpanSeparator = "-"

// replaceTemporarySuffix names the sibling a file's new content is written to before it is renamed onto the file.
const replaceTemporarySuffix = ".lymquarry-tmp"

// newMoveCmd returns the "move" subcommand.
// It calls root, scratchLink and location when the command runs.
// They give the resolved repository root, the path of its scratch link and the location, which is nil outside a hub.
func newMoveCmd(root, scratchLink func() string, location func() *lymcwd.Location) *cobra.Command {
	return &cobra.Command{
		Use:         "move <source> <destination>",
		Short:       "move a declaration or a span of lines to another file, or within one, without retyping it",
		Annotations: map[string]string{clihelp.AudienceAnnotation: clihelp.AudienceRole},
		Long: `Can be used to restructure files without retyping a block, which can change it by mistake.

It cuts the lines source names and inserts them, byte for byte, where
destination names, in another file or the same one.

source is path:start-end, a repository-relative file and a 1-based inclusive line
span, or a glyph naming one declaration, from its doc comment to its end as
lym quarry resolve reports. A glyph for a grouped member, a name of a multi-name
declaration, a parameter in a type's header or a declaration whose lines hold
other code is refused: use path:start-end. So is
a Python declaration that does not fit the destination at its indentation, or
that is all its block holds, and an enum member with no comma after it, or going
after one that has none.

destination is a repository-relative path, where the block goes after the last
line and which is created when missing, or path:line, where the block goes before
that line. A destination in the source's own file moves the block within it, with
line counted in the file as it stands before the move.

Either file may lie under the worktree's .scratch link. Name it from the repository root too: sub/.scratch/x.go when
the worktree is anchored at sub. Name a source there by path:start-end: a glyph
works for a Go package in a directory below .scratch, but not in .scratch itself.

A blank line sets the block off from each new neighbour, unless the two were
lines of one comment before the move. Comments are known only in languages with
glyphs, except a block comment that opens after code holding a quote. The gap
the block leaves closes to at most one blank line. Package clauses, imports and
file headers stay as they are: fix them with an edit afterwards. Both files are
left unchanged when the move is refused, as it is when git or lym keeps either
file.

Examples:
  lym quarry move internal/planglyph#Validate internal/planglyph/validate.go
  lym quarry move internal/planglyph/repo.go:40-72 internal/planglyph/open.go:12`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			out := cmd.OutOrStdout()

			fields, err := moveLines(root(), scratchLink(), location(), args[0], args[1])
			if err != nil {
				clihelp.SetExit(cmd.Context(), output.Err(out, err.Error()))
				return nil
			}
			output.Ok(out, fields)
			return nil
		},
	}
}

// moveLines moves the lines source names to destination and returns the answer's fields.
// Each lies under the repository at repoRoot or under the link at scratchLink, and neither is a file git or lym keeps.
// location is the hub worktree at repoRoot, or nil outside a hub.
func moveLines(repoRoot, scratchLink string, location *lymcwd.Location, source, destination string) (map[string]any, error) {
	sourceFile, span, symbol, err := moveSourceOf(repoRoot, source)
	if err != nil {
		return nil, err
	}
	destinationFile, at, err := moveDestinationOf(destination)
	if err != nil {
		return nil, err
	}
	// Making the path relative drops a trailing separator or dot, which would turn a directory into a file of that name.
	if destinationFile != "" && (os.IsPathSeparator(destinationFile[len(destinationFile)-1]) || filepath.Base(destinationFile) == ".") {
		return nil, fmt.Errorf("%s names a directory; give the path of a file", destination)
	}
	destinationFile, err = repositoryPath(repoRoot, destinationFile)
	if err != nil {
		return nil, err
	}

	sourceDir, sourceName, err := openConfiningDir(repoRoot, scratchLink, sourceFile)
	if err != nil {
		return nil, err
	}
	defer sourceDir.Close()

	// A file error inside sourceDir or destinationDir names a path relative to it,
	// so the source and the destination are named by their paths from repoRoot.
	sourceError := func(err error) error {
		return fmt.Errorf("source %s: %w", sourceFile, err)
	}
	destinationError := func(err error) error {
		return fmt.Errorf("destination %s: %w", destinationFile, err)
	}

	sourceContent, err := sourceDir.ReadFile(sourceName)
	if err != nil {
		return nil, sourceError(err)
	}

	if symbol != nil {
		if err := checkStandalone(repoRoot, source, *symbol, sourceContent); err != nil {
			return nil, err
		}
	}

	destinationDir, destinationName, err := openConfiningDir(repoRoot, scratchLink, destinationFile)
	if err != nil {
		return nil, err
	}
	defer destinationDir.Close()

	same, err := sameFile(sourceDir, sourceName, destinationDir, destinationName)
	if err != nil {
		return nil, destinationError(err)
	}
	if _, _, err := writableFileOf(repoRoot, scratchLink, location, sourceFile); err != nil {
		return nil, sourceError(err)
	}
	if _, _, err := writableFileOf(repoRoot, scratchLink, location, destinationFile); err != nil {
		return nil, destinationError(err)
	}
	checkMove := func(destinationContent []byte) error {
		if symbol == nil {
			return nil
		}
		move := planglyph.DeclarationMove{Symbol: *symbol, Source: sourceContent, Destination: destinationContent, Within: same, At: at}
		if err := planglyph.CheckMove(move); err != nil {
			return fmt.Errorf("%s: %w", source, err)
		}
		return nil
	}
	if same {
		oneComment := func(first, last int) bool {
			return planglyph.InOneComment(langtable.Shipped(), sourceFile, sourceContent, first, last)
		}
		moved, err := linemove.Within(sourceContent, span, at, oneComment)
		if err != nil {
			return nil, err
		}
		if err := checkMove(sourceContent); err != nil {
			return nil, err
		}
		if err := replaceFile(sourceDir, sourceName, moved); err != nil {
			return nil, sourceError(err)
		}
		// A second hard-linked name still holds the old file after the rename, so it is replaced too.
		same, err = sameFile(sourceDir, sourceName, destinationDir, destinationName)
		if err != nil {
			return nil, destinationError(err)
		}
		if !same {
			if err := replaceFile(destinationDir, destinationName, moved); err != nil {
				return nil, destinationError(err)
			}
		}
		return moveAnswer(sourceFile, span, destinationFile, at), nil
	}

	destinationContent, err := destinationDir.ReadFile(destinationName)
	if err != nil && !(errors.Is(err, fs.ErrNotExist) && at == linemove.Append) {
		return nil, destinationError(err)
	}

	newSource, newDestination, err := linemove.Between(sourceContent, span, destinationContent, at)
	if err != nil {
		return nil, err
	}
	if err := checkMove(destinationContent); err != nil {
		return nil, err
	}
	if err := destinationDir.MkdirAll(filepath.Dir(destinationName), 0o755); err != nil {
		return nil, destinationError(err)
	}
	// The destination is written first: a failed source write then leaves the block in both files, never in neither.
	if err := replaceFile(destinationDir, destinationName, newDestination); err != nil {
		return nil, destinationError(err)
	}
	if err := replaceFile(sourceDir, sourceName, newSource); err != nil {
		return nil, fmt.Errorf("the block was written to %s, but removing it from %s failed: %w", destinationFile, sourceFile, err)
	}
	return moveAnswer(sourceFile, span, destinationFile, at), nil
}

// moveAnswer returns the answer fields naming the moved lines and where they went;
// at is left out for an append.
func moveAnswer(sourceFile string, span linemove.Span, destinationFile string, at int) map[string]any {
	fields := map[string]any{
		"from":  sourceFile,
		"start": span.Start,
		"end":   span.End,
		"to":    destinationFile,
	}
	if at != linemove.Append {
		fields["at"] = at
	}
	return fields
}

// openConfiningDir opens the directory a move's use of file is confined to, and returns it with file's path inside it.
// That is the target of the link at scratchLink for a file at or below the link, and repoRoot for any other file.
// The caller closes the directory.
func openConfiningDir(repoRoot, scratchLink, file string) (*os.Root, string, error) {
	dir, name := repoRoot, file

	inScratch, err := filepath.Rel(scratchLink, filepath.Join(repoRoot, file))
	if err == nil && filepath.IsLocal(inScratch) {
		linked, err := fslink.IsLink(scratchLink)
		if err != nil {
			return nil, "", err
		}
		if linked {
			dir, name = scratchLink, inScratch
		}
	}

	opened, err := os.OpenRoot(dir)
	return opened, name, err
}

// sameFile reports whether source in sourceDir and destination in destinationDir are one file, however each is spelled.
// A destination that does not exist is another file.
func sameFile(sourceDir *os.Root, source string, destinationDir *os.Root, destination string) (bool, error) {
	sourceInfo, err := sourceDir.Stat(source)
	if err != nil {
		return false, err
	}
	destinationInfo, err := destinationDir.Stat(destination)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return os.SameFile(sourceInfo, destinationInfo), nil
}

// replaceFile gives the file name in dir the content, so that a failed write leaves the old content whole.
// An existing file keeps its permissions,
// and a symbolic link stays a link to the rewritten file.
func replaceFile(dir *os.Root, name string, content []byte) error {
	// A rename onto a link would replace the link itself, so the file it names is the target.
	if resolved, err := filepath.EvalSymlinks(filepath.Join(dir.Name(), name)); err == nil {
		root, err := filepath.EvalSymlinks(dir.Name())
		if err != nil {
			return err
		}
		if name, err = filepath.Rel(root, resolved); err != nil {
			return err
		}
	}

	info, statErr := dir.Stat(name)
	if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
		return statErr
	}
	// A rename needs no write permission on the file it replaces, so the permission is asked for here.
	if statErr == nil {
		existing, err := dir.OpenFile(name, os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		if err := existing.Close(); err != nil {
			return err
		}
	}

	temporary := name + replaceTemporarySuffix
	file, err := dir.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(content)
	err = errors.Join(writeErr, file.Close())
	if err == nil && statErr == nil {
		err = dir.Chmod(temporary, info.Mode().Perm())
	}
	if err == nil {
		err = dir.Rename(temporary, name)
	}
	if err != nil {
		return errors.Join(err, dir.Remove(temporary))
	}
	return nil
}

// moveSourceOf returns the file, as a path from repoRoot, and the line span source names.
// A source of the form path:start-end names those lines;
// any other source is a glyph, and it must name exactly one declaration, which is returned too.
func moveSourceOf(repoRoot, source string) (string, linemove.Span, *quarry.Symbol, error) {
	if file, span, ok := parseFileSpan(source); ok {
		relative, err := repositoryPath(repoRoot, file)
		return relative, span, nil, err
	}

	glyph, err := repositoryGlyph(repoRoot, source)
	if err != nil {
		return "", linemove.Span{}, nil, err
	}
	results, err := planglyph.Resolve(repoRoot, []string{glyph})
	if err != nil {
		return "", linemove.Span{}, nil, err
	}
	result := results[0]
	if result.Rejected() {
		return "", linemove.Span{}, nil, fmt.Errorf("%s is neither path:start-end nor a glyph: %s", source, result.Error)
	}
	if result.Status != quarry.StatusFound {
		return "", linemove.Span{}, nil, fmt.Errorf("%s: %s%s; a move takes a glyph naming exactly one declaration, or path:start-end", source, result.Status, unreadFilesNote(result.Incomplete))
	}
	// A found self glyph carries a listing and no symbol.
	if len(result.Symbols) != 1 {
		return "", linemove.Span{}, nil, fmt.Errorf("%s names a directory or file, not one declaration; a move takes a glyph naming exactly one declaration, or path:start-end", source)
	}
	symbol := result.Symbols[0]
	return symbol.File, linemove.Span{Start: symbol.Start, End: symbol.End}, &symbol, nil
}

// checkStandalone returns an error unless symbol's lines, in its file's content, are one whole declaration and no other.
// A grouped member lacks its group's keyword,
// and lines shared with another declaration would take that one along.
func checkStandalone(repoRoot, source string, symbol quarry.Symbol, content []byte) error {
	refusal := fmt.Errorf("%s does not stand alone: it is part of a grouped or multi-name declaration or of a type's header, or shares a line with another; move whole lines by path:start-end", source)

	lines := strings.Split(string(content), "\n")[symbol.Start-1 : symbol.End]
	signature, _, _ := strings.Cut(symbol.Signature, "\n")
	// A grouped member's signature carries the keyword its own lines lack.
	if !strings.Contains(strings.Join(lines, "\n"), strings.TrimSuffix(signature, "\r")) {
		return refusal
	}

	answer, err := planglyph.TOC(repoRoot, symbol.File)
	if err != nil {
		return err
	}
	for _, file := range answer.Files {
		if file.Symbols == nil {
			continue
		}
		for _, other := range *file.Symbols {
			if sharesLines(symbol, other) {
				return refusal
			}
		}
	}
	return nil
}

// sharesLines reports whether other holds a line of moved.
// A member of moved does not count, and nor does an owner that holds moved in its body.
func sharesLines(moved, other quarry.Symbol) bool {
	if other.End < moved.Start || other.Start > moved.End {
		return false
	}
	movedChain := append(slices.Clone(moved.Glyph.Owner), moved.Glyph.Name)
	otherChain := append(slices.Clone(other.Glyph.Owner), other.Glyph.Name)

	inside := other.Start >= moved.Start && other.End <= moved.End
	member := inside && len(otherChain) >= len(movedChain) && slices.Equal(otherChain[:len(movedChain)], movedChain)
	around := other.Start <= moved.Start && other.End >= moved.End && (other.Start < moved.Start || other.End > moved.End)
	inBody := moved.DeclStart >= other.BodyStart
	owner := around && inBody && len(movedChain) > len(otherChain) && slices.Equal(movedChain[:len(otherChain)], otherChain)
	return !member && !owner
}

// parseFileSpan splits source of the form path:start-end into its path and span.
// It reports whether source has that form.
func parseFileSpan(source string) (string, linemove.Span, bool) {
	file, lines, found := cutLast(source, moveLineSeparator)
	if !found || file == "" {
		return "", linemove.Span{}, false
	}
	first, last, found := strings.Cut(lines, moveSpanSeparator)
	if !found {
		return "", linemove.Span{}, false
	}
	start, err := strconv.Atoi(first)
	if err != nil {
		return "", linemove.Span{}, false
	}
	end, err := strconv.Atoi(last)
	if err != nil {
		return "", linemove.Span{}, false
	}
	return file, linemove.Span{Start: start, End: end}, true
}

// moveDestinationOf splits destination into its file and the line the block goes before.
// The line is linemove.Append when destination names none.
func moveDestinationOf(destination string) (string, int, error) {
	file, line, found := cutLast(destination, moveLineSeparator)
	if !found {
		return destination, linemove.Append, nil
	}
	at, err := strconv.Atoi(line)
	// A colon inside the volume name, such as a Windows drive letter's, is followed by a path rather than a line number.
	if err != nil && len(file) < len(filepath.VolumeName(destination)) {
		return destination, linemove.Append, nil
	}
	if err != nil || at < 1 || file == "" {
		return "", 0, fmt.Errorf("%s: a destination line is a number from 1; give path or path:line", destination)
	}
	return file, at, nil
}

// cutLast slices s around the last instance of separator, returning the text before and after it.
// The found result reports whether separator appears in s.
func cutLast(s, separator string) (before, after string, found bool) {
	index := strings.LastIndex(s, separator)
	if index < 0 {
		return s, "", false
	}
	return s[:index], s[index+len(separator):], true
}
