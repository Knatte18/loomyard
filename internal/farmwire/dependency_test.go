// dependency_test.go covers where each language's dependency cache keeps a dependency's files.
// It also covers which paths name such a file.

package farmwire_test

import (
	"slices"
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestHeldFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		language farmwire.Language
		dep      farmwire.Dependency
		want     []string
		wantOK   bool
	}{
		{"GoUpperCaseIsEscaped", farmwire.LanguageGo, farmwire.Dependency{Name: "github.com/BurntSushi/toml", Version: "v1.2.0"},
			[]string{"github.com/!burnt!sushi/toml/@v/v1.2.0.mod", "github.com/!burnt!sushi/toml/@v/v1.2.0.zip"}, true},
		{"GoMetadataOnly", farmwire.LanguageGo, farmwire.Dependency{Name: "example.com/m", Version: "v1.0.0", MetadataOnly: true},
			[]string{"example.com/m/@v/v1.0.0.mod"}, true},
		{"GoAPathThatLeavesTheDirectory", farmwire.LanguageGo, farmwire.Dependency{Name: "../x", Version: "v1.0.0"}, nil, false},
		{"GoAVersionWithASlash", farmwire.LanguageGo, farmwire.Dependency{Name: "example.com/m", Version: "v1/../../x"}, nil, false},
		{"GoAnEscapeInThePath", farmwire.LanguageGo, farmwire.Dependency{Name: "example.com/!m", Version: "v1.0.0"}, nil, false},
		{"GoNoVersion", farmwire.LanguageGo, farmwire.Dependency{Name: "example.com/m"}, nil, false},
		{"NuGetIsLowerCased", farmwire.LanguageDotnet, farmwire.Dependency{Name: "Newtonsoft.Json", Version: "13.0.3-Beta1"},
			[]string{"newtonsoft.json/13.0.3-beta1/.nupkg.metadata"}, true},
		{"NuGetAnIDWithASlash", farmwire.LanguageDotnet, farmwire.Dependency{Name: "a/b", Version: "1.0.0"}, nil, false},
		{"NuGetAParentStep", farmwire.LanguageDotnet, farmwire.Dependency{Name: "..", Version: "1.0.0"}, nil, false},
		{"NuGetAVersionWithASlash", farmwire.LanguageDotnet, farmwire.Dependency{Name: "a", Version: "1.0/x"}, nil, false},
		{"NuGetNoVersion", farmwire.LanguageDotnet, farmwire.Dependency{Name: "a"}, nil, false},
		{"AnUnknownLanguage", "python", farmwire.Dependency{Name: "a", Version: "1.0.0"}, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := tt.language.HeldFiles(tt.dep)
			if !slices.Equal(got, tt.want) || ok != tt.wantOK {
				t.Errorf("%s.HeldFiles(%+v) = %q, %v; want %q, %v", tt.language, tt.dep, got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestIsDependencyFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name     string
		language farmwire.Language
		path     string
		want     bool
		marker   bool
	}{
		{"GoAZip", farmwire.LanguageGo, "example.com/m/@v/v1.0.0.zip", true, false},
		{"GoAZipHash", farmwire.LanguageGo, "example.com/m/@v/v1.0.0.ziphash", true, false},
		{"GoAVersionList", farmwire.LanguageGo, "example.com/m/@v/list", false, false},
		{"GoALockFile", farmwire.LanguageGo, "example.com/m/@v/v1.0.0.lock", false, false},
		{"GoNoModulePath", farmwire.LanguageGo, "@v/v1.0.0.mod", false, false},
		{"GoOutsideAVersionDirectory", farmwire.LanguageGo, "example.com/m/v1.0.0.mod", false, false},
		{"GoAParentStep", farmwire.LanguageGo, "example.com/../@v/v1.0.0.mod", false, false},
		{"GoASuffixAlone", farmwire.LanguageGo, "example.com/m/@v/.mod", false, false},
		{"NuGetALibrary", farmwire.LanguageDotnet, "newtonsoft.json/13.0.3/lib/net6.0/Newtonsoft.Json.dll", true, false},
		{"NuGetTheMetadata", farmwire.LanguageDotnet, "newtonsoft.json/13.0.3/.nupkg.metadata", true, true},
		{"NuGetTheHash", farmwire.LanguageDotnet, "newtonsoft.json/13.0.3/newtonsoft.json.13.0.3.nupkg.sha512", true, true},
		{"NuGetAnUpperCaseID", farmwire.LanguageDotnet, "Newtonsoft.Json/13.0.3/x.dll", false, false},
		{"NuGetNoVersionDirectory", farmwire.LanguageDotnet, "newtonsoft.json/x.dll", false, false},
		{"NuGetAParentStep", farmwire.LanguageDotnet, "newtonsoft.json/13.0.3/../../x", false, false},
		{"NuGetAnAbsolutePath", farmwire.LanguageDotnet, "/newtonsoft.json/13.0.3/x", false, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := tt.language.IsDependencyFile(tt.path); got != tt.want {
				t.Errorf("%s.IsDependencyFile(%q) = %v; want %v", tt.language, tt.path, got, tt.want)
			}
			if got := tt.language.IsHeldMarker(tt.path); got != tt.marker {
				t.Errorf("%s.IsHeldMarker(%q) = %v; want %v", tt.language, tt.path, got, tt.marker)
			}
		})
	}
}
