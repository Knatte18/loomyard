// npmlock.go holds the hub's code for the npm-lock dependency kind.
// It reads the registry tarballs of a run's package-lock.json files that an install on a farm takes,
// and fetches them from the URLs the locks name into the kind's directory of the fetch root, from which they travel.

package farmcaller

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
)

// npmLockName is the lock file npm writes at a project's root.
const npmLockName = "package-lock.json"

// npmManifestName is the manifest of an npm package or workspace.
const npmManifestName = "package.json"

// npmToolLock is the package-lock.json npm takes in a directory.
var npmToolLock = toolLock{name: npmLockName, workspaceOf: npmWorkspaceOf}

// npmLockVersions are the lockfileVersion values whose packages map this package reads.
var npmLockVersions = []int{2, 3}

// nodeModulesSegment marks a lock key as a package installed below a node_modules directory, at any depth.
const nodeModulesSegment = "node_modules/"

// sha512IntegrityPrefix opens the SHA-512 hash of a lock entry's integrity, a Subresource Integrity string.
const sha512IntegrityPrefix = "sha512-"

// tarballScheme is the one URL scheme of a registry tarball an offline install on a farm can be sent.
const tarballScheme = "https"

// The platform of a farm machine as npm names it: Linux with glibc, and this machine's architecture.
const (
	farmNodeOS   = "linux"
	farmNodeLibc = "glibc"
)

// npmLockDependencies is the dependency kind of the npm package tarballs the package-lock.json files of a run name.
type npmLockDependencies struct{}

// worktreeDependencies returns the registry tarballs of the locks of commands that an install on a farm takes.
func (npmLockDependencies) worktreeDependencies(root string, commands []RunCommand, _ ToolchainReader, _ *RestoreRecord) ([]farmwire.Dependency, error) {
	tarballs, err := readLockedTarballs(root, commands, hubNodeArch())
	if err != nil {
		return nil, err
	}
	dependencies := make([]farmwire.Dependency, len(tarballs))
	for i, tarball := range tarballs {
		dependencies[i] = tarball.dependency()
	}
	return dependencies, nil
}

// localCause returns why the locks of commands cannot be sent, or "" when they can.
func (npmLockDependencies) localCause(root string, commands []RunCommand, _ ToolchainReader) string {
	if _, err := readLockedTarballs(root, commands, hubNodeArch()); err != nil {
		return err.Error()
	}
	return ""
}

// lockFiles returns the package-lock.json files that hold for commands.
func (npmLockDependencies) lockFiles(root string, commands []RunCommand) ([]string, error) {
	return runLockFiles(root, commands, npmToolLock)
}

// archive returns an archive of the missing packages' tarballs,
// each at the path an npm cache's content directory keeps it under.
// It first fetches into the npm-lock kind's directory of the fetch root each tarball that directory lacks.
func (npmLockDependencies) archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	if source.FetchRoot == "" {
		return nil, errors.New("farmlisten: no fetch root on this machine is named, so no npm package can be sent")
	}
	tarballs, err := readLockedTarballs(source.Dir, source.Commands, hubNodeArch())
	if err != nil {
		return nil, err
	}
	byDependency := map[farmwire.Dependency]lockedTarball{}
	for _, tarball := range tarballs {
		byDependency[tarball.dependency()] = tarball
	}
	dir := filepath.Join(source.FetchRoot, string(farmlang.DependenciesNPMLock))
	archive := &DependencyArchive{}
	for _, dep := range missing {
		tarball, ok := byDependency[farmwire.Dependency{Name: dep.Name, Version: dep.Version}]
		if !ok {
			return nil, fmt.Errorf("farmlisten: the worktree's %s names no tarball of %s as %s that an install on the farm takes", npmLockName, dep.Name, dep.Version)
		}
		name, ok := farmlang.NPMContentFile(dep)
		if !ok {
			return nil, fmt.Errorf("farmlisten: the npm package %s %s names no file of an npm cache", dep.Name, dep.Version)
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		if !isRegularFile(target) {
			if err := fetchTarball(ctx, source.Client, target, tarball); err != nil {
				return nil, err
			}
		}
		archive.add(dir, name)
	}
	return archive.measured()
}

// npmLock is the part of a package-lock.json that names installed packages.
type npmLock struct {
	// path is the lock's slash path in the worktree, which names it in a cause.
	path            string
	LockfileVersion int `json:"lockfileVersion"`
	// Packages holds each package by its path from the project's root, such as node_modules/a/node_modules/b.
	// The key "" is the root project, and a key with no node_modules segment a workspace package.
	Packages map[string]npmLockEntry `json:"packages"`
}

