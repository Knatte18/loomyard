// rust.go holds the farm's code for the cargo-lock dependency kind:
// the crates.io crates a cargo directory source holds unpacked.

package farmserve

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/internal/links"
)

// cargoLockDependencies is the dependency kind of the crates.io crates a Cargo.lock names.
// Its directory under the farm's dependency root holds each crate unpacked, as a cargo directory source lays it out.
// A crate's checksum file marks it whole, and the crate's directory's modification time is its last use.
// Each run gets, in place of crates.io, its own directory source of the crates it names that are held whole,
// so a crate the farm is still receiving never reaches a run's cargo.
type cargoLockDependencies struct{ cacheDirName }

// The run's own cargo directories, below the run's temp directory.
const (
	// cargoRunHomeName is the run's cargo home, which holds its config.
	cargoRunHomeName = "cargo-home"
	// cargoRunCratesName is the run's directory source: a link to each of the run's crates held whole.
	cargoRunCratesName = "cargo-crates"
)

// cargoConfigName is the config file of a cargo home.
const cargoConfigName = "config.toml"

// cargoHomeSetting is the environment entry that names cargo's home.
const cargoHomeSetting = "CARGO_HOME"

// cargoCratesSource is the name of the source that replaces crates.io in a run's cargo config.
const cargoCratesSource = "lym-farm-crates"

// settings implements serverDependencies: none, since cargo's home is the run's own
// and the settings get no run's temp directory.
func (cargoLockDependencies) settings(string) []string {
	return nil
}

// cacheItems implements serverDependencies: each crate's directory is one item, and any other file there is one.
func (d cargoLockDependencies) cacheItems(root string) ([]cacheItem, error) {
	return itemsBelow(d.cache(root), func(string) bool { return true })
}

// markUsed implements usageMarker: it marks a use of each crate among files.
func (cargoLockDependencies) markUsed(cache string, files []string) {
	markDependencyDirsUsed(cache, files)
}

// prepareRun implements runPreparer.
// It makes the run's directory source below temp, with a link to each crate of dependencies that cache holds whole.
// Any other crate of the cache stays out, since cargo loads every manifest of its directory source.
// It makes the run's cargo home below temp, whose config replaces crates.io with that directory source.
// It returns the entry that names that home to cargo.
func (cargoLockDependencies) prepareRun(temp, cache string, dependencies []farmwire.Dependency) ([]string, error) {
	home := filepath.Join(temp, cargoRunHomeName)
	crates := filepath.Join(temp, cargoRunCratesName)
	for _, dir := range []string{home, crates} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return nil, fmt.Errorf("create the run's cargo directory: %w", err)
		}
	}
	for _, dependency := range dependencies {
		crate, ok := farmlang.CrateDir(dependency)
		if !ok {
			continue
		}
		held := filepath.Join(cache, crate)
		if !isRegularFile(filepath.Join(held, farmlang.CrateChecksumName)) {
			continue
		}
		if err := links.Create(filepath.Join(crates, crate), held); err != nil {
			return nil, fmt.Errorf("link the run's directory source to the farm's crate %s: %w", crate, err)
		}
	}
	config, err := cargoSourceConfig(crates)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(home, cargoConfigName), []byte(config), 0o600); err != nil {
		return nil, fmt.Errorf("write the run's cargo config: %w", err)
	}
	return []string{cargoHomeSetting + "=" + home}, nil
}

// cargoSourceConfig returns the cargo config that replaces crates.io with the directory source at crates.
func cargoSourceConfig(crates string) (string, error) {
	if strings.ContainsFunc(crates, func(r rune) bool { return r == '\'' || unicode.IsControl(r) }) {
		return "", fmt.Errorf("the run's directory source %q is no path a TOML literal string can hold", crates)
	}
	return "[source.crates-io]\nreplace-with = '" + cargoCratesSource + "'\n\n" +
		"[source." + cargoCratesSource + "]\ndirectory = '" + crates + "'\n", nil
}
