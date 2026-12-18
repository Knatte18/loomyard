// provision_test.go covers the provisioning rule over a Hello's values and its bounds.
// It also covers the dpkg status reader over its recording.

package farmserve_test

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/Knatte18/lymnet/farmserve"
	"github.com/Knatte18/lymnet/farmwire"
	"github.com/Knatte18/lymnet/peerengine"
	"github.com/Knatte18/lymnet/testkit/tiercheck"
)

// dpkgRecording is Neve's dpkg status, cut to gcc, git and tmux installed and one package with config files alone.
const dpkgRecording = "testdata/dpkg/neve-status"

func TestLackingPackages(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	named := []string{"gcc", "git", "tmux", "jq"}
	tests := []struct {
		name  string
		hello farmwire.Hello
		want  []string
	}{
		{"EveryPackageHeldAndEveryFloorMet",
			farmwire.Hello{Packages: named, Git: "git version 2.53.0", Tmux: "tmux 3.6a"}, nil},
		{"AMissingPackage",
			farmwire.Hello{Packages: []string{"gcc", "git", "tmux"}, Git: "git version 2.53.0", Tmux: "tmux 3.6a"}, []string{"jq"}},
		{"AGitBelowTheFloor",
			farmwire.Hello{Packages: named, Git: "git version 2.40.1", Tmux: "tmux 3.6a"}, []string{"git"}},
		{"ATmuxBelowTheFloor",
			farmwire.Hello{Packages: named, Git: "git version 2.53.0", Tmux: "tmux 3.3a"}, []string{"tmux"}},
		{"AMissingGitBelowTheFloorIsNamedOnce",
			farmwire.Hello{Packages: []string{"gcc", "tmux", "jq"}, Git: "git version 2.40.1", Tmux: "tmux 3.6a"}, []string{"git"}},
		{"AnUnparsedLineIsAdmitted",
			farmwire.Hello{Packages: named, Git: "git version unknown", Tmux: "tmux next"}, nil},
		{"AFreshDistribution",
			farmwire.Hello{}, named},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			floors := farmserve.ToolFloors{Git: "2.43.0", Tmux: "3.4"}
			if got := farmserve.LackingPackages(tt.hello, named, floors); !slices.Equal(got, tt.want) {
				t.Errorf("LackingPackages(%+v, %q) = %q; want %q", tt.hello, named, got, tt.want)
			}
		})
	}
}

func TestProvisionPackages(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	named := []string{"gcc", "git", "tmux", "jq"}
	tests := []struct {
		name     string
		language farmwire.Language
		// extra is the language of the caller's extra toolchain; empty names none.
		extra farmwire.Language
		named []string
		want  []string
	}{
		{"AGoCallerGetsTheNamedPackages", farmwire.LanguageGo, "", named, named},
		{"ADotnetCallerGetsTheLibrariesTheRuntimeLoadsToo", farmwire.Language("dotnet"), "", named,
			[]string{"gcc", "git", "tmux", "jq", "libunwind8", "libicu-dev"}},
		{"ADotnetLibraryTheCallerNamesIsNamedOnce", farmwire.Language("dotnet"), "", []string{"libunwind8"},
			[]string{"libunwind8", "libicu-dev"}},
		{"ACallerOfNoLanguageGetsTheNamedPackages", "", "", named, named},
		{"AGoCallerWithAnExtraDotnetToolchainGetsItsLibrariesToo", farmwire.LanguageGo, farmwire.Language("dotnet"), named,
			[]string{"gcc", "git", "tmux", "jq", "libunwind8", "libicu-dev"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			request := farmwire.Provision{Toolchain: farmwire.Toolchain{Language: tt.language}, Packages: tt.named}
			if tt.extra != "" {
				request.ExtraToolchains = []farmwire.Toolchain{{Language: tt.extra, Version: "10.0.115"}}
			}
			if got := farmserve.ProvisionPackages(request); !slices.Equal(got, tt.want) {
				t.Errorf("ProvisionPackages(%+v) = %q; want %q", request, got, tt.want)
			}
		})
	}
}

func TestProvisionBounds(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	for _, tt := range []struct {
		version string
		want    bool
	}{
		{"go1.26.0", true}, {"go1.26", true}, {"go1.27rc1", true}, {"go1.27beta2", true},
		{"", false}, {"devel go1.27-0a1b2c3", false}, {"go1.26.0 X:nocoverageredesign", false}, {"../go1.26.0", false},
		{".incoming-1", false},
	} {
		if got := farmserve.ValidGoVersion(tt.version); got != tt.want {
			t.Errorf("ValidGoVersion(%q) = %v; want %v", tt.version, got, tt.want)
		}
	}
}

func TestReadInstalledPackages(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	got, err := farmserve.ReadInstalledPackages(dpkgRecording)
	if want := map[string]bool{"gcc": true, "git": true, "tmux": true}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ReadInstalledPackages(%s) = %v, %v; want %v", dpkgRecording, got, err, want)
	}
	if _, err := farmserve.ReadInstalledPackages(t.TempDir() + "/status"); err == nil {
		t.Error("ReadInstalledPackages() of a missing file error = nil; want one")
	}
}

func TestMissingPackages(t *testing.T) {
	tiercheck.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name string
		// status is the dpkg status text to read; empty reads the recording.
		status string
		named  []string
		want   []string
	}{
		{"ANameAnInstalledPackageHasOrProvidesIsHeld", "", []string{"gcc", "c-compiler", "git-core", "tmux"}, nil},
		{"AConfigFilesPackageHoldsNeitherItsNameNorWhatItProvides", "",
			[]string{"linux-image-7.0.0-14-generic", "kvm-api-4"}, []string{"linux-image-7.0.0-14-generic", "kvm-api-4"}},
		{"ALackingNameComesBackOnceInTheOrderNamed", "", []string{"jq", "tmux", "kvm-api-4", "jq"}, []string{"jq", "kvm-api-4"}},
		{"APackageNotInstalledHoldsNeitherItsNameNorWhatItProvides",
			"Package: jq\nStatus: install ok not-installed\nProvides: json-tool\n\n",
			[]string{"jq", "json-tool"}, []string{"jq", "json-tool"}},
		{"AStatusFileWithNoStanzaLacksEveryName", "\n", []string{"git", "tmux"}, []string{"git", "tmux"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			path := dpkgRecording
			if tt.status != "" {
				path = filepath.Join(t.TempDir(), "status")
				if err := os.WriteFile(path, []byte(tt.status), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got, err := peerengine.MissingPackages(path, tt.named); err != nil || !slices.Equal(got, tt.want) {
				t.Errorf("MissingPackages(%q, %q) = %q, %v; want %q", path, tt.named, got, err, tt.want)
			}
		})
	}
}
