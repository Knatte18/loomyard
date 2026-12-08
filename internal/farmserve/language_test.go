// language_test.go covers the languages the farm runs and the kind registries behind them.
// It also covers what each language reports as missing from its dependency cache,
// and the environment entries it sets over a run.

package farmserve

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymdirs"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// uvLockDir is the uv-lock kind's wheel root, by slash path below the RAM root.
const uvLockDir = lymdirs.FarmDependencyRootName + "/uv-lock"

// npmLockDir is the npm-lock kind's shared npm cache, by slash path below the RAM root.
const npmLockDir = lymdirs.FarmDependencyRootName + "/npm-lock"

// tarballDigest is a SHA-512 digest in lower-case hex, whose first four digits are 0f1e.
const tarballDigest = "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0" +
	"0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0"

// tarballFile is the content file of the tarball whose digest is tarballDigest, by slash path below the RAM root.
var tarballFile = npmLockDir + "/_cacache/content-v2/sha512/0f/1e/" + tarballDigest[4:]

// mustLanguage returns the served language named name, and fails the test for one the farm does not run.
func mustLanguage(t *testing.T, name farmwire.Language) *language {
	t.Helper()
	lang, ok := languageOf(name)
	if !ok {
		t.Fatalf("languageOf(%q) found no language; want one", name)
	}
	return lang
}

func TestServedLanguages_AreTheShippedRowsThatOwnAFarmBlock(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var want []farmwire.Language
	for _, name := range langtable.Shipped().FarmLanguages() {
		want = append(want, farmwire.Language(name))
	}
	var got []farmwire.Language
	for _, lang := range servedLanguages() {
		got = append(got, lang.name)
		row, _ := langtable.Shipped().Lookup(string(lang.name))
		if row.Farm == nil || lang.farm.ProgramPath != row.Farm.ProgramPath || lang.farm.Toolchain != row.Farm.Toolchain ||
			lang.farm.Dependencies != row.Farm.Dependencies {
			t.Errorf("served language %q runs with the block %+v; want its shipped row's block %+v", lang.name, lang.farm, row.Farm)
		}
	}
	if !slices.Equal(got, want) {
		t.Errorf("servedLanguages() = %q; want the shipped rows that own a farm block, %q", got, want)
	}
	if _, ok := languageOf("none"); ok {
		t.Errorf("languageOf(\"none\") found a language; want none, since the none row names another row's block")
	}
}

func TestKindRegistries_CoverEveryDeclaredKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, kind := range langtable.ToolchainKinds() {
		if _, ok := serverToolchains[kind]; !ok {
			t.Errorf("serverToolchains has no entry for the toolchain kind %s; want one for each declared kind", kind)
		}
	}
	for _, kind := range langtable.DependencyKinds() {
		if _, ok := serverDependencyKinds[kind]; !ok {
			t.Errorf("serverDependencyKinds has no entry for the dependency kind %s; want one for each declared kind", kind)
		}
	}
}

