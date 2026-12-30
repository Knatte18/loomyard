// ruff.go implements the ruff-format formatter kind: `ruff format` from the virtual environment of each file's project,
// or from PATH for a project whose environment is not made yet.

package sourceformat

import (
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
)

// ruffProgram is the name of ruff's program.
const ruffProgram = "ruff"

// pythonManifestName is the base name of the manifest that marks a directory as a Python project.
const pythonManifestName = "pyproject.toml"

// venvName is the base name of a project's virtual environment directory.
const venvName = ".venv"

// The slash paths of ruff relative to the directory that holds its virtual environment, per venv layout.
const (
	ruffPosixProgram   = venvName + "/bin/" + ruffProgram
	ruffWindowsProgram = venvName + "/Scripts/" + ruffProgram + ".exe"
)

// ruffRuns groups the slash paths files under root by the ruff that formats them, one toolRun per program.
// A file no ruff formats is counted in the skip that names why.
func ruffRuns(root string, files []string) (runs []toolRun, skips []toolSkip) {
	for _, file := range files {
		program, reason := ruffOf(root, file)
		if program == "" {
			at := slices.IndexFunc(skips, func(skip toolSkip) bool { return skip.reason == reason })
			if at < 0 {
				skips = append(skips, toolSkip{reason: reason})
				at = len(skips) - 1
			}
			skips[at].files++
			continue
		}
		at := slices.IndexFunc(runs, func(run toolRun) bool { return run.program == program })
		if at < 0 {
			// ruff formats a file named to it even when the project's config excludes the file, unless told otherwise.
			runs = append(runs, toolRun{program: program, args: []string{"format", "--force-exclude"}})
			at = len(runs) - 1
		}
		runs[at].files = append(runs[at].files, file)
	}
	return runs, skips
}

// ruffOf returns the ruff that formats the slash path file under root, or the reason there is none.
// That is the ruff in a `.venv` beside a project manifest above the file, the nearest such ruff first,
// else the one in root's `.venv`.
// A nearer manifest with no ruff beside it does not hide one further up,
// since a uv workspace's members share its root's `.venv`.
// The ruff on PATH stands in only for a file in a project when no manifest above it has a `.venv` beside it.
// A fresh worktree is such a case.
// A `.venv` without ruff beside such a manifest, or a file outside any project, gets no stand-in.
// Nobody chose ruff for such a file.
func ruffOf(root, file string) (program, reason string) {
	relative := ruffPosixProgram
	if runtime.GOOS == "windows" {
		relative = ruffWindowsProgram
	}
	project := "."
	inProject, hasVenv := false, false
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		full := filepath.Join(root, filepath.FromSlash(dir))
		isProject := isFile(filepath.Join(full, pythonManifestName))
		if isProject && !inProject {
			project, inProject = dir, true
		}
		if isProject || dir == "." {
			candidate := filepath.Join(full, filepath.FromSlash(relative))
			if isFile(candidate) {
				return candidate, ""
			}
			hasVenv = hasVenv || isProject && isDirectory(filepath.Join(full, venvName))
		}
		if dir == "." {
			break
		}
	}
	reason = path.Join(project, relative) + " is absent"
	if !inProject || hasVenv {
		return "", reason
	}
	program, err := exec.LookPath(ruffProgram)
	if err != nil {
		return "", reason + " and no " + ruffProgram + " program is on PATH"
	}
	return program, ""
}
