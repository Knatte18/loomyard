// narrowedwhole_integration_test.go compares the run a change narrows with the whole run over the same tree.
// Both are real runs of dotnet, pytest, vitest and cargo-nextest over a sample project per language.

package gatecli

import (
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// sampleProject is a project of one language whose tests all pass, and the changes made to it.
type sampleProject struct {
	language string
	// programs must be on PATH.
	programs []string
	// files maps a path to its text, the gate config left out.
	files map[string]string
	// gateYAML is the worktree's gate config.
	gateYAML string
	// setup is the shell command that prepares the project's tools, empty when none is needed.
	setup string
	// setupSkip is the line the test skips with when setup fails; when it is empty, such a failure fails the test.
	setupSkip string
	changes   []sampleChange
}

// sampleChange is one change to a sample project.
type sampleChange struct {
	name string
	// edits maps a file to the text it gets; an empty text deletes the file.
	edits map[string]string
	// wantFailed is how many tests the change breaks.
	wantFailed int
	// runsAll is set on a change that may reach every test, so its run need not be narrower.
	runsAll bool
}

//lym:only upkeep
func TestGateTest_NarrowedRunFailsEveryTestTheWholeRunFails(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()
	projects := []func(t *testing.T) sampleProject{csharpSample, pythonSample, typescriptSample, rustSample}
	for i, language := range []string{"csharp", "python", "typescript", "rust"} {
		t.Run(language, func(t *testing.T) {
			t.Parallel()
			compareNarrowedWithWhole(t, projects[i](t))
		})
	}
}

// compareNarrowedWithWhole makes each change of project in turn, and runs the tests narrowed to it and whole.
func compareNarrowedWithWhole(t *testing.T, project sampleProject) {
	t.Helper()
	files := maps.Clone(project.files)
	files["_lym/config/gate.yaml"] = project.gateYAML
	repo := plankit.Repo(t, files)
	if project.setup != "" {
		if output, err := runInDir(t, repo, "sh", "-c", project.setup); err != nil {
			if project.setupSkip == "" {
				t.Fatalf("setup %q: %v\n%s", project.setup, err, output)
			}
			// A skip is read by its last printed line, so the output goes before the reason.
			t.Log(output)
			t.Skip(project.setupSkip)
		}
	}
	gitkit.Git(t, repo, "init", "-q")
	gitkit.Git(t, repo, "add", "-A")
	gitkit.Git(t, repo, "commit", "-q", "-m", "the sample project")

	run := func(args ...string) gateslot.RunRecord {
		g, _ := callGate(t, gateRun{cwd: repo, args: append([]string{"test", "--wait"}, args...), env: dotnetEnv()})
		if !strings.Contains(g.stdout.String(), ".log") {
			t.Fatalf("gate %q printed %q, stderr %q; want a run of the tier", args, g.stdout.String(), g.stderr.String())
		}
		record, log := runRecordOf(t, g.stdout.String(), 0)
		if record.Discovered == 0 {
			t.Fatalf("gate %q ran no test; log: %s", args, log)
		}
		return record
	}
	if record := run("--all"); record.Failed != 0 {
		t.Fatalf("the unchanged project fails %+v; want every test to pass", record.Failures)
	}
	for _, change := range project.changes {
		for name, text := range change.edits {
			if text == "" {
				if err := os.Remove(filepath.Join(repo, filepath.FromSlash(name))); err != nil {
					t.Fatal(err)
				}
				continue
			}
			plankit.WriteTree(t, repo, map[string]string{name: text})
		}

		narrowed, whole := run("--base", "HEAD"), run("--all")

		if whole.Failed != change.wantFailed {
			t.Errorf("%s: the whole run fails %+v; want %d failed tests", change.name, whole.Failures, change.wantFailed)
		}
		if diff := cmp.Diff(failedNames(whole), failedNames(narrowed)); diff != "" {
			t.Errorf("%s: failed tests of the whole run and of the narrowed run %q mismatch (-whole +narrowed):\n%s", change.name, narrowed.Command, diff)
		}
		if !change.runsAll && narrowed.Discovered >= whole.Discovered {
			t.Errorf("%s: the narrowed run %q ran %d tests of %d; want fewer", change.name, narrowed.Command, narrowed.Discovered, whole.Discovered)
		}
		gitkit.Git(t, repo, "checkout", "-q", "HEAD", "--", ".")
	}
}

// failedNames returns the sorted names of the tests record failed.
func failedNames(record gateslot.RunRecord) []string {
	var names []string
	for _, failure := range record.Failures {
		names = append(names, failure.Package+" "+failure.Test)
	}
	slices.Sort(names)
	return names
}

// requirePrograms skips t unless every one of programs is on PATH.
func requirePrograms(t *testing.T, programs ...string) {
	t.Helper()
	for _, program := range programs {
		if _, err := exec.LookPath(program); err != nil {
			t.Skip(program + " is not on PATH")
		}
	}
}

// csharpSample returns a C# project whose tests reach most of the code they test without naming it.
func csharpSample(t *testing.T) sampleProject {
	t.Helper()
	requirePrograms(t, "dotnet")
	// The builds leave an MSBuild node running until the SDK's idle timeout.
	// Shutting it down would end the nodes of other runs.
	files, _ := dotnetFixtureFiles(t, "dotnet")
	gateYAML := files["_lym/config/gate.yaml"]
	delete(files, "_lym/config/gate.yaml")
	const (
		library = "namespace Circles;\n\n"
		tests   = "using NUnit.Framework;\nusing Circles;\n\nnamespace Fixture.Tests;\n\n"
	)
	maps.Copy(files, map[string]string{
		// An extension method, called without its class.
		"Circles/Scaling.cs":            library + "public static class Scaling { public static int Twice(this int value) => value * 2; }\n",
		"Fixture.Tests/ScalingTests.cs": tests + "public class ScalingTests { [Test] public void Doubles() { Assert.That(2.Twice(), Is.EqualTo(4)); } }\n",
		// A handler found by reflection; the test names its request alone.
		"Circles/IHandler.cs":     library + "public interface IHandler<TRequest, TResult> { TResult Handle(TRequest request); }\n",
		"Circles/GetPrice.cs":     library + "public record GetPrice(int Count);\n",
		"Circles/PriceHandler.cs": library + "public class PriceHandler : IHandler<GetPrice, int> { public int Handle(GetPrice request) => request.Count * 3; }\n",
		"Circles/Dispatcher.cs": library + "public static class Dispatcher\n{\n    public static int Send<T>(T request)\n    {\n" +
			"        foreach (var type in typeof(Dispatcher).Assembly.GetTypes())\n" +
			"            if (!type.IsInterface && typeof(IHandler<T, int>).IsAssignableFrom(type))\n" +
			"                return ((IHandler<T, int>)System.Activator.CreateInstance(type)).Handle(request);\n" +
			"        throw new System.InvalidOperationException(\"no handler\");\n    }\n}\n",
		"Fixture.Tests/PriceTests.cs": tests + "public class PriceTests { [Test] public void CostsThree() { Assert.That(Dispatcher.Send(new GetPrice(1)), Is.EqualTo(3)); } }\n",
		// A type named only in the hole of an interpolated string.
		"Circles/Digits.cs":           library + "public static class Digits { public static string Pad(int value) => value.ToString(\"00\"); }\n",
		"Circles/Label.cs":            library + "public static class Label { public static string Of(int value) => $\"{{n}} = \\\"{Digits.Pad(value)}\\\"\"; }\n",
		"Fixture.Tests/LabelTests.cs": tests + "public class LabelTests { [Test] public void Pads() { Assert.That(Label.Of(1), Does.Contain(\"01\")); } }\n",
		// A test inherited from an abstract class that alone names the type.
		"Circles/Polygon.cs":            library + "public static class Polygon { public const int Sides = 4; }\n",
		"Fixture.Tests/SidesChecks.cs":  tests + "public abstract class SidesChecks { protected abstract int Sides { get; } [Test] public void HasSides() { Assert.That(Polygon.Sides, Is.EqualTo(Sides)); } }\n",
		"Fixture.Tests/PolygonTests.cs": "namespace Fixture.Tests;\n\npublic class PolygonTests : SidesChecks { protected override int Sides => 4; }\n",
		// A file that opens with a byte order mark and a conditional group.
		"Circles/Platform.cs":            "\ufeff#if NET\nnamespace Circles;\n#else\nnamespace Circles.Old;\n#endif\n\npublic static class Platform { public static int Bits => 64; }\n",
		"Fixture.Tests/PlatformTests.cs": tests + "public class PlatformTests { [Test] public void HasBits() { Assert.That(Platform.Bits, Is.EqualTo(64)); } }\n",
		// Code that runs before every test of its assembly.
		"Fixture.Tests/Started.cs":      "namespace Fixture.Tests;\n\npublic static class Started { public static int Value; }\n",
		"Fixture.Tests/Start.cs":        "namespace Fixture.Tests;\n\nstatic class Start { [System.Runtime.CompilerServices.ModuleInitializer] internal static void Run() { Started.Value = 1; } }\n",
		"Fixture.Tests/StartedTests.cs": tests + "public class StartedTests { [Test] public void IsStarted() { Assert.That(Started.Value, Is.EqualTo(1)); } }\n",
	})
	edit := func(name, from, to string) string { return strings.Replace(files[name], from, to, 1) }
	return sampleProject{
		language: "C#", files: files, gateYAML: gateYAML,
		changes: []sampleChange{
			{
				name: "code the tests reach without naming it",
				edits: map[string]string{
					"Circles/Scaling.cs":      edit("Circles/Scaling.cs", "* 2", "* 5"),
					"Circles/PriceHandler.cs": edit("Circles/PriceHandler.cs", "* 3", "* 4"),
					"Circles/Digits.cs":       edit("Circles/Digits.cs", "00", "0"),
					"Circles/Polygon.cs":      edit("Circles/Polygon.cs", "= 4", "= 5"),
					"Circles/Platform.cs":     edit("Circles/Platform.cs", "64", "32"),
				},
				wantFailed: 5,
			},
			{name: "a deleted handler", edits: map[string]string{"Circles/PriceHandler.cs": ""}, wantFailed: 1},
			{
				name:       "a module initializer",
				edits:      map[string]string{"Fixture.Tests/Start.cs": edit("Fixture.Tests/Start.cs", "= 1", "= 2")},
				wantFailed: 1, runsAll: true,
			},
		},
	}
}

// pythonSample returns a Python project whose tests reach the code they test through other files.
func pythonSample(t *testing.T) sampleProject {
	t.Helper()
	requirePrograms(t, "uv")
	const install = "uv venv --relocatable --allow-existing .venv && uv pip install --offline --python .venv/bin/python pytest"
	return sampleProject{
		language: "Python", setup: install, setupSkip: "pytest is not in uv's local cache",
		gateYAML: "slots: 1\n" +
			"languages:\n  python:\n    build: {command: \"" + install + "\", timeout_min: 5}\n" +
			"tiers:\n  tier0:\n    command: \".venv/bin/python -m pytest {targets} {args}\"\n    all_targets: tests\n" +
			"    counter: pytest\n    results: junit\n    timeout_min: 5\n",
		files: map[string]string{
			".gitignore": ".venv/\n.lym/\n__pycache__/\n.pytest_cache/\n",
			// A name its package hands on.
			"store/__init__.py": "from .prices import price\n", "store/prices.py": "def price():\n    return 3\n",
			"tests/test_price.py": "from store import price\n\n\ndef test_price():\n    assert price() == 3\n",
			// A submodule a star import loads.
			"solids/__init__.py": "__all__ = [\"cube\"]\n", "solids/cube.py": "EDGES = 12\n",
			"tests/test_solids.py": "from solids import *\n\n\ndef test_edges():\n    assert cube.EDGES == 12\n",
			// An import in a function, below a string that holds quotes.
			"late.py":            "def late():\n    return 1\n",
			"tests/test_late.py": "def test_late():\n    name = f\"{'it'}'s\"\n    from late import late\n    assert late() == len(name) - 3\n",
			// A plugin module named in a string.
			"plugin.py":            "import pytest\n\n\n@pytest.fixture\ndef seven():\n    return 7\n",
			"tests/test_plugin.py": "pytest_plugins = [\"plugin\"]\n\n\ndef test_seven(seven):\n    assert seven == 7\n",
			// A fixture of a conftest.py that no test imports.
			"rig.py":                     "def size():\n    return 1\n",
			"tests/rigged/conftest.py":   "import pytest\nimport rig\n\n\n@pytest.fixture\ndef size():\n    return rig.size()\n",
			"tests/rigged/test_sizes.py": "def test_size(size):\n    assert size == 1\n",
			"tests/test_alone.py":        "def test_alone():\n    pass\n",
		},
		changes: []sampleChange{
			{
				name: "code the tests reach through other files",
				edits: map[string]string{
					"store/prices.py": "def price():\n    return 4\n",
					"solids/cube.py":  "EDGES = 11\n",
					"late.py":         "def late():\n    return 2\n",
					"plugin.py":       "import pytest\n\n\n@pytest.fixture\ndef seven():\n    return 8\n",
					"rig.py":          "def size():\n    return 2\n",
				},
				wantFailed: 5,
			},
			{
				name:       "a conftest.py",
				edits:      map[string]string{"tests/rigged/conftest.py": "import pytest\n\n\n@pytest.fixture\ndef size():\n    return 3\n"},
				wantFailed: 1,
			},
		},
	}
}

// typescriptSample returns a TypeScript project whose tests reach the code they test through other files.
func typescriptSample(t *testing.T) sampleProject {
	t.Helper()
	requirePrograms(t, "node", "npm", "npx")
	manifest, err := os.ReadFile(filepath.Join(vitestSuiteDir, "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	const (
		install = "npm install --offline --no-audit --no-fund"
		runner  = "import { expect, test, vi } from \"vitest\";\n"
	)
	return sampleProject{
		language: "TypeScript", setup: install, setupSkip: "vitest is not in npm's local cache",
		gateYAML: "slots: 1\n" +
			"languages:\n  typescript:\n    build: {command: \"" + install + "\", timeout_min: 5}\n" +
			"tiers:\n  tier0:\n    command: \"npx --no-install vitest run {targets} {args}\"\n    all_targets: src\n" +
			"    counter: vitest\n    results: junit\n    timeout_min: 5\n",
		files: map[string]string{
			".gitignore": "node_modules/\n.lym/\n", "package.json": string(manifest),
			"vitest.config.js": "export default { test: { include: [\"src/**/*.test.ts\"] } };\n",
			// A name another module hands on.
			"src/price.ts": "export const price = 3;\n", "src/index.ts": "export * from './price.js';\n",
			"src/price.test.ts": runner + "import { price } from './index';\n\ntest('price', () => expect(price).toBe(3));\n",
			// A module loaded below a regular expression that holds a quote.
			"src/late.ts":      "export const late = 1;\n",
			"src/late.test.ts": runner + "\ntest('late', async () => {\n  const quote = /[/'\"`]/;\n  const { late } = await import(`./late`);\n  expect(quote.test(\"'\") && late).toBe(1);\n});\n",
			// Files a glob loads.
			"src/panels/main.ts": "export const width = 10;\n",
			"src/panels.test.ts": runner + "\nconst panels = import.meta.glob('./panels/*.ts', { eager: true });\ntest('panels', () => expect(Object.values(panels)).toMatchObject([{ width: 10 }]));\n",
			// The real module behind a mock.
			"src/rate.ts":       "export const rate = 2;\n",
			"src/rate.test.ts":  runner + "\ntest('rate', async () => {\n  const real = await vi.importActual<{ rate: number }>('./rate');\n  expect(real.rate).toBe(2);\n});\n",
			"src/alone.test.ts": runner + "\ntest('alone', () => expect(1).toBe(1));\n",
		},
		changes: []sampleChange{{
			name: "code the tests reach through other files",
			edits: map[string]string{
				"src/price.ts":       "export const price = 4;\n",
				"src/late.ts":        "export const late = 2;\n",
				"src/panels/main.ts": "export const width = 11;\n",
				"src/rate.ts":        "export const rate = 5;\n",
			},
			wantFailed: 4,
		}},
	}
}

// rustSample returns a Cargo workspace whose crates reach each other through every kind of dependency.
func rustSample(t *testing.T) sampleProject {
	t.Helper()
	requirePrograms(t, "cargo", "cargo-nextest")
	crate := func(name, rest string) string {
		return "[package]\nname = \"" + name + "\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n" + rest
	}
	test := func(name, check string) string {
		return "#[test]\nfn " + name + "() { assert_eq!(" + check + "); }\n"
	}
	return sampleProject{
		language: "Rust", setup: "cargo generate-lockfile --offline",
		gateYAML: "slots: 2\n" +
			"languages:\n  rust:\n    build: {command: cargo test --workspace --locked --no-run, timeout_min: 2}\n" +
			"tiers:\n  tier0:\n    command: '" + strings.ReplaceAll(rustPresetCommand(t), "'", "''") + "'\n    all_targets: --workspace\n" +
			"    counter: nextest\n    results: junit\n    shared_build: true\n    timeout_min: 2\n",
		files: map[string]string{
			".gitignore": "target/\n.lym/\n",
			"Cargo.toml": "[workspace]\nmembers = [\"app\", \"tools\", \"shapes\", \"base\", \"units\", \"alone\"]\nexclude = [\"vendor\"]\nresolver = \"2\"\n",
			// A dependency, one for tests alone, and one through a crate outside the workspace.
			"shapes/Cargo.toml": crate("shapes", ""), "shapes/src/lib.rs": "pub fn sides() -> u32 { 4 }\n",
			"base/Cargo.toml": crate("base", ""), "base/src/lib.rs": "pub fn n() -> u32 { 1 }\n",
			"vendor/shim/Cargo.toml": crate("shim", "[dependencies]\nbase = { path = \"../../base\" }\n"),
			"vendor/shim/src/lib.rs": "pub fn n() -> u32 { base::n() }\n",
			"app/Cargo.toml":         crate("app", "[dependencies]\nshapes = { path = \"../shapes\" }\nshim = { path = \"../vendor/shim\" }\nunits = { path = \"../units\" }\n"),
			"app/src/lib.rs":         test("has_sides", "shapes::sides(), 4") + test("reaches_base", "shim::n(), 1"),
			"tools/Cargo.toml":       crate("tools", "[dev-dependencies]\nshapes = { path = \"../shapes\" }\n"),
			"tools/src/lib.rs":       "", "tools/tests/shapes.rs": test("has_sides", "shapes::sides(), 4"),
			// A test that a feature another crate asks for turns on.
			"units/Cargo.toml": crate("units", "[features]\nstrict = []\n"),
			"units/src/lib.rs": "#[cfg(feature = \"strict\")]\n" + test("strict", "1, 2"),
			"alone/Cargo.toml": crate("alone", ""), "alone/src/lib.rs": test("alone", "1, 1"),
		},
		changes: []sampleChange{
			{
				name:       "libraries of other crates",
				edits:      map[string]string{"shapes/src/lib.rs": "pub fn sides() -> u32 { 5 }\n", "base/src/lib.rs": "pub fn n() -> u32 { 2 }\n"},
				wantFailed: 3,
			},
			{
				name: "a feature a manifest turns on",
				edits: map[string]string{
					"app/Cargo.toml": crate("app", "[dependencies]\nshapes = { path = \"../shapes\" }\nshim = { path = \"../vendor/shim\" }\nunits = { path = \"../units\", features = [\"strict\"] }\n"),
				},
				wantFailed: 1,
			},
		},
	}
}
