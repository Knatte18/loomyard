// nextest_integration_test.go checks what the gate counts and reports of real cargo-nextest runs.
// Each run is that of the Rust preset's own tier command over a crate or workspace written for it.

package gatecli

import (
	"io"
	"maps"
	"os"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
)

// suiteManifest is the manifest of the package `suite`, which depends on nothing.
const suiteManifest = "[package]\nname = \"suite\"\nversion = \"0.1.0\"\nedition = \"2021\"\n"

// suiteCrate returns the files of the package `suite` with lib as its library, and the files of more beside them.
func suiteCrate(lib string, more map[string]string) map[string]string {
	files := map[string]string{"Cargo.toml": suiteManifest, "src/lib.rs": lib}
	maps.Copy(files, more)
	return files
}

// setupScriptConfig returns nextest's config file with command as the setup script of every test.
func setupScriptConfig(command string) map[string]string {
	return map[string]string{".config/nextest.toml": "experimental = [\"setup-scripts\"]\n\n[scripts.setup.prepare]\ncommand = \"" + command + "\"\n\n" +
		"[[profile.default.scripts]]\nfilter = \"all()\"\nsetup = \"prepare\"\n"}
}

// rustPresetCommand returns the command of tier0 in the Rust row's preset.
func rustPresetCommand(t *testing.T) string {
	t.Helper()
	row, _ := langtable.Shipped().Lookup("rust")
	for _, module := range row.Preset {
		for _, setting := range module.Settings {
			if module.Module != "gate" || setting.Key != "tiers.tier0" {
				continue
			}
			var tier struct {
				Command string `yaml:"command"`
			}
			if err := yaml.Unmarshal([]byte(setting.Value), &tier); err != nil {
				t.Fatalf("read the preset's tier0: %v", err)
			}
			return tier.Command
		}
	}
	t.Fatal("the rust preset names no tier0")
	return ""
}

// writeCargoTree writes files into a new directory, with the lock cargo makes for them, and returns the directory.
func writeCargoTree(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	plankit.WriteTree(t, root, files)
	if output, err := runInDir(t, root, "cargo", "generate-lockfile", "--offline"); err != nil {
		t.Fatalf("cargo generate-lockfile: %v: %s", err, output)
	}
	return root
}

// runRustPresetTier runs the Rust preset's tier command over the cargo tree at root.
// It returns the run's result and the failure report a call would print for it.
func runRustPresetTier(t *testing.T, root string, targets, args []string) (tierResult, string) {
	t.Helper()
	run := tierRun{
		tier:        gateslot.Tier{Command: rustPresetCommand(t), Counter: counterNextest, Results: resultsJUnit, TimeoutMin: 1},
		invocations: []invocation{{dir: root, targets: targets}},
		args:        args,
	}
	request := testRequest{root: root, stderr: io.Discard, timeoutUnit: 2 * time.Minute, pipeWaitDelay: defaultPipeWaitDelay}
	result := runTierUnlisted(t.Context(), io.Discard, run, os.Environ(), request)
	if result.refusal != "" {
		t.Fatalf("runTier() refusal = %q; want none", result.refusal)
	}
	row, _ := langtable.Shipped().Lookup("rust")
	failed := tierFailedRun(run, result, "", root, row)
	return result, strings.Join(renderFailureReport([]failedRun{failed}, nil), "\n")
}

