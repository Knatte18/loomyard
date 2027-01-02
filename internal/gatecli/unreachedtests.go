// unreachedtests.go names the tests a whole run leaves out, since no target of a declared tier reaches them.

package gatecli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/dotnetimpact"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/impactset"
	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
)

// testPlaces is how the tests of one language are found and compared with a tier's targets.
// The zero value finds none.
type testPlaces struct {
	// noun says in the plural what list finds.
	noun string
	// list returns the slash paths of what holds tests in the directory dir of root, relative to dir.
	list func(root, dir string, row langtable.Row) ([]string, error)
	// reaches reports whether a whole run of tier, whose run directory is the absolute dir, runs the listed place.
	// place is relative to dir.
	reaches func(dir string, tier gateslot.Tier, place string) bool
	// asTargets returns the targets that run places.
	asTargets func(places []string) []string
	// orElse is the clause of the way forward naming another target that runs the places, empty when there is none.
	orElse string
	// unsplittable names, in the way forward, what to give a tier for places whose paths hold a space.
	unsplittable string
}

// dotnetTestPlaces finds the .NET test projects.
var dotnetTestPlaces = testPlaces{
	noun: "test projects",
	list: func(root, dir string, _ langtable.Row) ([]string, error) {
		return dotnetimpact.TestProjects(root, dir)
	},
	reaches:      tierRunsProject,
	asTargets:    func(projects []string) []string { return projects },
	orElse:       ", or name there a solution file that lists them",
	unsplittable: "a solution file that lists them",
}

// importTestPlaces returns the test files a runner finds by the row's test-file names.
// dropsDir reports whether an absolute directory is one the language's tools write.
// matches reports whether the runner runs the test file when it is given target.
func importTestPlaces(dropsDir func(dir string) bool, matches func(target, file string) bool) testPlaces {
	return testPlaces{
		noun: "test files in",
		list: func(root, dir string, row langtable.Row) ([]string, error) {
			var files []string
			from := filepath.Join(root, filepath.FromSlash(dir))
			err := importimpact.WalkFiles(root, dir, row, importimpact.TrackedIn(root), dropsDir, func(file string) error {
				rel, err := filepath.Rel(from, file)
				if err != nil {
					return err
				}
				if rel = filepath.ToSlash(rel); row.NamesTestFile(rel) {
					files = append(files, rel)
				}
				return nil
			})
			return files, err
		},
		// A command without targets, and targets that hold an option, do not tell which files run.
		reaches: func(_ string, tier gateslot.Tier, file string) bool {
			return !gateslot.HoldsTargets(tier.Command) || slices.ContainsFunc(strings.Fields(tier.AllTargets), func(target string) bool {
				return strings.HasPrefix(target, "-") || matches(strings.TrimPrefix(target, "./"), file)
			})
		},
		asTargets:    outermostDirs,
		unsplittable: "a directory above them whose path holds no space",
	}
}

// pytestRuns reports whether pytest, given the path target, collects the test file.
func pytestRuns(target, file string) bool {
	target, _, _ = strings.Cut(target, "::")
	return impactset.UnderFolder(path.Clean(target), file)
}

// vitestRuns reports whether vitest, given the filter target, runs the test file.
// The file's path holds the filter, in any case of its letters.
func vitestRuns(target, file string) bool {
	return strings.Contains(strings.ToLower(file), strings.ToLower(target))
}

// outermostDirs returns the directories of files, leaving out one that lies in another, in path order.
// A file of the top directory stands for itself.
func outermostDirs(files []string) []string {
	var dirs []string
	for _, file := range files {
		if dir := path.Dir(file); dir != "." {
			file = dir
		}
		dirs = append(dirs, file)
	}
	slices.Sort(dirs)
	dirs = slices.Compact(dirs)
	return slices.DeleteFunc(slices.Clone(dirs), func(dir string) bool {
		return slices.ContainsFunc(dirs, func(outer string) bool { return outer != dir && impactset.UnderFolder(outer, dir) })
	})
}

// solutionFilterExtension is the extension of a file that names some of the projects of one solution.
const solutionFilterExtension = ".slnf"

// tierRunsProject reports whether a whole run of tier runs the test project.
// dir is the absolute directory the tier runs in, and project a slash path relative to it.
func tierRunsProject(dir string, tier gateslot.Tier, project string) bool {
	if gateslot.HoldsTargets(tier.Command) {
		return targetsRunProject(dir, strings.Fields(tier.AllTargets), project)
	}
	return commandRunsProject(dir, tier.Command, project)
}