// npmLockEntry is one package of a lock's packages map.
type npmLockEntry struct {
	// Name is set when the package's name differs from the last segment of its key, as for an alias.
	Name      string `json:"name"`
	Version   string `json:"version"`
	Resolved  string `json:"resolved"`
	Integrity string `json:"integrity"`
	// Link marks a link to the directory Resolved names, such as a workspace package's.
	Link bool `json:"link"`
	// InBundle marks a package that another package, the root project or a workspace package bundles.
	InBundle bool `json:"inBundle"`
	// OS, CPU and Libc are the platforms the package installs on, as its package.json names them.
	OS   npmPlatformList `json:"os"`
	CPU  npmPlatformList `json:"cpu"`
	Libc npmPlatformList `json:"libc"`
}

// npmPlatformList is a package's list of platforms: names it installs on, and names after `!` it does not.
type npmPlatformList []string

// UnmarshalJSON implements json.Unmarshaler: a list is an array of names, or one name alone.
// A null is an empty list.
func (l *npmPlatformList) UnmarshalJSON(data []byte) error {
	if string(bytes.TrimSpace(data)) == "null" {
		*l = nil
		return nil
	}
	var one string
	if err := json.Unmarshal(data, &one); err == nil {
		*l = npmPlatformList{one}
		return nil
	}
	var many []string
	if err := json.Unmarshal(data, &many); err != nil {
		return err
	}
	*l = many
	return nil
}

// allows reports whether the list admits the platform value, as npm's install checks judge it.
// An empty list admits every value, and so does a list that holds `!` names alone and not value's.
// A list with names of its own admits value only when it names it.
func (l npmPlatformList) allows(value string) bool {
	if len(l) == 1 && l[0] == "any" {
		return true
	}
	negated, named := 0, false
	for _, entry := range l {
		if excluded, ok := strings.CutPrefix(entry, "!"); ok {
			if excluded == value {
				return false
			}
			negated++
			continue
		}
		named = named || entry == value
	}
	return named || negated == len(l)
}

// lockedTarball is one registry tarball an install on the farm takes.
type lockedTarball struct {
	// lock is the slash path of the lock in the worktree and key the entry's path in it, which name the entry in a cause.
	lock, key, name, version, url string
	// sha512 is the tarball's SHA-512 in lower-case hex.
	sha512 string
}

// dependency returns the dependency that names the tarball.
func (t lockedTarball) dependency() farmwire.Dependency {
	return farmwire.Dependency{Name: t.name, Version: farmlang.NPMTarballVersion(t.version, t.sha512)}
}

// readLockedTarballs returns the registry tarballs of the locks of commands that an install on the farm takes.
// Each is named once.
// The farm is a Linux machine with glibc and the architecture arch, as npm names it.
// Its error names why the runs of commands stay on this machine.
func readLockedTarballs(root string, commands []RunCommand, arch string) ([]lockedTarball, error) {
	files, err := runLockFiles(root, commands, npmToolLock)
	if err != nil {
		return nil, err
	}
	return readEachLock(files, func(file string) ([]lockedTarball, error) {
		lock, err := readNPMLock(root, file)
		if err != nil {
			return nil, err
		}
		return lockedTarballs(lock, arch)
	}, lockedTarball.dependency)
}

// readNPMLock returns the package-lock.json at the path file in the worktree at root.
func readNPMLock(root, file string) (npmLock, error) {
	lock := npmLock{path: lockPathInWorktree(root, file)}
	data, err := os.ReadFile(file)
	if err != nil {
		return npmLock{}, fmt.Errorf("the worktree holds no readable %s (%v), so the npm packages its runs need are unknown", lock.path, err)
	}
	if err := json.Unmarshal(data, &lock); err != nil {
		return npmLock{}, fmt.Errorf("the worktree's %s does not parse: %v", lock.path, err)
	}
	if !slices.Contains(npmLockVersions, lock.LockfileVersion) {
		return npmLock{}, fmt.Errorf("the worktree's %s is of lockfileVersion %d, and lym reads versions %v alone; "+
			"way forward: run `npm install` with npm 7 or later, which writes version 3", lock.path, lock.LockfileVersion, npmLockVersions)
	}
	return lock, nil
}

