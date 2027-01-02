// farmfolder_integration_test.go covers the toolchain and the lock files that decide whether a tier run may go to a farm.
// It asks real rustup, dotnet, uv and git.

package gatecli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/lymnet/farmwire"
)

// folderCall returns a call that may use the farm, in the worktree at root of a hub of the row named scoper.
func folderCall(t *testing.T, scoper, root string) *execution {
	t.Helper()
	return &execution{
		cfg: gateslot.Config{Scoper: scoper, Languages: langtable.Shipped(), Farm: gateslot.FarmConfig{Enabled: true}},
		ctx: t.Context(), pool: &gateslot.Pool{}, paired: true, location: &lymcwd.Location{AnchorRel: "."}, request: testRequest{root: root},
	}
}

// Not parallel: the Python subtest changes the process's environment, which only a test with no parallel parent may.
//
//lym:watch internal/gatecli/farmlanguage.go internal/gatecli/farmroute.go internal/langtable/*
//lym:watch lymnet/farmcaller/*.go lymnet/farmlang/*.go
func TestAFarmRunIsJudgedByTheToolchainItsFolderPins(t *testing.T) {
	tiergate.Require(t, 1)

	t.Run("RustAToolchainFile", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath("rustup"); err != nil {
			t.Skip("rustup is not on PATH")
		}
		if set := os.Getenv("RUSTUP_TOOLCHAIN"); set != "" {
			t.Skipf("RUSTUP_TOOLCHAIN=%s overrides every toolchain file", set)
		}
		// rustup runs the programs of a toolchain named by its path, whose rustc here reports a release of its own.
		pinned, err := filepath.EvalSymlinks(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		for name, script := range map[string]string{
			"rustc": "#!/bin/sh\nif [ \"$1\" = --print ]; then echo '" + pinned + "'; else echo 'rustc 1.70.0 (90c541806 2023-05-31)'; fi\n",
			"cargo": "#!/bin/sh\n",
		} {
			filekit.WriteIn(t, pinned, "bin/"+name, script)
			if err := os.Chmod(filepath.Join(pinned, "bin", name), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.MkdirAll(filepath.Join(pinned, "lib", "rustlib"), 0o755); err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		filekit.WriteIn(t, root, "backend/rust-toolchain.toml", "[toolchain]\npath = \""+pinned+"\"\n")
		exe := folderCall(t, "rust", root)
		run := tierRun{tier: gateslot.Tier{Command: "cargo nextest run", Counter: counterNextest, Slots: 1}, invocations: []invocation{{dir: "backend"}}}

		got, err := exe.runToolchain(run)

		if err != nil || !strings.HasPrefix(got.Version, "1.70.0+") {
			t.Errorf("runToolchain() of a tier in backend = %+v, %v; want the 1.70.0 the folder pins", got, err)
		}

		// The build at the root resolves the machine's default, so no one toolchain serves the run.
		run.tier.SharedBuild = true
		exe.cfg.Build = gateslot.BuildStep{Command: "cargo build", Dir: "."}

		cause, _ := farmBar(exe.cfg, run, exe)

		for _, want := range []string{"two rust toolchains", "1.70.0+", "the folder backend of the worktree"} {
			if !strings.Contains(cause, want) {
				t.Errorf("farmBar() with a build at the root = %q; want it to hold %q", cause, want)
			}
		}
	})

	t.Run("DotnetAGlobalJSON", func(t *testing.T) {
		t.Parallel()
		if _, err := exec.LookPath("dotnet"); err != nil {
			t.Skip("dotnet is not on PATH")
		}
		root := t.TempDir()
		// No machine holds this SDK, so only a read in the folder fails.
		filekit.WriteIn(t, root, "backend/global.json", `{"sdk":{"version":"1.0.1","rollForward":"disable"}}`)
		exe := folderCall(t, "dotnet", root)
		if _, err := exe.toolchainIn("dotnet", root); err != nil {
			t.Fatalf("toolchainIn(the root) error = %v; want this machine's SDK", err)
		}
		run := tierRun{tier: gateslot.Tier{Command: "dotnet test", Counter: counterVSTest, Slots: 1}, invocations: []invocation{{dir: "backend"}}}

		cause, printed := farmBar(exe.cfg, run, exe)

		want := "with the SDK the global.json of the folder backend of the worktree " + root + " names"
		if !strings.Contains(cause, want) || !printed {
			t.Errorf("farmBar() = %q, %t; want a printed cause holding %q", cause, printed, want)
		}
	})

	t.Run("PythonAPinnedVersion", func(t *testing.T) {
		if _, err := exec.LookPath("uv"); err != nil {
			t.Skip("uv is not on PATH")
		}
		// UV_PYTHON overrides every version file. Setenv restores it once the subtest ends.
		t.Setenv("UV_PYTHON", "")
		if err := os.Unsetenv("UV_PYTHON"); err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		// No CPython has this version, so only a read in the folder fails.
		filekit.WriteIn(t, root, "backend/.python-version", "3.99.0\n")
		exe := folderCall(t, "python", root)
		exe.cfg.Build = gateslot.BuildStep{Command: "uv venv .venv", Dir: "backend"}
		if _, err := exe.toolchainIn("python", root); err != nil {
			t.Skipf("this machine has no uv-managed CPython: %v", err)
		}
		run := tierRun{tier: gateslot.Tier{Command: ".venv/bin/pytest", Counter: counterPytest, Slots: 1}, invocations: []invocation{{dir: "backend"}}}

		cause, printed := farmBar(exe.cfg, run, exe)

		// The way forward is run in the folder the cause names, so its build line changes to no other.
		for _, want := range []string{"the folder backend of the worktree " + root, "`uv venv .venv`"} {
			if !strings.Contains(cause, want) || !printed {
				t.Errorf("farmBar() = %q, %t; want a printed cause holding %q", cause, printed, want)
			}
		}
	})
}

func TestAFarmRunStaysHereWhileGitIgnoresItsLockFile(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	tests := []struct {
		scoper  string
		command string
		// lock is the slash path of the ignored lock file, and files are the worktree's, that one included.
		lock  string
		files map[string]string
	}{
		{"rust", "cargo nextest run --locked", "Cargo.lock", map[string]string{
			"Cargo.toml": "[package]\nname = \"app\"\nversion = \"0.1.0\"\n", "Cargo.lock": "version = 4\n",
		}},
		{"typescript", "npx vitest run", "package-lock.json", map[string]string{
			"package.json": "{}", "package-lock.json": `{"lockfileVersion":3}`,
		}},
		{"python", ".venv/bin/pytest", "uv.lock", map[string]string{
			"pyproject.toml": "[project]\nname = \"app\"\n",
			"uv.lock":        "version = 1\n\n[[package]]\nname = \"app\"\nversion = \"0.1.0\"\nsource = { virtual = \".\" }\n",
		}},
		{"go", "go test ./...", "go.sum", map[string]string{
			"go.mod": "module example.com/app\n", "go.sum": "example.com/x v1.0.0/go.mod h1:mod\n",
		}},
		{"go", "go test ./...", "go.work.sum", map[string]string{
			"go.work": "go 1.24\n\nuse ./app\n", "go.work.sum": "example.com/x v1.0.0/go.mod h1:mod\n",
			"app/go.mod": "module example.com/app\n",
		}},
		{"dotnet", "dotnet test App.csproj", "packages.lock.json", map[string]string{
			"App.csproj": "<Project />", "packages.lock.json": `{"version":1,"dependencies":{}}`,
		}},
	}
	for _, tt := range tests {
		t.Run(tt.lock, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			gitkit.Git(t, root, "init", "-q")
			filekit.WriteIn(t, root, ".gitignore", filepath.Base(tt.lock)+"\n")
			for name, content := range tt.files {
				filekit.WriteIn(t, root, name, content)
			}
			run := tierRun{tier: gateslot.Tier{Command: tt.command, Slots: 1}, invocations: make([]invocation, 1)}
			// Each cause is read by a call of its own, since a call reads it once.
			farmCause := func() string {
				exe := folderCall(t, tt.scoper, root)
				language := farmLanguage(exe.cfg, run.tier)
				exe.farmReads.of(language).readToolchain = func(string) (farmwire.Toolchain, error) {
					return farmwire.Toolchain{Language: language, Version: "3.12.7+uv0.13.9"}, nil
				}
				cause, _ := farmBar(exe.cfg, run, exe)
				return cause
			}

			if cause := farmCause(); !strings.Contains(cause, `"`+tt.lock+`"`) || !strings.Contains(cause, ".gitignore") {
				t.Errorf("farmBar() = %q; want a cause naming %s and .gitignore", cause, tt.lock)
			}
			// Git sends a file it tracks, whatever the ignore rules say.
			gitkit.Git(t, root, "add", "-f", tt.lock)
			if cause := farmCause(); cause != "" {
				t.Errorf("farmBar() with the lock tracked = %q; want none", cause)
			}
		})
	}

	t.Run("BesideEveryRowWithNoLockIgnored", func(t *testing.T) {
		t.Parallel()
		for _, row := range langtable.Shipped().Rows() {
			checkFarmRunsBeside(t, row.Name)
		}
	})
}

// checkFarmRunsBeside judges the farm runs of a hub of every row whose tier0 is of the row named hub.
// Every row of the shipped table in turn has an unreadable toolchain and is kept off this machine.
// Only the tiers of that row's language are held back, and each lease request is of its own tier's row.
// The dependencies of every tier's language are picked by the toolchain the call reads of that language.
func checkFarmRunsBeside(t *testing.T, hub string) {
	t.Helper()
	cfg, others := hubBesideEveryRow(hub)
	cfg.Farm.Enabled = true
	languageOf := func(name string) farmwire.Language {
		row, _ := cfg.Languages.Lookup(name)
		return farmwire.Language(row.Gate.FarmLanguage)
	}
	// toolchainOf is the toolchain the call reads of language while it can be read.
	toolchainOf := func(language farmwire.Language) farmwire.Toolchain {
		return farmwire.Toolchain{Language: language, Version: "1.2.3"}
	}
	root := t.TempDir()
	gitkit.Git(t, root, "init", "-q")
	filekit.WriteIn(t, root, "uv.lock", "version = 1\n\n[[package]]\nname = \"app\"\nversion = \"0.1.0\"\nsource = { virtual = \".\" }\n")
	filekit.WriteIn(t, root, "package-lock.json", `{"lockfileVersion":3}`)
	filekit.WriteIn(t, root, "Cargo.lock", "version = 4\n")
	for _, broken := range cfg.Languages.Names() {
		exe := &execution{cfg: cfg, pool: &gateslot.Pool{}, ctx: t.Context(), location: &lymcwd.Location{AnchorRel: "."}, paired: true,
			keptOff: []string{broken}, request: testRequest{root: root}}
		// Each language's toolchain read is settled here, so no check starts a toolchain program.
		for _, name := range cfg.Languages.Names() {
			language := languageOf(name)
			exe.farmReads.of(language).readToolchain = func(string) (farmwire.Toolchain, error) {
				if language == languageOf(broken) {
					return farmwire.Toolchain{}, errors.New("no program on PATH")
				}
				return toolchainOf(language), nil
			}
		}
		for _, number := range append([]int{0}, others...) {
			run := tierRun{number: number, tier: cfg.Tiers[tierName(number)], invocations: make([]invocation, 1)}
			name := run.tier.Scoper
			language, wantBar := languageOf(name), ""
			switch language {
			case "":
				wantBar = "the " + name + " scoper names no farm language"
			case languageOf(broken):
				wantBar = "this machine's " + string(language) + " toolchain cannot be read"
			}

			if bar, _ := farmBar(cfg, run, exe); (bar == "") != (wantBar == "") || !strings.Contains(bar, wantBar) {
				t.Errorf("a %s hub with the %s row broken: farmBar() of the %s tier = %q; want a cause holding %q, and none for an empty one",
					hub, broken, name, bar, wantBar)
			}
			if got := exe.noLocalCandidate(run); got != (name == broken) {
				t.Errorf("a %s hub with the %s row kept off: noLocalCandidate() of the %s tier = %t; want true for the kept-off row alone",
					hub, broken, name, got)
			}
			if request := exe.leaseRequest(run, nil); request.Language != language || request.Row != name {
				t.Errorf("a %s hub: the lease request of the %s tier is of the language %q and the row %q; want %q and its own row",
					hub, name, request.Language, request.Row, language)
			}
			if language == "" {
				continue
			}
			for _, other := range cfg.TierFarmLanguages() {
				want, unread := toolchainOf(other), other == languageOf(broken)
				if unread {
					want = farmwire.Toolchain{}
				}
				if got, err := exe.dependencyToolchain(run, other)(); got != want || (err != nil) != unread {
					t.Errorf("a %s hub with the %s row broken: the %s dependencies of the %s tier are picked by %+v, error %v; "+
						"want %+v and an error: %t", hub, broken, other, name, got, err, want, unread)
				}
			}
		}
	}
}
