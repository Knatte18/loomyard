// packagejson.go reads the package.json files whose names for a tree's files make a derivation run whole.

package typescriptimpact

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/importimpact"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// PackageJSONName is the base name of a package manifest.
const PackageJSONName = "package.json"

// The package.json keys that let a specifier name a file by something other than its path.
const (
	importsKey    = "imports"
	workspacesKey = "workspaces"
	nameKey       = "name"
	exportsKey    = "exports"
	mainKey       = "main"
	moduleKey     = "module"
)

// packageWholeKeys are the keys that make a derivation run whole in any package.json it reads.
var packageWholeKeys = []string{importsKey, workspacesKey}

// nestedWholeKeys are the keys that do so in a package.json below the tier's directory.
// There a specifier can name the directory, and the keys decide which file it then loads.
var nestedWholeKeys = []string{importsKey, workspacesKey, mainKey, moduleKey, exportsKey}

// dependencyKeys are the package.json keys that map a package's name to where npm installs it from.
var dependencyKeys = []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies"}

// localProtocols open the version of a dependency that npm links from a directory.
var localProtocols = []string{"file:", "link:"}

// utf8BOM is the byte order mark a file may open with.
var utf8BOM = []byte("\xef\xbb\xbf")

// packageReason returns the reason a derivation runs whole for the names worktree's package.json files give, or "".
// It reads the package.json at worktree's root, in dir and below dir.
// dir is relative to the worktree, and tracked are the worktree's tracked files.
// The files a scan of row's tree skips give no reason.
// A file it cannot read, or a failed walk, is a reason too.
func packageReason(worktree, dir string, tracked importimpact.TrackedFiles, row langtable.Row) string {
	rootManifest := filepath.Join(worktree, PackageJSONName)
	reason := manifestReason(worktree, rootManifest, packageWholeKeys)
	if reason != "" {
		return reason
	}
	treeRoot := filepath.Join(worktree, filepath.FromSlash(dir))
	err := importimpact.WalkFiles(worktree, dir, row, tracked, Reader{}.DropsDir, func(file string) error {
		if reason != "" || filepath.Base(file) != PackageJSONName || file == rootManifest {
			return nil
		}
		wholeKeys := nestedWholeKeys
		if filepath.Dir(file) == treeRoot {
			wholeKeys = packageWholeKeys
		}
		reason = manifestReason(worktree, file, wholeKeys)
		return nil
	})
	if err != nil {
		return fmt.Sprintf("scan failed: %v", err)
	}
	return reason
}

// manifestReason returns the reason the package.json at the absolute path file makes a derivation run whole, or "".
// It does when it sets one of wholeKeys, sets both name and exports, or has a dependency on a local directory.
// An absent file gives no reason, and one it cannot read gives that as the reason.
func manifestReason(worktree, file string, wholeKeys []string) string {
	rel := treeRelative(worktree, file)
	data, err := os.ReadFile(file)
	if errors.Is(err, fs.ErrNotExist) {
		return ""
	}
	var fields map[string]json.RawMessage
	if err == nil {
		err = json.Unmarshal(bytes.TrimPrefix(data, utf8BOM), &fields)
	}
	if err != nil {
		return fmt.Sprintf("cannot read %s: %v", rel, err)
	}
	for _, key := range wholeKeys {
		if _, set := fields[key]; set {
			return fmt.Sprintf("%s sets %s", rel, key)
		}
	}
	_, named := fields[nameKey]
	if _, exports := fields[exportsKey]; named && exports {
		return fmt.Sprintf("%s sets %s and %s", rel, nameKey, exportsKey)
	}
	for _, key := range dependencyKeys {
		raw, set := fields[key]
		if !set {
			continue
		}
		var versions map[string]string
		if err := json.Unmarshal(raw, &versions); err != nil {
			return fmt.Sprintf("cannot read the %s of %s: %v", key, rel, err)
		}
		for _, version := range versions {
			if slices.ContainsFunc(localProtocols, func(protocol string) bool { return strings.HasPrefix(version, protocol) }) {
				return fmt.Sprintf("%s has a local directory in its %s", rel, key)
			}
		}
	}
	return ""
}
