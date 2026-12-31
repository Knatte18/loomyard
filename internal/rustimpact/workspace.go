// workspace.go reads a Cargo workspace from `cargo metadata`.
// It names each member, the files it owns and the members it depends on, also through crates outside the workspace.

package rustimpact

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

// cargoProgram is the program whose metadata subcommand lists a workspace's members.
const cargoProgram = "cargo"

// cargoPipeWait bounds the wait for cargo's output once cargo has ended.
const cargoPipeWait = 2 * time.Second

// Workspace is a Cargo workspace as the derivation reads it.
type Workspace struct {
	// Root is the workspace root's slash path relative to the worktree, "." for the worktree root.
	Root string
	// Members are the workspace's packages.
	Members []Member
}

// Member is one package of a Cargo workspace.
type Member struct {
	// Name is the package's name.
	Name string
	// Version is the package's version.
	Version string
	// Manifest is the worktree-relative slash path of the package's `Cargo.toml`.
	Manifest string
	// Claims are the worktree-relative slash paths whose files the member owns: directories, or single files.
	Claims []string
	// Dependencies are the names of the members it depends on, through a dependency of any kind.
	// One reached through crates outside the workspace is among them.
	Dependencies []string
	// OutsideCrates are the worktree-relative slash paths of the crates outside the workspace that its dependencies reach.
	OutsideCrates []string
}

// cargoMetadata is the part of `cargo metadata --format-version 1` output the derivation reads.
type cargoMetadata struct {
	WorkspaceRoot string         `json:"workspace_root"`
	Packages      []cargoPackage `json:"packages"`
}

// cargoPackage is one package of `cargo metadata` output, its paths absolute.
type cargoPackage struct {
	Name         string            `json:"name"`
	Version      string            `json:"version"`
	ManifestPath string            `json:"manifest_path"`
	Dependencies []cargoDependency `json:"dependencies"`
	Targets      []cargoTarget     `json:"targets"`
}

// cargoDependency is one dependency of a package.
// Name is the depended-on package's name, and Path is set for a path dependency alone.
// Kind is empty for a normal dependency.
type cargoDependency struct {
	Name string `json:"name"`
	Path string `json:"path"`
	Kind string `json:"kind"`
}

// devKind is the kind of a dependency that only the package's own tests, examples and benchmarks use.
const devKind = "dev"

// cargoTarget is one build target of a package, such as its library, a binary or an integration test.
type cargoTarget struct {
	SrcPath string `json:"src_path"`
}

// ReadWorkspace returns the workspace cargo reads in the tier's dir under worktree.
// dir is relative to worktree.
// cargo runs in tent, or outside for a nil one, and a cancelled ctx kills it when it stalls.
func ReadWorkspace(ctx context.Context, tent *tentrun.Tent, worktree, dir string) (Workspace, error) {
	metadata, resolved, err := readWorkspaceMetadata(ctx, tent, worktree, dir)
	if err != nil {
		return Workspace{}, err
	}
	outside, err := readOutsideCrates(ctx, tent, metadata, resolved)
	if err != nil {
		return Workspace{}, err
	}
	return workspaceOf(metadata, outside, resolved)
}

// ReadMembers returns the workspace cargo reads in the tier's dir under worktree, reading no crate outside it.
// So no member has OutsideCrates, and its Dependencies lack the members reached through such a crate.
// dir is relative to worktree.
// cargo runs in tent, or outside for a nil one, and a cancelled ctx kills it when it stalls.
func ReadMembers(ctx context.Context, tent *tentrun.Tent, worktree, dir string) (Workspace, error) {
	metadata, resolved, err := readWorkspaceMetadata(ctx, tent, worktree, dir)
	if err != nil {
		return Workspace{}, err
	}
	return workspaceOf(metadata, nil, resolved)
}

// readWorkspaceMetadata returns the metadata cargo prints in dir under worktree,
// and the worktree with symbolic links resolved.
func readWorkspaceMetadata(ctx context.Context, tent *tentrun.Tent, worktree, dir string) (cargoMetadata, string, error) {
	// cargo prints the paths of the directory it runs in with symbolic links resolved,
	// so they are made relative to the resolved worktree.
	resolved, err := filepath.EvalSymlinks(worktree)
	if err != nil {
		return cargoMetadata{}, "", err
	}
	metadata, err := readMetadata(ctx, tent, filepath.Join(resolved, filepath.FromSlash(dir)))
	return metadata, resolved, err
}

