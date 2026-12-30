// projectindex.go tells which projects compile a C# file, from the place of the project files and their `Compile` items.

package dotnetimpact

import (
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

const (
	csharpProjectExtension = ".csproj"
	// sharedItemsExtension is the extension of a file whose items a project takes by importing it.
	sharedItemsExtension = ".projitems"
)

// otherLanguageExtensions are the extensions of the .NET projects whose source files are not read.
var otherLanguageExtensions = []string{".fsproj", ".vbproj"}

// ownDirectory matches the MSBuild property for the directory of the file it stands in, at the start of a path.
var ownDirectory = regexp.MustCompile(`(?i)^\$\(MSBuildThisFileDirectory\)/*`)

// projectDirectory matches the MSBuild property for the directory of the project that is built, at the start of a path.
// Its value ends in no slash, so a path goes on with one.
var projectDirectory = regexp.MustCompile(`(?i)^\$\(MSBuildProjectDirectory\)[/\\]+`)

// untoldCharacters are the characters of a path that MSBuild may read as other than themselves, and that of a drive.
const untoldCharacters = "$@%:"

// projectTexts maps the path of every project and shared items file of a tree, relative to its top, to the file's text.
type projectTexts map[string][]byte

// csharp returns the paths of the `.csproj` files, in path order.
func (t projectTexts) csharp() []string {
	return slices.DeleteFunc(sortedKeys(t), func(file string) bool { return path.Ext(file) != csharpProjectExtension })
}

// projectIndex answers which `.csproj` files compile a C# file.
type projectIndex struct {
	byDir map[string][]string
	// named maps the lower-case path of a file to the projects whose `Compile` items name it.
	named map[string][]string
	globs []compileGlob
	// unresolved says which `Compile` item names files that cannot be told, and is empty when there is none.
	unresolved string
}

// compileGlob is a `Compile` item of a project whose path holds wildcards.
type compileGlob struct {
	project string
	files   *regexp.Regexp
}

// newProjectIndex returns the index of the `.csproj` files of texts.
func newProjectIndex(texts projectTexts) projectIndex {
	index := projectIndex{byDir: map[string][]string{}, named: map[string][]string{}}
	for _, project := range texts.csharp() {
		dir := path.Dir(project)
		index.byDir[dir] = append(index.byDir[dir], project)
		index.addCompiled(project, project, texts, map[string]bool{})
	}
	return index
}

// addCompiled adds the `Compile` items that file gives project: the project file itself or shared items it imports.
// visited holds the files already added for the project.
func (index *projectIndex) addCompiled(project, file string, texts projectTexts, visited map[string]bool) {
	if visited[file] {
		return
	}
	visited[file] = true
	for _, include := range includedItems(texts[file], "Compile") {
		extension := path.Ext(include)
		if extension != "" && !strings.EqualFold(extension, ".cs") && !strings.ContainsAny(extension, "*?)") {
			continue
		}
		item, ok := resolveItem(project, file, include)
		switch {
		case !ok || strings.HasPrefix(item, "../"):
			index.markUnresolved(file, include)
		case strings.ContainsAny(item, "*?"):
			index.globs = append(index.globs, compileGlob{project: project, files: globExpression(item)})
		default:
			index.named[strings.ToLower(item)] = append(index.named[strings.ToLower(item)], project)
		}
	}
	for _, imported := range attributeValues(texts[file], "Import", "Project") {
		if !strings.EqualFold(path.Ext(imported), sharedItemsExtension) {
			continue
		}
		base := file
		if projectDirectory.MatchString(imported) {
			base = project
		}
		item, ok := resolveItem(base, file, imported)
		if _, known := texts[item]; !ok || !known {
			index.markUnresolved(file, imported)
			continue
		}
		index.addCompiled(project, item, texts, visited)
	}
}

// markUnresolved records that file takes source files through item, a path that cannot be resolved in the tree.
func (index *projectIndex) markUnresolved(file, item string) {
	if index.unresolved == "" {
		index.unresolved = fmt.Sprintf("%s compiles %s, whose files cannot be told", file, item)
	}
}

// resolveItem returns the slash path, relative to the top of the tree, that include names.
// include stands in file.
// A relative path starts from the folder of base, unless it opens with the property for the folder of file.
// So does one that opens with the property for the folder of the project, which base then is.
// Both paths are relative to the top.
// ok is false for an absolute path and for one that holds a property, an item list or a parent step after a wildcard.
func resolveItem(base, file, include string) (item string, ok bool) {
	include = strings.ReplaceAll(projectDirectory.ReplaceAllString(include, ""), `\`, "/")
	from := path.Dir(base)
	if own := ownDirectory.FindString(include); own != "" {
		include, from = include[len(own):], path.Dir(file)
	}
	if strings.HasPrefix(include, "/") || strings.ContainsAny(include, untoldCharacters) || strings.Contains(include, "*/../") {
		return "", false
	}
	return path.Join(from, include), true
}

// globExpression returns the expression that matches the paths an MSBuild wildcard path names, without regard to case.
func globExpression(glob string) *regexp.Regexp {
	var expression strings.Builder
	for rest := glob; rest != ""; {
		switch {
		case strings.HasPrefix(rest, "**/"):
			expression.WriteString("(?:.*/)?")
			rest = rest[len("**/"):]
		case strings.HasPrefix(rest, "**"):
			expression.WriteString(".*")
			rest = rest[len("**"):]
		case rest[0] == '*':
			expression.WriteString("[^/]*")
			rest = rest[1:]
		case rest[0] == '?':
			expression.WriteString("[^/]")
			rest = rest[1:]
		default:
			end := strings.IndexAny(rest, "*?")
			if end < 0 {
				end = len(rest)
			}
			expression.WriteString(regexp.QuoteMeta(rest[:end]))
			rest = rest[end:]
		}
	}
	return regexp.MustCompile("(?i)^" + expression.String() + "$")
}

// nearestDir returns the nearest ancestor directory of file, up to the top of the tree, that holds a `.csproj`.
// It returns the empty string when none does.
func (index projectIndex) nearestDir(file string) string {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		if len(index.byDir[dir]) > 0 {
			return dir
		}
		if dir == "." || dir == "/" {
			return ""
		}
	}
}

// nearest returns the `.csproj` paths of the nearest ancestor directory of file that holds one.
func (index projectIndex) nearest(file string) []string {
	dir := index.nearestDir(file)
	if dir == "" {
		return nil
	}
	return index.byDir[dir]
}

// owners returns the projects that compile file: those nearest above it, then every other whose `Compile` items take it.
func (index projectIndex) owners(file string) []string {
	owners := slices.Clone(index.nearest(file))
	add := func(project string) {
		if !slices.Contains(owners, project) {
			owners = append(owners, project)
		}
	}
	for _, project := range index.named[strings.ToLower(file)] {
		add(project)
	}
	for _, glob := range index.globs {
		if glob.files.MatchString(file) {
			add(glob.project)
		}
	}
	return owners
}
