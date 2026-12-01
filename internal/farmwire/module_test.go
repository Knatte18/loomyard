// module_test.go covers where a module cache keeps a module version's files, and which paths name such a file.

package farmwire_test

import (
	"testing"

	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestModuleCacheFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name   string
		module farmwire.Module
		want   string
		wantOK bool
	}{
		{"UpperCaseIsEscaped", farmwire.Module{Path: "github.com/BurntSushi/toml", Version: "v1.2.0"},
			"github.com/!burnt!sushi/toml/@v/v1.2.0.zip", true},
		{"APathThatLeavesTheDirectory", farmwire.Module{Path: "../x", Version: "v1.0.0"}, "", false},
		{"AVersionWithASlash", farmwire.Module{Path: "example.com/m", Version: "v1/../../x"}, "", false},
		{"AnEscapeInThePath", farmwire.Module{Path: "example.com/!m", Version: "v1.0.0"}, "", false},
		{"NoVersion", farmwire.Module{Path: "example.com/m"}, "", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, ok := tt.module.CacheFile(farmwire.ModuleZipSuffix)
			if got != tt.want || ok != tt.wantOK {
				t.Errorf("CacheFile(.zip) = %q, %v; want %q, %v", got, ok, tt.want, tt.wantOK)
			}
		})
	}
}

func TestIsModuleFile(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		path string
		want bool
	}{
		{"AZip", "example.com/m/@v/v1.0.0.zip", true},
		{"AZipHash", "example.com/m/@v/v1.0.0.ziphash", true},
		{"AVersionList", "example.com/m/@v/list", false},
		{"ALockFile", "example.com/m/@v/v1.0.0.lock", false},
		{"NoModulePath", "@v/v1.0.0.mod", false},
		{"OutsideAVersionDirectory", "example.com/m/v1.0.0.mod", false},
		{"AParentStep", "example.com/../@v/v1.0.0.mod", false},
		{"ASuffixAlone", "example.com/m/@v/.mod", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := farmwire.IsModuleFile(tt.path); got != tt.want {
				t.Errorf("IsModuleFile(%q) = %v; want %v", tt.path, got, tt.want)
			}
		})
	}
}
