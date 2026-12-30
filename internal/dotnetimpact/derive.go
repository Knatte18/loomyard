// derive.go declares the package's entry points DeriveDiff, DeriveCards and TestProjects, and the tree scan they share.

package dotnetimpact

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/planparser"
)

// skippedDirs are the directory names the tree scan never enters.
var skippedDirs = []string{"bin", "obj", ".scratch", ".git", "_lym", ".lym"}

// DeriveDiff derives the Scope of the diff between base and the working tree in worktree.
// dir is the tier's directory, relative to worktree.
// inert reports whether a worktree-relative path is inert;
// an inert path is dropped.
// A fallback is the Whole Scope with its reason and is no error;
// the one error is a cancelled context.
func DeriveDiff(ctx context.Context, worktree, dir, base string, inert func(rel string) bool) (Scope, error) {
	dir = path.Clean(filepath.ToSlash(dir))
	diff, fallback, err := impactset.DiffFrom(ctx, worktree, base)
	if err != nil {
		return Scope{}, err
	}
	if fallback != "" {
		return wholeScope(fallback), nil
	}
	resolved, changed := diff.Base, diff.Changed

	var files []string
	for _, changedPath := range changed {
		if inert(changedPath) {
			continue
		}
		if !strings.HasSuffix(changedPath, ".cs") {
			return wholeScope(fmt.Sprintf("%s is neither inert nor a .cs file", changedPath)), nil
		}
		if _, inside := relativeToDir(dir, changedPath); !inside {
			return wholeScope(fmt.Sprintf("%s lies outside %s", changedPath, dir)), nil
		}
		files = append(files, changedPath)
	}
	if len(files) == 0 {
		return Scope{}, nil
	}
	slices.Sort(files)
	files = slices.Compact(files)

	s := seed{Files: map[string]bool{}, Types: map[string]bool{}}
	for _, file := range files {
		rel, _ := relativeToDir(dir, file)
		s.Files[rel] = true
		declared, reason, err := declaredInEitherVersion(ctx, worktree, resolved, file)
		if err != nil {
			return readFallback(ctx, err)
		}
		if reason != "" {
			return wholeScope(reason), nil
		}
		for _, name := range declared {
			s.Types[name] = true
		}
	}
	return scanAndNarrow(worktree, dir, s), nil
}

// DeriveCards derives the Scope of the card targets in seeds, whose names are C# type names.
// dir is the tier's directory, relative to worktree.
// inert reports whether a worktree-relative path is inert;
// a seed whose file is inert is dropped.
// worktree need not be a repository;
// a seed list that is empty, or whose seeds are all dropped as inert, is the empty scope.
// A fallback is the Whole Scope with its reason and is no error;
// the one error is a cancelled context.
func DeriveCards(ctx context.Context, worktree, dir string, seeds []planparser.Seed, inert func(rel string) bool) (Scope, error) {
	dir = path.Clean(filepath.ToSlash(dir))
	if err := ctx.Err(); err != nil {
		return Scope{}, err
	}
	s := seed{Files: map[string]bool{}, Types: map[string]bool{}}
	for _, target := range seeds {
		if target.File == "" && len(target.Names) == 0 {
			return wholeScope(fmt.Sprintf("%s names neither a file nor a type", target.Ref)), nil
		}
		if target.File != "" {
			if inert(target.File) {
				continue
			}
			if !strings.HasSuffix(target.File, ".cs") {
				return wholeScope(fmt.Sprintf("%s is neither inert nor a .cs file", target.File)), nil
			}
			rel, inside := relativeToDir(dir, target.File)
			if !inside {
				return wholeScope(fmt.Sprintf("%s lies outside %s", target.File, dir)), nil
			}
			data, err := os.ReadFile(filepath.Join(worktree, filepath.FromSlash(target.File)))
			switch {
			case err == nil:
				if parseSource(target.File, data).declaresNothing() {
					return wholeScope(noTypeReason(target.File)), nil
				}
				s.Files[rel] = true
			case !os.IsNotExist(err):
				return readFallback(ctx, err)
			case len(target.Names) == 0:
				return wholeScope(fmt.Sprintf("%s is absent from the working tree and names no type", target.File)), nil
			default:
				// The file's place still says which projects held it.
				s.Files[rel] = true
			}
		}
		for _, name := range target.Names {
			s.Types[name] = true
			if short, ok := attributeShortName(name); ok {
				s.Types[short] = true
			}
		}
	}
	if len(s.Files) == 0 && len(s.Types) == 0 {
		return Scope{}, nil
	}
	return scanAndNarrow(worktree, dir, s), nil
}

