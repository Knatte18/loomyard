// rustfmt.go implements the rustfmt formatter kind: `rustfmt` from PATH over the files of Cargo crates.
// A file is rewritten only when `cargo fmt` would rewrite it, in the edition and style `cargo fmt` gives it.
// No file but the ones given is rewritten.

package sourceformat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/tentrun"
)

const (
	// rustfmtProgram is the name of Rust's formatter, which rustup puts on PATH as a proxy that honours rust-toolchain.toml.
	rustfmtProgram = "rustfmt"
	// cargoProgram is the name of Rust's package manager, which names each crate's root file and edition.
	cargoProgram = "cargo"
	// cargoManifestName is the base name of a Cargo manifest.
	cargoManifestName = "Cargo.toml"
)

// cargoMetadata is the part of `cargo metadata` output that names a workspace's crates, its paths absolute.
type cargoMetadata struct {
	WorkspaceRoot string `json:"workspace_root"`
	Packages      []struct {
		ManifestPath string      `json:"manifest_path"`
		Targets      []crateRoot `json:"targets"`
	} `json:"packages"`
}

// crateRoot is the source file a crate's module tree starts from, such as `src/lib.rs`.
type crateRoot struct {
	// SrcPath is absolute.
	SrcPath string `json:"src_path"`
	// Edition is never empty: it is the default edition when the manifest names none.
	Edition string `json:"edition"`
	// PackageDir is the absolute directory of the crate's package.
	PackageDir string `json:"-"`
}

// formatCrateFiles rewrites those of files, some of request's, that `cargo fmt` would rewrite.
// It returns a note per missing program and per failure that leaves one of files as it was.
// A file in no crate is left without a note.
func formatCrateFiles(ctx context.Context, request Request, language string, files []string) []string {
	root, tent := request.Root, request.Tent
	manifests := nearestManifests(root, files)
	if len(manifests) == 0 {
		return nil
	}
	for _, program := range []string{rustfmtProgram, cargoProgram} {
		if _, err := exec.LookPath(program); err != nil {
			skip := toolSkip{reason: "no " + program + " program is on PATH", files: len(files)}
			return []string{skipNote(language, skip, len(files))}
		}
	}
	// cargo and rustfmt print paths with symbolic links resolved.
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		logger.Warn("sourceformat: the worktree root could not be resolved", "root", root, "cause", err)
		return []string{fmt.Sprintf("%s: the worktree root could not be resolved, so no %s file was formatted", language, language)}
	}
	crates, notes := crateRoots(ctx, tent, resolved, language, manifests)
	pending := map[string]string{}
	for _, file := range files {
		pending[filepath.Join(resolved, filepath.FromSlash(file))] = file
	}
	// A file that crates of two editions share is rewritten by each in turn, and `cargo fmt` ends on the later edition.
	slices.SortStableFunc(crates, func(a, b crateRoot) int { return strings.Compare(a.Edition, b.Edition) })
	for _, crate := range crates {
		misformatted, err := misformattedFiles(ctx, tent, crate)
		if err != nil {
			name := slashRelative(resolved, crate.SrcPath)
			logger.Warn("sourceformat: rustfmt could not check a crate", "crateRoot", name, "cause", err)
			// A crate's root file can lie outside its package's directory.
			if _, asked := pending[crate.SrcPath]; asked || holdsFileOfPackage(pending, crates, crate.PackageDir) {
				notes = append(notes, fmt.Sprintf("%s: %s failed on the crate of %s, so the files only that crate reads were left as they are", language, rustfmtProgram, name))
			}
			continue
		}
		for _, full := range misformatted {
			file, ok := pending[full]
			if !ok {
				continue
			}
			if err := formatInCrate(ctx, tent, crate, full); err != nil {
				delete(pending, full)
				logger.Warn("sourceformat: rustfmt over a source file's text failed", "file", file, "cause", err)
				notes = append(notes, fmt.Sprintf("%s: %s failed on %s, so it was left as it is", language, rustfmtProgram, file))
			}
		}
	}
	return notes
}

// holdsFileOfPackage reports whether a key of files, absolute paths, belongs to the package in the directory dir:
// it lies under dir, and under no package directory of crates below dir.
func holdsFileOfPackage(files map[string]string, crates []crateRoot, dir string) bool {
	for full := range files {
		nested := func(crate crateRoot) bool {
			return liesUnder(crate.PackageDir, dir) && liesUnder(full, crate.PackageDir)
		}
		if liesUnder(full, dir) && !slices.ContainsFunc(crates, nested) {
			return true
		}
	}
	return false
}

// liesUnder reports whether the absolute path full lies under the directory dir.
func liesUnder(full, dir string) bool {
	return strings.HasPrefix(full, dir+string(filepath.Separator))
}

// nearestManifests returns the slash path of the nearest manifest above each of files, slash paths under root, each once.
// A file with no manifest between it and root adds none.
func nearestManifests(root string, files []string) []string {
	var manifests []string
	for _, file := range files {
		for dir := path.Dir(file); ; dir = path.Dir(dir) {
			manifest := path.Join(dir, cargoManifestName)
			if isFile(filepath.Join(root, filepath.FromSlash(manifest))) {
				if !slices.Contains(manifests, manifest) {
					manifests = append(manifests, manifest)
				}
				break
			}
			if dir == "." {
				break
			}
		}
	}
	return manifests
}