// checkNextestOneTestNames runs the filtersets a run agent's call may name one test by, over a crate of like names.
// Each must select one test, and the gate must take it for one.
func checkNextestOneTestNames(t *testing.T) {
	t.Helper()
	const shared = "#[test]\nfn works() {}\n"
	root := writeCargoTree(t, suiteCrate(
		"#[cfg(test)]\nmod tests {\n    mod adds {\n        #[test]\n        fn case_1() {}\n    }\n    #[test]\n    fn r#type() {}\n    #[test]\n    fn prüfe() {}\n}\n",
		map[string]string{"tests/a.rs": shared, "tests/b.rs": shared}))
	for _, filterset := range []string{
		"binary_id(=suite) & test(=tests::adds::case_1)",
		"binary_id(=suite) & test(=tests::r#type)",
		"binary_id(=suite) and test(=tests::prüfe)",
		"binary_id(=suite::a) & test(=works)",
	} {
		args := []string{"-E", filterset}
		if !nextestOneTest.named(true, nil, args) {
			t.Errorf("named(%q) = false; want true, since it names one test in full", args)
		}
		if result, _ := runRustPresetTier(t, root, nil, args); result.record.ExitCode != 0 || result.record.Passed != 1 {
			t.Errorf("filterset %q: exit = %d, passed = %d; want 0 and 1; log: %s", filterset, result.record.ExitCode, result.record.Passed, result.log)
		}
	}
}

