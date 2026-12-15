// rustfmt.go implements the rustfmt formatter kind: `rustfmt` from PATH.
// It runs the program once per edition, with the edition each file's crate manifest names.

package sourceformat

import (
	"os/exec"
	"path"
	"path/filepath"
	"slices"

	"github.com/BurntSushi/toml"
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

// rustfmtRuns splits the slash paths files under root into one run of the `rustfmt` on PATH per crate edition.
func rustfmtRuns(root string, files []string) ([]toolRun, []toolSkip) {
	program, err := exec.LookPath(rustfmtProgram)
	if err != nil {
		return nil, []toolSkip{{reason: "no " + rustfmtProgram + " program is on PATH", files: len(files)}}
	}
	runs := rustfmtEditionRuns(root, files)
	for i := range runs {
		runs[i].program = program
	}
	return runs, nil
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
