// unlistedproject.go names a .NET test project that the build step leaves out,
// so that a run without a build of its own never tests binaries from before the change.

package gatecli

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotnetimpact"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
)

// noBuildSwitch is the word that makes `dotnet test` run what is already built.
const noBuildSwitch = "--no-build"

var (
	// buildingSubcommands are the dotnet subcommands that build the projects and solutions their words name.
	buildingSubcommands = []string{"build", "msbuild", "publish", "pack", "test"}
	// otherSubcommands are the dotnet subcommands that build nothing.
	otherSubcommands = []string{"restore", "clean", "format", "nuget", "workload", "sln", "build-server", "--info", "--version"}
	// testableExtensions are the extensions of the files `dotnet test` takes as what to test.
	testableExtensions = slices.Concat(projectFileExtensions, solutionFileExtensions, builtAssemblyExtensions, []string{solutionFilterExtension, ".proj"})
)

// unlistedProjectLine returns the line of an invocation that would test a project the build step of run does not build.
// It returns "" for any other invocation, and for a build step whose command does not tell what it builds.
// dir is the invocation's absolute run directory and root the worktree.
// A solution among the invocation's targets is not judged, nor is a target that names no project file.
func unlistedProjectLine(run tierRun, inv invocation, dir, root string) string {
	words := strings.Fields(run.tier.Command)
	if run.build.Command == "" || !slices.Contains(words, "dotnet") || !slices.Contains(slices.Concat(words, run.args), noBuildSwitch) {
		return ""
	}
	built, told := filesBuiltBy(run.build, root)
	if !told {
		return ""
	}
	var left []string
	for _, project := range testedProjects(run, inv, dir) {
		rel, err := filepath.Rel(root, resolveRunDir(dir, filepath.FromSlash(project)))
		if err != nil {
			continue
		}
		if !buildsProject(root, built, filepath.ToSlash(rel)) {
			left = append(left, project)
		}
	}
	if len(left) == 0 {
		return ""
	}
	names := make([]string, len(built))
	wayForward := fmt.Sprintf("have the command of %s build it, with \"lym config gate\" from the prime%s", run.build.KeyName(), roleClause)
	for i, file := range built {
		names[i] = moduleKey(root, file)
		if slices.Contains(solutionFileExtensions, strings.ToLower(path.Ext(file))) {
			wayForward = fmt.Sprintf("run dotnet sln add %s, naming the solution file too when the directory holds several, then re-run the same command", strings.Join(left, " "))
		}
	}
	return fmt.Sprintf("gate test: %s cannot test %s: the build step builds %s, which leaves the project out, and the tier's command builds nothing, so it would test old binaries or none; way forward: %s",
		tierName(run.number), strings.Join(left, ", "), strings.Join(names, ", "), wayForward)
}

// testsUnbuiltProject reports whether an invocation of run would test a project the run's build step does not build.
// root is the worktree.
func testsUnbuiltProject(run tierRun, root string) bool {
	return slices.ContainsFunc(run.invocations, func(inv invocation) bool {
		return unlistedProjectLine(run, inv, resolveRunDir(root, inv.dir), root) != ""
	})
}

// testedProjects returns the project files that the invocation inv of run tests, as paths from dir, its run directory.
// A directory stands for the project files in it, and a project file that does not exist is left out.
// An invocation that names `.`, or nothing that can be tested, tests the project of dir.
func testedProjects(run tierRun, inv invocation, dir string) []string {
	words := inv.targets
	if !gateslot.HoldsTargets(run.tier.Command) {
		words = strings.Fields(run.tier.Command)
		// The subcommand can share its name with a directory of test projects.
		words = words[slices.Index(words, "test")+1:]
	}
	var projects []string
	namesTestable, namesDir := false, false
	for _, word := range words {
		word = slashWord(word)
		if path.Clean(word) == "." {
			namesDir = true
			continue
		}
		for _, named := range filesNamedBy(dir, word) {
			extension := strings.ToLower(path.Ext(named))
			namesTestable = namesTestable || slices.Contains(testableExtensions, extension)
			if !slices.Contains(projectFileExtensions, extension) {
				continue
			}
			if _, err := os.Stat(resolveRunDir(dir, filepath.FromSlash(named))); err == nil {
				projects = append(projects, named)
			}
		}
	}
	if namesDir || !namesTestable {
		projects = append(projects, projectsDirectlyIn(dir)...)
	}
	return projects
}

