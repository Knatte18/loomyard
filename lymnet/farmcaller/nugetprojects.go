// nugetprojects.go reads the solution and project files of a .NET worktree:
// which projects a run's commands reach, and which packages a project's tool references and versioned SDKs need.

package farmcaller

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
)

// dotnetProgram is the program whose commands name solution and project files.
const dotnetProgram = "dotnet"

// The solution file formats: the classic line format, the XML one and the filter that picks projects of a solution.
const (
	classicSolutionSuffix = ".sln"
	xmlSolutionSuffix     = ".slnx"
	solutionFilterSuffix  = ".slnf"
)

// The elements of a project file that name another project, a tool's package, a file read into it and a project SDK.
// The root element and an import may name an SDK too.
const (
	projectReferenceElement = "ProjectReference"
	toolReferenceElement    = "DotNetCliToolReference"
	importElement           = "Import"
	sdkElement              = "Sdk"
	projectRootElement      = "Project"
)

// toolRestoresDirName is the directory of a global packages folder that holds the restore results of tool references.
// It lies beside the packages, with a directory per tool, version and target framework.
const toolRestoresDirName = ".tools"

// sharedBuildFiles are the files MSBuild reads into each project at or below their directory, the nearest of each name.
var sharedBuildFiles = []string{"Directory.Build.props", "Directory.Build.targets", "Directory.Packages.props"}

// unreadFileSuffixes end the names of the files a dotnet command takes whose projects this package does not read.
var unreadFileSuffixes = []string{".proj"}

// valuelessOptions are the options of a dotnet command that take no value, so a word after one is not theirs.
var valuelessOptions = []string{
	"--no-restore", "--no-build", "--nologo", "--no-incremental", "--no-dependencies", "--force", "--blame", "--list-tests",
}

// solutionProjectLine matches the line of a classic solution file that names a project, with its path.
var solutionProjectLine = regexp.MustCompile(`(?m)^\s*Project\("[^"]*"\)\s*=\s*"[^"]*",\s*"([^"]+)"`)

// fileAboveImport matches the path of an import that names the nearest file above the importing one.
// It captures that file's name, whether or not the arguments are quoted.
var fileAboveImport = regexp.MustCompile(
	`^\$\(\[MSBuild\]::GetPathOfFileAbove\(\s*'?([^'$,\s()]+)'?\s*,\s*'?\$\(MSBuildThisFileDirectory\)\.\.[/\\]?'?\s*\)\)$`)

// projectItem is one project or tool reference of a project, or one project SDK it names with a version.
// An SDK's element is sdkElement, whichever element names it.
type projectItem struct {
	element string
	include string
	version string
	// file is the file that holds the item.
	file string
}

// isProjectFile reports whether name is the name of a .NET project file.
func isProjectFile(name string) bool {
	return hasSuffixFold(name, projectFileSuffixes...)
}

// hasSuffixFold reports whether name ends with one of the lower-case suffixes, whatever the case of its letters.
func hasSuffixFold(name string, suffixes ...string) bool {
	lower := strings.ToLower(name)
	return slices.ContainsFunc(suffixes, func(suffix string) bool { return strings.HasSuffix(lower, suffix) })
}

// reachedProjects returns the paths of the project files that commands build, with every project those reference.
// It reports false when the files do not tell, as for no command, a script or a reference MSBuild must evaluate.
func reachedProjects(commands []RunCommand) (map[string]bool, bool) {
	var pending []string
	for _, command := range commands {
		named, known := namedProjects(command)
		if !known {
			return nil, false
		}
		pending = append(pending, named...)
	}
	if len(pending) == 0 {
		return nil, false
	}
	reached := map[string]bool{}
	for len(pending) > 0 {
		project := pending[len(pending)-1]
		pending = pending[:len(pending)-1]
		if reached[project] || !isRegularFile(project) {
			continue
		}
		reached[project] = true
		referenced, known := referencedProjects(project)
		if !known {
			return nil, false
		}
		pending = append(pending, referenced...)
	}
	return reached, true
}

// builtProjects returns the sorted paths of the project files that commands build, with every project those reference.
// When the files do not tell what commands build, every project of the worktree counts, with those it references.
func builtProjects(root string, commands []RunCommand) ([]string, error) {
	reached, known := reachedProjects(commands)
	if !known {
		var err error
		if reached, err = projectsWithReferences(root); err != nil {
			return nil, fmt.Errorf("the .NET projects of the worktree cannot be read: %w", err)
		}
	}
	return slices.Sorted(maps.Keys(reached)), nil
}