// lockedTarballs returns the registry tarballs of lock that an install on a farm of the architecture arch takes.
// They are ordered by name and version, each tarball once.
// An install takes each entry installed below a node_modules directory, at any depth.
// It skips the root, the workspace packages, the links and the packages another package's tarball carries.
// It also skips the entries whose platforms exclude the farm.
// A link that leaves the worktree is an error.
func lockedTarballs(lock npmLock, arch string) ([]lockedTarball, error) {
	seen := map[farmwire.Dependency]bool{}
	var tarballs []lockedTarball
	for _, key := range slices.Sorted(maps.Keys(lock.Packages)) {
		entry := lock.Packages[key]
		if entry.Link && leavesWorktree(lock.path, entry.Resolved) {
			return nil, outsideWorktreeError(lock.path, key, entry.Resolved)
		}
		name, installed := installedPackageName(key)
		if !installed || entry.Link || lock.inPackageTarball(key) ||
			!entry.OS.allows(farmNodeOS) || !entry.CPU.allows(arch) || !entry.Libc.allows(farmNodeLibc) {
			continue
		}
		source, err := url.Parse(entry.Resolved)
		if err != nil || source.Scheme != tarballScheme || source.Host == "" {
			return nil, fmt.Errorf("the worktree's %s takes %s from %q, which is no registry tarball an offline install on the farm can be sent",
				lock.path, key, entry.Resolved)
		}
		digest, ok := sha512Hex(entry.Integrity)
		if !ok {
			return nil, fmt.Errorf("the worktree's %s names no SHA-512 integrity of %s, by which a farm's npm cache finds its tarball",
				lock.path, key)
		}
		tarball := lockedTarball{lock: lock.path, key: key, name: cmp.Or(entry.Name, name), version: entry.Version, url: entry.Resolved, sha512: digest}
		if dep := tarball.dependency(); !seen[dep] {
			seen[dep] = true
			tarballs = append(tarballs, tarball)
		}
	}
	slices.SortFunc(tarballs, func(a, b lockedTarball) int {
		return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.version, b.version), cmp.Compare(a.sha512, b.sha512))
	})
	return tarballs, nil
}

// inPackageTarball reports whether the tarball of another package carries the installed package at key.
// The root project and a workspace package have no tarball, so what they bundle is in none.
// A bundled package for which the lock names no source is in one, also when the root bundles its holder.
func (l npmLock) inPackageTarball(key string) bool {
	for l.Packages[key].InBundle {
		if l.Packages[key].Resolved == "" {
			return true
		}
		rooted := "/" + key
		holder := strings.TrimPrefix(rooted[:strings.LastIndex(rooted, "/"+nodeModulesSegment)], "/")
		if _, installed := installedPackageName(holder); !installed {
			return false
		}
		if !l.Packages[holder].InBundle {
			return true
		}
		key = holder
	}
	return false
}

// installedPackageName returns the package name a lock key installs, the path after its last node_modules segment.
// It reports false for a key with no such segment: the root project or a workspace package.
func installedPackageName(key string) (string, bool) {
	rooted := "/" + key
	at := strings.LastIndex(rooted, "/"+nodeModulesSegment)
	if at < 0 {
		return "", false
	}
	name := rooted[at+1+len(nodeModulesSegment):]
	return name, name != ""
}

// sha512Hex returns the SHA-512, in lower-case hex, that a Subresource Integrity string names.
// It reports false for one that names no SHA-512.
func sha512Hex(integrity string) (string, bool) {
	for _, hash := range strings.Fields(integrity) {
		encoded, ok := strings.CutPrefix(hash, sha512IntegrityPrefix)
		if !ok {
			continue
		}
		encoded, _, _ = strings.Cut(encoded, "?")
		digest, err := base64.StdEncoding.DecodeString(encoded)
		if err == nil && len(digest) == sha512.Size {
			return hex.EncodeToString(digest), true
		}
	}
	return "", false
}

// hubNodeArch returns this machine's architecture as Node's process.arch names it.
// The farm machine shares it, since the toolchain sent from here runs there.
func hubNodeArch() string {
	switch runtime.GOARCH {
	case "amd64":
		return "x64"
	case "386":
		return "ia32"
	case "ppc64le":
		return "ppc64"
	case "mipsle":
		return "mipsel"
	case "mips64le":
		return "mips64el"
	}
	return runtime.GOARCH
}

// fetchTarball fetches tarball from its URL with client into the file target,
// which it writes whole, with the lock's SHA-512, or not at all.
func fetchTarball(ctx context.Context, client *http.Client, target string, tarball lockedTarball) error {
	digest := fileDigest{algorithm: "SHA-512", newHash: sha512.New, hex: tarball.sha512, lock: tarball.lock}
	err := fetchFile(ctx, client, target, tarball.url, "the tarball of "+tarball.key, digest)
	var refused *fetchStatusError
	if errors.As(err, &refused) && (refused.code == http.StatusUnauthorized || refused.code == http.StatusForbidden) {
		host := tarball.url
		if parsed, parseErr := url.Parse(tarball.url); parseErr == nil {
			host = parsed.Host
		}
		return fmt.Errorf("the registry %s refused the tarball of the worktree's %s entry %s with %s, and lym fetches with no credentials",
			host, tarball.lock, tarball.key, refused.status)
	}
	return err
}
