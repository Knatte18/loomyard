// redfirst_integration_test.go holds integration tests of the red-first gate, run over a test hub whose prime holds a small Go module.
// It covers the refusals of what the gate cannot diff or build, the unjudged exit of a non-Go scoper, and the red, green and no-test verdicts.
// It is a tier 1 test.

package gatecli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/clihelp"
	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// redFirstGateYAML is the config of a hub whose gate `rf` runs tier 0 as a Go test run over the explicit targets.
const redFirstGateYAML = "slots: 2\nlanguages: {go: {}}\n" +
	"tiers:\n  tier0: {command: 'go test -json -count=1 {targets} {args}', all_targets: ./..., timeout_min: 2, counter: go-json, env: {LYM_TEST_TIER: \"0\"}}\n" +
	"gates:\n  rf: {tiers: [0], scope: diff}\n"

// redFirstModule is the import path of the fixture module: the repository's, so the tiergate import reaches the stand-in.
const redFirstModule = "github.com/Knatte18/loomyard"

// redFirstTiergateStub stands in for the tier gate in the fixture module: every test runs.
const redFirstTiergateStub = "package tiergate\n\nimport \"testing\"\n\n// Require stands in for the tier gate: every test runs.\nfunc Require(t testing.TB, tier int) {}\n"

