// buildconfiguration.go reads the build configuration in which a dotnet command builds or tests,
// so that a run without a build of its own is compared with the build step before it.

package gatecli

import (
	"cmp"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotnetimpact"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/lymnet/farmcaller"
)

// defaultConfiguration is the build configuration of a dotnet command that names none.
const defaultConfiguration = "Debug"

// The MSBuild properties, which environment variables set too, that name the build configuration and the platform.
const (
	configurationProperty = "Configuration"
	platformProperty      = "Platform"
)

// releaseSubcommands are the dotnet subcommands whose default configuration depends on the project's target framework.
var releaseSubcommands = []string{"publish", "pack"}

// outputSetting matches an element of a build file that sets the build configuration or the output directory.
var outputSetting = regexp.MustCompile(`(?i)<(?:Configuration|OutputPath|OutDir)[\s>]`)

// buildSetting is what a dotnet command builds or tests with.
type buildSetting struct {
	// configuration is the build configuration, empty when nothing tells it.
	configuration string
	// platform is the platform the command names, empty when it names none.
	platform string
}

// configuredFile is a solution, solution filter or project file that a dotnet command builds or tests.
type configuredFile struct {
	// path is the file's absolute path, with slashes.
	path string
	buildSetting
	// unnamed is the configuration of a command of the file's build step that names none.
	unnamed string
}

// switchesOff reports whether the file's solution lists the project and leaves it out of its build.
// project is a slash path relative to root.
// The solution of a solution filter is the one the filter stands over.
// A project that the solution sets no line for is not switched off.
func (f configuredFile) switchesOff(root, project string) bool {
	if strings.ToLower(path.Ext(f.path)) == solutionFilterExtension {
		solution, _, err := solutionFilterProjects(f.path)
		if err != nil {
			return false
		}
		f.path = filepath.ToSlash(solution)
	}
	taken, listed := f.takes(root, project)
	return listed && !taken.builds && !taken.unassigned
}

// takes returns how the command takes the project, a slash path relative to root, through the file.
// It reports whether the file lists the project; a project file lists itself alone.
func (f configuredFile) takes(root, project string) (taken projectBuild, listed bool) {
	if !fileLists(root, f.path, project) {
		return projectBuild{}, false
	}
	solution := f.path
	switch extension := strings.ToLower(path.Ext(f.path)); {
	case slices.Contains(projectFileExtensions, extension):
		return projectBuild{builds: true, configuration: f.configuration}, true
	case extension == solutionFilterExtension:
		filtered, _, err := solutionFilterProjects(f.path)
		if err != nil {
			return projectBuild{builds: true, configuration: f.configuration}, true
		}
		solution = filtered
	}
	return solutionBuildOf(root, solution, project, f.buildSetting), true
}

// namedBuildSetting returns what a dotnet command with words builds or tests with.
// env is the environment its step sets, which an option among words wins over.
// unnamed is what the command takes for what neither names.
// The words after a `--` are not read.
// Its configuration is empty when nothing tells it: the shell expands it or the platform,
// or the command names its own output directory.
func namedBuildSetting(words []string, env map[string]string, unnamed buildSetting) buildSetting {
	plain := joinedQuotedWords(words)
	for i, word := range plain {
		plain[i] = strings.TrimSuffix(strings.NewReplacer(`"`, "", `'`, "").Replace(word), ";")
	}
	if at := slices.Index(plain, "--"); at >= 0 {
		plain = plain[:at]
	}
	if slices.ContainsFunc(plain, func(word string) bool { return strings.HasPrefix(word, "$") || namesOutputDirectory(word) }) {
		return buildSetting{}
	}
	configuration, platform := namedProperty(plain, env, configurationProperty), namedProperty(plain, env, platformProperty)
	const expanded = "$`%{"
	if strings.ContainsAny(configuration, expanded) || strings.ContainsAny(platform, expanded) {
		return buildSetting{}
	}
	return buildSetting{configuration: cmp.Or(configuration, unnamed.configuration), platform: cmp.Or(platform, unnamed.platform)}
}

// joinedQuotedWords returns words, those of a command split at spaces, with the parts of each quoted text joined.
func joinedQuotedWords(words []string) []string {
	var joined []string
	open := false
	for _, word := range words {
		if open {
			joined[len(joined)-1] += " " + word
		} else {
			joined = append(joined, word)
		}
		open = holdsUnpairedQuote(joined[len(joined)-1])
	}
	return joined
}

// namedProperty returns the value of the MSBuild property name that words set, else the one env sets, else "".
func namedProperty(words []string, env map[string]string, name string) string {
	if value := farmcaller.DotnetProperty(words, name); value != "" {
		return value
	}
	for variable, value := range env {
		if strings.EqualFold(variable, name) {
			return value
		}
	}
	return ""
}

// unnamedSetting returns what a build or test command of request takes for what it does not name.
// The call's own environment sets it, with the hub's variables over the session's.
func unnamedSetting(request testRequest) buildSetting {
	entries := slices.Concat(request.sessionEnv, request.hubEnv.Entries())
	value := func(name string) string {
		set := ""
		for _, entry := range entries {
			if variable, to, assigns := strings.Cut(entry, "="); assigns && strings.EqualFold(variable, name) {
				set = to
			}
		}
		return set
	}
	return buildSetting{configuration: cmp.Or(value(configurationProperty), defaultConfiguration), platform: value(platformProperty)}
}

// setsConfiguration reports whether entry, a NAME=value word or environment entry, sets the build configuration.
func setsConfiguration(entry string) bool {
	name, _, assigns := strings.Cut(entry, "=")
	return assigns && strings.EqualFold(name, configurationProperty)
}