// checkProjects returns an error naming a project that commands build and no farm can be sent or can restore.
// Such is one from outside the worktree at root.
// So is one with no lock file whose restore took a version that only a package source tells.
func checkProjects(root string, commands []RunCommand) error {
	projects, err := builtProjects(root, commands)
	if err != nil {
		return err
	}
	for _, project := range projects {
		if relative, err := filepath.Rel(root, project); err != nil || !filepath.IsLocal(relative) {
			return fmt.Errorf("the run builds the project %s, which lies outside the worktree, and a farm is sent the worktree alone",
				lockPathInWorktree(root, project))
		}
	}
	return checkUnlockedVersions(projects)
}

// projectsWithReferences returns the paths of the project files in the worktree at root.
// Every project those reference is among them.
// Of a project's references, those only MSBuild can tell are not among them.
func projectsWithReferences(root string) (map[string]bool, error) {
	projects := map[string]bool{}
	err := filepath.WalkDir(root, func(file string, entry fs.DirEntry, err error) error {
		if err != nil {
			return skipUnreadableDir(root, file, entry, err)
		}
		if entry.IsDir() {
			if file != root && slices.Contains(skippedDirNames, entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !isProjectFile(entry.Name()) {
			return nil
		}
		projects[file] = true
		referenced, _ := referencedProjects(file)
		for _, project := range referenced {
			if isRegularFile(project) {
				projects[project] = true
			}
		}
		return nil
	})
	return projects, err
}

// namedProjects returns the project files command names, itself or through a solution file.
// A command that names no file takes the one of its directory.
// A command of a built assembly names none.
// It reports false for a command whose projects its words do not tell.
// A directory word that may be an option's value is one such case.
func namedProjects(command RunCommand) ([]string, bool) {
	files, known := namedBuildFiles(command)
	if !known {
		return nil, false
	}
	var projects []string
	for _, file := range files {
		found, known := projectsOfFile(file)
		if !known {
			return nil, false
		}
		projects = append(projects, found...)
	}
	return projects, true
}

// namedBuildFiles returns the solution and project files command builds, as its words or its directory name them.
// A command of a built assembly names none.
// It reports false for a command whose files its words do not tell.
func namedBuildFiles(command RunCommand) ([]string, bool) {
	words := wordsOf(command)
	program := slices.IndexFunc(words, func(word shellWord) bool { return !strings.Contains(word.text, "=") })
	if program < 0 || words[program].text != dotnetProgram || holdFurtherCommand(words) {
		return nil, false
	}
	var files []string
	namesAssembly := false
	for index, argument := range words[program+1:] {
		word := argument.text
		// The first word is the verb, which may share its name with a directory.
		if index == 0 || word == "" || strings.HasPrefix(word, "-") || strings.Contains(word, "=") {
			continue
		}
		file := worktreePath(command.Dir, word)
		switch {
		case strings.Contains(word, "$"):
			return nil, false
		case hasSuffixFold(word, unreadFileSuffixes...):
			return nil, false
		case hasSuffixFold(word, ".dll", ".exe"):
			namesAssembly = true
			continue
		case hasSuffixFold(word, classicSolutionSuffix, xmlSolutionSuffix, solutionFilterSuffix), isProjectFile(word):
			if !isRegularFile(file) {
				return nil, false
			}
		default:
			held := buildFilesOf(file)
			if len(held) == 0 {
				continue
			}
			// The word before may be an option that takes this one as its value.
			previous := words[program+index].text
			mayBeValue := strings.HasPrefix(previous, "-") && !strings.ContainsAny(previous, "=:") &&
				!slices.Contains(valuelessOptions, previous)
			if mayBeValue || len(held) > 1 {
				return nil, false
			}
			file = held[0]
		}
		files = append(files, file)
	}
	if len(files) > 0 || namesAssembly {
		return files, true
	}
	held := buildFilesOf(command.Dir)
	return held, len(held) == 1
}

// wordsOf returns the words of command as its program gets them, so a quoted name that holds a space is one word.
func wordsOf(command RunCommand) []shellWord {
	shellText := len(command.Words) - command.RawWords
	return withRawWords(shellWords(strings.Join(command.Words[:shellText], " ")), command.Words[shellText:])
}

// holdFurtherCommand reports whether words, those of a shell line, hold a command besides the first.
// A command substitution is such a command.
func holdFurtherCommand(words []shellWord) bool {
	return slices.ContainsFunc(words[:len(words)-1], func(word shellWord) bool { return word.last }) ||
		slices.ContainsFunc(words, func(word shellWord) bool {
			return strings.Contains(word.text, "`") || strings.Contains(word.text, "$(")
		})
}

// buildFilesOf returns the solution and project files that lie in the directory dir.
// It returns none for a dir that is no readable directory.
func buildFilesOf(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var files []string
	for _, entry := range entries {
		if !entry.IsDir() && (isProjectFile(entry.Name()) || hasSuffixFold(entry.Name(), classicSolutionSuffix, xmlSolutionSuffix)) {
			files = append(files, filepath.Join(dir, entry.Name()))
		}
	}
	return files
}

// projectsOfFile returns the project files that file, a solution, solution filter or project file, stands for.
// It reports false for a file that cannot be read.
func projectsOfFile(file string) ([]string, bool) {
	if isProjectFile(file) {
		return []string{file}, isRegularFile(file)
	}
	if hasSuffixFold(file, solutionFilterSuffix) {
		return projectsOfFilter(file)
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, false
	}
	var named []string
	if hasSuffixFold(file, xmlSolutionSuffix) {
		err = eachElement(data, func(decoder *xml.Decoder, start xml.StartElement) error {
			if start.Name.Local != "Project" {
				return nil
			}
			for _, attribute := range start.Attr {
				if attribute.Name.Local == "Path" {
					named = append(named, attribute.Value)
				}
			}
			return nil
		})
		if err != nil {
			return nil, false
		}
	} else {
		for _, match := range solutionProjectLine.FindAllStringSubmatch(string(data), -1) {
			named = append(named, match[1])
		}
	}
	return projectPaths(filepath.Dir(file), named), true
}

// projectsOfFilter returns the project files the solution filter at file picks.
// It reports false for a file that cannot be read.
func projectsOfFilter(file string) ([]string, bool) {
	var filter struct {
		Solution struct {
			Path     string   `json:"path"`
			Projects []string `json:"projects"`
		} `json:"solution"`
	}
	if err := readJSON(file, &filter); err != nil {
		netlog.Debug("farmlisten: the projects of a solution filter are not read", "filter", file, "err", err)
		return nil, false
	}
	solution := worktreePath(filepath.Dir(file), filter.Solution.Path)
	return projectPaths(filepath.Dir(solution), filter.Solution.Projects), true
}

// projectPaths returns the paths of those of names that name a project file, each read in the directory dir.
func projectPaths(dir string, names []string) []string {
	var projects []string
	for _, name := range names {
		if isProjectFile(name) {
			projects = append(projects, worktreePath(dir, name))
		}
	}
	return projects
}

// referencedProjects returns the project files the project file at project references.
// It reports false, with none, when a file it is read from cannot be parsed.
// It also reports false when a reference is one MSBuild must evaluate, and then returns the others.
func referencedProjects(project string) ([]string, bool) {
	items, err := projectItems(project)
	if err != nil {
		netlog.Debug("farmlisten: the references of a project are not read", "project", project, "err", err)
		return nil, false
	}
	projectDir := filepath.Dir(project)
	var referenced []string
	known := true
	for _, item := range items {
		if item.element != projectReferenceElement {
			continue
		}
		for include := range strings.SplitSeq(expandDirectoryProperties(item.include, filepath.Dir(item.file), projectDir), ";") {
			include = strings.TrimSpace(include)
			if include == "" {
				continue
			}
			if strings.ContainsAny(include, "$@%*?") {
				known = false
				continue
			}
			referenced = append(referenced, worktreePath(projectDir, include))
		}
	}
	return referenced, known
}

// expandDirectoryProperties returns value with the properties that name a directory written out:
// fileDir, that of the file holding value, and projectDir, that of the project.
func expandDirectoryProperties(value, fileDir, projectDir string) string {
	return strings.NewReplacer(
		"$(MSBuildThisFileDirectory)", fileDir+"/", "$(MSBuildProjectDirectory)", projectDir,
	).Replace(value)
}

// projectItems returns the project and tool references of the project file at project, and its SDKs with a version.
// They are those of the file itself and of the nearest shared build files at or above its directory.
// Those of the files these import count too, as far as an import's path can be told without evaluating it.
func projectItems(project string) ([]projectItem, error) {
	items, _, _, err := readProject(project)
	if err != nil {
		return nil, err
	}
	return items, nil
}

// rootBuildFiles returns the project file at project and the nearest shared build files at or above its directory.
func rootBuildFiles(project string) []string {
	files := []string{project}
	for _, name := range sharedBuildFiles {
		if file, found := nearestFile(filepath.Dir(project), name); found {
			files = append(files, file)
		}
	}
	return files
}

// readProject returns the items of the project file at project and the path of every build file they are read from.
// A file that cannot be parsed is among the paths, and the error then tells why.
// doubtful reports an import whose file only MSBuild can tell, which is not among the paths.
func readProject(project string) (items []projectItem, files []string, doubtful bool, err error) {
	pending := rootBuildFiles(project)
	var failed []error
	for len(pending) > 0 {
		file := pending[0]
		pending = pending[1:]
		if slices.Contains(files, file) {
			continue
		}
		files = append(files, file)
		held, imported, unresolved, err := readBuildFile(file, filepath.Dir(project))
		if err != nil {
			failed = append(failed, fmt.Errorf("read %s: %w", file, err))
		}
		items = append(items, held...)
		pending = append(pending, imported...)
		doubtful = doubtful || unresolved
	}
	return items, files, doubtful, errors.Join(failed...)
}

// nearestFile returns the path of the file name in the directory dir or the nearest one above it that holds one.
func nearestFile(dir, name string) (string, bool) {
	for {
		if file := filepath.Join(dir, name); isRegularFile(file) {
			return file, true
		}
		if dir == filepath.Dir(dir) {
			return "", false
		}
		dir = filepath.Dir(dir)
	}
}

// readBuildFile returns what file, read for the project in the directory projectDir, holds:
// its project and tool references, its SDKs with a version and the files it imports.
// doubtful reports an import whose file only MSBuild can tell.
func readBuildFile(file, projectDir string) (items []projectItem, imported []string, doubtful bool, err error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, nil, false, err
	}
	fileDir := filepath.Dir(file)
	err = eachElement(data, func(decoder *xml.Decoder, start xml.StartElement) error {
		for _, sdk := range versionedSDKs(start) {
			items = append(items, projectItem{element: sdkElement, include: sdk.Name, version: sdk.Version, file: file})
		}
		switch start.Name.Local {
		case importElement:
			path, unresolved := importedFile(start, fileDir, projectDir)
			if path != "" {
				imported = append(imported, path)
			}
			doubtful = doubtful || unresolved
		case projectReferenceElement, toolReferenceElement:
			var reference struct {
				Include        string `xml:"Include,attr"`
				Version        string `xml:"Version,attr"`
				VersionElement string `xml:"Version"`
			}
			if err := decoder.DecodeElement(&reference, &start); err != nil {
				return err
			}
			version := reference.Version
			if version == "" {
				version = reference.VersionElement
			}
			items = append(items, projectItem{
				element: start.Name.Local, include: reference.Include, version: strings.TrimSpace(version), file: file,
			})
		}
		return nil
	})
	return items, imported, doubtful, err
}

// importedFile returns the file that the import element start, of a file in the directory fileDir, reads.
// The file is empty for an import of an SDK's file and of a file that does not exist.
// doubtful reports a path only MSBuild can tell, whose file is empty too.
func importedFile(start xml.StartElement, fileDir, projectDir string) (file string, doubtful bool) {
	var path string
	for _, attribute := range start.Attr {
		switch attribute.Name.Local {
		case "Sdk":
			return "", false
		case "Project":
			path = strings.TrimSpace(attribute.Value)
		}
	}
	if above := fileAboveImport.FindStringSubmatch(path); above != nil {
		if fileDir == filepath.Dir(fileDir) {
			return "", false
		}
		file, _ = nearestFile(filepath.Dir(fileDir), above[1])
		return file, false
	}
	path = expandDirectoryProperties(path, fileDir, projectDir)
	if strings.ContainsAny(path, "$*?") {
		return "", true
	}
	if file = worktreePath(fileDir, path); path == "" || !isRegularFile(file) {
		return "", false
	}
	return file, false
}

// eachElement calls visit with each start element of the XML document data, in order.
// visit may read the element from the decoder it is given.
func eachElement(data []byte, visit func(decoder *xml.Decoder, start xml.StartElement) error) error {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if start, ok := token.(xml.StartElement); ok {
			if err := visit(decoder, start); err != nil {
				return err
			}
		}
	}
}