// readMetadata returns what `cargo metadata --no-deps --offline` prints in the absolute directory runDir.
// It runs in tent, since the toolchain file and the cargo config there choose the programs it starts.
func readMetadata(ctx context.Context, tent *tentrun.Tent, runDir string) (cargoMetadata, error) {
	var output, complaints bytes.Buffer
	cmd := exec.CommandContext(ctx, cargoProgram, "metadata", "--format-version", "1", "--no-deps", "--offline")
	cmd.Dir, cmd.Stdout, cmd.Stderr = runDir, &output, &complaints
	cmd.WaitDelay = cargoPipeWait
	logger.Info("rustimpact: spawning cargo metadata", "dir", runDir)
	stay, err := tent.Enter(ctx, cmd)
	if err == nil {
		runErr := cmd.Run()
		// ErrWaitDelay means cargo exited 0 and only a program it left behind still held the output.
		if errors.Is(runErr, exec.ErrWaitDelay) {
			runErr = nil
		}
		err = stay.End(runErr)
	}
	logger.Info("rustimpact: cargo metadata exited", "dir", runDir, "err", err)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return cargoMetadata{}, fmt.Errorf("%w: %s", err, strings.TrimSpace(complaints.String()))
		}
		return cargoMetadata{}, err
	}
	return parseMetadata(output.Bytes())
}

// parseMetadata returns the metadata that output, printed by `cargo metadata --no-deps`, holds.
func parseMetadata(output []byte) (cargoMetadata, error) {
	var metadata cargoMetadata
	if err := json.Unmarshal(output, &metadata); err != nil {
		return cargoMetadata{}, fmt.Errorf("parse the cargo metadata output: %w", err)
	}
	return metadata, nil
}

// dir returns the absolute directory that holds the package's manifest.
func (p cargoPackage) dir() string {
	return filepath.Dir(p.ManifestPath)
}

// readOutsideCrates returns the crates in worktree that metadata's packages depend on by path and that are none of them.
// A crate that only another such crate depends on is among them.
// The keys are the absolute directories the dependencies name.
// A directory that leads to a package of metadata through a symbolic link holds that package.
func readOutsideCrates(ctx context.Context, tent *tentrun.Tent, metadata cargoMetadata, worktree string) (map[string]cargoPackage, error) {
	members := map[string]cargoPackage{}
	for _, pkg := range metadata.Packages {
		members[pkg.dir()] = pkg
	}
	outside := map[string]cargoPackage{}
	seen := map[string]bool{}
	pending := slices.Clone(metadata.Packages)
	for len(pending) > 0 {
		pkg := pending[0]
		pending = pending[1:]
		for _, dependency := range pkg.Dependencies {
			dir := filepath.Clean(dependency.Path)
			if dependency.Path == "" || seen[dir] {
				continue
			}
			seen[dir] = true
			if _, member := members[dir]; member {
				continue
			}
			if _, err := relativeTo(worktree, dir); err != nil {
				continue
			}
			crate, member, err := readCrate(ctx, tent, dir, members)
			if err != nil {
				return nil, fmt.Errorf("read the crate at %s: %w", dir, err)
			}
			outside[dir] = crate
			if !member {
				pending = append(pending, crate)
			}
		}
	}
	return outside, nil
}

// readCrate returns the package whose manifest lies in the directory that dir leads to, without its dev dependencies.
// member reports whether it is one of members, keyed by their directories, which is returned as it is.
func readCrate(ctx context.Context, tent *tentrun.Tent, dir string, members map[string]cargoPackage) (crate cargoPackage, member bool, err error) {
	resolved, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return cargoPackage{}, false, err
	}
	if crate, member = members[resolved]; member {
		return crate, true, nil
	}
	read, err := readMetadata(ctx, tent, resolved)
	if err != nil {
		return cargoPackage{}, false, err
	}
	for _, crate := range read.Packages {
		if crate.dir() == resolved {
			crate.Dependencies = slices.DeleteFunc(crate.Dependencies, func(d cargoDependency) bool { return d.Kind == devKind })
			return crate, false, nil
		}
	}
	return cargoPackage{}, false, fmt.Errorf("cargo metadata lists no package at %s", resolved)
}

