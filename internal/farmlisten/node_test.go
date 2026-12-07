// node_test.go covers which node program's distribution a farm can be sent under the node-dist toolchain kind.
// It also holds the node-dist fixtures the stream tests share.

package farmlisten_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmlisten"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// nodeTable is a language table whose one row's farm block names the node-dist toolchain kind.
const nodeTable = `
languages:
  - name: node
    files:
      source_extensions: [.js]
      fixture_dirs: []
      tool_paths: []
      shell_guard_extensions: []
      build_config:
        base_names: []
        extensions: []
    gate:
      scope: whole
      own_as_diff: true
      card_as_diff: false
      test_unit: ""
      red_first: none
      red_first_shared_build: false
      build_cache: none
      extras: none
    farm:
      toolchain: node-dist
      programs: [node, npm]
      version_pattern: '^v[0-9]+\.[0-9]+\.[0-9]+$'
      program_path: bin/node
      run_settings: []
      go_flags: []
      prebuilds: false
      system_packages: []
      dependencies: none
`

// writeNodeDist lays out an official Node.js Linux tarball under root, its npm and npx links into npm's package included.
// Without npm it leaves npm's package and the links out.
func writeNodeDist(t *testing.T, root string, npm bool) {
	t.Helper()
	files := map[string]string{
		"bin/node":                            "node binary",
		"include/node/node.h":                 "header",
		"share/doc/node/gdbinit":              "doc",
		"lib/node_modules/corepack/dist/a.js": "corepack",
		"LICENSE":                             "license",
		"README.md":                           "readme",
	}
	if npm {
		files["lib/node_modules/npm/bin/npm-cli.js"] = "npm cli"
		files["lib/node_modules/npm/bin/npx-cli.js"] = "npx cli"
		files["lib/node_modules/npm/package.json"] = "{}"
	}
	for rel, text := range files {
		file := filepath.Join(root, filepath.FromSlash(rel))
		mustDo(t, os.MkdirAll(filepath.Dir(file), 0o755))
		mustDo(t, os.WriteFile(file, []byte(text), 0o755))
	}
	mustDo(t, os.Symlink("../lib/node_modules/corepack/dist/a.js", filepath.Join(root, "bin", "corepack")))
	if npm {
		mustDo(t, os.Symlink("../lib/node_modules/npm/bin/npm-cli.js", filepath.Join(root, "bin", "npm")))
		mustDo(t, os.Symlink("../lib/node_modules/npm/bin/npx-cli.js", filepath.Join(root, "bin", "npx")))
	}
}

func TestNodeDistRoot(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	mustDo(t, err)
	official := filepath.Join(dir, "node-v20.11.1-linux-x64")
	writeNodeDist(t, official, true)
	noNpm := filepath.Join(dir, "node-without-npm")
	writeNodeDist(t, noNpm, false)
	shim := filepath.Join(dir, "volta", "bin", "volta-shim")
	mustDo(t, os.MkdirAll(filepath.Dir(shim), 0o755))
	mustDo(t, os.WriteFile(shim, []byte("shim"), 0o755))

	tests := []struct {
		name     string
		resolved string
		// wantRoot is the root returned for a node a farm can be sent; empty wants a refusal.
		wantRoot string
		// wantCause is a text the refusal holds.
		wantCause string
	}{
		{"AnOfficialTarball", filepath.Join(official, "bin", "node"), official, ""},
		{"ARootWithoutNpmsPackage", filepath.Join(noNpm, "bin", "node"), "", "lacks lib/node_modules/npm"},
		{"ARootOfUsr", "/usr/bin/node", "", "where a system package installs node"},
		{"ARootOfUsrLocal", "/usr/local/bin/node", "", "where a system package installs node"},
		{"ADebianNodeReachedThroughItsAlternativesLink", "/usr/bin/nodejs", "", "where a system package installs node"},
		{"AVersionManagersShim", shim, "", "a version manager's shim"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root, err := farmlisten.NodeDistRoot("node", tt.resolved)
			if tt.wantRoot != "" {
				if err != nil || root != tt.wantRoot {
					t.Errorf("NodeDistRoot(node, %q) = %q, %v; want %q", tt.resolved, root, err, tt.wantRoot)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantCause) || !strings.Contains(err.Error(), "official Node tarball") {
				t.Errorf("NodeDistRoot(node, %q) error = %v; want one holding %q and naming an official Node tarball", tt.resolved, err, tt.wantCause)
			}
		})
	}
}
