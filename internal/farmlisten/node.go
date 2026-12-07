// node.go holds the hub's code for the node-dist toolchain kind: an official Node.js Linux distribution.
// The kind reads it from the node program on PATH and sends it with node and npm alone.

package farmlisten

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/farmwire"
)

// npmPackageDir is the slash path of npm's package in an official Node.js distribution.
const npmPackageDir = "lib/node_modules/npm"

// nodeDistLayout are the slash paths an official Node.js Linux tarball holds, which a node-dist root must hold.
// Node's install script puts node in bin and npm's package under lib/node_modules,
// and the binary target of Node's Makefile copies LICENSE to the top level.
var nodeDistLayout = []string{"bin/node", npmPackageDir, "LICENSE"}

// keptNodeDistEntries are the slash paths of a node-dist distribution that travel to a farm.
// Everything below each travels too.
var keptNodeDistEntries = []string{"bin/node", npmPackageDir}

// npmCLIFiles maps each npm program of a node-dist bin directory to the JavaScript file it runs in npm's package.
var npmCLIFiles = map[string]string{"npm": "npm-cli.js", "npx": "npx-cli.js"}

// systemNodeRoots are the roots where a system package installs node beside the machine's other programs.
var systemNodeRoots = []string{"/usr", "/usr/local"}

// nodeDistWayForward is the way forward when the node program on PATH is no node-dist toolchain.
const nodeDistWayForward = "way forward: put on the PATH the hub's gate calls run with the bin directory of an official Node tarball " +
	"from nodejs.org, or the node that nvm or fnm installs from one"

// nodeDistToolchain is an official Node.js Linux distribution, laid out as nodejs.org's tarball.
// Its farm block's first program is node's.
type nodeDistToolchain struct{}

// callerToolchain implements hubToolchain.
// The version is what `node --version` prints, such as v20.11.1.
// The root is the distribution two levels above the node program on PATH, resolved through its links.
func (nodeDistToolchain) callerToolchain(ctx context.Context, language farmwire.Language, programs []string, dir string) (farmwire.Toolchain, string, error) {
	found, err := exec.LookPath(programs[0])
	if err != nil {
		return farmwire.Toolchain{}, "", fmt.Errorf("farmlisten: find %s: %w; %s", programs[0], err, nodeDistWayForward)
	}
	resolved, err := filepath.EvalSymlinks(found)
	if err != nil {
		return farmwire.Toolchain{}, "", fmt.Errorf("farmlisten: resolve %s: %w", found, err)
	}
	root, err := nodeDistRoot(programs[0], resolved)
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	version, err := runToolchain(ctx, dir, resolved, "--version")
	if err != nil {
		return farmwire.Toolchain{}, "", err
	}
	return farmwire.Toolchain{Language: language, Version: strings.TrimSpace(version)}, root, nil
}

// nodeDistRoot returns the root of the official Node.js distribution whose node program resolves to resolved.
// program is node's name, and resolved the path the program on PATH resolves to through its links.
// It returns an error, naming the way forward, for a root of /usr or /usr/local, where a system package installs node.
// The name the program resolves to there does not matter, so a Debian system's nodejs gets this error too.
// It does so too for a version manager's shim: a program elsewhere that resolves to another name.
// It does so too for a root not laid out as the tarball, such as the directory of a shim script.
// Bound: the layout does not prove node self-contained.
// A build laid out alike whose node links libraries the farm lacks fails on the farm instead of staying local.
func nodeDistRoot(program, resolved string) (string, error) {
	root := filepath.Dir(filepath.Dir(resolved))
	if slices.Contains(systemNodeRoots, root) {
		return "", fmt.Errorf("farmlisten: %s lies in %s, where a system package installs node; %s", resolved, root, nodeDistWayForward)
	}
	if filepath.Base(resolved) != program {
		return "", fmt.Errorf("farmlisten: %s resolves to %s, a version manager's shim rather than node itself; %s", program, resolved, nodeDistWayForward)
	}
	for _, entry := range nodeDistLayout {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(entry))); err != nil {
			return "", fmt.Errorf("farmlisten: %s lacks %s, so it is not laid out as an official Node tarball, as a version manager's shim is not; %s",
				root, entry, nodeDistWayForward)
		}
	}
	return root, nil
}

// keepsDistributionEntry implements hubToolchain: node, npm's package, and the directories above them.
func (nodeDistToolchain) keepsDistributionEntry(farmwire.Toolchain) func(string) bool {
	return func(name string) bool {
		return slices.ContainsFunc(keptNodeDistEntries, func(kept string) bool {
			return name == kept || strings.HasPrefix(kept, name+"/") || strings.HasPrefix(name, kept+"/")
		})
	}
}

// carriedFiles implements hubToolchain: a Node distribution carries nothing from outside it.
func (nodeDistToolchain) carriedFiles([]string) (map[string]string, error) {
	return nil, nil
}

// writtenPrograms implements hubToolchain: bin/npm and bin/npx, as scripts that run npm's JavaScript file of each.
// The tarball's own are links into npm's package, and npm's file finds the rest of npm from its own path,
// so a copy in bin fails to load it.
func (nodeDistToolchain) writtenPrograms() map[string]string {
	programs := make(map[string]string, len(npmCLIFiles))
	for program, cliFile := range npmCLIFiles {
		programs[path.Join("bin", program)] = npmLauncherScript(cliFile)
	}
	return programs
}

// npmLauncherScript returns a POSIX shell script that runs cliFile of npm's package with the node beside the script.
// It takes its own directory from $0 by parameter expansion, so it runs with no other program on PATH.
func npmLauncherScript(cliFile string) string {
	return "#!/bin/sh\n" +
		`bin="${0%/*}"` + "\n" +
		`exec "$bin/node" "$bin/../` + path.Join(npmPackageDir, "bin", cliFile) + `" "$@"` + "\n"
}

// dependencyProgram implements hubToolchain: the npm program on PATH.
func (nodeDistToolchain) dependencyProgram(string) string {
	return "npm"
}

// anchorWayForward implements hubToolchain.
func (nodeDistToolchain) anchorWayForward() string {
	return "put node from an official Node tarball, or one nvm or fnm installs, on the PATH the hub's gate calls run with"
}
