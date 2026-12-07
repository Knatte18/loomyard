// npmlock.go holds the hub's code for the npm-lock dependency kind.
// It reads the registry tarballs of a worktree's package-lock.json that an install on a farm takes.
// It fetches those tarballs from the URLs the lock names into the kind's directory of the fetch root.
// They travel from there.

package farmlisten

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

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
)

// npmLockName is the lock file npm writes at a project's root.
const npmLockName = "package-lock.json"

// npmLockVersions are the lockfileVersion values whose packages map this package reads.
var npmLockVersions = []int{2, 3}

// nodeModulesSegment marks a lock key as a package installed below a node_modules directory, at any depth.
const nodeModulesSegment = "node_modules/"

// sha512IntegrityPrefix opens the SHA-512 hash of a lock entry's integrity, a Subresource Integrity string.
const sha512IntegrityPrefix = "sha512-"

// tarballScheme is the one URL scheme of a registry tarball an offline install on a farm can be sent.
const tarballScheme = "https"

// The platform of a farm machine as npm names it: Linux with glibc, and an architecture as hubNodeArch names it.
const (
	farmNodeOS   = "linux"
	farmNodeLibc = "glibc"
)

// npmLockDependencies is the dependency kind of the npm package tarballs a worktree's package-lock.json names.
type npmLockDependencies struct{}

// worktreeDependencies implements hubDependencies: the lock's registry tarballs an install on a farm takes.
func (npmLockDependencies) worktreeDependencies(root string, _ ToolchainReader) ([]farmwire.Dependency, error) {
	tarballs, err := readLockedTarballs(root, hubNodeArch())
	if err != nil {
		return nil, err
	}
	dependencies := make([]farmwire.Dependency, len(tarballs))
	for i, tarball := range tarballs {
		dependencies[i] = tarball.dependency()
	}
	return dependencies, nil
}

// localCause implements hubDependencies: why the worktree's lock cannot be sent, as readLockedTarballs names it.
func (npmLockDependencies) localCause(root string, _ ToolchainReader) string {
	if _, err := readLockedTarballs(root, hubNodeArch()); err != nil {
		return err.Error()
	}
	return ""
}

// archive implements hubDependencies.
// Each missing package travels as its tarball, at the path an npm cache's content directory keeps it under.
// The npm-lock kind's directory of the fetch root holds the tarballs, or fetches them.
func (npmLockDependencies) archive(ctx context.Context, source DependencySource, missing []farmwire.Dependency) (*DependencyArchive, error) {
	if source.FetchRoot == "" {
		return nil, errors.New("farmlisten: no fetch root on this machine is named, so no npm package can be sent")
	}
	tarballs, err := readLockedTarballs(source.Dir, hubNodeArch())
	if err != nil {
		return nil, err
	}
	byDependency := map[farmwire.Dependency]lockedTarball{}
	for _, tarball := range tarballs {
		byDependency[tarball.dependency()] = tarball
	}
	dir := filepath.Join(source.FetchRoot, langtable.DependenciesNPMLock.String())
	archive := &DependencyArchive{base: dir}
	for _, dep := range missing {
		tarball, ok := byDependency[farmwire.Dependency{Name: dep.Name, Version: dep.Version}]
		if !ok {
			return nil, fmt.Errorf("farmlisten: the worktree's %s names no tarball of %s as %s that an install on the farm takes", npmLockName, dep.Name, dep.Version)
		}
		name, ok := farmwire.NPMContentFile(dep)
		if !ok {
			return nil, fmt.Errorf("farmlisten: the npm package %s %s names no file of an npm cache", dep.Name, dep.Version)
		}
		target := filepath.Join(dir, filepath.FromSlash(name))
		if !isRegularFile(target) {
			if err := fetchTarball(ctx, source.Client, target, tarball); err != nil {
				return nil, err
			}
		}
		archive.files = append(archive.files, name)
	}
	return archive.measured()
}

// npmLock is the part of a package-lock.json that names installed packages.
type npmLock struct {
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
	// Link marks a link to a package of the project's own, such as a workspace package.
	Link bool `json:"link"`
	// InBundle marks a package that ships inside the tarball of the package that bundles it.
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
	// key is the lock entry's path, which names the entry in a cause.
	key, name, version, url string
	// sha512 is the tarball's SHA-512 in lower-case hex.
	sha512 string
}

