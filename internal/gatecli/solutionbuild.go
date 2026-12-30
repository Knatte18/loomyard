// solutionbuild.go reads which of the projects a .NET solution lists it builds, and in which build configuration.

package gatecli

import (
	"bytes"
	"encoding/xml"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// projectBuild is how a solution takes one of the projects it lists.
type projectBuild struct {
	// builds is false for a project the solution leaves out of its build.
	builds bool
	// configuration is the project's own build configuration, empty when nothing tells it.
	configuration string
	// unassigned is true for a project the solution sets no line for, which it builds only as a reference of another.
	unassigned bool
}

// solutionProjectLine matches the line of a `.sln` file that declares a project, and captures its path and its id.
var solutionProjectLine = regexp.MustCompile(`(?m)^\s*Project\("[^"]*"\)\s*=\s*"[^"]*",\s*"([^"]*)",\s*"([^"]*)"`)

// solutionConfigurationLine matches the line of a `.sln` file that says how a solution configuration takes a project.
// It captures the project's id, the solution's configuration and platform, the setting and the project's configuration.
var solutionConfigurationLine = regexp.MustCompile(`(?m)^\s*(\{[^}\r\n]*\})\.([^|\r\n]+)\|([^=\r\n]*?)\.(ActiveCfg|Build\.0)\s*=\s*([^|\r\n]+)`)

// The platforms MSBuild picks for a solution when the command names none, the first that the solution has.
const (
	mixedPlatforms = "Mixed Platforms"
	anyPlatform    = "Any CPU"
)

// solutionPairsSection matches the section of a `.sln` file that declares its configurations, and captures its lines.
var solutionPairsSection = regexp.MustCompile(`(?s)GlobalSection\(SolutionConfigurationPlatforms\)[^\r\n]*\n(.*?)EndGlobalSection`)

// solutionPair is a configuration and platform that a solution declares.
type solutionPair struct {
	configuration string
	platform      string
}

// declaredPairs returns the pairs that a solution of the `.sln` format with the content text declares, in file order.
func declaredPairs(text string) []solutionPair {
	section := solutionPairsSection.FindStringSubmatch(text)
	if section == nil {
		return nil
	}
	var pairs []solutionPair
	for _, line := range strings.Split(section[1], "\n") {
		declared, _, _ := strings.Cut(line, "=")
		if configuration, platform, found := strings.Cut(strings.TrimSpace(declared), "|"); found {
			pairs = append(pairs, solutionPair{configuration: configuration, platform: platform})
		}
	}
	return pairs
}

// builtPlatform returns the platform that a solution which declares the platforms declared, in file order, is built for.
// named is the platform the command names, empty when it names none.
func builtPlatform(declared []string, named string) string {
	if named != "" {
		return named
	}
	for _, preferred := range []string{mixedPlatforms, anyPlatform} {
		if slices.ContainsFunc(declared, func(one string) bool { return strings.EqualFold(one, preferred) }) {
			return preferred
		}
	}
	if len(declared) > 0 {
		return declared[0]
	}
	return anyPlatform
}

// solutionBuildOf returns how the solution takes the project it lists when it is built or tested with setting.
// solution and project are paths relative to dir.
// A project the solution's text sets nothing for is built in the solution's own configuration.
// A `.sln` that declares the configuration and platform leaves such a project out instead.
// Every project of a solution that cannot be read is built in the solution's own configuration.
func solutionBuildOf(dir, solution, project string, setting buildSetting) projectBuild {
	own := projectBuild{builds: true, configuration: setting.configuration}
	file := resolveRunDir(dir, filepath.FromSlash(solution))
	data, err := os.ReadFile(file)
	if err != nil || setting.configuration == "" {
		return own
	}
	rel, err := filepath.Rel(filepath.Dir(file), resolveRunDir(dir, filepath.FromSlash(project)))
	if err != nil {
		return own
	}
	data = bytes.TrimSpace(bytes.TrimPrefix(data, []byte("\uFEFF")))
	if bytes.HasPrefix(data, []byte("<")) {
		return xmlSolutionBuildOf(data, filepath.ToSlash(rel), setting)
	}
	return textSolutionBuildOf(string(data), filepath.ToSlash(rel), setting)
}

// textSolutionBuildOf returns how a solution of the `.sln` format with the content text takes the project at path.
// path is a slash path from the solution's directory, and setting names the solution's configuration and platform.
// A project is left out when text declares the configuration and platform and sets no line of them for it.
// Under a pair that text does not declare, a project it sets nothing for is built in the solution's own configuration.
// One it sets nothing for on that platform takes what it sets for every platform.
// A project whose configuration then differs among them has none that is told.
func textSolutionBuildOf(text, path string, setting buildSetting) projectBuild {
	own := projectBuild{builds: true, configuration: setting.configuration}
	id := ""
	for _, match := range solutionProjectLine.FindAllStringSubmatch(text, -1) {
		if isSolutionPath(match[1], path) {
			id = match[2]
		}
	}
	if id == "" {
		return own
	}
	pairs := declaredPairs(text)
	platforms := make([]string, len(pairs))
	for i, pair := range pairs {
		platforms[i] = pair.platform
	}
	platform := builtPlatform(platforms, setting.platform)
	declaresPair := slices.ContainsFunc(pairs, func(pair solutionPair) bool {
		return strings.EqualFold(pair.configuration, setting.configuration) && strings.EqualFold(pair.platform, platform)
	})
	lines := slices.DeleteFunc(solutionConfigurationLine.FindAllStringSubmatch(text, -1), func(line []string) bool {
		return !strings.EqualFold(line[1], id) || !strings.EqualFold(line[2], setting.configuration)
	})
	ofPlatform := slices.DeleteFunc(slices.Clone(lines), func(line []string) bool { return !strings.EqualFold(strings.TrimSpace(line[3]), platform) })
	if len(ofPlatform) == 0 && !declaresPair {
		ofPlatform = lines
	}
	var active []string
	builds := false
	for _, line := range ofPlatform {
		if line[4] == "ActiveCfg" {
			active = append(active, strings.TrimSpace(line[5]))
		} else {
			builds = true
		}
	}
	if len(active) == 0 {
		own.builds, own.unassigned = !declaresPair, declaresPair
		return own
	}
	taken := projectBuild{builds: builds, configuration: active[0]}
	for _, configuration := range active {
		if !strings.EqualFold(configuration, active[0]) {
			taken.configuration = ""
		}
	}
	return taken
}

// solutionRule is a setting of a project in a solution of the `.slnx` format.
type solutionRule struct {
	// Solution names the configuration and platform of the solution that the rule holds for, such as `Release|*`.
	// An empty one holds for all.
	Solution string `xml:"Solution,attr"`
	// Project is the value the project takes there.
	Project string `xml:"Project,attr"`
}

// holdsFor reports whether the rule holds for the solution's configuration and platform that setting names.
// setting's platform is the one the solution is built for, never empty.
func (r solutionRule) holdsFor(setting buildSetting) bool {
	named, platform, _ := strings.Cut(r.Solution, "|")
	return (named == "" || named == "*" || strings.EqualFold(named, setting.configuration)) &&
		(platform == "" || platform == "*" || strings.EqualFold(platform, setting.platform))
}

// xmlSolutionBuildOf returns how a solution of the `.slnx` format with the content data takes the project at path.
// path is a slash path from the solution's directory, and setting names the solution's configuration and platform.
// A project that data sets nothing for is built in the solution's own configuration.
func xmlSolutionBuildOf(data []byte, path string, setting buildSetting) projectBuild {
	own := projectBuild{builds: true, configuration: setting.configuration}
	var solution struct {
		Platforms []struct {
			Name string `xml:"Name,attr"`
		} `xml:"Configurations>Platform"`
	}
	if err := xml.Unmarshal(data, &solution); err != nil {
		return own
	}
	platforms := make([]string, len(solution.Platforms))
	for i, platform := range solution.Platforms {
		platforms[i] = platform.Name
	}
	setting.platform = builtPlatform(platforms, setting.platform)
	decoder := xml.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.Token()
		if err != nil {
			return own
		}
		element, opens := token.(xml.StartElement)
		if !opens || element.Name.Local != "Project" {
			continue
		}
		var listed struct {
			Path   string         `xml:"Path,attr"`
			Builds []solutionRule `xml:"Build"`
			Types  []solutionRule `xml:"BuildType"`
		}
		if err := decoder.DecodeElement(&listed, &element); err != nil {
			return own
		}
		if !isSolutionPath(listed.Path, path) {
			continue
		}
		taken := own
		for _, rule := range listed.Builds {
			if rule.holdsFor(setting) {
				taken.builds = !strings.EqualFold(rule.Project, "false")
			}
		}
		for _, rule := range listed.Types {
			if rule.holdsFor(setting) {
				taken.configuration = rule.Project
			}
		}
		return taken
	}
}

// isSolutionPath reports whether listed, a project's path as a solution spells it, is the slash path.
func isSolutionPath(listed, path string) bool {
	return strings.EqualFold(strings.ReplaceAll(listed, `\`, "/"), path)
}
