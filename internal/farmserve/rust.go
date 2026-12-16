// rust.go holds the farm's code for the rustup toolchain kind and the cargo-lock dependency kind:
// a rustup toolchain directory, and the crates.io crates a cargo directory source holds unpacked.

package farmserve

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/fslink"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/logger"
	"github.com/Knatte18/loomyard/internal/lymdirs"
)

// rustupToolchain is a rustup toolchain directory with rustc at the row's program path, cargo beside it,
// and the caller's cargo-nextest in its bin directory.
// It keeps no cache and no home directory of its own: cargo's home is the run's, and its build output lies in the tree.
type rustupToolchain struct{}

// cacheDirNames implements serverToolchain: none.
func (rustupToolchain) cacheDirNames() []string {
	return nil
}

// homeDirs implements serverToolchain: none.
func (rustupToolchain) homeDirs() []string {
	return nil
}

// settings implements serverToolchain: none.
// The rust row's run settings and the cargo-lock dependency kind state each of cargo's settings.
func (rustupToolchain) settings(string, string, string) []string {
	return nil
}

// crashReportPattern implements serverToolchain: none.
func (rustupToolchain) crashReportPattern() string {
	return ""
}

// cacheItems implements serverToolchain: none.
func (rustupToolchain) cacheItems(string) ([]cacheItem, error) {
	return nil, nil
}

// cargoLockDependencies is the dependency kind of the crates.io crates a Cargo.lock names.
// Its directory under the farm's dependency root holds each crate unpacked, as a cargo directory source lays it out.
// A crate's checksum file marks it whole, and the crate's directory's modification time is its last use.
// Each run gets its own directory source of links to the crates it names that are held whole.
// It also gets a cargo home whose config replaces crates.io with that source.
// A crate the farm is still receiving so never reaches a run's cargo.
type cargoLockDependencies struct{}

// cargoLockDirName is the shared crates' path below a peer's caches.
var cargoLockDirName = filepath.Join(lymdirs.FarmDependencyRootName, langtable.DependenciesCargoLock.String())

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

// cacheDirNames implements serverDependencies: the shared crates.
func (cargoLockDependencies) cacheDirNames() []string {
	return []string{cargoLockDirName}
}

// cache implements serverDependencies: the shared crates.
func (cargoLockDependencies) cache(root string) string {
	return filepath.Join(root, cargoLockDirName)
}

// cachePath implements serverDependencies: a crate's file lies in the shared crates as the caller names it.
func (cargoLockDependencies) cachePath(name string) string {
	return name
}

// settings implements serverDependencies: none.
// cargo's home is the run's own, which prepareRun makes and names, since the settings get no run's temp directory.
func (cargoLockDependencies) settings(string) []string {
	return nil
}

// cacheItems implements serverDependencies: each crate's directory is one item, and any other file there is one.
func (d cargoLockDependencies) cacheItems(root string) ([]cacheItem, error) {
	dir := d.cache(root)
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var items []cacheItem
	for _, entry := range entries {
		path := filepath.Join(dir, entry.Name())
		if entry.IsDir() {
			item, err := dirItem(path, entry)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			if err != nil {
				return nil, err
			}
			items = append(items, item)
			continue
		}
		item, ok, err := regularFileItem(path, entry)
		if err != nil {
			return nil, err
		}
		if ok {
			items = append(items, item)
		}
	}
	return items, nil
}

// markUsed implements usageMarker: it sets the modification time of the directory of each crate among files to now.
// A grant calls it while its run holds slots, so no trim runs meanwhile.
// A directory that cannot be touched keeps its time, and the crate is then evicted as if used no later.
func (cargoLockDependencies) markUsed(cache string, files []string) {
	now := time.Now()
	for _, file := range files {
		dir := path.Dir(file)
		if err := os.Chtimes(filepath.Join(cache, filepath.FromSlash(dir)), now, now); err != nil {
			logger.Warn("farmserve: a held crate's last use was not recorded", "crate", dir, "err", err)
		}
	}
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
		crate, ok := farmwire.CrateDir(dependency)
		if !ok {
			continue
		}
		held := filepath.Join(cache, crate)
		if !isRegularFile(filepath.Join(held, farmwire.CrateChecksumName)) {
			continue
		}
		if err := fslink.CreateDirLink(filepath.Join(crates, crate), held); err != nil {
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
// The path goes into a TOML literal string, so one holding a quote or a control character is an error.
func cargoSourceConfig(crates string) (string, error) {
	if strings.ContainsFunc(crates, func(r rune) bool { return r == '\'' || unicode.IsControl(r) }) {
		return "", fmt.Errorf("the run's directory source %q is no path a TOML literal string can hold", crates)
	}
	return "[source.crates-io]\nreplace-with = '" + cargoCratesSource + "'\n\n" +
		"[source." + cargoCratesSource + "]\ndirectory = '" + crates + "'\n", nil
}
