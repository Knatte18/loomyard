// language_test.go covers what each language of the farm reports as missing from its dependency cache,
// and the environment entries it sets over a run.

package farmserve

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestMissingDependencies(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const goDownloads = lymdirs.FarmGoModCacheDirName + "/cache/download/example.com/m/@v/"
	const nugetDir = lymdirs.FarmNuGetPackagesDirName + "/newtonsoft.json/13.0.3/"
	module := farmwire.Dependency{Name: "example.com/m", Version: "v1.0.0"}
	metadataOnly := farmwire.Dependency{Name: "example.com/m", Version: "v1.0.0", MetadataOnly: true}
	nugetPackage := farmwire.Dependency{Name: "Newtonsoft.Json", Version: "13.0.3"}
	tests := []struct {
		name     string
		language farmwire.Language
		// held are the slash paths, below the RAM root, of the files the root holds.
		held   []string
		wanted []farmwire.Dependency
		want   []farmwire.Dependency
	}{
		{"AGoModuleWithItsModAndZipIsHeld", farmwire.LanguageGo, []string{goDownloads + "v1.0.0.mod", goDownloads + "v1.0.0.zip"},
			[]farmwire.Dependency{module}, nil},
		{"AGoModuleWithoutItsZipIsMissing", farmwire.LanguageGo, []string{goDownloads + "v1.0.0.mod"},
			[]farmwire.Dependency{module}, []farmwire.Dependency{module}},
		{"AGoModuleWhoseMetadataAloneIsNeededNeedsNoZip", farmwire.LanguageGo, []string{goDownloads + "v1.0.0.mod"},
			[]farmwire.Dependency{metadataOnly}, nil},
		{"AGoModuleWhoseVersionNamesAnotherDirectoryIsMissing", farmwire.LanguageGo, []string{goDownloads + "v1.0.0.mod"},
			[]farmwire.Dependency{{Name: "example.com/m", Version: "../v1"}}, []farmwire.Dependency{{Name: "example.com/m", Version: "../v1"}}},
		{"ANuGetPackageWithItsMetadataFileIsHeld", farmwire.LanguageDotnet, []string{nugetDir + ".nupkg.metadata"},
			[]farmwire.Dependency{nugetPackage}, nil},
		{"ANuGetPackageWithoutItsMetadataFileIsMissing", farmwire.LanguageDotnet, []string{nugetDir + "lib/x.dll"},
			[]farmwire.Dependency{nugetPackage}, []farmwire.Dependency{nugetPackage}},
		{"ANuGetPackageWhoseIdNamesAnotherDirectoryIsMissing", farmwire.LanguageDotnet, nil,
			[]farmwire.Dependency{{Name: "../x", Version: "1.0.0"}}, []farmwire.Dependency{{Name: "../x", Version: "1.0.0"}}},
		{"EveryDependencyOfALanguageTheFarmDoesNotRunIsMissing", "python", []string{goDownloads + "v1.0.0.mod"},
			[]farmwire.Dependency{module, nugetPackage}, []farmwire.Dependency{module, nugetPackage}},
		{"ADependencyThatNamesItsLanguageIsLookedUpInThatLanguagesCache", farmwire.LanguageGo,
			[]string{goDownloads + "v1.0.0.mod", goDownloads + "v1.0.0.zip", nugetDir + ".nupkg.metadata"},
			[]farmwire.Dependency{module, {Name: "Newtonsoft.Json", Version: "13.0.3", Language: farmwire.LanguageDotnet}}, nil},
		{"ADependencyThatNamesItsLanguageIsMissingWithoutItInThatLanguagesCache", farmwire.LanguageGo,
			[]string{goDownloads + "v1.0.0.mod", goDownloads + "v1.0.0.zip"},
			[]farmwire.Dependency{module, {Name: "Newtonsoft.Json", Version: "13.0.3", Language: farmwire.LanguageDotnet}},
			[]farmwire.Dependency{{Name: "Newtonsoft.Json", Version: "13.0.3", Language: farmwire.LanguageDotnet}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			for _, name := range tt.held {
				path := filepath.Join(root, filepath.FromSlash(name))
				mustDo(t, os.MkdirAll(filepath.Dir(path), 0o755))
				mustDo(t, os.WriteFile(path, []byte("x"), 0o644))
			}

			got := missingDependencies(tt.language, root, tt.wanted)

			if !slices.Equal(got, tt.want) {
				t.Errorf("missingDependencies(%q, %v) = %v; want %v", tt.language, tt.wanted, got, tt.want)
			}
		})
	}
}

func TestRunSettings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		lang language
		// viaLink says the program the settings are asked for is a symlink to the program in the distribution.
		viaLink bool
		// want returns the entries the settings must hold, given the distribution's directory and the run's directories.
		want func(distribution, home, temp, root string) []string
		// unset names variables the settings must not set.
		unset []string
	}{
		{"DotnetRootIsTheDirectoryOfTheProgramTheLinkResolvesTo", dotnetLanguage{}, true,
			func(distribution, home, temp, root string) []string {
				return []string{
					"DOTNET_ROOT=" + distribution, "DOTNET_CLI_HOME=" + home,
					"NUGET_PACKAGES=" + filepath.Join(root, "nugetpackages"),
				}
			}, nil},
		{"DotnetRootIsTheDirectoryOfAProgramThatIsNoLink", dotnetLanguage{}, false,
			func(distribution, _, _, _ string) []string { return []string{"DOTNET_ROOT=" + distribution} }, nil},
		// A test's temp directories follow TMPDIR, as on a local run, because GOTMPDIR would win over it.
		{"GoCachesLieInTheRamRootAndTempDirectoriesFollowTMPDIR", goLanguage{}, false,
			func(_, _, _, root string) []string {
				return []string{
					"GOMODCACHE=" + filepath.Join(root, "gomodcache"),
					"GOPROXY=file://" + filepath.Join(root, "gomodcache", "cache", "download"),
				}
			}, []string{"GOTMPDIR"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir, err := filepath.EvalSymlinks(t.TempDir())
			mustDo(t, err)
			distribution := filepath.Join(dir, "distribution")
			mustDo(t, os.MkdirAll(distribution, 0o755))
			program := filepath.Join(distribution, "dotnet")
			mustDo(t, os.WriteFile(program, []byte("binary"), 0o755))
			if tt.viaLink {
				link := filepath.Join(dir, "bin", "dotnet")
				mustDo(t, os.MkdirAll(filepath.Dir(link), 0o755))
				mustDo(t, os.Symlink(program, link))
				program = link
			}
			home, temp, root := filepath.Join(dir, "home"), filepath.Join(dir, "temp"), filepath.Join(dir, "ram")

			got := tt.lang.runSettings(home, temp, root, program)

			for _, want := range tt.want(distribution, home, temp, root) {
				if !slices.Contains(got, want) {
					t.Errorf("runSettings() = %q; want it to hold %q", got, want)
				}
			}
			for _, name := range tt.unset {
				if slices.ContainsFunc(got, func(entry string) bool { return strings.HasPrefix(entry, name+"=") }) {
					t.Errorf("runSettings() = %q; want no entry setting %s", got, name)
				}
			}
		})
	}
}
