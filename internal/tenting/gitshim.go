// gitshim.go names the directories that hold the git shim scripts and writes those scripts.
// It also takes those directories out of a PATH value.

package tenting

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/shell"
	"github.com/Knatte18/loomyard/internal/standalonestate"
)

// GitShimDirEnv is the variable a session started inside tenter or with the git shim carries to name its shim directory,
// so that whatever rebuilds the session's PATH can keep that directory first.
const GitShimDirEnv = "LYM_GIT_SHIM_DIR"

// GitShimScriptHeader is the first two lines of every git shim script.
// A shim directory is known by it whatever state root the reading process resolves.
// That root comes from environment variables a program inside a tent may change for its children.
const GitShimScriptHeader = "#!/bin/sh\n# lym git shim\n"

// GitShimRoot returns the directory that holds every git shim directory.
// It creates nothing, and fails when no per-user state directory resolves.
func GitShimRoot() (string, error) {
	stateDir, err := standalonestate.UserStateDir()
	if err != nil {
		return "", fmt.Errorf("tenting: resolve the git shim root: %w", err)
	}
	return filepath.Join(stateDir, lymdirs.GitShimDirName), nil
}

// GitShimDir returns the git shim directory of the lym binary at the absolute path lymBinary.
// Each binary has its own, so preparing one never repoints the sessions of another binary.
// It creates nothing.
func GitShimDir(lymBinary string) (string, error) {
	root, err := GitShimRoot()
	if err != nil {
		return "", err
	}
	hash, err := standalonestate.Hash8(lymBinary)
	if err != nil {
		return "", fmt.Errorf("tenting: name the git shim directory of %s: %w", lymBinary, err)
	}
	return filepath.Join(root, hash), nil
}

// EnsureGitShimDir returns the git shim directory of the lym binary at the absolute path lymBinary.
// It first makes sure the directory holds that binary's `git` script.
// An equal script is left as it is, and a differing or missing one is renamed into place,
// so no session reads a half-written script.
func EnsureGitShimDir(lymBinary string) (string, error) {
	dir, err := GitShimDir(lymBinary)
	if err != nil {
		return "", err
	}
	if err := writeGitShimScript(dir, gitShimScript(lymBinary)); err != nil {
		return "", fmt.Errorf("tenting: write the git shim in %s: %w; way forward: make the per-user lym state directory writable", dir, err)
	}
	return dir, nil
}

// writeGitShimScript makes dir and replaces its `git` file with script, unless that file already holds it.
func writeGitShimScript(dir, script string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, "git")
	existing, err := os.ReadFile(path)
	if err == nil && string(existing) == script {
		return nil
	}
	temporary, err := os.CreateTemp(dir, ".git-")
	if err != nil {
		return err
	}
	// The removal finds nothing once the rename has taken the file.
	defer os.Remove(temporary.Name())
	_, err = temporary.WriteString(script)
	if err == nil {
		err = temporary.Chmod(0o755)
	}
	if closeErr := temporary.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}

// gitShimScript returns the shim script that runs the gitshim verb of the lym binary at lymBinary with every argument.
func gitShimScript(lymBinary string) string {
	return GitShimScriptHeader + "exec " + shell.Posix().Quote(lymBinary) + ` gitshim "$@"` + "\n"
}

// IsGitShimDir reports whether dir is a git shim directory:
// dir is root or lies below it, links resolved, or its git file opens with GitShimScriptHeader.
// An empty dir is never one, and an empty root holds none.
func IsGitShimDir(dir, root string) bool {
	if dir == "" {
		return false
	}
	if root != "" {
		relative, err := filepath.Rel(resolvedPath(root), resolvedPath(dir))
		if err == nil && relative != ".." && !strings.HasPrefix(relative, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return hasShimScript(dir)
}

// StripGitShimDirs returns pathValue, a PATH list, without its git shim directories under root or anywhere else.
// The kept entries stay in order.
func StripGitShimDirs(pathValue, root string) string {
	kept := slices.DeleteFunc(filepath.SplitList(pathValue), func(entry string) bool {
		return IsGitShimDir(entry, root)
	})
	return strings.Join(kept, string(os.PathListSeparator))
}

// StripGitShimEnv returns env, NAME=value entries, with a session's git shim taken off.
// The shim's variables are dropped, and no git shim directory stays on PATH.
// It is the environment of a program that such a session starts and that reaches the real git.
// env is left as it is.
func StripGitShimEnv(env []string) []string {
	// With no root, a shim directory is still known by its script.
	root, _ := GitShimRoot()
	stripped := make([]string, 0, len(env))
	for _, entry := range env {
		name, value, _ := strings.Cut(entry, "=")
		switch name {
		case GitShimDirEnv, WorktreeEnv, CodeStoreEnv:
			continue
		case "PATH":
			entry = name + "=" + StripGitShimDirs(value, root)
		}
		stripped = append(stripped, entry)
	}
	return stripped
}

// resolvedPath returns path cleaned, with its links resolved where it resolves.
func resolvedPath(path string) string {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return filepath.Clean(path)
	}
	return resolved
}

// hasShimScript reports whether dir holds a regular git file that opens with GitShimScriptHeader.
func hasShimScript(dir string) bool {
	script := filepath.Join(dir, "git")
	// A PATH entry may hold anything by that name, and opening a FIFO would block.
	info, err := os.Stat(script)
	if err != nil || !info.Mode().IsRegular() {
		return false
	}
	file, err := os.Open(script)
	if err != nil {
		return false
	}
	defer file.Close()
	header := make([]byte, len(GitShimScriptHeader))
	_, err = io.ReadFull(file, header)
	return err == nil && bytes.Equal(header, []byte(GitShimScriptHeader))
}