// crateRoots returns the root of every crate in the workspaces of manifests, slash paths under root.
// It returns a note per manifest whose workspace cargo could not read.
func crateRoots(ctx context.Context, tent *tentrun.Tent, root, language string, manifests []string) (crates []crateRoot, notes []string) {
	read := map[string]bool{}
	for _, manifest := range manifests {
		full := filepath.Join(root, filepath.FromSlash(manifest))
		if read[full] {
			continue
		}
		metadata, err := readCargoMetadata(ctx, tent, filepath.Dir(full))
		if err != nil {
			logger.Warn("sourceformat: cargo could not read a manifest", "manifest", manifest, "cause", err)
			notes = append(notes, fmt.Sprintf("%s: %s could not read %s, so the files of its crates were left as they are", language, cargoProgram, manifest))
			continue
		}
		read[filepath.Join(metadata.WorkspaceRoot, cargoManifestName)] = true
		for _, pkg := range metadata.Packages {
			read[filepath.Clean(pkg.ManifestPath)] = true
			for _, crate := range pkg.Targets {
				crate.PackageDir = filepath.Dir(pkg.ManifestPath)
				if !slices.Contains(crates, crate) {
					crates = append(crates, crate)
				}
			}
		}
	}
	return crates, notes
}

// readCargoMetadata returns the metadata of the workspace that the manifest in the directory dir belongs to.
func readCargoMetadata(ctx context.Context, tent *tentrun.Tent, dir string) (cargoMetadata, error) {
	var metadata cargoMetadata
	output, err := runForOutput(ctx, tent, dir, nil, cargoProgram, "metadata", "--format-version", "1", "--no-deps", "--offline")
	if err != nil {
		return metadata, err
	}
	if err := json.Unmarshal(output, &metadata); err != nil {
		return metadata, fmt.Errorf("parse the cargo metadata output: %w", err)
	}
	return metadata, nil
}

// misformattedFiles returns the absolute paths of the files rustfmt would change when it formats crate.
func misformattedFiles(ctx context.Context, tent *tentrun.Tent, crate crateRoot) ([]string, error) {
	output, err := runForOutput(ctx, tent, filepath.Dir(crate.SrcPath), nil, rustfmtProgram, "--edition", crate.Edition, "--check", "-l", crate.SrcPath)
	listed := strings.TrimSpace(string(output))
	if listed == "" {
		return nil, err
	}
	// rustfmt exits non-zero both when it lists a file and when it fails, and it lists none of a crate it cannot parse.
	var files []string
	for line := range strings.Lines(listed) {
		// rustfmt resolves the path it is given, and Windows returns a resolved path with this prefix.
		files = append(files, filepath.Clean(strings.TrimPrefix(strings.TrimSpace(line), `\\?\`)))
	}
	return files, nil
}

// formatInCrate rewrites the file at the absolute path full to its formatting as a module of crate.
// The file is left as it was when rustfmt gives no formatting of it.
func formatInCrate(ctx context.Context, tent *tentrun.Tent, crate crateRoot, full string) error {
	info, err := os.Stat(full)
	if err != nil {
		return err
	}
	source, err := os.ReadFile(full)
	if err != nil {
		return err
	}
	// rustfmt rewrites the modules of a file named to it too, so it gets the text alone.
	// It then looks for its config from its working directory, and a crate's config is the one its root file finds.
	formatted, err := runForOutput(ctx, tent, filepath.Dir(crate.SrcPath), source, rustfmtProgram, "--edition", crate.Edition)
	if err != nil {
		// rustfmt exits 1 with a complete formatting when it could not remove some whitespace.
		var exit *exec.ExitError
		if !(errors.As(err, &exit) && exit.ExitCode() == 1 && len(formatted) > 0) {
			return err
		}
		logger.Warn("sourceformat: rustfmt reported a fault in a file it formatted", "file", full, "cause", err)
	}
	return os.WriteFile(full, formatted, info.Mode().Perm())
}

// runForOutput runs program with args in dir over input, in tent when it is not nil, and returns its standard output.
// A program that fails by itself still gives its output; a run the timeout or ctx stops gives none.
// The error of a run that exits non-zero holds the end of its standard error.
func runForOutput(ctx context.Context, tent *tentrun.Tent, dir string, input []byte, program string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	var output, complaints bytes.Buffer
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Dir = dir
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(input), &output, &complaints
	// A program on PATH can be a proxy whose child holds the pipes open after the timeout has killed the proxy.
	cmd.WaitDelay = time.Second
	logger.Info("sourceformat: running a program", "program", program, "dir", dir)
	stay, err := tent.Enter(ctx, cmd)
	if err == nil {
		err = stay.End(cmd.Run())
	}
	logger.Info("sourceformat: the program ended", "program", program, "exitCode", cmd.ProcessState.ExitCode())
	if err != nil {
		// Windows ends a killed program with exit code 1, so only the context tells a cut-off output from a whole one.
		if stopped := ctx.Err(); stopped != nil {
			return nil, fmt.Errorf("%w: %w", stopped, err)
		}
		return output.Bytes(), fmt.Errorf("%w: %s", err, outputTail(complaints.Bytes()))
	}
	return output.Bytes(), nil
}

// slashRelative returns the absolute path full as a slash path relative to root, or full itself when it has none.
func slashRelative(root, full string) string {
	relative, err := filepath.Rel(root, full)
	if err != nil {
		return full
	}
	return filepath.ToSlash(relative)
}