// dependency returns the dependency that names the tarball.
func (t lockedTarball) dependency() farmwire.Dependency {
	return farmwire.Dependency{Name: t.name, Version: farmwire.NPMTarballVersion(t.version, t.sha512)}
}

// readLockedTarballs returns the registry tarballs of root's package-lock.json that an install on the farm takes.
// The farm is a Linux machine with glibc and the architecture arch, as npm names it.
// They are ordered by name and version, each tarball once.
// It returns an error for a lock that cannot be read or parsed or is of another lockfileVersion than 2 or 3.
// It also returns one for an installed entry with no https source or no SHA-512 integrity.
// The error names why the worktree's runs stay on this machine.
func readLockedTarballs(root, arch string) ([]lockedTarball, error) {
	data, err := os.ReadFile(filepath.Join(root, npmLockName))
	if err != nil {
		return nil, fmt.Errorf("the worktree holds no readable %s (%v), so the npm packages its runs need are unknown", npmLockName, err)
	}
	var lock npmLock
	if err := json.Unmarshal(data, &lock); err != nil {
		return nil, fmt.Errorf("the worktree's %s does not parse: %v", npmLockName, err)
	}
	if !slices.Contains(npmLockVersions, lock.LockfileVersion) {
		return nil, fmt.Errorf("the worktree's %s is of lockfileVersion %d, and lym reads versions %v alone; "+
			"way forward: run `npm install` with npm 7 or later, which writes version 3", npmLockName, lock.LockfileVersion, npmLockVersions)
	}
	return lockedTarballs(lock, arch)
}

// lockedTarballs returns the registry tarballs of lock that an install on a farm of the architecture arch takes.
// An install takes each entry installed below a node_modules directory, at any depth.
// It skips the root, the workspace packages, the links and the bundled packages.
// It also skips the entries whose platforms exclude the farm.
func lockedTarballs(lock npmLock, arch string) ([]lockedTarball, error) {
	seen := map[farmwire.Dependency]bool{}
	var tarballs []lockedTarball
	for _, key := range slices.Sorted(maps.Keys(lock.Packages)) {
		entry := lock.Packages[key]
		name, installed := installedPackageName(key)
		if !installed || entry.Link || entry.InBundle ||
			!entry.OS.allows(farmNodeOS) || !entry.CPU.allows(arch) || !entry.Libc.allows(farmNodeLibc) {
			continue
		}
		source, err := url.Parse(entry.Resolved)
		if err != nil || source.Scheme != tarballScheme || source.Host == "" {
			return nil, fmt.Errorf("the worktree's %s takes %s from %q, which is no registry tarball an offline install on the farm can be sent",
				npmLockName, key, entry.Resolved)
		}
		digest, ok := sha512Hex(entry.Integrity)
		if !ok {
			return nil, fmt.Errorf("the worktree's %s names no SHA-512 integrity of %s, by which a farm's npm cache finds its tarball",
				npmLockName, key)
		}
		tarball := lockedTarball{key: key, name: cmp.Or(entry.Name, name), version: entry.Version, url: entry.Resolved, sha512: digest}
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

// fetchTarball fetches tarball from its URL with client into the file target, which it writes whole or not at all.
// It returns an error for a fetch that fails or a file whose SHA-512 is not the lock's.
// A registry that refuses the fetch as unauthorized or forbidden gets an error naming the entry and the registry's host.
func fetchTarball(ctx context.Context, client *http.Client, target string, tarball lockedTarball) error {
	digest := fileDigest{algorithm: "SHA-512", newHash: sha512.New, hex: tarball.sha512, lock: npmLockName}
	err := fetchFile(ctx, client, target, tarball.url, "the tarball of "+tarball.key, digest)
	var refused *fetchStatusError
	if errors.As(err, &refused) && (refused.code == http.StatusUnauthorized || refused.code == http.StatusForbidden) {
		host := tarball.url
		if parsed, parseErr := url.Parse(tarball.url); parseErr == nil {
			host = parsed.Host
		}
		return fmt.Errorf("the registry %s refused the tarball of the worktree's %s entry %s with %s, and lym fetches with no credentials",
			host, npmLockName, tarball.key, refused.status)
	}
	return err
}
