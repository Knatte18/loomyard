// unlistedproject.go names a .NET test project that the build step leaves out,
// so that a run without a build of its own never tests binaries from before the change.

package gatecli

import (
	"cmp"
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
// So does one that would test a project in another build configuration than that step builds.
// It returns "" for any other invocation, and for a build step whose command does not tell what it builds.
// dir is the invocation's absolute run directory, and request the call's, which names the worktree and its environment.
// A solution or solution filter among the invocation's targets is judged by the test projects it lists.
// A project that such a target leaves out of its build is not judged, unless the invocation names it too.
// A target that names no project, solution or solution filter file is not judged.
// Nor is the configuration of a project whose build files may set it or the output directory.
func unlistedProjectLine(run tierRun, inv invocation, dir string, request testRequest) string {
	root := request.root
	words := strings.Fields(run.tier.Command)
	if run.build.Command == "" || !slices.Contains(words, "dotnet") || !slices.Contains(slices.Concat(words, run.args), noBuildSwitch) {
		return ""
	}
	unnamed := unnamedSetting(request)
	built, told := filesBuiltBy(run.build, root, unnamed)
	if !told {
		return ""
	}
	command := testedSetting(run, unnamed)
	named, listed, solutions := testedProjects(run, inv, dir, root, built, command)
	var unlisted, switchedOff, differing []string
	differingBuilt, differingTested := "", ""
	for i, project := range slices.Concat(named, listed) {
		file := resolveRunDir(dir, filepath.FromSlash(project))
		rel, err := filepath.Rel(root, file)
		if err != nil {
			continue
		}
		rel = filepath.ToSlash(rel)
		lists := func(one configuredFile) bool { return fileLists(root, one.path, rel) }
		tested := command.configuration
		if taken := takenBy(solutions, root, rel); len(taken) > 0 {
			at := slices.IndexFunc(taken, func(one projectBuild) bool { return one.builds })
			// A test of a solution does not reach a project the solution leaves out of its build.
			if at < 0 && i >= len(named) {
				continue
			}
			tested = taken[max(at, 0)].configuration
		}
		configurations := builtConfigurations(root, built, rel, tested)
		switch {
		case len(configurations) == 0 && slices.ContainsFunc(built, lists):
			switchedOff = append(switchedOff, project)
		case len(configurations) == 0:
			unlisted = append(unlisted, project)
		case slices.ContainsFunc(configurations, func(one string) bool { return configurationsMatch(one, tested) }) || setsOwnOutput(file, root):
		case len(differing) == 0 || differingBuilt == configurations[0] && differingTested == tested:
			differing = append(differing, project)
			differingBuilt, differingTested = configurations[0], tested
		}
	}
	switch {
	case len(unlisted)+len(switchedOff) > 0:
		return notBuiltLine(run, built, root, unlisted, switchedOff)
	case len(differing) > 0:
		return otherConfigurationLine(run, differing, differingBuilt, differingTested)
	}
	return ""
}

// notBuiltLine returns the line of a run of projects that a build of the files built leaves out.
// No file of built lists one of unlisted, and one lists each of switchedOff without building it.
// At least one of the two holds a project, and root is the worktree.
func notBuiltLine(run tierRun, built []configuredFile, root string, unlisted, switchedOff []string) string {
	names := make([]string, len(built))
	addUnlisted := fmt.Sprintf("have the command of %s build it, with \"lym config gate\" from the prime%s", run.build.KeyName(), roleClause)
	for i, file := range built {
		names[i] = moduleKey(root, file.path)
		if slices.Contains(solutionFileExtensions, strings.ToLower(path.Ext(file.path))) {
			addUnlisted = fmt.Sprintf("run dotnet sln add %s, naming the solution file too when the directory holds several, then re-run the same command", strings.Join(unlisted, " "))
		}
	}
	var ways []string
	if len(switchedOff) > 0 {
		ways = append(ways, fmt.Sprintf("make the solution build %s in the configuration of the build step, "+
			"with a Build.0 line in a .sln file or without <Build Project=\"false\" /> in a .slnx file, then re-run the same command", strings.Join(switchedOff, " ")))
	}
	if len(unlisted) > 0 {
		ways = append(ways, addUnlisted)
	}
	return fmt.Sprintf("gate test: %s cannot test %s: the build step builds %s, which leaves the project out, and the tier's command builds nothing, so it would test old binaries or none; way forward: %s",
		tierName(run.number), strings.Join(slices.Concat(unlisted, switchedOff), ", "), strings.Join(slices.Compact(names), ", "), strings.Join(ways, "; also "))
}

// takenBy returns how each of files that lists the project, a slash path relative to root, takes it.
func takenBy(files []configuredFile, root, project string) []projectBuild {
	var taken []projectBuild
	for _, file := range files {
		if one, listed := file.takes(root, project); listed {
			taken = append(taken, one)
		}
	}
	return taken
}

// testsUnbuiltProject reports whether an invocation of run would test a project the run's build step does not build.
// A project that step builds in another configuration alone is one.
// request is the call's, which names the worktree and its environment.
func testsUnbuiltProject(run tierRun, request testRequest) bool {
	return slices.ContainsFunc(run.invocations, func(inv invocation) bool {
		return unlistedProjectLine(run, inv, resolveRunDir(request.root, inv.dir), request) != ""
	})
}

// testedProjects returns the project files that the invocation inv of run tests, as paths from dir, its run directory.
// named are those the invocation names itself, and listed the others, which a solution or solution filter stands for.
// A directory stands for the project and solution files in it, and a file that does not exist is left out.
// A solution or solution filter stands for the test projects under root, the worktree, that it lists.
// setting is what the invocation tests with, and built are the files the build step builds.
// A solution among built stands for no project when its configuration there matches.
// solutions are the solutions and solution filters that stand for projects.
// An invocation that names `.`, or nothing that can be tested, tests the solution or else the project of dir.
func testedProjects(run tierRun, inv invocation, dir, root string, built []configuredFile, setting buildSetting) (named, listed []string, solutions []configuredFile) {
	words := inv.targets
	if !gateslot.HoldsTargets(run.tier.Command) {
		words = strings.Fields(run.tier.Command)
		// The subcommand can share its name with a directory of test projects.
		words = words[slices.Index(words, "test")+1:]
	}
	var solutionPaths []string
	add := func(target string) {
		file := resolveRunDir(dir, filepath.FromSlash(target))
		extension := strings.ToLower(path.Ext(target))
		switch {
		case isAbsentHere(file):
		case slices.Contains(projectFileExtensions, extension):
			named = append(named, target)
		case extension == solutionFilterExtension || slices.Contains(solutionFileExtensions, extension):
			isBuilt := slices.ContainsFunc(built, func(one configuredFile) bool {
				return strings.EqualFold(filepath.FromSlash(one.path), file) && configurationsMatch(one.configuration, setting.configuration)
			})
			if !isBuilt {
				solutionPaths = append(solutionPaths, file)
				solutions = append(solutions, configuredFile{path: filepath.ToSlash(file), buildSetting: setting})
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
		for _, target := range filesNamedBy(dir, word) {
			namesTestable = namesTestable || slices.Contains(testableExtensions, strings.ToLower(path.Ext(target)))
			add(target)
		}
	}
	if namesDir || !namesTestable {
		for _, target := range testedDirectlyIn(dir) {
			add(target)
		}
	}
	for _, project := range testProjectsListedBy(solutionPaths, dir, root) {
		if !slices.Contains(named, project) {
			listed = append(listed, project)
		}
	}
	return named, listed, solutions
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
		_, _, err := solutionFilterProjects(file)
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

// filesBuiltBy returns the solution, solution filter and project files that build builds, each with its configuration.
// told is false when its command does not tell them, as a script does not.
// unnamed is what a command takes for what it does not name.
func filesBuiltBy(build gateslot.BuildStep, root string, unnamed buildSetting) (files []configuredFile, told bool) {
	command := strings.NewReplacer("&&", ";", "\n", ";").Replace(joinedShellLines(build.Command))
	if strings.ContainsAny(command, "$`|&<>()") {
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
		alone := unnamed
		if slices.Contains(releaseSubcommands, words[1]) {
			alone.configuration = ""
		}
		setting := namedBuildSetting(words[2:], build.Env, alone)
		for _, file := range named {
			files = append(files, configuredFile{path: file, buildSetting: setting, unnamed: cmp.Or(namedProperty(nil, build.Env, configurationProperty), unnamed.configuration)})
		}
	}
	return files, len(files) > 0
}

// joinedShellLines returns the shell text command with each comment line emptied.
// Each line that a backslash continues is joined to the next.
func joinedShellLines(command string) string {
	lines := strings.Split(command, "\n")
	for i, line := range lines {
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			lines[i] = ""
		}
	}
	return strings.NewReplacer("\\\r\n", " ", "\\\n", " ").Replace(strings.Join(lines, "\n"))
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
