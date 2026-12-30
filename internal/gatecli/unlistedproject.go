// unlistedproject.go names a .NET test project that the build step leaves out,
// so that a run without a build of its own never tests binaries from before the change.

package gatecli

import (
	"fmt"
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
// A solution or solution filter among the invocation's targets is judged by the test projects it lists.
// A target that names no project, solution or solution filter file is not judged.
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
	for _, project := range testedProjects(run, inv, dir, root, built) {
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
// A directory stands for the project and solution files in it, and a file that does not exist is left out.
// A solution or solution filter stands for the test projects under root, the worktree, that it lists.
// One among built, the absolute slash paths of the files the build step builds, stands for none.
// An invocation that names `.`, or nothing that can be tested, tests the solution or else the project of dir.
func testedProjects(run tierRun, inv invocation, dir, root string, built []string) []string {
	words := inv.targets
	if !gateslot.HoldsTargets(run.tier.Command) {
		words = strings.Fields(run.tier.Command)
		// The subcommand can share its name with a directory of test projects.
		words = words[slices.Index(words, "test")+1:]
	}
	var projects, solutions []string
	add := func(named string) {
		file := resolveRunDir(dir, filepath.FromSlash(named))
		extension := strings.ToLower(path.Ext(named))
		switch {
		case isAbsentHere(file):
		case slices.Contains(projectFileExtensions, extension):
			projects = append(projects, named)
		case extension == solutionFilterExtension || slices.Contains(solutionFileExtensions, extension):
			if !slices.ContainsFunc(built, func(one string) bool { return strings.EqualFold(filepath.FromSlash(one), file) }) {
				solutions = append(solutions, file)
			}
		}
	}
	namesTestable, namesDir := false, false
	for _, word := range words {
		word = slashWord(word)
		if path.Clean(word) == "." {
			namesDir = true
			continue
		}
		for _, named := range filesNamedBy(dir, word) {
			namesTestable = namesTestable || slices.Contains(testableExtensions, strings.ToLower(path.Ext(named)))
			add(named)
		}
	}
	if namesDir || !namesTestable {
		for _, named := range testedDirectlyIn(dir) {
			add(named)
		}
	}
	for _, project := range testProjectsListedBy(solutions, dir, root) {
		if !slices.Contains(projects, project) {
			projects = append(projects, project)
		}
	}
	return projects
}

// testedDirectlyIn returns the names of the files that a test of the absolute directory dir takes:
// the solution files directly in it, or the project files when it holds no solution file.
func testedDirectlyIn(dir string) []string {
	var projects, solutions []string
	for _, file := range filesNamedBy(dir, filepath.ToSlash(dir)) {
		switch extension := strings.ToLower(path.Ext(file)); {
		case slices.Contains(solutionFileExtensions, extension):
			solutions = append(solutions, path.Base(file))
		case slices.Contains(projectFileExtensions, extension):
			projects = append(projects, path.Base(file))
		}
	}
	if len(solutions) > 0 {
		return solutions
	}
	return projects
}

// testProjectsListedBy returns the test projects under root that solutions list, as slash paths from dir.
// solutions are the absolute paths of solution and solution filter files, and dir is an absolute directory.
// A solution filter that cannot be read lists none, and so does every file when the tree cannot be read.
func testProjectsListedBy(solutions []string, dir, root string) []string {
	solutions = slices.DeleteFunc(slices.Clone(solutions), func(file string) bool {
		if !strings.EqualFold(filepath.Ext(file), solutionFilterExtension) {
			return false
		}
		_, err := solutionFilterProjects(file)
		if err != nil {
			logger.Warn("gate test: could not read a solution filter, so the projects it lists count as built", "file", file, "cause", err)
		}
		return err != nil
	})
	if len(solutions) == 0 {
		return nil
	}
	tests, err := dotnetimpact.TestProjects(root, ".")
	if err != nil {
		logger.Warn("gate test: could not list the test projects, so those a solution lists count as built", "solutions", solutions, "cause", err)
		return nil
	}
	var listed []string
	for _, project := range tests {
		if !slices.ContainsFunc(solutions, func(file string) bool { return fileLists(root, file, project) }) {
			continue
		}
		rel, err := filepath.Rel(dir, filepath.Join(root, filepath.FromSlash(project)))
		if err != nil {
			continue
		}
		listed = append(listed, filepath.ToSlash(rel))
	}
	return listed
}

// fileLists reports whether file, the absolute path of a solution, solution filter or project file, takes in the project.
// project is a slash path relative to root, and a project file takes in itself alone.
func fileLists(root, file, project string) bool {
	switch extension := strings.ToLower(path.Ext(file)); {
	case extension == solutionFilterExtension:
		return solutionFilterLists(root, file, project)
	case slices.Contains(solutionFileExtensions, extension):
		return solutionLists(root, file, project)
	}
	return strings.EqualFold(filepath.FromSlash(file), filepath.Join(root, filepath.FromSlash(project)))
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
		return slices.ContainsFunc(built, func(file string) bool { return fileLists(root, file, project) })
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