// worktreePath returns the path that name, written with either slash, has when it is read in the directory dir.
func worktreePath(dir, name string) string {
	name = filepath.FromSlash(strings.ReplaceAll(name, `\`, "/"))
	if filepath.IsAbs(name) {
		return filepath.Clean(name)
	}
	return filepath.Join(dir, name)
}

// addItems adds the packages of the tool references and the SDKs of the project file at project.
// It adds none when a file the project is read from cannot be parsed.
func (r restoredPackages) addItems(project string) error {
	items, err := projectItems(project)
	if err != nil {
		netlog.Debug("farmlisten: the tool references and SDKs of a project are not read", "project", project, "err", err)
		return nil
	}
	r.addSDKs(project, items)
	return r.addTools(project, items)
}

// addTools adds the packages that a restore of the project file at project reads for the tool references of items.
// They are each tool's own and those its restore result in the global packages folder names.
// A tool whose version is not written out is left out.
// So is one whose package the project's folders lack after a restore that is newer than the file naming the tool.
// No lock file holds for a tool's restore, whatever lies beside the project.
func (r restoredPackages) addTools(project string, items []projectItem) error {
	list := packagesFolders(project)
	for _, item := range items {
		if item.element != toolReferenceElement {
			continue
		}
		version, _ := minimumVersion(item.version)
		tool := farmwire.Dependency{Name: strings.TrimSpace(item.include), Version: normalizedVersion(version)}
		dir, ok := farmlang.NuGetPackageDir(tool)
		if !ok {
			netlog.Debug("farmlisten: a tool reference names no one package version", "project", project, "tool", item.include, "version", item.version)
			continue
		}
		// The text of a reference tells neither a condition nor a removal, so a restore may never fetch its package.
		if _, held := list.holding(tool); !held && restoredSince(project, item.file) {
			netlog.Debug("farmlisten: a tool's package is not in the packages folder", "project", project, "tool", tool.Name, "version", tool.Version)
			continue
		}
		r.in(list).add(tool.Name, tool.Version)
		restores := filepath.Join(list.folders()[0], toolRestoresDirName, filepath.FromSlash(dir))
		frameworks, err := os.ReadDir(restores)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		for _, framework := range frameworks {
			result := filepath.Join(restores, framework.Name(), assetsFileName)
			if !isRegularFile(result) {
				continue
			}
			var assets projectAssets
			if err := readJSON(result, &assets); err != nil {
				return err
			}
			r.addAssets(assets, list)
		}
	}
	return nil
}

// restoredSince reports whether the restore result of the project file at project is not older than the file at file.
func restoredSince(project, file string) bool {
	written, err := os.Stat(file)
	if err != nil {
		return false
	}
	restored, err := os.Stat(filepath.Join(filepath.Dir(project), objDirName, assetsFileName))
	return err == nil && !restored.ModTime().Before(written.ModTime())
}

// packagesFolders returns the folders a restore of the project file at project reads packages from.
// They are those its restore result names, or else NuGet's default for this process.
func packagesFolders(project string) folderList {
	if list := restoredAssets(filepath.Dir(project)).folders(); list != "" {
		return list
	}
	return listFolders(defaultPackagesFolder())
}

// defaultPackagesFolder returns NuGet's global packages folder for this process when no setting file names another.
func defaultPackagesFolder() string {
	if folder := os.Getenv("NUGET_PACKAGES"); folder != "" {
		return folder
	}
	home, err := os.UserHomeDir()
	if err != nil {
		netlog.Debug("farmlisten: this user's home is unknown, so no default NuGet packages folder is read", "err", err)
	}
	return filepath.Join(home, ".nuget", "packages")
}

// normalizedVersion returns version as NuGet names a package's directory:
// with at least three numbers, none with leading zeros, and with a fourth only when it is not zero.
func normalizedVersion(version string) string {
	numbers, label := version, ""
	if at := strings.IndexAny(version, "-+"); at >= 0 {
		numbers, label = version[:at], version[at:]
	}
	if numbers == "" {
		return version
	}
	parts := strings.Split(numbers, ".")
	for len(parts) < 3 {
		parts = append(parts, "0")
	}
	for i, part := range parts {
		if number, err := strconv.ParseUint(part, 10, 64); err == nil {
			parts[i] = strconv.FormatUint(number, 10)
		}
	}
	if len(parts) == 4 && parts[3] == "0" {
		parts = parts[:3]
	}
	// Build metadata after a plus sign is no part of the directory's name.
	label, _, _ = strings.Cut(label, "+")
	return strings.Join(parts, ".") + label
}