func TestMissingDependencies(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const goDownloads = lymdirs.FarmGoModCacheDirName + "/cache/download/example.com/m/@v/"
	const nugetDir = lymdirs.FarmNuGetPackagesDirName + "/newtonsoft.json/13.0.3/"
	const dotnet = farmwire.Language("dotnet")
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
		{"ANuGetPackageWithItsMetadataFileIsHeld", dotnet, []string{nugetDir + ".nupkg.metadata"},
			[]farmwire.Dependency{nugetPackage}, nil},
		{"ANuGetPackageWithoutItsMetadataFileIsMissing", dotnet, []string{nugetDir + "lib/x.dll"},
			[]farmwire.Dependency{nugetPackage}, []farmwire.Dependency{nugetPackage}},
		{"ANuGetPackageWhoseIdNamesAnotherDirectoryIsMissing", dotnet, nil,
			[]farmwire.Dependency{{Name: "../x", Version: "1.0.0"}}, []farmwire.Dependency{{Name: "../x", Version: "1.0.0"}}},
		{"APythonPackageWithItsMarkerIsHeld", "python", []string{uvLockDir + "/held/cffi/2.0.0/cp312"},
			[]farmwire.Dependency{{Name: "CFFI", Version: "2.0.0/cp312"}}, nil},
		{"APythonPackageHeldForAnotherCPythonIsMissing", "python", []string{uvLockDir + "/held/cffi/2.0.0/cp312"},
			[]farmwire.Dependency{{Name: "cffi", Version: "2.0.0/cp313"}}, []farmwire.Dependency{{Name: "cffi", Version: "2.0.0/cp313"}}},
		{"APythonPackageWithItsWheelsAndNoMarkerIsMissing", "python",
			[]string{uvLockDir + "/wheels/cffi-2.0.0-py3-none-any.whl"},
			[]farmwire.Dependency{{Name: "cffi", Version: "2.0.0/cp312"}}, []farmwire.Dependency{{Name: "cffi", Version: "2.0.0/cp312"}}},
		{"AnNPMTarballWithItsContentFileIsHeld", "typescript", []string{tarballFile},
			[]farmwire.Dependency{{Name: "lodash", Version: "4.17.21/" + tarballDigest}}, nil},
		{"AnNPMTarballOfAnotherDigestIsMissing", "typescript", []string{tarballFile},
			[]farmwire.Dependency{{Name: "lodash", Version: "4.17.21/" + strings.Repeat("a", 128)}},
			[]farmwire.Dependency{{Name: "lodash", Version: "4.17.21/" + strings.Repeat("a", 128)}}},
		{"EveryDependencyOfALanguageTheFarmDoesNotRunIsMissing", "cobol", []string{goDownloads + "v1.0.0.mod"},
			[]farmwire.Dependency{module, nugetPackage}, []farmwire.Dependency{module, nugetPackage}},
		{"ADependencyThatNamesItsLanguageIsLookedUpInThatLanguagesCache", farmwire.LanguageGo,
			[]string{goDownloads + "v1.0.0.mod", goDownloads + "v1.0.0.zip", nugetDir + ".nupkg.metadata"},
			[]farmwire.Dependency{module, {Name: "Newtonsoft.Json", Version: "13.0.3", Language: dotnet}}, nil},
		{"ADependencyThatNamesItsLanguageIsMissingWithoutItInThatLanguagesCache", farmwire.LanguageGo,
			[]string{goDownloads + "v1.0.0.mod", goDownloads + "v1.0.0.zip"},
			[]farmwire.Dependency{module, {Name: "Newtonsoft.Json", Version: "13.0.3", Language: dotnet}},
			[]farmwire.Dependency{{Name: "Newtonsoft.Json", Version: "13.0.3", Language: dotnet}}},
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

func TestMarkHeldDependenciesUsed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	otherDigest := strings.Repeat("a", 128)
	tests := []struct {
		name     string
		language farmwire.Language
		// heldFile and missingFile are the marker files, by slash path below the RAM root, of held and missing.
		heldFile, missingFile string
		held, missing         farmwire.Dependency
	}{
		{"APythonPackagesMarker", "python", uvLockDir + "/held/cffi/2.0.0/cp312", uvLockDir + "/held/six/1.0.0/cp312",
			farmwire.Dependency{Name: "cffi", Version: "2.0.0/cp312"}, farmwire.Dependency{Name: "six", Version: "1.0.0/cp312"}},
		{"AnNPMTarball", "typescript", tarballFile, npmLockDir + "/_cacache/content-v2/sha512/aa/aa/" + otherDigest[4:],
			farmwire.Dependency{Name: "lodash", Version: "4.17.21/" + tarballDigest},
			farmwire.Dependency{Name: "six", Version: "1.0.0/" + otherDigest}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			old := time.Unix(60, 0)
			root := t.TempDir()
			for _, name := range []string{tt.heldFile, tt.missingFile} {
				path := filepath.Join(root, filepath.FromSlash(name))
				mustDo(t, os.MkdirAll(filepath.Dir(path), 0o755))
				mustDo(t, os.WriteFile(path, []byte("x"), 0o644))
				mustDo(t, os.Chtimes(path, old, old))
			}

			markHeldDependenciesUsed(tt.language, root, []farmwire.Dependency{tt.held, tt.missing}, []farmwire.Dependency{tt.missing})

			for name, wantUsed := range map[string]bool{tt.heldFile: true, tt.missingFile: false} {
				info, err := os.Stat(filepath.Join(root, filepath.FromSlash(name)))
				mustDo(t, err)
				if used := info.ModTime().After(old); used != wantUsed {
					t.Errorf("modification time of %s advanced = %v; want %v", name, used, wantUsed)
				}
			}
		})
	}
}

func TestRunSettings(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		lang farmwire.Language
		// viaLink says the program the settings are asked for is a symlink to the program in the distribution.
		viaLink bool
		// want returns the entries the settings must hold, given the distribution's directory and the run's directories.
		want func(distribution, home, temp, root string) []string
		// unset names variables the settings must not set.
		unset []string
	}{
		{"DotnetRootIsTheDirectoryOfTheProgramTheLinkResolvesTo", "dotnet", true,
			func(distribution, home, temp, root string) []string {
				return []string{
					"DOTNET_ROOT=" + distribution, "DOTNET_CLI_HOME=" + home,
					"NUGET_PACKAGES=" + filepath.Join(root, "nugetpackages"),
					"DOTNET_DbgEnableMiniDump=1", "DOTNET_EnableCrashReportOnly=1",
					"DOTNET_DbgMiniDumpName=" + filepath.Join(temp, "dotnet-crash-%p"),
					"DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=true",
				}
			}, nil},
		{"DotnetRootIsTheDirectoryOfAProgramThatIsNoLink", "dotnet", false,
			func(distribution, _, _, _ string) []string { return []string{"DOTNET_ROOT=" + distribution} }, nil},
		// A test's temp directories follow TMPDIR, as on a local run, because GOTMPDIR would win over it.
		{"GoCachesLieInTheRamRootAndTempDirectoriesFollowTMPDIR", farmwire.LanguageGo, false,
			func(_, _, _, root string) []string {
				return []string{
					"GOMODCACHE=" + filepath.Join(root, "gomodcache"),
					"GOPROXY=file://" + filepath.Join(root, "gomodcache", "cache", "download"),
				}
			}, []string{"GOTMPDIR"}},
		{"UVInstallsOfflineWithTheRunsToolchainFromTheFarmsWheelDirectory", "python", false,
			func(distribution, _, temp, root string) []string {
				return []string{
					"UV_OFFLINE=1", "UV_PYTHON=" + filepath.Join(distribution, "dotnet"),
					"UV_FIND_LINKS=" + filepath.Join(root, uvLockDir, farmwire.WheelDir),
					"UV_CACHE_DIR=" + filepath.Join(temp, "uv-cache"),
				}
			}, nil},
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

			got := mustLanguage(t, tt.lang).runSettings(home, temp, root, program)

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