// relativeTo returns the slash path of absolute relative to worktree, and an error when it lies outside.
func relativeTo(worktree, absolute string) (string, error) {
	rel, err := filepath.Rel(worktree, absolute)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("cargo metadata names %s, which lies outside the worktree %s", absolute, worktree)
	}
	return filepath.ToSlash(rel), nil
}

// memberIndex finds the workspace members that a package's dependencies lead to.
type memberIndex struct {
	// ofDir maps the absolute directory of a member's manifest to its name.
	ofDir map[string]string
	named map[string]bool
	// outside holds the packages read for the dependencies that name no member's directory, by the directory they name.
	outside map[string]cargoPackage
}

// reachedBy returns the names of the members that dependencies name, directly or through crates outside the workspace.
// crates are the absolute directories of those crates.
func (m memberIndex) reachedBy(dependencies []cargoDependency) (names, crates []string) {
	visited := map[string]bool{}
	pending := slices.Clone(dependencies)
	for len(pending) > 0 {
		dependency := pending[0]
		pending = pending[1:]
		// A dependency with no path may still be a member, redirected onto its path by `[patch]`,
		// so a member's name alone makes the edge.
		name, ok := dependency.Name, m.named[dependency.Name]
		if dependency.Path != "" {
			dir := filepath.Clean(dependency.Path)
			crate, read := m.outside[dir]
			if read {
				dir = crate.dir()
			}
			name, ok = m.ofDir[dir]
			if !ok && read && !visited[dir] {
				visited[dir] = true
				crates = append(crates, dir)
				pending = append(pending, crate.Dependencies...)
			}
		}
		if ok && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	return names, crates
}

// workspaceOf returns the workspace metadata describes, its paths relative to worktree.
// outside holds the packages of the path dependencies in worktree that name no member's directory.
// Its keys are the directories they name.
func workspaceOf(metadata cargoMetadata, outside map[string]cargoPackage, worktree string) (Workspace, error) {
	root, err := relativeTo(worktree, metadata.WorkspaceRoot)
	if err != nil {
		return Workspace{}, err
	}
	members := memberIndex{ofDir: map[string]string{}, named: map[string]bool{}, outside: outside}
	for _, pkg := range metadata.Packages {
		members.ofDir[pkg.dir()] = pkg.Name
		members.named[pkg.Name] = true
	}
	workspace := Workspace{Root: root}
	for _, pkg := range metadata.Packages {
		manifest, err := relativeTo(worktree, pkg.ManifestPath)
		if err != nil {
			return Workspace{}, err
		}
		dir := pkg.dir()
		claims := []string{dir}
		if dir == filepath.Clean(metadata.WorkspaceRoot) {
			claims = rootMemberClaims(dir, pkg.Targets)
		}
		// A target's source file may lie under another member's directory, so each is claimed by itself too.
		for _, target := range pkg.Targets {
			claims = append(claims, target.SrcPath)
		}
		dependencies, crates := members.reachedBy(pkg.Dependencies)
		member := Member{Name: pkg.Name, Version: pkg.Version, Manifest: manifest, Dependencies: dependencies}
		for _, crate := range crates {
			// A crate reached through a symbolic link may lie outside the worktree, and still identifies itself.
			rel, err := filepath.Rel(worktree, crate)
			if err != nil {
				return Workspace{}, err
			}
			member.OutsideCrates = append(member.OutsideCrates, filepath.ToSlash(rel))
		}
		for _, claim := range claims {
			rel, err := relativeTo(worktree, claim)
			if err != nil {
				return Workspace{}, err
			}
			if !slices.Contains(member.Claims, rel) {
				member.Claims = append(member.Claims, rel)
			}
		}
		workspace.Members = append(workspace.Members, member)
	}
	return workspace, nil
}

// rootMemberClaims returns the absolute paths a member whose manifest sits in the workspace root dir owns.
// That directory holds the whole workspace, so the member owns the directory of each target's source file.
// Of a target file in dir itself, it owns that file alone.
func rootMemberClaims(dir string, targets []cargoTarget) []string {
	var claims []string
	for _, target := range targets {
		claim := filepath.Dir(target.SrcPath)
		if claim == dir {
			claim = target.SrcPath
		}
		claims = append(claims, claim)
	}
	return claims
}
