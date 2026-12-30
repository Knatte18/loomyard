// unrestoredproject.go tells a .NET test project that no build of the call reached from one that holds no test.

package gatecli

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// restoredMarker is the file a restore leaves in a project's directory, unless a build setting moves it.
var restoredMarker = filepath.Join("obj", "project.assets.json")

// neverBuiltClause is what the line on a project that was never restored says of it.
const neverBuiltClause = "but the project was never built"

// restoreMovingSettings are the MSBuild properties that move a project's restore output, in lower case.
var restoreMovingSettings = []string{"useartifactsoutput", "artifactspath", "baseintermediateoutputpath", "msbuildprojectextensionspath"}

// targetProject returns the absolute path of the project file that is inv's one target.
// It returns "" for any other targets, for a file that does not exist and for a tier that names no empty invocation.
// dir is the invocation's absolute run directory.
func targetProject(run tierRun, inv invocation, dir string) string {
	if !run.tier.NamesEmptyInvocation() || len(inv.targets) != 1 {
		return ""
	}
	project := resolveRunDir(dir, filepath.FromSlash(inv.targets[0]))
	if !slices.Contains(projectFileExtensions, strings.ToLower(filepath.Ext(project))) || isAbsentHere(project) {
		return ""
	}
	return project
}

// restoredMarkerOf returns the path of the file a restore leaves for the project file at project.
func restoredMarkerOf(project string) string {
	return filepath.Join(filepath.Dir(project), restoredMarker)
}

// isAbsentHere reports whether this machine holds nothing at path.
func isAbsentHere(path string) bool {
	_, err := os.Stat(path)
	return os.IsNotExist(err)
}

// unrestoredProjectLine returns the line of a passing invocation whose missing restore left it with no test.
// Its one target is a project file, or a solution or solution filter file, judged by the test projects it lists.
// It returns "" for any other invocation.
// dir is the invocation's absolute run directory, root the worktree and discovered the invocation's reported test count.
// isAbsent reports whether the machine the invocation ran on lacks the file at a path of the worktree.
// `dotnet test --no-build` of a project without restore output exits 0 in silence.
// A project missing from the solution has none when the build step builds that solution.
// A project whose restore output may be moved is never named.
func unrestoredProjectLine(run tierRun, inv invocation, dir, root string, discovered int, isAbsent func(path string) bool) string {
	if discovered > 0 {
		return ""
	}
	words := slices.Concat(strings.Fields(run.tier.Command), run.args, slices.Collect(maps.Keys(run.tier.Env)))
	neverRestored := func(project string) bool {
		return isAbsent(restoredMarkerOf(project)) && !movesRestoreOutput(project, root, words)
	}
	if project := targetProject(run, inv, dir); project != "" {
		if !neverRestored(project) {
			return ""
		}
		target := inv.targets[0]
		return fmt.Sprintf("gate test: %s ran no test of %s: dotnet test exited 0, %s, since its directory holds no %s, "+
			"as when the solution the build step builds does not list it; "+
			"way forward: run dotnet sln add %s, naming the solution file too when the directory holds several, then re-run the same command",
			tierName(run.number), target, neverBuiltClause, filepath.ToSlash(restoredMarker), target)
	}
	var unbuilt []string
	for _, project := range targetSolutionProjects(run, inv, dir, root) {
		if neverRestored(resolveRunDir(dir, filepath.FromSlash(project))) {
			unbuilt = append(unbuilt, project)
		}
	}
	if len(unbuilt) == 0 {
		return ""
	}
	return fmt.Sprintf("gate test: %s ran no test of %s: dotnet test exited 0, %s, since no %s stands in the directory of any project named here, "+
		"as when the build step does not build %s; way forward: have the build step build it, then re-run the same command",
		tierName(run.number), strings.Join(unbuilt, ", "), neverBuiltClause, filepath.ToSlash(restoredMarker), inv.targets[0])
}

