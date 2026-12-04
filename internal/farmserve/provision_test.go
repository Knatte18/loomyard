// provision_test.go covers the provisioning rule over a Hello's values and its bounds.
// It also covers the package tool's rendered commands and the dpkg status reader over its recording.

package farmserve_test

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/farmserve"
	"github.com/Knatte18/loomyard/internal/farmwire"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// dpkgRecording is Neve's dpkg status, cut to gcc, git and tmux installed and one package with config files alone.
const dpkgRecording = "testdata/dpkg/neve-status"

// aptRecordings holds apt-get's recorded answers, a directory each.
const aptRecordings = "testdata/apt-get"

func TestPackagesToInstall(t *testing.T) {
	tiergate.Require(t, 0)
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
			if got := farmserve.PackagesToInstall(tt.hello, named); !slices.Equal(got, tt.want) {
				t.Errorf("PackagesToInstall(%+v, %q) = %q; want %q", tt.hello, named, got, tt.want)
			}
		})
	}
}

func TestProvisionPackages(t *testing.T) {
	tiergate.Require(t, 0)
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
		{"ADotnetCallerGetsTheLibrariesTheRuntimeLoadsToo", farmwire.LanguageDotnet, "", named,
			[]string{"gcc", "git", "tmux", "jq", "libunwind8", "libicu-dev"}},
		{"ADotnetLibraryTheCallerNamesIsNamedOnce", farmwire.LanguageDotnet, "", []string{"libunwind8"},
			[]string{"libunwind8", "libicu-dev"}},
		{"ACallerOfNoLanguageGetsTheNamedPackages", "", "", named, named},
		{"AGoCallerWithAnExtraDotnetToolchainGetsItsLibrariesToo", farmwire.LanguageGo, farmwire.LanguageDotnet, named,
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
	tiergate.Require(t, 0)
	t.Parallel()
	for _, tt := range []struct {
		name string
		want bool
	}{
		{"jq", true}, {"g++", true}, {"libc6-dev", true}, {"python3.12", true},
		{"", false}, {"-y", false}, {"Jq", false}, {"jq;reboot", false}, {"../jq", false}, {"jq.deb ", false},
	} {
		if got := farmserve.ValidPackageName(tt.name); got != tt.want {
			t.Errorf("ValidPackageName(%q) = %v; want %v", tt.name, got, tt.want)
		}
	}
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

	t.Run("AnInstallRefusesAnotherNameBeforeItRunsAnything", func(t *testing.T) {
		t.Parallel()
		err := farmserve.InstallWith(context.Background(), "/nonexistent/apt-get", []string{"jq", "jq;reboot"})
		if err == nil || !strings.Contains(err.Error(), `"jq;reboot" is no package name`) {
			t.Errorf("install error = %v; want a refusal naming the package", err)
		}
	})
}

func TestAptCommands(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	if got, want := farmserve.AptUpdateArgs(), []string{"update"}; !slices.Equal(got, want) {
		t.Errorf("AptUpdateArgs() = %q; want %q", got, want)
	}
	want := []string{"-o", "DPkg::Lock::Timeout=300", "install", "-y", "--no-install-recommends", "gcc", "jq"}
	if got := farmserve.AptInstallArgs([]string{"gcc", "jq"}); !slices.Equal(got, want) {
		t.Errorf("AptInstallArgs() = %q; want %q", got, want)
	}
	base := []string{"PATH=/usr/sbin:/usr/bin"}
	if got, want := farmserve.AptEnv(base), []string{"PATH=/usr/sbin:/usr/bin", "DEBIAN_FRONTEND=noninteractive"}; !slices.Equal(got, want) {
		t.Errorf("AptEnv(%q) = %q; want %q", base, got, want)
	}
	if farmserve.AptLockBound != 300*time.Second || farmserve.AptRetryPeriod != 5*time.Second {
		t.Errorf("lock bound and retry period = %s, %s; want 5m0s, 5s", farmserve.AptLockBound, farmserve.AptRetryPeriod)
	}
}

func TestAptReaders(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		answer        string
		wantHeldLock  bool
		wantCauseHead string
	}{
		{"update", false, "Reading package lists..."},
		{"held-update", true,
			"E: Could not get lock /var/lib/apt/lists/lock. It is held by process 665 (apt-get); E: Unable to lock directory /var/lib/apt/lists/"},
		{"held-install", true,
			"E: Could not get lock /var/lib/dpkg/lock-frontend. It is held by process 741 (apt-get); " +
				"E: Unable to acquire the dpkg frontend lock (/var/lib/dpkg/lock-frontend), is another process using it?"},
		{"install", false, "locale: Cannot set LC_ALL to default locale: No such file or directory"},
		{"simulate-missing", false, "E: Unable to locate package lym-no-such-package"},
	}
	for _, tt := range tests {
		t.Run(tt.answer, func(t *testing.T) {
			t.Parallel()
			stdout, err := os.ReadFile(filepath.Join(aptRecordings, tt.answer, "stdout"))
			if err != nil {
				t.Fatal(err)
			}
			stderr, err := os.ReadFile(filepath.Join(aptRecordings, tt.answer, "stderr"))
			if err != nil {
				t.Fatal(err)
			}
			if got := farmserve.NamesHeldLock(string(stdout), string(stderr)); got != tt.wantHeldLock {
				t.Errorf("NamesHeldLock(%s) = %v; want %v", tt.answer, got, tt.wantHeldLock)
			}
			if got := farmserve.AptCause(string(stdout), string(stderr)); got != tt.wantCauseHead {
				t.Errorf("AptCause(%s) = %q; want %q", tt.answer, got, tt.wantCauseHead)
			}
		})
	}
}

func TestReadInstalledPackages(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	got, err := farmserve.ReadInstalledPackages(dpkgRecording)
	if want := map[string]bool{"gcc": true, "git": true, "tmux": true}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ReadInstalledPackages(%s) = %v, %v; want %v", dpkgRecording, got, err, want)
	}
	if _, err := farmserve.ReadInstalledPackages(t.TempDir() + "/status"); err == nil {
		t.Error("ReadInstalledPackages() of a missing file error = nil; want one")
	}
}