func TestGateRedFirst(t *testing.T) {
	tiergate.Require(t, 1)
	// The rows run one after another: each rewrites the one working tree and gate config that the next row starts from.
	t.Parallel()

	h := hubforge.CopyHub(t, hubforge.Shape{Anchor: "."})
	prime := seedRedFirstModule(t, h, redFirstGateYAML)
	plankit.WriteTree(t, prime, map[string]string{"internal/testkit/tiergate/tiergate.go": redFirstTiergateStub})
	// The package other holds a test named TestTwoIsTwo that fails wherever it runs,
	// and a TestOther the diff will change.
	writeOtherTests := func(otherBody string) {
		t.Helper()
		source := "package other\n\nimport (\n\t\"testing\"\n\n\t\"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n)\n\n" +
			"func TestTwoIsTwo(t *testing.T) {\n\ttiergate.Require(t, 0)\n\tt.Fatal(\"fails wherever it runs\")\n}\n\n" +
			"func TestOther(t *testing.T) {\n\ttiergate.Require(t, 0)\n" + otherBody + "}\n"
		if err := os.WriteFile(filepath.Join(prime, "other", "other_test.go"), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeOtherTests("\t_ = 1\n")
	// The package spec embeds text.txt, whose base text is "base", and the lym command prints it.
	plankit.WriteTree(t, prime, map[string]string{
		"cmd/lym/main.go": "package main\n\nimport (\n\t\"fmt\"\n\n\t\"github.com/Knatte18/loomyard/spec\"\n)\n\nfunc main() { fmt.Print(spec.Text) }\n",
		"internal/testkit/lymbin/lymbin.go": "package lymbin\n\nimport \"os\"\n\n// Path returns the path of the prebuilt lym binary.\n" +
			"func Path() string { return os.Getenv(\"" + gateslot.PrebuiltLymEnv + "\") }\n",
		"spec/spec.go":  "package spec\n\nimport _ \"embed\"\n\n// Text is the embedded text.\n//\n//go:embed text.txt\nvar Text string\n",
		"spec/text.txt": "base\n",
	})
	gitkit.Git(t, prime, "add", "cmd", "internal", "other", "spec")
	gitkit.Git(t, prime, "commit", "-q", "-m", "add the tier gate stand-in")
	base := gitkit.RevParse(t, prime, "HEAD")

	fix := func() {
		t.Helper()
		editRedFirstCalc(t, prime, "func One() int { return 1 }", "func One() int { return 2 }")
	}
	writeTest := func(name, body string) {
		t.Helper()
		source := "package calc\n\nimport (\n\t\"testing\"\n\n\t\"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n)\n\nfunc " + name +
			"(t *testing.T) {\n\ttiergate.Require(t, 0)\n" + body + "}\n"
		if err := os.WriteFile(filepath.Join(prime, "calc", "calc_test.go"), []byte(source), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	// call runs the red-first gate with the extra arguments after `--gate rf`.
	// It returns the exit code, the envelope line and the envelope's error.
	call := func(extra ...string) (int, string, string) {
		t.Helper()
		var out bytes.Buffer
		code := clihelp.ExecuteIn(Command(), prime, &out, append([]string{"red-first", "--gate", "rf"}, extra...))
		lines := strings.Split(strings.TrimSpace(out.String()), "\n")
		var answer struct {
			OK    bool   `json:"ok"`
			Error string `json:"error"`
		}
		if err := json.Unmarshal([]byte(lines[len(lines)-1]), &answer); err != nil {
			t.Fatalf("red-first printed %q; want the envelope on its last line: %v", out.String(), err)
		}
		return code, lines[len(lines)-1], answer.Error
	}
	run := func() (int, string, string) {
		t.Helper()
		return call("--base", base)
	}
	setGate := func(gate string) {
		t.Helper()
		if err := os.WriteFile(configengine.ConfigFile(h.BoardDir(), "gate"), []byte(gate), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	refusals := []struct {
		name string
		gate string
		args []string
		want []string
	}{
		{
			"NoBaseInAWorktreeWithNoParentBranchIsRefused", redFirstGateYAML, nil,
			[]string{"the worktree has no parent branch to diff from", "pass --base"},
		},
		{
			"ABaseNamingNoCommitIsRefused", redFirstGateYAML, []string{"--base", "no-such-commit"},
			[]string{"names no commit", "pass the SHA of a commit"},
		},
		{
			"ATierDirHoldingNoGoModuleIsRefused", strings.Replace(redFirstGateYAML, "counter: go-json", "counter: go-json, dir: calc", 1), []string{"--base", base},
			[]string{"holds no go.mod naming a module inside the worktree", "set the dir of the hub's lowest Go tier to the Go module's root"},
		},
	}
	for _, tt := range refusals {
		t.Run(tt.name, func(t *testing.T) {
			setGate(tt.gate)
			code, _, message := call(tt.args...)
			if code != 1 {
				t.Errorf("red-first = exit %d, error %q; want exit 1", code, message)
			}
			for _, want := range tt.want {
				if !strings.Contains(message, want) {
					t.Errorf("red-first error = %q; want it to contain %q", message, want)
				}
			}
		})
	}
	setGate(redFirstGateYAML)

	fix()
	t.Run("ADiffWithNoTestExitsWithTheNoTestCode", func(t *testing.T) {
		code, _, message := run()
		if code != gateslot.RedFirstNoTestExit || !strings.Contains(message, "adds or changes no test") || !strings.Contains(message, "No test seam") {
			t.Errorf("red-first = exit %d, error %q; want exit %d naming the missing test and the No test seam way forward", code, message, gateslot.RedFirstNoTestExit)
		}
	})
	t.Run("AChangedTestDoesNotRunUnderItsNameInAnotherTargetPackage", func(t *testing.T) {
		// calc.TestTwoIsTwo and other.TestOther pass on the base,
		// and the unchanged other.TestTwoIsTwo fails wherever it runs.
		// The changed tests must run in their own packages: one pattern over both packages would run other.TestTwoIsTwo and judge none of the tests.
		writeTest("TestTwoIsTwo", "\tif Two() != 2 {\n\t\tt.Fatal(\"Two() != 2\")\n\t}\n")
		writeOtherTests("\t_ = 2\n")
		code, _, message := run()
		if code != gateslot.RedFirstGreenExit || !strings.Contains(message, "does not show the bug") {
			t.Errorf("red-first = exit %d, error %q; want exit %d, the changed tests passing in their own packages", code, message, gateslot.RedFirstGreenExit)
		}
	})
	t.Run("ANonGoFileNoProductionFileEmbedsAndANewTestHelperLeaveTheVerdictToTheTests", func(t *testing.T) {
		plankit.WriteTree(t, prime, map[string]string{
			"calc/data.json":                      "{}\n",
			"internal/testkit/numbers/numbers.go": "package numbers\n\n// Two returns two.\nfunc Two() int { return 2 }\n",
			"calc/calc_test.go": "package calc\n\nimport (\n\t\"testing\"\n\n\t\"github.com/Knatte18/loomyard/internal/testkit/numbers\"\n\t\"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n)\n\n" +
				"func TestTwoIsTwo(t *testing.T) {\n\ttiergate.Require(t, 0)\n\tif Two() != numbers.Two() {\n\t\tt.Fatal(\"Two() != 2\")\n\t}\n}\n",
		})
		code, _, message := run()
		if code != gateslot.RedFirstGreenExit || !strings.Contains(message, "does not show the bug") {
			t.Errorf("red-first = exit %d, error %q; want exit %d, the changed tests passing on the base", code, message, gateslot.RedFirstGreenExit)
		}
	})
	t.Run("ATestOfAnEmbeddedFileTheDiffChangesRunsOnTheBasesText", func(t *testing.T) {
		plankit.WriteTree(t, prime, map[string]string{
			"spec/text.txt": "fixed\n",
			"spec/spec_test.go": "package spec\n\nimport (\n\t\"testing\"\n\n\t\"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n)\n\n" +
				"func TestTextIsFixed(t *testing.T) {\n\ttiergate.Require(t, 0)\n\tif Text != \"fixed\\n\" {\n\t\tt.Fatalf(\"Text = %q\", Text)\n\t}\n}\n",
		})
		code, envelope, message := run()
		if code != 0 || !strings.Contains(envelope, `"red_tests":["github.com/Knatte18/loomyard/spec.TestTextIsFixed"]`) {
			t.Errorf("red-first = exit %d, envelope %q, error %q; want exit 0 naming TestTextIsFixed as red on the base's text", code, envelope, message)
		}
		// The embedded file is then the only production change, and calc.TestTwoIsTwo calls the new helper.
		editRedFirstCalc(t, prime, "func One() int { return 2 }", "func One() int { return 1 }")
		code, envelope, message = run()
		if code != 0 || !strings.Contains(envelope, `"red_tests":["github.com/Knatte18/loomyard/spec.TestTextIsFixed"]`) {
			t.Errorf("red-first = exit %d, envelope %q, error %q; want exit 0 with TestTextIsFixed alone red", code, envelope, message)
		}
		// A test that runs the prebuilt lym gets a binary with the base's text too.
		setGate(strings.Replace(redFirstGateYAML, "counter: go-json", "counter: go-json, prebuilt_lym: true", 1))
		plankit.WriteTree(t, prime, map[string]string{
			"printed/printed_test.go": "package printed\n\nimport (\n\t\"os/exec\"\n\t\"testing\"\n\n" +
				"\t\"github.com/Knatte18/loomyard/internal/testkit/lymbin\"\n\t\"github.com/Knatte18/loomyard/internal/testkit/tiergate\"\n)\n\n" +
				"func TestLymPrintsTheFixedText(t *testing.T) {\n\ttiergate.Require(t, 0)\n\tout, err := exec.Command(lymbin.Path()).Output()\n" +
				"\tif err != nil || string(out) != \"fixed\\n\" {\n\t\tt.Fatalf(\"lym printed %q, %v\", out, err)\n\t}\n}\n",
		})
		code, envelope, message = run()
		if code != 0 || !strings.Contains(envelope, `"red_tests":["github.com/Knatte18/loomyard/printed.TestLymPrintsTheFixedText",`) {
			t.Errorf("red-first = exit %d, envelope %q, error %q; want exit 0 with TestLymPrintsTheFixedText red on a lym built from the base", code, envelope, message)
		}
		if err := os.RemoveAll(filepath.Join(prime, "printed")); err != nil {
			t.Fatal(err)
		}
		setGate(redFirstGateYAML)
	})
	t.Run("AHubOfSeveralLanguagesRunsTheTestsOfTheKeysTiersAlone", func(t *testing.T) {
		plankit.WriteTree(t, prime, map[string]string{"app/test_app.py": "def test_app():\n    assert True\n"})
		for _, tt := range []struct {
			// languages and tier replace the hub's language list and the counter key of tier0.
			languages, tier string
			want            string
		}{
			{"{none: {}}", "counter: go-json", "the language row none"},
			{"{go: {}, python: {}}", "counter: go-json, scoper: python", `no tier of --gate "rf" is of the go row`},
			{"{python: {}}", "counter: go-json", "set gate.tiers.tier0.scoper to go"},
		} {
			setGate(strings.NewReplacer("{go: {}}", tt.languages, "counter: go-json", tt.tier).Replace(redFirstGateYAML))
			code, envelope, message := run()
			if code != gateslot.RedFirstUnjudgedExit || strings.Contains(envelope, `"ok":true`) || !strings.Contains(message, tt.want) || !strings.Contains(message, "a red-first gate passes this exit") {
				t.Errorf("red-first with languages %s and a tier of %q = exit %d, envelope %q, error %q; want exit %d naming %q and that a red-first gate passes it", tt.languages, tt.tier, code, envelope, message, gateslot.RedFirstUnjudgedExit, tt.want)
			}
		}

		setGate(strings.NewReplacer("{go: {}}", "{python: {}, go: {}}", "counter: go-json", "counter: go-json, scoper: go").Replace(redFirstGateYAML))
		code, envelope, message := run()
		if code != 0 || !strings.Contains(envelope, `"red_tests":["github.com/Knatte18/loomyard/spec.TestTextIsFixed"]`) || !strings.Contains(envelope, `"unjudged":["python: no tier of`) {
			t.Errorf("red-first in a hub of go and python with a go tier alone = exit %d, envelope %q, error %q; want exit 0 naming the red Go test and the python tests as unjudged", code, envelope, message)
		}
	})
}
