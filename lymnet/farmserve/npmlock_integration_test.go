// npmlock_integration_test.go drives real npm over tarballs the npm-lock kind lays out:
// an offline `npm ci` that needs no registry metadata, from a run's own npm cache,
// linked to a read-only shared content directory that holds the tarballs under their digests alone.

package farmserve

import (
	"bytes"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// lockRegistry is the registry the test's lock names, which no machine reaches.
const lockRegistry = "https://registry.npmjs.invalid"

// packedPackage is a package tarball npm packed: its name, version and bytes.
type packedPackage struct {
	name, version string
	tarball       []byte
}

// dependency returns the npm dependency that names the tarball.
func (p packedPackage) dependency() farmwire.Dependency {
	digest := sha512.Sum512(p.tarball)
	return farmwire.Dependency{Name: p.name, Version: farmlang.NPMTarballVersion(p.version, hex.EncodeToString(digest[:]))}
}

// lockEntry returns the package's entry of a package-lock.json of version 3, with fields added to it.
func (p packedPackage) lockEntry(fields map[string]any) map[string]any {
	digest := sha512.Sum512(p.tarball)
	entry := map[string]any{
		"version":   p.version,
		"resolved":  lockRegistry + "/" + p.name + "/-/" + p.name + "-" + p.version + ".tgz",
		"integrity": "sha512-" + base64.StdEncoding.EncodeToString(digest[:]),
	}
	for key, value := range fields {
		entry[key] = value
	}
	return entry
}

// packPackage packs the package whose package.json is manifest with npm, in a directory of its own below work.
func packPackage(t *testing.T, work string, env []string, manifest map[string]any) packedPackage {
	t.Helper()
	name, version := manifest["name"].(string), manifest["version"].(string)
	source := filepath.Join(work, "src", name)
	mustDo(t, os.MkdirAll(source, 0o755))
	writeJSON(t, filepath.Join(source, "package.json"), manifest)
	mustDo(t, os.WriteFile(filepath.Join(source, "index.js"), []byte("module.exports = "+strconvQuote(name)+";\n"), 0o644))
	packed := filepath.Join(work, "packed")
	mustDo(t, os.MkdirAll(packed, 0o755))
	runNPM(t, source, env, "npm", "pack", "--ignore-scripts", "--pack-destination", packed)
	tarball, err := os.ReadFile(filepath.Join(packed, name+"-"+version+".tgz"))
	mustDo(t, err)
	return packedPackage{name: name, version: version, tarball: tarball}
}

// strconvQuote returns text as a JavaScript string literal.
func strconvQuote(text string) string {
	quoted, _ := json.Marshal(text)
	return string(quoted)
}

// writeJSON writes value to file as indented JSON.
func writeJSON(t *testing.T, file string, value any) {
	t.Helper()
	data, err := json.MarshalIndent(value, "", "  ")
	mustDo(t, err)
	mustDo(t, os.WriteFile(file, append(data, '\n'), 0o644))
}

// runNPM runs the command words in dir with env and fails the test with its output when it fails.
func runNPM(t *testing.T, dir string, env []string, words ...string) {
	t.Helper()
	cmd := exec.Command(words[0], words[1:]...)
	cmd.Dir, cmd.Env = dir, env
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%s in %s: %v\n%s", strings.Join(words, " "), dir, err, output)
	}
}

// tarballFiles returns the files a hub sends of packages: each tarball at its path in an npm cache.
func tarballFiles(t *testing.T, packages ...packedPackage) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, pkg := range packages {
		held, ok := farmlang.LayoutOf(farmlang.DependenciesNPMLock).HeldFiles(pkg.dependency())
		if !ok {
			t.Fatalf("the npm-lock layout names no file of %s %s", pkg.name, pkg.version)
		}
		files[held[0]] = string(pkg.tarball)
	}
	return files
}

// makeReadOnly takes every write permission off the tree at dir for the rest of the test.
func makeReadOnly(t *testing.T, dir string) {
	t.Helper()
	mustDo(t, filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		mode := fs.FileMode(0o444)
		if entry.IsDir() {
			mode = 0o555
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if err := os.Chmod(path, mode); err != nil {
			return err
		}
		t.Cleanup(func() { _ = os.Chmod(path, info.Mode().Perm()) })
		return nil
	}))
}

//lym:watch lymnet/farmserve/language*.go lymnet/farmserve/node.go lymnet/farmserve/dependencies*.go
//lym:watch lymnet/farmserve/unpack.go lymnet/farmserve/runner.go lymnet/farmserve/rig_test.go
//lym:watch lymnet/farmlang/*.go lymnet/testkit/netkit/*.go
func TestNPMLockInstallsOfflineFromTheRunsOwnCache(t *testing.T) {
	tiercheck.Require(t, 1)
	t.Parallel()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm is not on PATH")
	}
	work := t.TempDir()
	home, temp, root := filepath.Join(work, "home"), filepath.Join(work, "temp"), filepath.Join(work, "ram")
	for _, dir := range []string{home, temp, root} {
		mustDo(t, os.MkdirAll(dir, 0o755))
	}
	lang := mustLanguage(t, "typescript")
	env := slices.Concat([]string{"PATH=" + filepath.Dir(node) + string(filepath.ListSeparator) + distroPath},
		homeSettings(home, temp), lang.runSettings(home, temp, root, node))
	packEnv := append(slices.Clone(env), "npm_config_cache="+filepath.Join(work, "pack-cache"))
	alpha := packPackage(t, work, packEnv, map[string]any{"name": "alpha", "version": "1.0.0", "dependencies": map[string]any{"beta": "1.0.0"}})
	beta := packPackage(t, work, packEnv, map[string]any{"name": "beta", "version": "1.0.0"})

	project := filepath.Join(work, "project")
	mustDo(t, os.MkdirAll(project, 0o755))
	manifest := map[string]any{"name": "app", "version": "1.0.0", "dependencies": map[string]any{"alpha": "1.0.0"}}
	writeJSON(t, filepath.Join(project, "package.json"), manifest)
	writeJSON(t, filepath.Join(project, "package-lock.json"), map[string]any{
		"name": "app", "version": "1.0.0", "lockfileVersion": 3, "requires": true,
		"packages": map[string]any{
			"":                   manifest,
			"node_modules/alpha": alpha.lockEntry(map[string]any{"dependencies": map[string]any{"beta": "1.0.0"}}),
			"node_modules/beta":  beta.lockEntry(nil),
		},
	})

	stream := tarStream(t, tarballFiles(t, alpha, beta))
	cache := lang.dependencyCache(root)
	mustDo(t, receiveDependencies(bytes.NewReader(stream), int64(len(stream)), filepath.Join(work, "staging"), cache, "typescript"))
	makeReadOnly(t, cache)
	prepared, err := lang.prepareRun(temp, root, nil)
	mustDo(t, err)
	env = append(env, prepared...)

	runNPM(t, project, env, "npm", "ci", "--ignore-scripts")

	for _, name := range []string{"alpha", "beta"} {
		if _, err := os.Stat(filepath.Join(project, "node_modules", name, "package.json")); err != nil {
			t.Errorf("stat of the installed %s = %v; want it installed", name, err)
		}
	}
}
