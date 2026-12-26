// dependencies_test.go covers the install of a run's dependency stream into its language's dependency cache.

package farmserve

import (
	"archive/tar"
	"bytes"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// dependencyStream returns a tar stream of the files, a map from entry name to content.
// The files named in executable are owner-executable.
func dependencyStream(t *testing.T, files map[string]string, executable ...string) []byte {
	t.Helper()
	var stream bytes.Buffer
	writer := tar.NewWriter(&stream)
	for _, name := range slices.Sorted(maps.Keys(files)) {
		content := files[name]
		mode := int64(0o644)
		for _, program := range executable {
			if program == name {
				mode = 0o755
			}
		}
		mustDo(t, writer.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(content)), Typeflag: tar.TypeReg}))
		_, err := writer.Write([]byte(content))
		mustDo(t, err)
	}
	mustDo(t, writer.Close())
	return stream.Bytes()
}

func TestReceiveDependencies(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	const (
		modFile   = "example.com/m/@v/v1.0.0.mod"
		modCached = "cache/download/example.com/m/@v/v1.0.0.mod"
		dllFile   = "newtonsoft.json/13.0.3/lib/x.dll"
		marker    = "newtonsoft.json/13.0.3/.nupkg.metadata"
	)
	tests := []struct {
		name     string
		language farmwire.Language
		files    map[string]string
		// executable is the name of the file in files that is owner-executable.
		executable string
		// extraBytes is added to the stream's length to give the length the caller names.
		extraBytes int64
		// prepare lays out the dependency cache before the install;
		// it may return a directory the install must leave empty.
		prepare func(t *testing.T, cache string) (untouched string)
		// wantErr is what the error holds;
		// empty means the install succeeds.
		wantErr string
		// wantFiles are the files, by slash path below the cache, with the content each holds afterwards.
		wantFiles map[string]string
		// wantAbsent is a slash path below the cache that the cache does not hold afterwards.
		wantAbsent string
		// wantMode is the mode of the file wantModeOf;
		// zero means no check.
		wantModeOf string
		wantMode   os.FileMode
		// wantUsed is a file, by slash path below the cache, that prepare dates long ago and the install marks used.
		wantUsed string
	}{
		{name: "AGoModuleFileIsInstalled", language: farmwire.LanguageGo, files: map[string]string{modFile: "module m"},
			wantFiles: map[string]string{modCached: "module m"}},
		{name: "AModuleCacheThatDoesNotExistIsCreated", language: farmwire.LanguageGo, files: map[string]string{modFile: "module m"},
			wantFiles: map[string]string{modCached: "module m"},
			prepare: func(t *testing.T, cache string) string {
				mustDo(t, os.Remove(cache))
				return ""
			}},
		{name: "AFileTheCacheHoldsIsKept", language: farmwire.LanguageGo, files: map[string]string{modFile: "new"},
			wantFiles: map[string]string{modCached: "old"}, wantUsed: modCached,
			prepare: func(t *testing.T, cache string) string {
				path := filepath.Join(cache, filepath.FromSlash(modCached))
				mustDo(t, os.MkdirAll(filepath.Dir(path), 0o755))
				mustDo(t, os.WriteFile(path, []byte("old"), 0o644))
				mustDo(t, os.Chtimes(path, time.Unix(60, 0), time.Unix(60, 0)))
				return ""
			}},
		{name: "AnEntryThatIsNoGoDependencyFileIsRefused", language: farmwire.LanguageGo,
			files:   map[string]string{"example.com/m/@v/list": "v1.0.0"},
			wantErr: `"example.com/m/@v/list" is no go dependency file`},
		{name: "AStreamEndingShortOfItsLengthIsRefused", language: farmwire.LanguageGo, files: map[string]string{modFile: "module m"},
			extraBytes: 512, wantErr: "the dependency stream ended after", wantAbsent: modCached},
		{name: "ASymlinkInTheModulePathIsRefusedAndNothingIsWrittenThroughIt", language: farmwire.LanguageGo,
			files: map[string]string{modFile: "module m"}, wantErr: "is no directory",
			prepare: func(t *testing.T, cache string) string {
				elsewhere := t.TempDir()
				download := filepath.Join(cache, "cache", "download")
				mustDo(t, os.MkdirAll(download, 0o755))
				mustDo(t, os.Symlink(elsewhere, filepath.Join(download, "example.com")))
				return elsewhere
			}},
		{name: "ANuGetPackageFileIsInstalledAtTheSamePath", language: farmwire.Language("dotnet"),
			files: map[string]string{dllFile: "dll"}, wantFiles: map[string]string{dllFile: "dll"}},
		{name: "ANuGetPackageWithItsMarkerIsInstalledWhole", language: farmwire.Language("dotnet"),
			files: map[string]string{dllFile: "dll", marker: "{}"}, wantFiles: map[string]string{dllFile: "dll", marker: "{}"}},
		{name: "ANuGetPackageWhoseOtherFilesFailToInstallIsNotMarkedWhole", language: farmwire.Language("dotnet"),
			files: map[string]string{dllFile: "dll", marker: "{}"}, wantErr: "is no directory", wantAbsent: marker,
			prepare: func(t *testing.T, cache string) string {
				blocker := filepath.Join(cache, "newtonsoft.json", "13.0.3", "lib")
				mustDo(t, os.MkdirAll(filepath.Dir(blocker), 0o755))
				mustDo(t, os.WriteFile(blocker, []byte("a file where the directory belongs"), 0o644))
				return ""
			}},
		{name: "ANuGetPathWithAnUpperCaseIdIsRefused", language: farmwire.Language("dotnet"),
			files:   map[string]string{"Newtonsoft.Json/13.0.3/lib/x.dll": "dll"},
			wantErr: `"Newtonsoft.Json/13.0.3/lib/x.dll" is no dotnet dependency file`, wantAbsent: "Newtonsoft.Json"},
		{name: "AnOwnerExecutableFileIsInstalledExecutableForEveryUser", language: farmwire.Language("dotnet"),
			files: map[string]string{"tool.pkg/1.0.0/tools/run": "#!/bin/sh"}, executable: "tool.pkg/1.0.0/tools/run",
			wantFiles:  map[string]string{"tool.pkg/1.0.0/tools/run": "#!/bin/sh"},
			wantModeOf: "tool.pkg/1.0.0/tools/run", wantMode: 0o755},
		{name: "ALanguageTheFarmDoesNotRunIsRefused", language: "cobol", files: map[string]string{dllFile: "dll"},
			wantErr: `"cobol" is no language the farm runs`, wantAbsent: dllFile},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cache := t.TempDir()
			untouched := ""
			if tt.prepare != nil {
				untouched = tt.prepare(t, cache)
			}
			stream := dependencyStream(t, tt.files, tt.executable)

			err := receiveDependencies(bytes.NewReader(stream), int64(len(stream))+tt.extraBytes,
				filepath.Join(t.TempDir(), "staging"), cache, tt.language)

			if (tt.wantErr == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), tt.wantErr)) {
				t.Fatalf("receiveDependencies() error = %v; want one holding %q", err, tt.wantErr)
			}
			for name, want := range tt.wantFiles {
				got, readErr := os.ReadFile(filepath.Join(cache, filepath.FromSlash(name)))
				if string(got) != want {
					t.Errorf("the file %s = %q, %v; want %q", name, got, readErr, want)
				}
			}
			if tt.wantAbsent != "" {
				if _, statErr := os.Lstat(filepath.Join(cache, filepath.FromSlash(tt.wantAbsent))); !os.IsNotExist(statErr) {
					t.Errorf("Lstat(%s) error = %v; want the refused stream to leave it absent", tt.wantAbsent, statErr)
				}
			}
			if tt.wantMode != 0 {
				info, statErr := os.Stat(filepath.Join(cache, filepath.FromSlash(tt.wantModeOf)))
				if statErr != nil || info.Mode().Perm() != tt.wantMode {
					t.Errorf("mode of %s = %v, %v; want %o", tt.wantModeOf, info, statErr, tt.wantMode)
				}
			}
			if tt.wantUsed != "" {
				info, statErr := os.Stat(filepath.Join(cache, filepath.FromSlash(tt.wantUsed)))
				if statErr != nil || !info.ModTime().After(time.Unix(60, 0)) {
					t.Errorf("Stat(%s) = %v, %v; want its modification time advanced", tt.wantUsed, info, statErr)
				}
			}
			if untouched != "" {
				entries, err := os.ReadDir(untouched)
				if err != nil || len(entries) != 0 {
					t.Errorf("the directory the symlink names = %v, %v; want it empty", entries, err)
				}
			}
		})
	}
}
