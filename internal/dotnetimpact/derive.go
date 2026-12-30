// derive.go declares the package's entry points over a tree on disk, such as DeriveDiff, and the tree scan they share.

package dotnetimpact

import (
	"cmp"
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

// featureExtension is the extension of a Gherkin file, whose scenarios are tests that run step definitions.
const featureExtension = ".feature"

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

	changes := seeds{}
	for _, file := range files {
		reason, err := changes.at(file).addEitherVersion(ctx, worktree, dir, resolved, file)
		if err != nil {
			return readFallback(ctx, err)
		}
		if reason != "" {
			return wholeScope(reason), nil
		}
	}
	return scanAndNarrow(worktree, dir, changes), nil
}

// DeriveCards derives the Scope of the card targets in targets, whose names are C# type names.
// dir is the tier's directory, relative to worktree.
// inert reports whether a worktree-relative path is inert;
// a target whose file is inert is dropped.
// worktree need not be a repository;
// a target list that is empty, or whose targets are all dropped as inert, is the empty scope.
// A fallback is the Whole Scope with its reason and is no error;
// the one error is a cancelled context.
func DeriveCards(ctx context.Context, worktree, dir string, targets []planparser.Seed, inert func(rel string) bool) (Scope, error) {
	dir = path.Clean(filepath.ToSlash(dir))
	if err := ctx.Err(); err != nil {
		return Scope{}, err
	}
	changes := seeds{}
	for _, target := range targets {
		if target.File == "" && len(target.Names) == 0 {
			return wholeScope(fmt.Sprintf("%s names neither a file nor a type", target.Ref)), nil
		}
		if target.File != "" && inert(target.File) {
			continue
		}
		s := changes.at(cmp.Or(target.File, target.Ref))
		if target.File != "" {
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
	if len(changes) == 0 {
		return Scope{}, nil
	}
	return scanAndNarrow(worktree, dir, changes), nil
}

// TestProjects returns the `.csproj` files under dir whose project holds a non-abstract test class, in path order.
// dir is relative to worktree, and the paths are relative to dir.
// A test class counts for the `.csproj` in the nearest directory above it that holds one.
// When that directory holds several, the class counts for none of them.
// It also counts for every project elsewhere whose `Compile` items take its file.
func TestProjects(worktree, dir string) ([]string, error) {
	tree, err := readTree(filepath.Join(worktree, filepath.FromSlash(dir)))
	if err != nil {
		return nil, err
	}
	sources, index := parseSources(tree.sources), newProjectIndex(tree.projects)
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

// IsReferenced reports whether a project that from accepts references project, directly or through others.
// project and the paths from gets are slash paths relative to root.
// A reference whose path holds a property that is not known counts for each project whose path ends as it does.
// Its ending is what follows its last property.
// One with no such ending counts as one to every project.
func IsReferenced(root, project string, from func(project string) bool) (bool, error) {
	tree, err := readTree(root)
	if err != nil {
		return false, err
	}
	references := tree.projects.directReferences(projectsEndingAs)
	return slices.ContainsFunc(tree.projects.projects(), func(candidate string) bool {
		return from(candidate) && referencesAny(candidate, references, map[string]bool{project: true}, map[string]bool{})
	}), nil
}

// scanAndNarrow returns the Scope that changes select in the tier's tree at dir, relative to worktree.
// A tree that cannot be read gives the Whole Scope naming the failure.
func scanAndNarrow(worktree, dir string, changes seeds) Scope {
	tree, err := readTree(filepath.Join(worktree, filepath.FromSlash(dir)))
	if err != nil {
		return wholeScope(fmt.Sprintf("scan failed: %v", err))
	}
	if project := tree.projects.projectReferencingOutside(); project != "" {
		return wholeScope(fmt.Sprintf("%s references a project outside %s", project, dir))
	}
	return narrow(parseSources(tree.sources), tree.projects, tree.features, changes)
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

// addEitherVersion adds the changed C# file, a worktree-relative path inside the tier's dir, to s.
// It adds what the version at base and the one in the working tree declare, so a renamed or deleted name counts.
// An attribute class counts under its short name too.
// A version with top-level statements declares `Program` too, and a missing version declares nothing.
// reason is non-empty, and err is nil, when neither version declares a type or an extension member.
func (s seed) addEitherVersion(ctx context.Context, worktree, dir, base, file string) (reason string, err error) {
	rel, _ := relativeToDir(dir, file)
	s.Files[rel] = true
	declaresNothing := true
	add := func(data []byte) {
		source := parseSource(file, data)
		for _, name := range source.linkedNames() {
			s.Types[name] = true
		}
		for _, name := range source.Served {
			s.Served[name] = true
		}
		if source.Binding {
			s.Bindings[rel] = true
		}
		if source.Initializer {
			s.Initializers[rel] = true
		}
		s.Declared[rel] = append(s.Declared[rel], source.Types...)
		declaresNothing = declaresNothing && source.declaresNothing()
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	listed, err := gitexec.Run([]string{"ls-tree", "--name-only", "-z", base, "--", file}, worktree)
	if err != nil {
		return "", err
	}
	if listed != "" {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		content, err := gitexec.Run([]string{"show", base + ":" + file}, worktree)
		if err != nil {
			return "", err
		}
		add([]byte(content))
	}
	data, readErr := os.ReadFile(filepath.Join(worktree, filepath.FromSlash(file)))
	switch {
	case readErr == nil:
		add(data)
	case !os.IsNotExist(readErr):
		return "", readErr
	}
	if declaresNothing {
		return noTypeReason(file), nil
	}
	return "", nil
}

// treeFiles are the files of a tree that a derivation reads, by their slash paths relative to its top.
type treeFiles struct {
	// sources holds the text of every `.cs` and `.razor` file.
	sources map[string][]byte
	// projects holds the text of the .NET project files and the shared items files.
	projects projectTexts
	// features are the paths of the `.feature` files, in path order.
	features []string
}

// readTree returns the files under dir.
// It skips build output, git, scratch and record directories below dir, and a link to a file that does not exist.
func readTree(dir string) (treeFiles, error) {
	tree := treeFiles{sources: map[string][]byte{}, projects: projectTexts{}}
	err := filepath.WalkDir(dir, func(p string, entry fs.DirEntry, walkErr error) error {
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
		into := tree.sources
		switch {
		case extension == featureExtension:
			tree.features = append(tree.features, rel)
			return nil
		case extension == ".cs", extension == razorExtension:
		case extension == csharpProjectExtension, extension == sharedItemsExtension, slices.Contains(otherLanguageExtensions, extension):
			into = tree.projects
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
	return tree, err
}