// checkGateOverCargoWorkspace runs whole gate calls over a hub whose code is a Cargo workspace.
// Crate a holds a failing test alone, and crate suite one passing test beside two that no run selects by default.
// A call must run the crates its targets name, and fail when its targets and words select no test.
func checkGateOverCargoWorkspace(t *testing.T) {
	t.Helper()
	config, err := yaml.Marshal(map[string]any{
		"slots":     2,
		"languages": map[string]any{"rust": map[string]any{"build": map[string]any{"command": "cargo test --workspace --locked --no-run", "timeout_min": 2}}},
		"tiers": map[string]any{"tier0": map[string]any{
			"command": rustPresetCommand(t), "all_targets": "--workspace", "counter": "nextest", "results": "junit", "shared_build": true, "timeout_min": 2,
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	f := newScenarioHub(t)
	f.writeConfig(t, config)
	plankit.WriteTree(t, f.prime, map[string]string{
		"Cargo.toml":              "[workspace]\nmembers = [\"crates/a\", \"crates/suite\"]\nresolver = \"2\"\n",
		".config/nextest.toml":    "[profile.default]\ndefault-filter = \"not test(=slow)\"\n",
		"crates/a/Cargo.toml":     "[package]\nname = \"a\"\nversion = \"0.1.0\"\nedition = \"2021\"\n",
		"crates/a/src/lib.rs":     "#[test]\nfn fails() { assert_eq!(1, 2); }\n",
		"crates/suite/Cargo.toml": suiteManifest,
		"crates/suite/src/lib.rs": "#[test]\nfn works() {}\n#[test]\n#[ignore]\nfn live() {}\n#[test]\nfn slow() {}\n",
	})
	if output, err := runInDir(t, f.prime, "cargo", "generate-lockfile", "--offline"); err != nil {
		t.Fatalf("cargo generate-lockfile: %v: %s", err, output)
	}
	for _, call := range []struct {
		args     []string
		wantPass bool
		// want is a text the call's output must hold.
		want string
	}{
		{args: []string{"--all"}, want: "a.fails"},
		{args: []string{"crates/a"}, want: "a.fails"},
		{args: []string{"crates/a/src/lib.rs"}, want: "a.fails"},
		{args: []string{"crates"}, want: "a.fails"},
		{args: []string{"./internal/x"}, want: "./internal/x"},
		{args: []string{"crates/suite", "Cargo.lock"}, want: "Cargo.lock"},
		{args: []string{"crates/suite"}, wantPass: true, want: "discovered 1 passed 1"},
		{args: []string{"--all", "--", "-E", "package(=suite) & test(=works)"}, wantPass: true, want: "discovered 1 passed 1"},
		{args: []string{"--all", "--", "-E", "package(=suite) & test(=live)"}, want: "test(=live)"},
		{args: []string{"--all", "--", "-E", "package(=suite) & test(=wroks)"}, want: "test(=wroks)"},
		{args: []string{"crates/suite", "--", "-E", "test(=slow)"}, want: "(no test selected)"},
	} {
		g, code := callGate(t, gateRun{cwd: f.prime, args: append([]string{"test"}, call.args...)})
		printed := g.stdout.String() + g.stderr.String()
		if (code == 0) != call.wantPass || !strings.Contains(printed, call.want) {
			t.Errorf("gate %q = exit %d; want a pass: %t, with output naming %q; got %s", call.args, code, call.wantPass, call.want, printed)
		}
	}
}

// checkRustPresetReports runs the Rust preset's tier over trees whose runs go wrong in ways an exit code alone hides.
// It checks each run's exit code, its counts and what its failure report names.
func checkRustPresetReports(t *testing.T) {
	const passing = "#[test]\nfn passes() {}\n"
	tests := []struct {
		name  string
		files map[string]string
		// targets are the words of the tier's targets, the whole workspace when nil.
		targets    []string
		wantExit   int
		wantCounts tierCounts
		wantReport []string
	}{
		{
			name: "APassingSetupScriptCountsAsNoTest", files: suiteCrate(passing, setupScriptConfig("true")),
			wantCounts: tierCounts{discovered: 1, passed: 1},
		},
		{
			name: "AFailedSetupScriptIsNamedWithTheMeaningOfItsExitCode", files: suiteCrate(passing, setupScriptConfig("false")),
			wantExit: 105, wantReport: []string{"exited with code 105, a failed setup script", "@setup-script:prepare"},
		},
		{
			name: "ATestBinaryThatDoesNotListItsTestsIsNamed",
			files: suiteCrate(passing, map[string]string{
				"Cargo.toml":      suiteManifest + "\n[[test]]\nname = \"custom\"\nharness = false\n",
				"tests/custom.rs": "fn main() { panic!(\"no list\") }\n",
			}),
			wantExit: 104, wantReport: []string{"suite::custom"},
		},
		{
			// The crate a compiles only with the feature its sibling b turns on, so a build of the workspace passes.
			name: "ACompileErrorOfANarrowedRunIsNamedWithItsPlace",
			files: map[string]string{
				"Cargo.toml":   "[workspace]\nmembers = [\"a\", \"b\"]\nresolver = \"2\"\n",
				"a/Cargo.toml": "[package]\nname = \"a\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n[features]\nx = []\n",
				"a/src/lib.rs": "#[cfg(feature = \"x\")]\npub fn only_with_x() {}\n#[test]\nfn calls() { only_with_x() }\n",
				"b/Cargo.toml": "[package]\nname = \"b\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n[dependencies]\na = { path = \"../a\", features = [\"x\"] }\n",
				"b/src/lib.rs": "",
			},
			targets: []string{"--package=a@0.1.0"}, wantExit: 101,
			wantReport: []string{"error[E0425]", "only_with_x", "a/src/lib.rs:4:"},
		},
		{
			name: "EveryFailedTestIsNamedNotOnlyTheFirst",
			files: suiteCrate("#[test]\nfn first() { panic!() }\n#[test]\nfn second() { panic!() }\n",
				map[string]string{".config/nextest.toml": "[profile.default]\ntest-threads = 1\n"}),
			wantExit: 100, wantCounts: tierCounts{discovered: 2, failed: 2}, wantReport: []string{"suite.first", "suite.second"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			targets := tt.targets
			if targets == nil {
				targets = []string{"--workspace"}
			}

			result, report := runRustPresetTier(t, writeCargoTree(t, tt.files), targets, nil)

			record := result.record
			counts := tierCounts{discovered: record.Discovered, passed: record.Passed, failed: record.Failed, skipped: record.Skipped}
			if record.ExitCode != tt.wantExit || counts != tt.wantCounts {
				t.Errorf("exit = %d, counts = %+v; want %d and %+v; log: %s", record.ExitCode, counts, tt.wantExit, tt.wantCounts, result.log)
			}
			for _, want := range tt.wantReport {
				if !strings.Contains(report, want) {
					t.Errorf("failure report = %q; want it to name %q", report, want)
				}
			}
		})
	}
}
