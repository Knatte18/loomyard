// nodepackage.go implements the node-package formatter kind:
// the formatter a worktree's package manifest declares, run from its node_modules.

package sourceformat

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// packageManifest is the file whose declared packages pick the node-package kind's formatter.
const packageManifest = "package.json"

// nodeFormatter is one formatter the node-package kind may run.
// It names the package that declares it, its program under node_modules, and the arguments that come before the files.
type nodeFormatter struct {
	pkg     string
	program string
	args    []string
}

// nodeFormatters are the formatters the node-package kind runs, the first the manifest declares winning.
var nodeFormatters = []nodeFormatter{
	{pkg: "prettier", program: filepath.Join("node_modules", ".bin", "prettier"), args: []string{"--write"}},
	// Biome fails when the project's config excludes every file named to it, unless told otherwise.
	// Biome 1.5 and earlier, told so, also exits zero for a file it cannot parse, so such a file gets no note.
	{pkg: "@biomejs/biome", program: filepath.Join("node_modules", ".bin", "biome"), args: []string{"format", "--write", "--no-errors-on-unmatched"}},
}

// nodeManifest holds the package lists of a package manifest that declare a formatter.
type nodeManifest struct {
	Dependencies    map[string]string `json:"dependencies"`
	DevDependencies map[string]string `json:"devDependencies"`
}

// nodePackageTool returns the program and arguments of the first formatter, in order of preference,
// that the manifest at root declares, or the reason for a skip.
// All three results are empty for a worktree with no manifest, or a manifest that declares no formatter.
// A declared formatter whose program node_modules lacks, or a manifest that does not parse, is a skip.
func nodePackageTool(root string) (string, []string, string) {
	data, err := os.ReadFile(filepath.Join(root, packageManifest))
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, ""
	}
	if err != nil {
		return "", nil, packageManifest + " could not be read: " + err.Error()
	}
	var manifest nodeManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return "", nil, packageManifest + " does not parse: " + err.Error()
	}
	for _, candidate := range nodeFormatters {
		_, dependency := manifest.Dependencies[candidate.pkg]
		_, devDependency := manifest.DevDependencies[candidate.pkg]
		if !dependency && !devDependency {
			continue
		}
		program := filepath.Join(root, candidate.program)
		if !isFile(program) {
			return "", nil, packageManifest + " declares " + candidate.pkg + " but " + filepath.ToSlash(candidate.program) + " is absent"
		}
		return program, candidate.args, ""
	}
	return "", nil, ""
}
