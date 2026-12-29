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

	"github.com/Knatte18/lymnet/farmlang"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/netdirs"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// uvLockDir is the uv-lock kind's wheel root, by slash path below the RAM root.
const uvLockDir = netdirs.FarmDependencyRootName + "/uv-lock"

// npmLockDir is the npm-lock kind's shared npm cache, by slash path below the RAM root.
const npmLockDir = netdirs.FarmDependencyRootName + "/npm-lock"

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

func TestKindRegistries_CoverEveryDeclaredKind(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	for _, kind := range farmlang.ToolchainKinds() {
		if _, ok := serverToolchains[kind]; !ok {
			t.Errorf("serverToolchains has no entry for the toolchain kind %s; want one for each declared kind", kind)
		}
	}
	for _, kind := range farmlang.DependencyKinds() {
		if _, ok := serverDependencyKinds[kind]; !ok {
			t.Errorf("serverDependencyKinds has no entry for the dependency kind %s; want one for each declared kind", kind)
		}
	}
}

func TestMissingDependencies(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	const goDownloads = netdirs.FarmGoModCacheDirName + "/cache/download/example.com/m/@v/"
	const nugetDir = netdirs.FarmNuGetPackagesDirName + "/newtonsoft.json/13.0.3/"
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

func TestMarkDependenciesUsedMarksWhatTheCacheHoldsOfEach(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	otherDigest := strings.Repeat("a", 128)
	const goModules, nugetPackages = netdirs.FarmGoModCacheDirName, netdirs.FarmNuGetPackagesDirName
	const wheel = "cffi-2.0.0-py3-none-any.whl"
	tests := []struct {
		name     string
		language farmwire.Language
		// files are files, by slash path below the RAM root, that the cache holds of wanted.
		// The mark of a use lies on the file or on its directory.
		files []string
		// listing is the content of the first of files.
		listing string
		wanted  []farmwire.Dependency
	}{
		{"APythonPackagesMarkerAndTheWheelItLists", "python",
			[]string{uvLockDir + "/held/cffi/2.0.0/cp312", uvLockDir + "/wheels/" + wheel}, wheel + "\n",
			[]farmwire.Dependency{{Name: "cffi", Version: "2.0.0/cp312"}, {Name: "six", Version: "1.0.0/cp312"}}},
		{"AnNPMTarball", "typescript",
			[]string{tarballFile, npmLockDir + "/_cacache/content-v2/sha512/aa/aa/" + otherDigest[4:]}, "x",
			[]farmwire.Dependency{{Name: "lodash", Version: "4.17.21/" + tarballDigest}, {Name: "six", Version: "1.0.0/" + otherDigest}}},
		{"AGoModulesDownload", "go", []string{goModules + "/cache/download/example.com/m/@v/v1.0.0.info"}, "x",
			[]farmwire.Dependency{{Name: "example.com/m", Version: "v1.0.0"}}},
		{"AGoModuleWhoseNameOpensABracket", "go", []string{goModules + "/cache/download/example.com/[/@v/v1.0.0.info"}, "x",
			[]farmwire.Dependency{{Name: "example.com/[", Version: "v1.0.0"}}},
		{"AnExtractedGoModule", "go", []string{goModules + "/example.com/m@v1.0.0/m.go"}, "x",
			[]farmwire.Dependency{{Name: "example.com/m", Version: "v1.0.0"}}},
		{"ANuGetPackage", "dotnet", []string{nugetPackages + "/xunit/2.0.0/.nupkg.metadata"}, "x",
			[]farmwire.Dependency{{Name: "xunit", Version: "2.0.0"}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			old := time.Unix(60, 0)
			root := t.TempDir()
			for i, name := range tt.files {
				path := filepath.Join(root, filepath.FromSlash(name))
				content := "x"
				if i == 0 {
					content = tt.listing
				}
				mustDo(t, os.MkdirAll(filepath.Dir(path), 0o755))
				mustDo(t, os.WriteFile(path, []byte(content), 0o644))
				mustDo(t, os.Chtimes(path, old, old))
				mustDo(t, os.Chtimes(filepath.Dir(path), old, old))
			}

			markDependenciesUsed(tt.language, root, tt.wanted)

			for _, name := range tt.files {
				path := filepath.Join(root, filepath.FromSlash(name))
				if !usedSince(path, old.Add(1)) && !usedSince(filepath.Dir(path), old.Add(1)) {
					t.Errorf("modification time of %s did not advance", name)
				}
			}
		})
	}
}

func TestRunSettings(t *testing.T) {
	tiercheck.Require(t, 0)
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
					"RestorePackagesPath=" + filepath.Join(root, "nugetpackages"),
					"DOTNET_DbgEnableMiniDump=1", "DOTNET_EnableCrashReportOnly=1",
					"DOTNET_DbgMiniDumpName=" + filepath.Join(temp, "dotnet-crash-%p"),
					"DOTNET_CLI_WORKLOAD_UPDATE_NOTIFY_DISABLE=true", "NuGetAudit=false",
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
					"UV_FIND_LINKS=" + filepath.Join(root, uvLockDir, farmlang.WheelDir),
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
