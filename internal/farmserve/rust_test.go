// rust_test.go covers the cargo-lock dependency kind: a run's directory source and cargo home.
// It also covers the crate directories a trim sees, and the record of a crate's use.

package farmserve

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// cargoLockDir is the cargo-lock kind's directory source, by slash path below the RAM root.
const cargoLockDir = lymdirs.FarmDependencyRootName + "/cargo-lock"

// writeFiles writes each file of files, a map from slash path below dir to content, below dir.
func writeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		mustDo(t, os.MkdirAll(filepath.Dir(path), 0o755))
		mustDo(t, os.WriteFile(path, []byte(content), 0o644))
	}
}

func TestCargoLockPrepareRun(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// files are the contents of the files, by slash path below the farm's crates.
		files map[string]string
		// named are the crates of the run, each at version 1.0.0.
		named []string
		// linked are the crate directories the run's directory source must hold, in name order.
		linked []string
	}{
		{"AWholeCrateIsLinked", map[string]string{
			"serde-1.0.0/.cargo-checksum.json": "{}",
			"serde-1.0.0/src/lib.rs":           "pub fn f() {}",
		}, []string{"serde"}, []string{"serde-1.0.0"}},
		{"ACrateWithoutItsChecksumFileIsLeftOut", map[string]string{
			"serde-1.0.0/.cargo-checksum.json": "{}",
			"tokio-1.0.0/src/lib.rs":           "pub fn g() {}",
		}, []string{"serde", "tokio"}, []string{"serde-1.0.0"}},
		{"AHeldCrateTheRunDoesNotNameIsLeftOut", map[string]string{
			"serde-1.0.0/.cargo-checksum.json": "{}",
			"tokio-1.0.0/.cargo-checksum.json": "{}",
		}, []string{"serde"}, []string{"serde-1.0.0"}},
		{"AnAbsentCacheGivesAnEmptyDirectorySource", nil, []string{"serde"}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			temp, root := t.TempDir(), t.TempDir()
			cache := filepath.Join(root, filepath.FromSlash(cargoLockDir))
			writeFiles(t, cache, tt.files)
			crates := filepath.Join(temp, "cargo-crates")

			var dependencies []farmwire.Dependency
			for _, name := range tt.named {
				dependencies = append(dependencies, farmwire.Dependency{Name: name, Version: "1.0.0"})
			}

			got, err := mustLanguage(t, "rust").prepareRun(temp, root, dependencies)

			if err != nil {
				t.Fatalf("prepareRun() error = %v; want nil", err)
			}
			if want := []string{"CARGO_HOME=" + filepath.Join(temp, "cargo-home")}; !slices.Equal(got, want) {
				t.Errorf("prepareRun() = %q; want %q", got, want)
			}
			entries, err := os.ReadDir(crates)
			mustDo(t, err)
			var names []string
			for _, entry := range entries {
				names = append(names, entry.Name())
			}
			if !slices.Equal(names, tt.linked) {
				t.Errorf("the run's directory source holds %q; want %q", names, tt.linked)
			}
			for name, content := range tt.files {
				if dir, _, _ := strings.Cut(name, "/"); !slices.Contains(tt.linked, dir) {
					continue
				}
				viaLink, err := os.ReadFile(filepath.Join(crates, filepath.FromSlash(name)))
				mustDo(t, err)
				if string(viaLink) != content {
					t.Errorf("the run's directory source holds %s with %q; want %q", name, viaLink, content)
				}
			}
			config, err := os.ReadFile(filepath.Join(temp, "cargo-home", "config.toml"))
			mustDo(t, err)
			wantConfig := "[source.crates-io]\nreplace-with = 'lym-farm-crates'\n\n" +
				"[source.lym-farm-crates]\ndirectory = '" + crates + "'\n"
			if string(config) != wantConfig {
				t.Errorf("the run's cargo config = %q; want %q", config, wantConfig)
			}
		})
	}
}

func TestCargoLockCacheItemsAndMarking(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	type item struct {
		kind  int
		bytes int64
	}

	t.Run("EachCrateDirectoryIsOneItemOfItsFilesBytesAndEachLooseFileOne", func(t *testing.T) {
		t.Parallel()
		root := t.TempDir()
		writeFiles(t, filepath.Join(root, filepath.FromSlash(cargoLockDir)), map[string]string{
			"serde-1.0.0/.cargo-checksum.json": "{}",
			"serde-1.0.0/src/lib.rs":           "12345678",
			"tokio-1.0.0/Cargo.toml":           "abc",
			"stray.txt":                        "xyz",
		})

		items, err := mustLanguage(t, "rust").cacheItems(root)

		if err != nil {
			t.Fatalf("cacheItems() error = %v; want nil", err)
		}
		got := map[string]item{}
		for _, held := range items {
			relative, err := filepath.Rel(root, held.path)
			mustDo(t, err)
			got[filepath.ToSlash(relative)] = item{held.kind, held.bytes}
		}
		want := map[string]item{
			cargoLockDir + "/serde-1.0.0": {itemModuleDir, 10},
			cargoLockDir + "/tokio-1.0.0": {itemModuleDir, 3},
			cargoLockDir + "/stray.txt":   {itemFile, 3},
		}
		if !maps.Equal(got, want) {
			t.Errorf("cacheItems() kinds and bytes by path = %v; want %v", got, want)
		}
	})

	t.Run("AnAbsentCacheHoldsNoItem", func(t *testing.T) {
		t.Parallel()

		items, err := mustLanguage(t, "rust").cacheItems(t.TempDir())

		if err != nil || len(items) != 0 {
			t.Errorf("cacheItems() = %v, %v; want no item and no error", items, err)
		}
	})

	t.Run("MarkingUsedMovesTheNamedCratesDirectoryTimeAlone", func(t *testing.T) {
		t.Parallel()
		old := time.Unix(60, 0)
		root := t.TempDir()
		cache := filepath.Join(root, filepath.FromSlash(cargoLockDir))
		writeFiles(t, cache, map[string]string{
			"serde-1.0.0/.cargo-checksum.json": "{}",
			"tokio-1.0.0/.cargo-checksum.json": "{}",
		})
		for _, crate := range []string{"serde-1.0.0", "tokio-1.0.0"} {
			mustDo(t, os.Chtimes(filepath.Join(cache, crate), old, old))
		}
		serde := farmwire.Dependency{Name: "serde", Version: "1.0.0"}
		tokio := farmwire.Dependency{Name: "tokio", Version: "1.0.0"}

		markHeldDependenciesUsed("rust", root, []farmwire.Dependency{serde, tokio}, []farmwire.Dependency{tokio})

		for crate, wantUsed := range map[string]bool{"serde-1.0.0": true, "tokio-1.0.0": false} {
			info, err := os.Stat(filepath.Join(cache, crate))
			mustDo(t, err)
			if used := info.ModTime().After(old); used != wantUsed {
				t.Errorf("modification time of %s advanced = %v; want %v", crate, used, wantUsed)
			}
		}
	})
}