// TestProjects returns the `.csproj` files under dir whose project holds a non-abstract test class, in path order.
// dir is relative to worktree, and the paths are relative to dir.
// A test class counts for the `.csproj` in the nearest directory above it that holds one.
// When that directory holds several, the class counts for none of them.
// It also counts for every project elsewhere whose `Compile` items take its file.
func TestProjects(worktree, dir string) ([]string, error) {
	files, projects, err := readTree(filepath.Join(worktree, filepath.FromSlash(dir)))
	if err != nil {
		return nil, err
	}
	sources, index := parseSources(files), newProjectIndex(projects)
	classes, byName := indexClasses(sources)
	holding := map[string]bool{}
	for _, ref := range classes {
		if ref.decl.Abstract || !isTestClass(ref.decl, byName, map[string]bool{}) {
			continue
		}
		file := sources[ref.file].Rel
		owners := index.owners(file)
		if nearest := index.nearest(file); len(nearest) > 1 {
			owners = owners[len(nearest):]
		}
		for _, project := range owners {
			holding[project] = true
		}
	}
	return sortedKeys(holding), nil
}

// scanAndNarrow returns the Scope that s selects in the tier's tree at dir, relative to worktree.
// A tree that cannot be read gives the Whole Scope naming the failure.
func scanAndNarrow(worktree, dir string, s seed) Scope {
	files, projects, err := readTree(filepath.Join(worktree, filepath.FromSlash(dir)))
	if err != nil {
		return wholeScope(fmt.Sprintf("scan failed: %v", err))
	}
	return narrow(parseSources(files), projects, s)
}

// readFallback turns a failed git or source read into the Whole Scope naming the failure,
// and it returns the context's error instead when the context is cancelled.
func readFallback(ctx context.Context, err error) (Scope, error) {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return Scope{}, ctxErr
	}
	return wholeScope(fmt.Sprintf("read failed: %v", err)), nil
}

// relativeToDir returns the path relative to the tier's dir, and whether the path lies inside it.
func relativeToDir(dir, rel string) (string, bool) {
	if dir == "." {
		return rel, true
	}
	return strings.CutPrefix(rel, dir+"/")
}

// declaredInEitherVersion returns the names of the types and extension members the C# file declares.
// It reads the base version and the working tree, so the names include a renamed or deleted one.
// An attribute class counts under its short name too.
// A version with top-level statements declares `Program` too, and a missing version declares none.
// reason is non-empty, and err is nil, when neither version declares a type or an extension member.
func declaredInEitherVersion(ctx context.Context, worktree, base, file string) (names []string, reason string, err error) {
	declaresNothing := true
	add := func(data []byte) {
		source := parseSource(file, data)
		names = append(names, source.declaredNames()...)
		declaresNothing = declaresNothing && source.declaresNothing()
	}
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	listed, err := gitexec.Run([]string{"ls-tree", "--name-only", "-z", base, "--", file}, worktree)
	if err != nil {
		return nil, "", err
	}
	if listed != "" {
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		content, err := gitexec.Run([]string{"show", base + ":" + file}, worktree)
		if err != nil {
			return nil, "", err
		}
		add([]byte(content))
	}
	data, readErr := os.ReadFile(filepath.Join(worktree, filepath.FromSlash(file)))
	switch {
	case readErr == nil:
		add(data)
	case !os.IsNotExist(readErr):
		return nil, "", readErr
	}
	if declaresNothing {
		return nil, noTypeReason(file), nil
	}
	return names, "", nil
}

// readTree returns the text of every `.cs` and `.razor` file under dir by its slash path relative to dir.
// projects holds the .NET project files and the shared items files the same way.
// It skips build output, git, scratch and record directories below dir, and a link to a file that does not exist.
func readTree(dir string) (files map[string][]byte, projects projectTexts, err error) {
	files, projects = map[string][]byte{}, projectTexts{}
	err = filepath.WalkDir(dir, func(p string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			if p != dir && slices.Contains(skippedDirs, entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		extension := path.Ext(rel)
		into := files
		switch {
		case extension == ".cs", extension == razorExtension:
		case extension == csharpProjectExtension, extension == sharedItemsExtension, slices.Contains(otherLanguageExtensions, extension):
			into = projects
		default:
			return nil
		}
		data, err := os.ReadFile(p)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		into[rel] = data
		return nil
	})
	return files, projects, err
}