// projectsDirectlyIn returns the names of the project files directly in the absolute directory dir.
// It returns none when dir also holds a solution file, which then is what a test of dir takes.
func projectsDirectlyIn(dir string) []string {
	var projects []string
	for _, file := range filesNamedBy(dir, filepath.ToSlash(dir)) {
		switch extension := strings.ToLower(path.Ext(file)); {
		case slices.Contains(solutionFileExtensions, extension):
			return nil
		case slices.Contains(projectFileExtensions, extension):
			projects = append(projects, path.Base(file))
		}
	}
	return projects
}

// slashWord returns a command's word without quotes around it and with slashes for backslashes.
func slashWord(word string) string {
	return strings.ReplaceAll(strings.Trim(word, `"'`), `\`, "/")
}

// filesBuiltBy returns the absolute slash paths of the solution, solution filter and project files that build builds.
// told is false when its command does not tell them, as a script does not.
func filesBuiltBy(build gateslot.BuildStep, root string) (files []string, told bool) {
	command := strings.ReplaceAll(build.Command, "&&", ";")
	if strings.ContainsAny(command, "$`|&<>()\n") {
		return nil, false
	}
	dir := filepath.ToSlash(resolveRunDir(root, build.Dir))
	for _, segment := range strings.Split(command, ";") {
		words := strings.Fields(segment)
		if len(words) == 0 {
			continue
		}
		if len(words) < 2 || words[0] != "dotnet" || slices.ContainsFunc(words, holdsUnpairedQuote) {
			return nil, false
		}
		// `dotnet tool run` can start a tool that builds, so of the tool subcommands only the restore is passed over.
		restoresTools := len(words) > 2 && words[1] == "tool" && words[2] == "restore"
		if restoresTools || slices.Contains(otherSubcommands, words[1]) {
			continue
		}
		if !slices.Contains(buildingSubcommands, words[1]) {
			return nil, false
		}
		named, told := buildFilesAmong(words[2:], dir)
		if !told {
			return nil, false
		}
		files = append(files, named...)
	}
	return files, len(files) > 0
}

// holdsUnpairedQuote reports whether word holds an odd number of double or of single quotes.
// A part of a quoted text with a space in it does.
func holdsUnpairedQuote(word string) bool {
	return strings.Count(word, `"`)%2 == 1 || strings.Count(word, `'`)%2 == 1
}

// buildFilesAmong returns the absolute slash paths of the solution, solution filter and project files words name.
// dir is the absolute directory the words are read in, whose own files are built when words name none.
// told is false when a word names a file that may build others.
func buildFilesAmong(words []string, dir string) (files []string, told bool) {
	for _, word := range append(slices.Clone(words), dir) {
		if word == dir && len(files) > 0 {
			break
		}
		if optionWord.MatchString(word) {
			continue
		}
		word = path.Clean(slashWord(word))
		if strings.HasPrefix(word, "@") || strings.EqualFold(path.Ext(word), ".proj") {
			return nil, false
		}
		if !filepath.IsAbs(filepath.FromSlash(word)) {
			word = path.Join(dir, word)
		}
		for _, named := range filesNamedBy(dir, word) {
			extension := strings.ToLower(path.Ext(named))
			if extension == solutionFilterExtension || slices.Contains(solutionFileExtensions, extension) || slices.Contains(projectFileExtensions, extension) {
				files = append(files, named)
			}
		}
	}
	return files, true
}

// buildsProject reports whether a build of the files built, absolute slash paths, builds the project.
// project is a slash path relative to root.
// Such a build takes in what a listed project references, directly or through others.
// It is true too when the tree's project files cannot be read.
func buildsProject(root string, built []string, project string) bool {
	lists := func(project string) bool {
		return slices.ContainsFunc(built, func(file string) bool {
			switch extension := strings.ToLower(path.Ext(file)); {
			case extension == solutionFilterExtension:
				return solutionFilterLists(root, file, project)
			case slices.Contains(solutionFileExtensions, extension):
				return solutionLists(root, file, project)
			}
			return strings.EqualFold(filepath.FromSlash(file), filepath.Join(root, filepath.FromSlash(project)))
		})
	}
	if lists(project) {
		return true
	}
	referenced, err := dotnetimpact.IsReferenced(root, project, lists)
	if err != nil {
		logger.Warn("gate test: could not read the project files, so a project outside the build counts as built", "project", project, "cause", err)
		return true
	}
	return referenced
}
