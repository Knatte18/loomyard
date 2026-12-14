// workspace.go reads a Cargo workspace from `cargo metadata`.
// It names each member, the files it owns and the members it depends on.

package rustimpact

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/logger"
)

// cargoProgram is the program whose metadata subcommand lists a workspace's members.
const cargoProgram = "cargo"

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
	// Claims are the worktree-relative slash paths whose files the member owns: directories, or single files.
	Claims []string
	// Dependencies are the names of the members it depends on, through a dependency of any kind.
	Dependencies []string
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
type cargoDependency struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

// cargoTarget is one build target of a package, such as its library, a binary or an integration test.
type cargoTarget struct {
	SrcPath string `json:"src_path"`
}

// ReadWorkspace runs `cargo metadata --no-deps --offline` in the tier's dir under worktree and returns its workspace.
// dir is relative to worktree.
// ctx bounds the spawn: a cancelled ctx kills a stalled cargo.
// A cargo that fails, output that does not parse and a member outside worktree are returned as the error.
func ReadWorkspace(ctx context.Context, worktree, dir string) (Workspace, error) {
	// cargo prints the paths of the directory it runs in with symbolic links resolved,
	// so they are made relative to the resolved worktree.
	resolved, err := filepath.EvalSymlinks(worktree)
	if err != nil {
		return Workspace{}, err
	}
	runDir := filepath.Join(resolved, filepath.FromSlash(dir))
	cmd := exec.CommandContext(ctx, cargoProgram, "metadata", "--format-version", "1", "--no-deps", "--offline")
	cmd.Dir = runDir
	logger.Info("rustimpact: spawning cargo metadata", "dir", runDir)
	output, err := cmd.Output()
	logger.Info("rustimpact: cargo metadata exited", "dir", runDir, "err", err)
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return Workspace{}, fmt.Errorf("%w: %s", err, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return Workspace{}, err
	}
	return parseMetadata(output, resolved)
}

// parseMetadata returns the workspace `cargo metadata --no-deps` output describes, its paths relative to worktree.
func parseMetadata(output []byte, worktree string) (Workspace, error) {
	var metadata cargoMetadata
	if err := json.Unmarshal(output, &metadata); err != nil {
		return Workspace{}, fmt.Errorf("parse the cargo metadata output: %w", err)
	}
	relative := func(absolute string) (string, error) {
		rel, err := filepath.Rel(worktree, absolute)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("cargo metadata names %s, which lies outside the worktree %s", absolute, worktree)
		}
		return filepath.ToSlash(rel), nil
	}
	root, err := relative(metadata.WorkspaceRoot)
	if err != nil {
		return Workspace{}, err
	}
	memberOfDir := map[string]string{}
	isMember := map[string]bool{}
	for _, pkg := range metadata.Packages {
		memberOfDir[filepath.Dir(pkg.ManifestPath)] = pkg.Name
		isMember[pkg.Name] = true
	}
	workspace := Workspace{Root: root}
	for _, pkg := range metadata.Packages {
		dir := filepath.Dir(pkg.ManifestPath)
		claims := []string{dir}
		if dir == filepath.Clean(metadata.WorkspaceRoot) {
			claims = rootMemberClaims(dir, pkg.Targets)
		}
		// A target's source file may lie under another member's directory, so each is claimed by itself too.
		for _, target := range pkg.Targets {
			claims = append(claims, target.SrcPath)
		}
		member := Member{Name: pkg.Name, Version: pkg.Version}
		for _, claim := range claims {
			rel, err := relative(claim)
			if err != nil {
				return Workspace{}, err
			}
			if !slices.Contains(member.Claims, rel) {
				member.Claims = append(member.Claims, rel)
			}
		}
		for _, dependency := range pkg.Dependencies {
			// A dependency with no path may still be a member, redirected onto its path by `[patch]`,
			// so a member's name alone makes the edge.
			name, ok := dependency.Name, isMember[dependency.Name]
			if dependency.Path != "" {
				name, ok = memberOfDir[filepath.Clean(dependency.Path)]
			}
			if ok && !slices.Contains(member.Dependencies, name) {
				member.Dependencies = append(member.Dependencies, name)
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