// targetSolutionProjects returns the test projects under root that inv's one target lists.
// That target is a solution or solution filter file.
// The paths have slashes and start at dir, the invocation's absolute run directory.
// It returns none for any other targets and for a tier that names no empty invocation.
func targetSolutionProjects(run tierRun, inv invocation, dir, root string) []string {
	if !run.tier.NamesEmptyInvocation() || len(inv.targets) != 1 {
		return nil
	}
	file := resolveRunDir(dir, filepath.FromSlash(inv.targets[0]))
	extension := strings.ToLower(filepath.Ext(file))
	if extension != solutionFilterExtension && !slices.Contains(solutionFileExtensions, extension) || isAbsentHere(file) {
		return nil
	}
	return testProjectsListedBy([]string{file}, dir, root)
}

// movesRestoreOutput reports whether the restore output of the project may stand outside its directory.
// It is true when one of words, the command-line words and environment names of the run,
// or a build file of the project names a setting that moves the output.
// Those files are the project file, each shared props file from its directory up to root and what they import.
// It is also true when a file cannot be read or an import does not spell out its path.
// Nothing then says where the output goes.
func movesRestoreOutput(project, root string, words []string) bool {
	// A command-line switch spells a setting with hyphens, as --artifacts-path does.
	if slices.ContainsFunc(words, func(word string) bool { return namesRestoreMovingSetting(strings.ReplaceAll(word, "-", "")) }) {
		return true
	}
	texts, whole := buildFileTexts(project, root)
	return !whole || slices.ContainsFunc(texts, namesRestoreMovingSetting)
}

// buildFileTexts returns the contents of the build files of the project:
// the project file, each shared props file from its directory up to root and what they import.
// whole is false when a file cannot be read or an import does not spell out its path, and the texts then lack that file.
func buildFileTexts(project, root string) (texts []string, whole bool) {
	files := []string{project}
	for dir := filepath.Dir(project); ; dir = filepath.Dir(dir) {
		files = append(files, filepath.Join(dir, sharedPropsFile))
		if dir == root || dir == filepath.Dir(dir) {
			break
		}
	}
	whole = true
	for i := 0; i < len(files); i++ {
		data, err := os.ReadFile(files[i])
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			logger.Warn("gate test: could not read a build file, so what it sets for its project is unknown", "file", files[i], "cause", err)
			whole = false
			continue
		}
		texts = append(texts, string(data))
		imported, computed := importedBuildFiles(files[i], string(data))
		whole = whole && !computed
		for _, file := range imported {
			if !slices.Contains(files, file) {
				files = append(files, file)
			}
		}
	}
	return texts, whole
}

// namesRestoreMovingSetting reports whether text names a setting that moves the restore output, in any case.
func namesRestoreMovingSetting(text string) bool {
	text = strings.ToLower(text)
	return slices.ContainsFunc(restoreMovingSettings, func(setting string) bool { return strings.Contains(text, setting) })
}

// importPath matches an Import element of a build file and captures the value of its Project attribute.
var importPath = regexp.MustCompile(`(?i)<Import\b[^>]*?\sProject\s*=\s*(?:"([^"]*)"|'([^']*)')`)

// thisFileDirectory matches the property that stands for the directory of the build file naming it.
var thisFileDirectory = regexp.MustCompile(`(?i)\$\(MSBuildThisFileDirectory\)`)

// importedBuildFiles returns the files that text, the content of the build file at file, imports by a spelled-out path.
// Such a path may open with the property for that file's own directory.
// computed reports an import whose path a build works out, bar the search for a shared props file above the importer.
func importedBuildFiles(file, text string) (files []string, computed bool) {
	for _, match := range importPath.FindAllStringSubmatch(text, -1) {
		// The property ends in a separator, and what follows it is relative to the file's directory either way.
		imported := thisFileDirectory.ReplaceAllLiteralString(match[1]+match[2], "")
		lower := strings.ToLower(imported)
		switch {
		case strings.Contains(lower, "getpathoffileabove") && strings.Contains(lower, strings.ToLower(sharedPropsFile)):
		case strings.Contains(imported, "$(") || strings.Contains(imported, "*"):
			computed = true
		default:
			files = append(files, resolveRunDir(filepath.Dir(file), filepath.FromSlash(strings.ReplaceAll(imported, `\`, "/"))))
		}
	}
	return files, computed
}
