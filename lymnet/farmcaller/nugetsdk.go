// nugetsdk.go finds the packages of a .NET worktree that no restore result and no lock file names:
// the project SDKs its project and global.json files name and the tools of its tool manifests.

package farmcaller

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netlog"
)

// The files of a .NET worktree that name packages by version for every project below them.
const (
	// globalJSONName is the file whose msbuild-sdks give the version of each project SDK a project names without one.
	globalJSONName = "global.json"
	// toolManifestName is the file whose tools `dotnet tool restore` installs.
	toolManifestName = "dotnet-tools.json"
)

// versionFileNames are the names of the files that name packages by version for every project below them.
var versionFileNames = []string{globalJSONName, toolManifestName}

// jsonStringOrComment matches a JSON string, or a `//` or `/* */` comment outside one.
var jsonStringOrComment = regexp.MustCompile(`"(?:[^"\\]|\\.)*"|//[^\n]*|(?s:/\*.*?\*/)`)

// versionedSDKs returns the project SDKs that start, an element of a project file, names with their version.
// An SDK named without one is the SDK's own or one a global.json gives the version of.
func versionedSDKs(start xml.StartElement) []farmwire.Dependency {
	attributes := map[string]string{}
	for _, attribute := range start.Attr {
		attributes[attribute.Name.Local] = strings.TrimSpace(attribute.Value)
	}
	var named []farmwire.Dependency
	switch start.Name.Local {
	case projectRootElement:
		for sdk := range strings.SplitSeq(attributes["Sdk"], ";") {
			name, version, _ := strings.Cut(strings.TrimSpace(sdk), "/")
			named = append(named, farmwire.Dependency{Name: name, Version: version})
		}
	case importElement:
		named = append(named, farmwire.Dependency{Name: attributes["Sdk"], Version: attributes["Version"]})
	case sdkElement:
		named = append(named, farmwire.Dependency{Name: attributes["Name"], Version: attributes["Version"]})
	}
	return slices.DeleteFunc(named, func(sdk farmwire.Dependency) bool { return sdk.Name == "" || sdk.Version == "" })
}

// addSDKs adds the packages of the project SDKs of items, which the project file at project names.
// One that no packages folder of this machine holds is left out.
func (r restoredPackages) addSDKs(project string, items []projectItem) {
	lists := []folderList{packagesFolders(project), listFolders(defaultPackagesFolder())}
	for _, item := range items {
		if item.element == sdkElement {
			r.addHeld(farmwire.Dependency{Name: item.include, Version: normalizedVersion(item.version)}, lists)
		}
	}
}

// addVersionFiles adds the packages that files, each a global.json or a tool manifest, name.
// Each is taken from the first of lists that holds it, or else from this process's global packages folder.
// One that none of these holds is left out, and so are those of a file that cannot be read.
func (r restoredPackages) addVersionFiles(files []string, lists []folderList) {
	lists = append(slices.Clone(lists), listFolders(defaultPackagesFolder()))
	for _, file := range files {
		named, err := packagesOfVersionFile(file)
		if err != nil {
			netlog.Warn("farmlisten: the packages a file of the worktree names are not read", "file", file, "err", err)
			continue
		}
		for name, version := range named {
			r.addHeld(farmwire.Dependency{Name: name, Version: normalizedVersion(version)}, lists)
		}
	}
}

// packagesOfVersionFile returns the versions of the packages that file, a global.json or a tool manifest, names, by id.
func packagesOfVersionFile(file string) (map[string]string, error) {
	if filepath.Base(file) == globalJSONName {
		return sdksOfGlobalJSON(file)
	}
	var manifest struct {
		Tools map[string]struct {
			Version string `json:"version"`
		} `json:"tools"`
	}
	if err := readJSON(file, &manifest); err != nil {
		return nil, err
	}
	named := make(map[string]string, len(manifest.Tools))
	for name, tool := range manifest.Tools {
		named[name] = tool.Version
	}
	return named, nil
}

// sdksOfGlobalJSON returns the versions of the msbuild-sdks of the global.json at file, by id.
// The file may hold comments.
func sdksOfGlobalJSON(file string) (map[string]string, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return nil, err
	}
	plain := jsonStringOrComment.ReplaceAllFunc(bytes.TrimPrefix(data, []byte(byteOrderMark)), func(match []byte) []byte {
		if match[0] == '"' {
			return match
		}
		return []byte(" ")
	})
	var global struct {
		SDKs map[string]string `json:"msbuild-sdks"`
	}
	if err := json.Unmarshal(plain, &global); err != nil {
		return nil, fmt.Errorf("decode %s: %w", file, err)
	}
	return global.SDKs, nil
}
