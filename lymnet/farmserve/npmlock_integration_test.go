// npmlock_integration_test.go drives real npm over tarballs the npm-lock kind lays out:
// the documented build's offline install from a run's own npm cache, linked to a read-only shared content directory.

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

// documentedBuild is the install step of a TypeScript hub's documented build, without its type check.
// It installs only when package.json or the lock is newer than the hidden lock of the last install.
const documentedBuild = "{ [ -f node_modules/.package-lock.json ] && [ ! package-lock.json -nt node_modules/.package-lock.json ] && " +
	"[ ! package.json -nt node_modules/.package-lock.json ]; } || npm ci --ignore-scripts"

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

// modTime returns the modification time of the file at path.
func modTime(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Stat(path)
	mustDo(t, err)
	return info.ModTime().UnixNano()
}

// TestNPMLockInstallsOfflineFromTheRunsOwnCache pins what an offline `npm ci` does over the npm-lock kind's cache.
// It installs from tarballs the cache holds under their digests alone, with no registry metadata.
// It skips a foreign platform's optional package whose tarball the cache lacks.
// It writes node_modules/.package-lock.json, which the documented build's guard reads,
// so the build run again over the same lock keeps node_modules.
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
	gamma := packPackage(t, work, packEnv, map[string]any{"name": "gamma", "version": "1.0.0", "os": []string{"win32"}})

	project := filepath.Join(work, "project")
	mustDo(t, os.MkdirAll(project, 0o755))
	manifest := map[string]any{
		"name": "app", "version": "1.0.0",
		"dependencies":         map[string]any{"alpha": "1.0.0"},
		"optionalDependencies": map[string]any{"gamma": "1.0.0"},
	}
	writeJSON(t, filepath.Join(project, "package.json"), manifest)
	rootEntry := map[string]any{"name": "app", "version": "1.0.0", "dependencies": manifest["dependencies"], "optionalDependencies": manifest["optionalDependencies"]}
	writeJSON(t, filepath.Join(project, "package-lock.json"), map[string]any{
		"name": "app", "version": "1.0.0", "lockfileVersion": 3, "requires": true,
		"packages": map[string]any{
			"":                   rootEntry,
			"node_modules/alpha": alpha.lockEntry(map[string]any{"dependencies": map[string]any{"beta": "1.0.0"}}),
			"node_modules/beta":  beta.lockEntry(nil),
			"node_modules/gamma": gamma.lockEntry(map[string]any{"optional": true, "os": []string{"win32"}}),
		},
	})

	// The hub sends no tarball of gamma, an optional package of a platform the farm is not.
	stream := dependencyStream(t, tarballFiles(t, alpha, beta))
	cache := lang.dependencyCache(root)
	mustDo(t, receiveDependencies(bytes.NewReader(stream), int64(len(stream)), filepath.Join(work, "staging"), cache, "typescript"))
	makeReadOnly(t, cache)
	prepared, err := lang.prepareRun(temp, root, nil)
	mustDo(t, err)
	env = append(env, prepared...)

	runNPM(t, project, env, runShell, "-c", documentedBuild)

	for name, wantInstalled := range map[string]bool{"alpha": true, "beta": true, "gamma": false} {
		_, err := os.Stat(filepath.Join(project, "node_modules", name, "package.json"))
		if installed := err == nil; installed != wantInstalled {
			t.Errorf("npm ci installed %s = %v; want %v", name, installed, wantInstalled)
		}
	}
	hidden := filepath.Join(project, "node_modules", ".package-lock.json")
	installed := modTime(t, hidden)
	for _, name := range []string{"package.json", "package-lock.json"} {
		if written := modTime(t, filepath.Join(project, name)); installed < written {
			t.Errorf("node_modules/.package-lock.json is older than %s; want it no older", name)
		}
	}
	kept := filepath.Join(project, "node_modules", ".kept")
	mustDo(t, os.WriteFile(kept, nil, 0o644))

	runNPM(t, project, env, runShell, "-c", documentedBuild)

	if _, err := os.Stat(kept); err != nil {
		t.Errorf("the documented build run again over the same lock removed node_modules: %v", err)
	}
}
