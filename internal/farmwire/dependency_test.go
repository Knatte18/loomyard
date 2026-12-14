// dependency_test.go covers where each dependency kind's cache keeps a dependency's files.
// It also covers which paths name such a file, and that every declared kind has a layout.

package farmwire_test

import (
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// sha512Hex is a SHA-512 digest in lower-case hex, whose first four digits are 0f1e.
const sha512Hex = "0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0" +
	"0f1e2d3c4b5a69788796a5b4c3d2e1f00f1e2d3c4b5a69788796a5b4c3d2e1f0"

// TestLayoutOf_CoversEveryDependencyKind fails while a dependency kind the language table declares has no layout.
func TestLayoutOf_CoversEveryDependencyKind(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	for _, kind := range langtable.DependencyKinds() {
		if !farmwire.HasLayout(kind) {
			t.Errorf("the dependency kind %s has no layout; want an entry for each declared kind", kind)
		}
	}
}

func TestHeldFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	goSum, nugetLock, cargoLock := langtable.DependenciesGoSum, langtable.DependenciesNuGetLock, langtable.DependenciesCargoLock
	tests := []struct {
		name   string
		kind   langtable.DependencyKind
		dep    farmwire.Dependency
		want   []string
		wantOK bool
	}{
		{"GoUpperCaseIsEscaped", goSum, farmwire.Dependency{Name: "github.com/BurntSushi/toml", Version: "v1.2.0"},
			[]string{"github.com/!burnt!sushi/toml/@v/v1.2.0.mod", "github.com/!burnt!sushi/toml/@v/v1.2.0.zip"}, true},
		{"GoMetadataOnly", goSum, farmwire.Dependency{Name: "example.com/m", Version: "v1.0.0", MetadataOnly: true},
			[]string{"example.com/m/@v/v1.0.0.mod"}, true},
		{"GoAPathThatLeavesTheDirectory", goSum, farmwire.Dependency{Name: "../x", Version: "v1.0.0"}, nil, false},
		{"GoAVersionWithASlash", goSum, farmwire.Dependency{Name: "example.com/m", Version: "v1/../../x"}, nil, false},
		{"GoAnEscapeInThePath", goSum, farmwire.Dependency{Name: "example.com/!m", Version: "v1.0.0"}, nil, false},
		{"GoNoVersion", goSum, farmwire.Dependency{Name: "example.com/m"}, nil, false},
		{"NuGetIsLowerCased", nugetLock, farmwire.Dependency{Name: "Newtonsoft.Json", Version: "13.0.3-Beta1"},
			[]string{"newtonsoft.json/13.0.3-beta1/.nupkg.metadata"}, true},
		{"NuGetAnIDWithASlash", nugetLock, farmwire.Dependency{Name: "a/b", Version: "1.0.0"}, nil, false},
		{"NuGetAParentStep", nugetLock, farmwire.Dependency{Name: "..", Version: "1.0.0"}, nil, false},
		{"NuGetAVersionWithASlash", nugetLock, farmwire.Dependency{Name: "a", Version: "1.0/x"}, nil, false},
		{"NuGetNoVersion", nugetLock, farmwire.Dependency{Name: "a"}, nil, false},
		{"PythonTheNameIsNormalized", langtable.DependenciesUVLock, farmwire.Dependency{Name: "Typing_Extensions", Version: "4.15.0/cp312"},
			[]string{"held/typing-extensions/4.15.0/cp312"}, true},
		{"PythonAVersionWithAParentStep", langtable.DependenciesUVLock, farmwire.Dependency{Name: "a", Version: "1/../x/cp312"}, nil, false},
		{"PythonANameWithASlash", langtable.DependenciesUVLock, farmwire.Dependency{Name: "../a", Version: "1.0/cp312"}, nil, false},
		{"PythonNoCPythonTag", langtable.DependenciesUVLock, farmwire.Dependency{Name: "a", Version: "1.0"}, nil, false},
		{"PythonACPythonTagOfAnotherForm", langtable.DependenciesUVLock, farmwire.Dependency{Name: "a", Version: "1.0/../x"}, nil, false},
		{"NPMTheTarballLiesUnderItsDigest", langtable.DependenciesNPMLock,
			farmwire.Dependency{Name: "@scope/a", Version: farmwire.NPMTarballVersion("1.0.0-beta.1", sha512Hex)},
			[]string{"_cacache/content-v2/sha512/0f/1e/" + sha512Hex[4:]}, true},
		{"NPMADigestInUpperCase", langtable.DependenciesNPMLock,
			farmwire.Dependency{Name: "a", Version: "1.0.0/" + strings.ToUpper(sha512Hex)}, nil, false},
		{"NPMAShortDigest", langtable.DependenciesNPMLock, farmwire.Dependency{Name: "a", Version: "1.0.0/" + sha512Hex[:64]}, nil, false},
		{"NPMNoDigest", langtable.DependenciesNPMLock, farmwire.Dependency{Name: "a", Version: "1.0.0"}, nil, false},
		{"NPMAVersionWithAParentStep", langtable.DependenciesNPMLock, farmwire.Dependency{Name: "a", Version: "../1/" + sha512Hex}, nil, false},
		{"NPMNoName", langtable.DependenciesNPMLock, farmwire.Dependency{Version: "1.0.0/" + sha512Hex}, nil, false},
		{"CargoACrateDirectoryHoldsItsChecksumFile", cargoLock, farmwire.Dependency{Name: "serde", Version: "1.0.0"},
			[]string{"serde-1.0.0/.cargo-checksum.json"}, true},
		{"CargoAPrereleaseVersion", cargoLock, farmwire.Dependency{Name: "serde", Version: "1.0.0-rc.1"},
			[]string{"serde-1.0.0-rc.1/.cargo-checksum.json"}, true},
		{"CargoAnUnderscoreInTheName", cargoLock, farmwire.Dependency{Name: "tokio_util", Version: "0.7.10"},
			[]string{"tokio_util-0.7.10/.cargo-checksum.json"}, true},
		{"CargoNoName", cargoLock, farmwire.Dependency{Version: "1.0.0"}, nil, false},
		{"CargoAVersionWithAParentStep", cargoLock, farmwire.Dependency{Name: "serde", Version: "../1"}, nil, false},
		{"CargoAVersionWithASlash", cargoLock, farmwire.Dependency{Name: "serde", Version: "1/x"}, nil, false},
		{"CargoANameWithASlash", cargoLock, farmwire.Dependency{Name: "a/b", Version: "1.0.0"}, nil, false},
		{"CargoAVersionThatDoesNotStartWithADigit", cargoLock, farmwire.Dependency{Name: "serde", Version: "v1.0.0"}, nil, false},
		{"AKindThatKeepsNoDependency", langtable.DependenciesNone, farmwire.Dependency{Name: "a", Version: "1.0.0"}, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := farmwire.LayoutOf(tt.kind).HeldFiles(tt.dep)
			if !slices.Equal(got, tt.want) || ok != tt.wantOK {
				t.Errorf("LayoutOf(%s).HeldFiles(%+v) = %q, %v; want %q, %v", tt.kind, tt.dep, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestIsDependencyFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	goSum, nugetLock, cargoLock := langtable.DependenciesGoSum, langtable.DependenciesNuGetLock, langtable.DependenciesCargoLock
	tests := []struct {
		name   string
		kind   langtable.DependencyKind
		path   string
		want   bool
		marker bool
	}{
		{"GoAZip", goSum, "example.com/m/@v/v1.0.0.zip", true, false},
		{"GoAZipHash", goSum, "example.com/m/@v/v1.0.0.ziphash", true, false},
		{"GoAVersionList", goSum, "example.com/m/@v/list", false, false},
		{"GoALockFile", goSum, "example.com/m/@v/v1.0.0.lock", false, false},
		{"GoNoModulePath", goSum, "@v/v1.0.0.mod", false, false},
		{"GoOutsideAVersionDirectory", goSum, "example.com/m/v1.0.0.mod", false, false},
		{"GoAParentStep", goSum, "example.com/../@v/v1.0.0.mod", false, false},
		{"GoASuffixAlone", goSum, "example.com/m/@v/.mod", false, false},
		{"NuGetALibrary", nugetLock, "newtonsoft.json/13.0.3/lib/net6.0/Newtonsoft.Json.dll", true, false},
		{"NuGetTheMetadata", nugetLock, "newtonsoft.json/13.0.3/.nupkg.metadata", true, true},
		{"NuGetTheHash", nugetLock, "newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg.sha512", true, true},
		{"NuGetAnUpperCaseID", nugetLock, "Newtonsoft.Json/13.0.3/x.dll", false, false},
		{"NuGetNoVersionDirectory", nugetLock, "newtonsoft.json/x.dll", false, false},
		{"NuGetAParentStep", nugetLock, "newtonsoft.json/13.0.3/../../x", false, false},
		{"NuGetAnAbsolutePath", nugetLock, "/newtonsoft.json/13.0.3/x", false, false},
		{"PythonAWheel", langtable.DependenciesUVLock, "wheels/cffi-2.0.0-cp312-cp312-manylinux_2_17_x86_64.whl", true, false},
		{"PythonAMarker", langtable.DependenciesUVLock, "held/cffi/2.0.0/cp312", true, true},
		{"PythonAMarkerOfAnUnnormalizedName", langtable.DependenciesUVLock, "held/Cffi/2.0.0/cp312", false, false},
		{"PythonAMarkerWithNoCPythonTag", langtable.DependenciesUVLock, "held/cffi/2.0.0", false, false},
		{"PythonASourceArchive", langtable.DependenciesUVLock, "wheels/cffi-2.0.0.tar.gz", false, false},
		{"PythonAWheelBelowTheWheelDirectory", langtable.DependenciesUVLock, "wheels/sub/cffi-2.0.0-py3-none-any.whl", false, false},
		{"NPMATarballIsItsOwnMarker", langtable.DependenciesNPMLock, "_cacache/content-v2/sha512/0f/1e/" + sha512Hex[4:], true, true},
		{"NPMAnIndexEntry", langtable.DependenciesNPMLock, "_cacache/index-v5/0f/1e/" + sha512Hex[4:], false, false},
		{"NPMADigestSplitOtherwise", langtable.DependenciesNPMLock, "_cacache/content-v2/sha512/0f1/e/" + sha512Hex[4:], false, false},
		{"NPMAShortDigest", langtable.DependenciesNPMLock, "_cacache/content-v2/sha512/0f/1e/" + sha512Hex[4:64], false, false},
		{"NPMAFileBelowATarball", langtable.DependenciesNPMLock, "_cacache/content-v2/sha512/0f/1e/" + sha512Hex[4:] + "/x", false, false},
		{"CargoASourceFile", cargoLock, "serde-1.0.0/src/lib.rs", true, false},
		{"CargoTheChecksumFile", cargoLock, "serde-1.0.0/.cargo-checksum.json", true, true},
		{"CargoAChecksumFileBelowASubdirectory", cargoLock, "serde-1.0.0/sub/.cargo-checksum.json", true, false},
		{"CargoACrateDirectoryAlone", cargoLock, "serde-1.0.0", false, false},
		{"CargoAParentStepBeforeTheCrateDirectory", cargoLock, "../serde-1.0.0/x", false, false},
		{"CargoAParentStepAfterTheCrateDirectory", cargoLock, "serde-1.0.0/../x", false, false},
		{"AKindThatKeepsNoDependencyTakesNoFile", langtable.DependenciesNone, "example.com/m/@v/v1.0.0.zip", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			layout := farmwire.LayoutOf(tt.kind)
			if got := layout.IsDependencyFile(tt.path); got != tt.want {
				t.Errorf("LayoutOf(%s).IsDependencyFile(%q) = %v; want %v", tt.kind, tt.path, got, tt.want)
			}
			if got := layout.IsHeldMarker(tt.path); got != tt.marker {
				t.Errorf("LayoutOf(%s).IsHeldMarker(%q) = %v; want %v", tt.kind, tt.path, got, tt.marker)
			}
		})
	}
}
