// rustfmt.go implements the rustfmt formatter kind: `rustfmt` from PATH.
// It runs the program once per file, on the file's text, with the edition the file's crate manifest names,
// so no file but the ones given is rewritten.

package sourceformat

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/Knatte18/loomyard/internal/logger"
)

// rustfmtProgram is the name of Rust's formatter, which rustup puts on PATH as a proxy that honours rust-toolchain.toml.
const rustfmtProgram = "rustfmt"

// cargoManifestName is the base name of a Cargo manifest.
const cargoManifestName = "Cargo.toml"

// cargoManifest is the part of a Cargo manifest that decides an edition.
type cargoManifest struct {
	Package *struct {
		// Edition is the edition's string, or the table that inherits the workspace's.
		Edition any `toml:"edition"`
	} `toml:"package"`
	Workspace struct {
		Package struct {
			Edition string `toml:"edition"`
		} `toml:"package"`
	} `toml:"workspace"`
}

// rustfmtRuns splits the slash paths files under root into one run per crate edition of the `rustfmt` on PATH.
// Each run formats the text of each of its files.
func rustfmtRuns(root string, files []string) ([]toolRun, []toolSkip) {
	program, err := exec.LookPath(rustfmtProgram)
	if err != nil {
		return nil, []toolSkip{{reason: "no " + rustfmtProgram + " program is on PATH", files: len(files)}}
	}
	runs := rustfmtEditionRuns(root, files)
	for i := range runs {
		runs[i].program = program
		runs[i].throughStdin = true
	}
	return runs, nil
}

// formatThroughStdin rewrites each file of run, a slash path under root.
// The program runs in the file's directory and reads the file's text on standard input.
// Its standard output becomes the file's new text.
// It returns a note per file it left as it was because the program or the write failed.
func formatThroughStdin(ctx context.Context, root, language string, run toolRun) []string {
	var notes []string
	for _, file := range run.files {
		if err := formatFileThroughStdin(ctx, filepath.Join(root, filepath.FromSlash(file)), run); err != nil {
			logger.Warn("sourceformat: a program over a source file's text failed", "program", run.program, "file", file, "cause", err)
			notes = append(notes, fmt.Sprintf("%s: %s failed on %s, so it was left as it is", language, filepath.Base(run.program), file))
		}
	}
	return notes
}

// formatFileThroughStdin rewrites the file at full to what run's program writes when it reads the file's text.
// The file is left as it was unless the program exits zero within toolTimeout.
func formatFileThroughStdin(ctx context.Context, full string, run toolRun) error {
	info, err := os.Stat(full)
	if err != nil {
		return err
	}
	source, err := os.ReadFile(full)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, toolTimeout)
	defer cancel()
	var formatted, complaints bytes.Buffer
	cmd := exec.CommandContext(ctx, run.program, run.args...)
	// The program looks for its config from its working directory, so a nested one applies.
	cmd.Dir = filepath.Dir(full)
	// A program on PATH can be a proxy whose child holds the pipes open after the timeout has killed the proxy.
	cmd.WaitDelay = time.Second
	cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(source), &formatted, &complaints
	logger.Info("sourceformat: running a program over a source file's text", "program", run.program)
	err = cmd.Run()
	logger.Info("sourceformat: the program ended", "program", run.program, "exitCode", cmd.ProcessState.ExitCode())
	if err != nil {
		return fmt.Errorf("%w: %s", err, outputTail(complaints.Bytes()))
	}
	if bytes.Equal(formatted.Bytes(), source) {
		return nil
	}
	return os.WriteFile(full, formatted.Bytes(), info.Mode().Perm())
}

// rustfmtEditionRuns groups the slash paths files under root by their crate's edition, one run per edition.
// It leaves each run's program unset.
// Run on files alone, rustfmt parses them as the 2015 edition unless a rustfmt.toml names another,
// so each run passes its edition; files whose manifest names none leave the choice to rustfmt and its config.
func rustfmtEditionRuns(root string, files []string) []toolRun {
	var runs []toolRun
	for _, file := range files {
		var args []string
		if edition := crateEdition(root, file); edition != "" {
			args = []string{"--edition", edition}
		}
		at := slices.IndexFunc(runs, func(run toolRun) bool { return slices.Equal(run.args, args) })
		if at < 0 {
			runs = append(runs, toolRun{args: args})
			at = len(runs) - 1
		}
		runs[at].files = append(runs[at].files, file)
	}
	return runs
}

// crateEdition returns the edition the nearest manifest above the slash path file under root names.
// A package that inherits its edition takes the `[workspace.package]` one of root's manifest.
// It returns "" when no manifest is found or the nearest one names no edition.
func crateEdition(root, file string) string {
	for dir := path.Dir(file); ; dir = path.Dir(dir) {
		manifest, found := readCargoManifest(filepath.Join(root, filepath.FromSlash(dir), cargoManifestName))
		if !found {
			if dir == "." {
				return ""
			}
			continue
		}
		if manifest.Package == nil {
			return manifest.Workspace.Package.Edition
		}
		switch edition := manifest.Package.Edition.(type) {
		case string:
			return edition
		case map[string]any:
			if edition["workspace"] == true {
				workspace, _ := readCargoManifest(filepath.Join(root, cargoManifestName))
				return workspace.Workspace.Package.Edition
			}
		}
		return ""
	}
}

// readCargoManifest reads the manifest at path; found is false when it cannot be read as TOML.
func readCargoManifest(path string) (manifest cargoManifest, found bool) {
	_, err := toml.DecodeFile(path, &manifest)
	return manifest, err == nil
}