// commandRunsProject reports whether command, which takes no targets, runs the test project.
// dir is the absolute directory it runs in, and project a slash path relative to it.
// A project file it names matches by the end of its path.
func commandRunsProject(dir, command, project string) bool {
	words := strings.Fields(command)
	// The subcommand can share its name with a directory of test projects.
	words = words[slices.Index(words, "test")+1:]
	files, runs := projectFilesAmong(dir, words, project)
	return runs || namesProject(files, project)
}

// targetsRunProject reports whether a run of targets runs the test project.
// dir is the absolute directory it runs in, and project a slash path relative to it.
// A project file among targets is a path from dir.
func targetsRunProject(dir string, targets []string, project string) bool {
	files, runs := projectFilesAmong(dir, targets, project)
	return runs || slices.ContainsFunc(files, func(named string) bool {
		if slices.Contains(builtAssemblyExtensions, strings.ToLower(path.Ext(named))) {
			return namesProject([]string{named}, project)
		}
		return strings.EqualFold(resolveRunDir(dir, filepath.FromSlash(named)), filepath.Join(dir, filepath.FromSlash(project)))
	})
}

// projectFilesAmong returns the project and built assembly files that words name, as slash paths.
// dir is the absolute directory the words are read in, and project a slash path relative to it.
// runs reports whether the words run the test project whatever those files are.
// A solution file or solution filter among them runs the projects it lists,
// and a directory what the project and solution files directly in it run.
// Words that name no project, solution or built assembly file run every project, since they do not tell which.
func projectFilesAmong(dir string, words []string, project string) (files []string, runs bool) {
	namesSolution := false
	for _, word := range words {
		for _, named := range filesNamedBy(dir, strings.ReplaceAll(strings.Trim(word, `"'`), `\`, "/")) {
			switch extension := strings.ToLower(path.Ext(named)); {
			case slices.Contains(solutionFileExtensions, extension):
				namesSolution = true
				if solutionLists(dir, named, project) {
					return nil, true
				}
			case extension == solutionFilterExtension:
				namesSolution = true
				if solutionFilterLists(dir, named, project) {
					return nil, true
				}
			case slices.Contains(projectFileExtensions, extension), slices.Contains(builtAssemblyExtensions, extension):
				files = append(files, named)
			case path.Clean(named) == path.Dir(project):
				return nil, true
			}
		}
	}
	return files, len(files) == 0 && !namesSolution
}

// filesNamedBy returns the project and solution files directly in the directory word, as paths that open with it.
// It returns word itself when word is the top directory, no directory, or a directory holding neither.
func filesNamedBy(dir, word string) []string {
	if path.Clean(word) == "." {
		return []string{word}
	}
	entries, err := os.ReadDir(resolveRunDir(dir, filepath.FromSlash(word)))
	if err != nil {
		return []string{word}
	}
	var files []string
	for _, entry := range entries {
		extension := strings.ToLower(path.Ext(entry.Name()))
		if !entry.IsDir() && (slices.Contains(projectFileExtensions, extension) || slices.Contains(solutionFileExtensions, extension)) {
			files = append(files, path.Join(word, entry.Name()))
		}
	}
	if len(files) == 0 {
		return []string{word}
	}
	return files
}

// solutionFilterLists reports whether the solution filter lists the project; both are relative to dir.
// It is true for a filter that cannot be read, whose run fails by itself.
func solutionFilterLists(dir, filter, project string) bool {
	_, listed, err := solutionFilterProjects(resolveRunDir(dir, filepath.FromSlash(filter)))
	return err != nil || slices.ContainsFunc(listed, func(file string) bool {
		return strings.EqualFold(file, filepath.Join(dir, filepath.FromSlash(project)))
	})
}

// solutionFilterProjects returns the absolute paths of a solution filter's solution and of the projects it lists.
// file is the filter's absolute path.
func solutionFilterProjects(file string) (solution string, projects []string, err error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return "", nil, err
	}
	var content struct {
		Solution struct {
			Path     string   `json:"path"`
			Projects []string `json:"projects"`
		} `json:"solution"`
	}
	if err := json.Unmarshal(bytes.TrimPrefix(data, []byte("\uFEFF")), &content); err != nil {
		return "", nil, fmt.Errorf("decode %s: %w", file, err)
	}
	native := func(listed string) string { return filepath.FromSlash(strings.ReplaceAll(listed, `\`, "/")) }
	// The filter names its solution from its own directory, and the solution's projects from the solution's.
	solution = resolveRunDir(filepath.Dir(file), native(content.Solution.Path))
	projects = make([]string, len(content.Solution.Projects))
	for i, listed := range content.Solution.Projects {
		projects[i] = resolveRunDir(filepath.Dir(solution), native(listed))
	}
	return solution, projects, nil
}

// solutionLists reports whether the solution file lists the project; both are relative to dir.
// It is true for a solution that cannot be read, whose run fails by itself.
func solutionLists(dir, solution, project string) bool {
	file := resolveRunDir(dir, filepath.FromSlash(solution))
	data, err := os.ReadFile(file)
	if err != nil {
		return true
	}
	rel, err := filepath.Rel(filepath.Dir(file), filepath.Join(dir, filepath.FromSlash(project)))
	if err != nil {
		return true
	}
	text := strings.ToLower(strings.ReplaceAll(string(data), `\`, "/"))
	return strings.Contains(text, `"`+strings.ToLower(filepath.ToSlash(rel))+`"`)
}

// unreachedTestLines returns one stderr line per run directory in which a whole run of runs leaves tests out:
// those of cfg's own language that no whole run of a declared tier reaches, a manual one included.
// A call of explicit targets, one with words after `--` and one in a checkout of a base get none.
// Neither does a call that runs marked or guard tests alone.
func unreachedTestLines(cfg gateslot.Config, request testRequest, runs []tierRun, sc scope) []string {
	places := scopeKindOf(cfg).tests
	if places.list == nil || slices.Contains([]string{scopeTargets, scopeMarked, scopeGuardsOnly}, sc.form) || len(request.args) > 0 || request.checkoutRoot != "" {
		return nil
	}
	var lines, seen []string
	for _, run := range runs {
		whole := sc.forTier(run.number).whole || run.tier.NoCarry
		if run.guardStep || run.vetStep || run.noCode || !whole || isOtherLanguageTier(cfg, run.number) || !gateslot.HoldsTargets(run.tier.Command) {
			continue
		}
		folder, inside := tierFolder(request.root, run.tier.Dir)
		if !inside || slices.Contains(seen, folder) {
			continue
		}
		seen = append(seen, folder)
		listed, err := places.list(request.root, folder, cfg.Language())
		if err != nil {
			logger.Warn("gate test: could not list the tests under a tier's directory, so none its targets miss is named", "tier", tierName(run.number), "dir", folder, "cause", err)
			continue
		}
		missed := slices.DeleteFunc(listed, func(place string) bool {
			return someTierReaches(cfg, places, request.root, path.Join(folder, place))
		})
		if len(missed) == 0 {
			continue
		}
		targets := places.asTargets(missed)
		lines = append(lines, fmt.Sprintf("gate test: no target of a declared tier reaches the %s %s, so the whole run of %s leaves them out and none of their tests ran; "+
			"way forward: %s; a session that is not the prime names them to its parent",
			places.noun, strings.Join(targets, ", "), tierName(run.number), addTargetsWayForward(cfg, run, places, targets)))
	}
	return lines
}

// addTargetsWayForward returns how to make the tier of run also run targets.
// It gives the new value of the tier's targets only when that value runs:
// the value cannot hold a path with a space, nor an option beside several targets that each need a command of their own.
func addTargetsWayForward(cfg gateslot.Config, run tierRun, places testPlaces, targets []string) string {
	const when = "when they should run, add them once the change that holds them has landed"
	key := tierKeyName(tierName(run.number), tierAllTargetsLeaf)
	held := strings.Fields(run.tier.AllTargets)
	switch {
	case scopeKindOf(cfg).oneTargetPerInvocation && slices.ContainsFunc(held, optionWord.MatchString):
		return fmt.Sprintf("%s: from the prime, move the options of %s into the tier's command, then add %s to that key", when, key, strings.Join(targets, " "))
	case slices.ContainsFunc(targets, func(target string) bool { return strings.Contains(target, " ") }):
		return fmt.Sprintf("%s, by naming in %s from the prime %s", when, key, places.unsplittable)
	}
	return fmt.Sprintf("%s, with lym config gate --set '%s.%s.%s=%s' from the prime%s",
		when, tiersKey, tierName(run.number), tierAllTargetsLeaf, strings.Join(append(held, targets...), " "), places.orElse)
}

// someTierReaches reports whether a whole run of a declared tier of cfg's own language runs the place.
// place is a slash path relative to root.
func someTierReaches(cfg gateslot.Config, places testPlaces, root, place string) bool {
	return slices.ContainsFunc(cfg.TierNumbers(), func(number int) bool {
		tier := cfg.Tiers[tierName(number)]
		folder, inside := tierFolder(root, tier.Dir)
		if !inside || isOtherLanguageTier(cfg, number) || !impactset.UnderFolder(folder, place) {
			return false
		}
		return places.reaches(filepath.Join(root, filepath.FromSlash(folder)), tier, strings.TrimPrefix(place, folder+"/"))
	})
}
