// unreachedtests_test.go covers naming the tests that no target of a whole run reaches.

package gatecli

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestUnreachedTestLines_NameTheTestsNoWholeRunReaches(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const nunitTest = "class SomeTests { [Test] public void M() { } }"
	dotnetTree := map[string]string{
		"Lib/Lib.csproj": "<Project />", "Lib/Circle.cs": "class Circle { }",
		"A.Tests/A.Tests.csproj": "<Project />", "A.Tests/SomeTests.cs": nunitTest,
		"New.Tests/New.Tests.csproj": "<Project />", "New.Tests/SomeTests.cs": nunitTest,
		"Both.sln":  `= "A.Tests", "A.Tests\A.Tests.csproj", "{1}"` + "\r\n" + `= "New.Tests", "New.Tests\New.Tests.csproj", "{2}"`,
		"One.slnx":  `<Solution><Project Path="A.Tests/A.Tests.csproj" /></Solution>`,
		"A.slnf":    `{"solution":{"path":"Both.sln","projects":["A.Tests\\A.Tests.csproj"]}}`,
		"README.md": "",
	}
	nestedTree := map[string]string{
		"Tests/Tests.csproj": "<Project />", "Tests/SomeTests.cs": nunitTest,
		"x/Tests/Tests.csproj": "<Project />", "x/Tests/SomeTests.cs": nunitTest,
	}
	pythonTree := map[string]string{"tests/test_a.py": "", "pkg/tests/test_b.py": "", "pkg/tests/deep/test_c.py": "", "pkg/code.py": ""}
	typescriptTree := map[string]string{"src/a.test.ts": "", "e2e/login.spec.ts": "", "e2e/page.ts": ""}
	whole := scope{form: scopeAll, whole: true}

	tests := []struct {
		name    string
		scoper  string
		files   map[string]string
		targets string
		// otherTargets are the all_targets of a manual tier1 the call does not run; empty for no such tier.
		otherTargets string
		sc           scope
		// want is the value the line gives tier0's all_targets, empty when there is no line or no value.
		want string
		// moveOptions wants a line that names the key in place of a value, since its options must move first.
		moveOptions bool
	}{
		{name: "ADotnetListWithoutTheProject", scoper: "dotnet", files: dotnetTree, targets: "A.Tests/A.Tests.csproj", sc: whole, want: "A.Tests/A.Tests.csproj New.Tests/New.Tests.csproj"},
		{name: "ASolutionWithoutTheProject", scoper: "dotnet", files: dotnetTree, targets: "One.slnx", sc: whole, want: "One.slnx New.Tests/New.Tests.csproj"},
		{name: "ASolutionThatListsEveryProject", scoper: "dotnet", files: dotnetTree, targets: "Both.sln", sc: whole},
		{name: "ADirectoryOfOneProject", scoper: "dotnet", files: dotnetTree, targets: "A.Tests", sc: whole, want: "A.Tests New.Tests/New.Tests.csproj"},
		{name: "ASolutionFilterWithoutTheProject", scoper: "dotnet", files: dotnetTree, targets: "A.slnf", sc: whole, want: "A.slnf New.Tests/New.Tests.csproj"},
		{name: "AProjectWhosePathEndsAsAListedOne", scoper: "dotnet", files: nestedTree, targets: "Tests/Tests.csproj", sc: whole, want: "Tests/Tests.csproj x/Tests/Tests.csproj"},
		{name: "ADotnetListWithAnOption", scoper: "dotnet", files: dotnetTree, targets: "A.Tests/A.Tests.csproj -v:q", sc: whole, moveOptions: true},
		{name: "AnotherTierRunsTheProject", scoper: "dotnet", files: dotnetTree, targets: "A.Tests/A.Tests.csproj", otherTargets: "New.Tests/New.Tests.csproj", sc: whole},
		{name: "ANarrowedRun", scoper: "dotnet", files: dotnetTree, targets: "A.Tests/A.Tests.csproj", sc: scope{form: scopeBase}},
		{name: "ACallOfExplicitTargets", scoper: "dotnet", files: dotnetTree, targets: "A.Tests/A.Tests.csproj", sc: scope{form: scopeTargets, whole: true}},
		{name: "APythonTestDirectory", scoper: "python", files: pythonTree, targets: "tests", sc: whole, want: "tests pkg/tests"},
		{name: "PythonTargetsThatHoldEveryTest", scoper: "python", files: pythonTree, targets: "tests/ ./pkg", sc: whole},
		{name: "ATypeScriptTestDirectory", scoper: "typescript", files: typescriptTree, targets: "src tests", sc: whole, want: "src tests e2e"},
		{name: "TypeScriptFiltersThatMatchEveryTest", scoper: "typescript", files: typescriptTree, targets: "src login", sc: whole},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			plankit.WriteTree(t, root, tt.files)
			tier0 := gateslot.Tier{Command: "run {targets}", AllTargets: tt.targets}
			cfg := gateslot.Config{Scoper: tt.scoper, Languages: langtable.Shipped(), Tiers: map[string]gateslot.Tier{"tier0": tier0}}
			if tt.otherTargets != "" {
				cfg.Tiers["tier1"] = gateslot.Tier{Command: "run {targets}", AllTargets: tt.otherTargets, Manual: true}
			}

			lines := unreachedTestLines(cfg, testRequest{root: root}, []tierRun{{number: 0, tier: tier0}}, tt.sc)

			if tt.moveOptions {
				key := "move the options of gate.tiers.tier0.all_targets"
				if len(lines) != 1 || !strings.Contains(lines[0], key) || strings.Contains(lines[0], "--set") {
					t.Errorf("unreachedTestLines() = %q; want one line holding %q and no value to set", lines, key)
				}
				return
			}
			if tt.want == "" {
				if len(lines) > 0 {
					t.Errorf("unreachedTestLines() = %q; want none", lines)
				}
				return
			}
			if call := "lym config gate --set 'tiers.tier0.all_targets=" + tt.want + "'"; len(lines) != 1 || !strings.Contains(lines[0], call) {
				t.Errorf("unreachedTestLines() = %q; want one line holding %q", lines, call)
			}
		})
	}
}