// namesOutputDirectory reports whether word, one of a dotnet command, sets the directory of the build output.
func namesOutputDirectory(word string) bool {
	name, _, _ := splitOptionWord(word)
	lower := strings.ToLower(word)
	return name == "-o" || name == "--output" || strings.Contains(lower, "outdir=") || strings.Contains(lower, "outputpath=")
}

// testedSetting returns what the `dotnet test` command of run tests with.
// unnamed is what the command takes for what it does not name.
// Its configuration is empty when nothing tells it, as when an assignment in front of the command sets one.
func testedSetting(run tierRun, unnamed buildSetting) buildSetting {
	command := strings.Fields(run.tier.Command)
	if slices.ContainsFunc(command[:max(slices.Index(command, "dotnet"), 0)], setsConfiguration) {
		return buildSetting{}
	}
	var words []string
	for _, word := range command[slices.Index(command, "test")+1:] {
		if slices.Contains([]string{"&&", "||", "|", ";"}, word) {
			break
		}
		if strings.Contains(word, "{args}") {
			words = append(words, run.args...)
			continue
		}
		words = append(words, word)
		if strings.HasSuffix(word, ";") {
			break
		}
	}
	return namedBuildSetting(words, run.tier.Env, unnamed)
}

// configurationsMatch reports whether a and b are one build configuration, or one of them is not told.
func configurationsMatch(a, b string) bool {
	return a == "" || b == "" || strings.EqualFold(a, b)
}

// builtConfigurations returns the build configurations in which a build of the files built builds the project.
// project is a slash path relative to root.
// Such a build takes in what a project it builds references, directly or through others.
// A file whose solution switches the project off takes in no reference to it.
// A referenced project that a file's solution sets no line for is built in the configuration of a command naming none.
// It returns none for a project the build leaves out.
// One is empty when nothing tells it, and when the tree's project files cannot be read.
// So is that of a referenced project when a file takes a project that references it in another configuration.
// When one of them matches tested, the rest may be missing.
func builtConfigurations(root string, built []configuredFile, project, tested string) []string {
	var configurations []string
	matches := func(configuration string) bool { return configurationsMatch(configuration, tested) }
	for _, file := range built {
		if taken, _ := file.takes(root, project); taken.builds {
			configurations = append(configurations, taken.configuration)
		}
	}
	referring := slices.DeleteFunc(slices.Clone(built), func(file configuredFile) bool { return file.switchesOff(root, project) })
	var judged []string
	for _, file := range referring {
		if slices.ContainsFunc(configurations, matches) {
			break
		}
		if slices.Contains(judged, file.configuration) {
			continue
		}
		judged = append(judged, file.configuration)
		// A solution that maps a referencing project to another configuration does not tell the one of what it references.
		mapped, err := isReferencedByBuilt(root, project, referring, file.configuration, true)
		referenced := mapped
		if err == nil && !mapped {
			referenced, err = isReferencedByBuilt(root, project, referring, file.configuration, false)
		}
		if err != nil {
			logger.Warn("gate test: could not read the project files, so a project outside the build counts as built", "project", project, "cause", err)
			return append(configurations, "")
		}
		unassigned := slices.ContainsFunc(referring, func(one configuredFile) bool {
			taken, _ := one.takes(root, project)
			return one.configuration == file.configuration && taken.unassigned
		})
		switch {
		case referenced && unassigned:
			configurations = append(configurations, cmp.Or(file.unnamed, defaultConfiguration))
		case mapped:
			configurations = append(configurations, "")
		case referenced:
			configurations = append(configurations, file.configuration)
		}
	}
	return configurations
}

// isReferencedByBuilt reports whether a project that a file of built builds references project.
// The reference may be direct or through others.
// Only the files whose command has configuration count.
// With mappedOnly, only a referencing project that its file takes in another configuration does.
func isReferencedByBuilt(root, project string, built []configuredFile, configuration string, mappedOnly bool) (bool, error) {
	return dotnetimpact.IsReferenced(root, project, func(referencing string) bool {
		return slices.ContainsFunc(built, func(file configuredFile) bool {
			taken, _ := file.takes(root, referencing)
			return file.configuration == configuration && taken.builds && (!mappedOnly || !strings.EqualFold(taken.configuration, configuration))
		})
	})
}

// setsOwnOutput reports whether the build files of the project may set its build configuration or output directory.
// project is the project file's absolute path and root the worktree.
func setsOwnOutput(project, root string) bool {
	texts, whole := buildFileTexts(project, root)
	return !whole || slices.ContainsFunc(texts, outputSetting.MatchString)
}

// otherConfigurationLine returns the line of a run of projects that the build step builds in another configuration.
// built is that configuration and tested the one the run tests.
func otherConfigurationLine(run tierRun, projects []string, built, tested string) string {
	return fmt.Sprintf("gate test: %s cannot test %s: the build step builds the configuration %s, and the tier's command builds nothing and tests the configuration %s, so it would test old binaries or none; "+
		"way forward: name one configuration in both %s and %s, such as -c %s, with \"lym config gate\" from the prime%s",
		tierName(run.number), strings.Join(projects, ", "), built, tested,
		buildCommandKey(run.build), tierKeyName(tierName(run.number), tierCommandLeaf), built, roleClause)
}

// buildCommandKey returns the full name of the config key that holds the command of build.
func buildCommandKey(build gateslot.BuildStep) string {
	return build.KeyName() + "." + tierCommandLeaf
}
