// derive_test.go covers DeriveCards over fixture trees on disk.

package dotnetimpact

import (
	"context"
	"encoding/binary"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/planparser"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestDeriveCards(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	tests := []struct {
		name  string
		extra map[string]string
		// lock names a file, relative to the worktree, that the row makes unreadable.
		lock  string
		seeds []planparser.Seed
		// want is the expected Scope; "{worktree}" in its Fallback stands for the worktree path.
		want Scope
	}{
		{
			name:  "MemberGlyphSeed_SelectsOwnersTestClass",
			seeds: []planparser.Seed{{Ref: "Circle.Area", Names: []string{"Circle", "Area"}}},
			want:  circleScope(),
		},
		{
			name:  "FileSeed_SelectsTestClass",
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want:  circleScope(),
		},
		{
			name: "TestAttributesOfOtherLibrariesAndTheProject_SelectTheirClasses",
			extra: map[string]string{
				"cs/Lib.Tests/HostTests.cs": "namespace Lib.Tests;\n" +
					"class SkippableTests { [SkippableFact] void M() { new Circle(); } }\n" +
					"class StaTests { [StaFact] void M() { new Circle(); } }\n" +
					"class RetryTests { [RetryTheory(3)] void M(int x) { new Circle(); } }\n" +
					"class UiTests { [UITestMethod] void M() { new Circle(); } }\n" +
					"class DockerTests { [Docker] void M() { new Circle(); } }\n" +
					"class SmokeTests { [SmokeAttribute] void M() { new Circle(); } }\n" +
					"class Helper { [Obsolete] void M() { new Circle(); } }\n",
				"cs/Lib.Tests/DockerAttribute.cs": "namespace Lib.Tests; class DockerAttribute : FactAttribute { }",
				"cs/Lib.Tests/SmokeAttribute.cs":  "namespace Lib.Tests; class SmokeAttribute : DockerAttribute { }",
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want: Scope{Projects: []Project{{
				Path: "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{
					"FullyQualifiedName~Lib.Tests.CircleTests",
					"FullyQualifiedName~Lib.Tests.DockerTests",
					"FullyQualifiedName~Lib.Tests.RetryTests",
					"FullyQualifiedName~Lib.Tests.SkippableTests",
					"FullyQualifiedName~Lib.Tests.SmokeTests",
					"FullyQualifiedName~Lib.Tests.StaTests",
					"FullyQualifiedName~Lib.Tests.UiTests",
				},
			}}},
		},
		{
			name: "BracesInABaseConstructorArgument_SelectTheirClasses",
			extra: map[string]string{
				"cs/Lib.Tests/HostTests.cs": "namespace Lib.Tests;\n" +
					"class InitializerTests() : HostBase(new Options { Seed = true }) { [Fact] void M() { new Circle(); } }\n" +
					"class LambdaTests() : HostBase(o => { o.Seed = true; }) { [Fact] void M() { new Circle(); } }\n" +
					"class TargetTypedTests() : HostBase(new() { Seed = true }) { [Fact] void M() { new Circle(); } }\n",
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want: Scope{Projects: []Project{{
				Path: "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{
					"FullyQualifiedName~Lib.Tests.CircleTests",
					"FullyQualifiedName~Lib.Tests.InitializerTests",
					"FullyQualifiedName~Lib.Tests.LambdaTests",
					"FullyQualifiedName~Lib.Tests.TargetTypedTests",
				},
			}}},
		},
		{
			name: "RazorComponent_PassesTheTypesItNamesOn",
			extra: map[string]string{
				"cs/Lib/Counter.razor":        "@inject Circle Shape\n<p title=\"it's @Shape\">Don't @(new Circle())</p>\n",
				"cs/Lib.Tests/CircleTests.cs": "namespace Lib.Tests; class CircleTests : BunitContext { [Fact] public void M() { Render<Counter>(); } }",
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want:  circleScope(),
		},
		{
			name: "BraceInBothConditionalBranches_KeepsTheClassesAndTheNamesBelow",
			extra: map[string]string{
				"cs/Lib.Tests/FormatTests.cs": "namespace Lib.Tests;\n#if NET8_0_OR_GREATER\npublic class FormatTests : System.IDisposable\n{\n#else\npublic class FormatTests\n{\n#endif\n" +
					"  [Fact] public void M() { new Circle(); }\n}\npublic class TotalTests { [Fact] public void M() { } }\n",
				"cs/Lib.Tests/HelperTests.cs": "namespace Lib.Tests;\npublic class HelperTests\n{\n  void Help(bool a)\n  {\n#if NET8_0_OR_GREATER\n    if (a) {\n#else\n    if (!a) {\n#endif\n    }\n  }\n" +
					"  [Fact] public void M() { new Circle(); }\n}\n",
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want: Scope{Projects: []Project{{
				Path: "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{
					"FullyQualifiedName~Lib.Tests.CircleTests",
					"FullyQualifiedName~Lib.Tests.FormatTests",
					"FullyQualifiedName~Lib.Tests.HelperTests",
					"FullyQualifiedName~Lib.Tests.TotalTests",
				},
			}}},
		},
		{
			name: "TestFileCompiledByOtherProjects_SelectedInEach",
			extra: map[string]string{
				"cs/Glob.Tests/Glob.Tests.csproj":     `<Project><ItemGroup><Compile Include="..\Lib.Tests\**\C*Tests.cs" /></ItemGroup></Project>`,
				"cs/Shared.Tests/Shared.Tests.csproj": `<Project><Import Project="..\Contracts\Contracts.projitems" Label="Shared" /></Project>`,
				"cs/Contracts/Contracts.projitems":    `<Project><ItemGroup><Compile Include="$(MSBuildThisFileDirectory)Contract.cs" /></ItemGroup></Project>`,
				"cs/Contracts/Contract.cs":            "class Contract { [Fact] void M() { new Circle(); } }",
				"cs/Strict.Tests/Strict.Tests.csproj": `<Project><ItemGroup><Compile Include="$(MSBuildProjectDirectory)\..\Lib.Tests\CircleTests.cs;../Lib.Tests/OtherTests.cs" Link="T.cs" /></ItemGroup></Project>`,
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want: Scope{Projects: []Project{
				{Path: "Glob.Tests/Glob.Tests.csproj", Terms: []string{"FullyQualifiedName~Lib.Tests.CircleTests"}},
				circleScope().Projects[0],
				{Path: "Shared.Tests/Shared.Tests.csproj", Terms: []string{"FullyQualifiedName~Contract"}},
				{Path: "Strict.Tests/Strict.Tests.csproj", Terms: []string{"FullyQualifiedName~Lib.Tests.CircleTests"}},
			}},
		},
		{
			name: "CompileItemWithAnUnknownProperty_Whole",
			extra: map[string]string{
				"cs/Strict.Tests/Strict.Tests.csproj": `<Project><ItemGroup><Compile Include="$(Contracts)\T.cs" /></ItemGroup></Project>`,
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want:  Scope{Whole: true, Fallback: `Strict.Tests/Strict.Tests.csproj compiles $(Contracts)\T.cs, whose files cannot be told`},
		},
		{
			name: "ProjectReferenceThatLeavesTheTiersDir_Whole",
			extra: map[string]string{
				"cs/Strict.Tests/Strict.Tests.csproj": `<Project><ItemGroup><ProjectReference Include="..\..\vendor\Shim\Shim.csproj" /></ItemGroup></Project>`,
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want:  Scope{Whole: true, Fallback: "Strict.Tests/Strict.Tests.csproj references a project outside cs"},
		},
		{
			name: "TestProjectsOverTheChangeThroughOtherLanguages_RunWhole",
			extra: map[string]string{
				"cs/Mid/Mid.csproj":             `<Project><ItemGroup><ProjectReference Include="..\Lib\Lib.csproj" /></ItemGroup></Project>`,
				"cs/Fs.Tests/Fs.Tests.fsproj":   `<Project><ItemGroup><ProjectReference Include="..\Mid\Mid.csproj" /></ItemGroup></Project>`,
				"cs/Vb.Specs/Vb.Specs.vbproj":   `<Project><ItemGroup><PackageReference Include="xunit" /><ProjectReference Include="../Lib/Lib.csproj" /></ItemGroup></Project>`,
				"cs/FsLib/FsLib.fsproj":         `<Project><ItemGroup><ProjectReference Include="..\Lib\Lib.csproj" /></ItemGroup></Project>`,
				"cs/Over/Over.csproj":           `<Project><ItemGroup><ProjectReference Include="..\FsLib\FsLib.fsproj" /></ItemGroup></Project>`,
				"cs/Over/OverChecks.cs":         "class OverChecks { [Fact] void M() { } }",
				"cs/Apart.Tests/Apart.fsproj":   "<Project />",
				"cs/Unrelated/Unrelated.csproj": "<Project />",
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want: Scope{Projects: []Project{
				{Path: "Fs.Tests/Fs.Tests.fsproj"},
				{Path: "FsLib/FsLib.fsproj"},
				circleScope().Projects[0],
				{Path: "Over/Over.csproj"},
				{Path: "Vb.Specs/Vb.Specs.vbproj"},
			}},
		},
		{
			name:  "FileOfTopLevelStatements_Whole",
			extra: map[string]string{"cs/Lib/Program.cs": "Run();"},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Program.cs", File: "cs/Lib/Program.cs"}},
			want:  Scope{Whole: true, Fallback: "cs/Lib/Program.cs declares no type"},
		},
		{
			name: "ProgramThatDeclaresAType_SelectsTheTestsOfTheWholeApp",
			extra: map[string]string{
				"cs/Lib/Program.cs":        "Run();\nrecord Health(string Status);",
				"cs/Lib.Tests/ApiTests.cs": "class ApiTests(WebApplicationFactory<Program> factory) { [Fact] void M() { factory.CreateClient(); } }",
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Program.cs", File: "cs/Lib/Program.cs"}},
			want:  Scope{Projects: []Project{{Path: "Lib.Tests/Lib.Tests.csproj", Terms: []string{"FullyQualifiedName~ApiTests"}}}},
		},
		{
			name: "StepDefinitionOverTheChange_RunsTheProjectsOfItsFeaturesWhole",
			extra: map[string]string{
				"cs/Shop.Steps/Shop.Steps.csproj":   "<Project />",
				"cs/Shop.Steps/CartSteps.cs":        "[Binding] public class CartSteps { [When(\"I add a circle\")] public void Add() { new Circle(); } }",
				"cs/Shop.Specs/Shop.Specs.csproj":   `<Project><ItemGroup><ProjectReference Include="..\Shop.Steps\Shop.Steps.csproj" /></ItemGroup></Project>`,
				"cs/Shop.Specs/Cart/Cart.feature":   "Feature: Cart",
				"cs/Other.Specs/Other.Specs.csproj": "<Project />",
				"cs/Other.Specs/Other.feature":      "Feature: Other",
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want:  Scope{Projects: []Project{circleScope().Projects[0], {Path: "Shop.Specs/Shop.Specs.csproj"}}},
		},
		{
			name: "ControllerOverTheChange_SelectsTheTestsThatStartItsApp",
			extra: map[string]string{
				"cs/Lib/Program.cs":         "Run();",
				"cs/Lib/AppController.cs":   "namespace Lib; public abstract class AppController : ControllerBase { }",
				"cs/Lib/SidesController.cs": "namespace Lib; public class SidesController(Circle circle) : AppController { }",
				"cs/Lib.Tests/ApiTests.cs":  "class ApiTests(WebApplicationFactory<Program> factory) { [Fact] void M() { factory.CreateClient(); } }",
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want: Scope{Projects: []Project{{
				Path:  "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{"FullyQualifiedName~ApiTests", "FullyQualifiedName~Lib.Tests.CircleTests"},
			}}},
		},
		{
			name: "TestProjectsOverCodeTheChangedProjectGenerates_RunWhole",
			extra: map[string]string{
				"cs/App/App.csproj":                 `<Project><ItemGroup><ProjectReference Include="..\Lib\Lib.csproj" OutputItemType="Analyzer" ReferenceOutputAssembly="false" /></ItemGroup></Project>`,
				"cs/App.Tests/App.Tests.csproj":     `<Project><ItemGroup><ProjectReference Include="..\App\App.csproj" /></ItemGroup></Project>`,
				"cs/Gen/Gen.csproj":                 `<Project><ItemGroup><ProjectReference Include="..\Lib\Lib.csproj" /></ItemGroup></Project>`,
				"cs/Web/Web.csproj":                 `<Project><ItemGroup><ProjectReference Include="..\Gen\Gen.csproj"><OutputItemType>Analyzer</OutputItemType></ProjectReference></ItemGroup></Project>`,
				"cs/Web.Tests/Web.Tests.csproj":     `<Project><ItemGroup><ProjectReference Include="..\Web\Web.csproj" /></ItemGroup></Project>`,
				"cs/Plain.Tests/Plain.Tests.csproj": `<Project><ItemGroup><ProjectReference Include="..\Lib\Lib.csproj" /></ItemGroup></Project>`,
				"cs/Mapper/Mapper.csproj":           `<Project><ItemGroup><ProjectReference Include="..\Lib\Lib.csproj" /></ItemGroup></Project>`,
				"cs/Upd/Upd.csproj": `<Project><ItemGroup><ProjectReference Include="..\Mapper\Mapper.csproj" />` +
					`<ProjectReference Update="..\Mapper\Mapper.csproj" OutputItemType="Analyzer" /></ItemGroup></Project>`,
				"cs/Upd.Tests/Upd.Tests.csproj": `<Project><ItemGroup><ProjectReference Include="..\Upd\Upd.csproj" /></ItemGroup></Project>`,
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want: Scope{Projects: []Project{
				{Path: "App.Tests/App.Tests.csproj"}, circleScope().Projects[0], {Path: "Upd.Tests/Upd.Tests.csproj"}, {Path: "Web.Tests/Web.Tests.csproj"},
			}},
		},
		{
			name: "FixtureWithANameOfItsOwn_RunsItsProjectWhole",
			extra: map[string]string{
				"cs/Lib.Tests/MarkedTests.cs":       "namespace Lib.Tests; [IntegrationTest] class MarkedTests { [Fact] void M() { new Circle(); } }",
				"cs/Sized.Tests/Sized.Tests.csproj": "<Project />",
				"cs/Sized.Tests/SizedTests.cs":      "[TestFixture(1, TestName = \"small\")] class SizedTests { [Test] void M() { new Circle(); } }",
				"cs/Heir.Tests/Heir.Tests.csproj":   "<Project />",
				"cs/Heir.Tests/HeirTests.cs":        "[TestFixture(TestName = \"heir\")] abstract class NamedBase { [Test] void M() { new Circle(); } } class HeirTests : NamedBase { }",
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want: Scope{Projects: []Project{
				{Path: "Heir.Tests/Heir.Tests.csproj"},
				{Path: "Lib.Tests/Lib.Tests.csproj", Terms: []string{"FullyQualifiedName~Lib.Tests.CircleTests", "FullyQualifiedName~Lib.Tests.MarkedTests"}},
				{Path: "Sized.Tests/Sized.Tests.csproj"},
			}},
		},
		{
			name: "AssemblyInitializersOverTheChange_RunTheTestProjectsOverThemWhole",
			extra: map[string]string{
				"cs/Boot/Boot.csproj":             "<Project />",
				"cs/Boot/Start.cs":                "static class Start { [ModuleInitializer] internal static void Run() { new Circle(); } }",
				"cs/Boot.Tests/Boot.Tests.csproj": `<Project><ItemGroup><ProjectReference Include="..\Boot\Boot.csproj" /></ItemGroup></Project>`,
				"cs/Ms.Tests/Ms.Tests.csproj":     "<Project />",
				"cs/Ms.Tests/SetUp.cs":            "[TestClass] public class SetUp { [AssemblyInitialize] public static void Up(TestContext context) { new Circle(); } }",
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want: Scope{Projects: []Project{
				{Path: "Boot.Tests/Boot.Tests.csproj"}, circleScope().Projects[0], {Path: "Ms.Tests/Ms.Tests.csproj"},
			}},
		},
		{
			name: "TestFilesInUTF16_SelectTheirClasses",
			extra: map[string]string{
				"cs/Lib.Tests/CircleTests.cs": inUTF16("namespace Lib.Tests; class CircleTests { [Fact] void M() { new Circle(); } }", binary.LittleEndian),
				"cs/Lib.Tests/RoundTests.cs":  inUTF16("namespace Lib.Tests; class RoundTests { [Fact] void M() { new Circle(); } }", binary.BigEndian),
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want: Scope{Projects: []Project{{
				Path:  "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{"FullyQualifiedName~Lib.Tests.CircleTests", "FullyQualifiedName~Lib.Tests.RoundTests"},
			}}},
		},
		{
			name: "InertSeedDroppedBesideRealOne",
			seeds: []planparser.Seed{
				{Ref: "docs/readme.md", File: "docs/readme.md"},
				{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"},
			},
			want: circleScope(),
		},
		{
			name:  "TargetsThatSelectNothing_NamedByTheirFileOrTheirOwnSpelling",
			extra: map[string]string{"cs/Lib/Idle.cs": "namespace Lib; class Idle { }"},
			seeds: []planparser.Seed{
				{Ref: "Missing.Area", Names: []string{"Missing"}},
				{Ref: "cs/Lib/Idle.cs#Idle", File: "cs/Lib/Idle.cs", Names: []string{"Idle"}},
				{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"},
			},
			want: Scope{Projects: circleScope().Projects, Unselected: []string{"Missing.Area", "cs/Lib/Idle.cs"}},
		},
		{
			name:  "AllInertSeeds_EmptyScope",
			seeds: []planparser.Seed{{Ref: "docs/readme.md", File: "docs/readme.md"}},
			want:  Scope{},
		},
		{
			name: "BinAndObjAreNotScanned",
			extra: map[string]string{
				"cs/Lib.Tests/obj/Gen.cs":       "[TestFixture] class GenTests { [Test] void M() { new Circle(); } }",
				"cs/Lib.Tests/bin/Other.csproj": "<Project />",
			},
			seeds: []planparser.Seed{{Ref: "Circle", Names: []string{"Circle"}}},
			want:  circleScope(),
		},
		{
			name:  "NonInertJsonFile_Whole",
			seeds: []planparser.Seed{{Ref: "cs/appsettings.json", File: "cs/appsettings.json"}},
			want:  Scope{Whole: true, Fallback: "cs/appsettings.json is neither inert nor a .cs file"},
		},
		{
			name:  "DeletedCsFile_Whole",
			seeds: []planparser.Seed{{Ref: "cs/Lib/Gone.cs", File: "cs/Lib/Gone.cs"}},
			want:  Scope{Whole: true, Fallback: "cs/Lib/Gone.cs is absent from the working tree and names no type"},
		},
		{
			name: "DeletedCsFileWithNames_RunsTheOtherLanguageTestsOverIt",
			extra: map[string]string{
				"cs/Fs.Tests/Fs.Tests.fsproj": `<Project><ItemGroup><ProjectReference Include="..\Lib\Lib.csproj" /></ItemGroup></Project>`,
			},
			seeds: []planparser.Seed{{Ref: "cs/Lib/Gone.cs", File: "cs/Lib/Gone.cs", Names: []string{"Gone"}}},
			want:  Scope{Projects: []Project{{Path: "Fs.Tests/Fs.Tests.fsproj"}}},
		},
		{
			name:  "CsFileOutsideDir_Whole",
			seeds: []planparser.Seed{{Ref: "Outside.cs", File: "Outside.cs"}},
			want:  Scope{Whole: true, Fallback: "Outside.cs lies outside cs"},
		},
		{
			name:  "EmptySeed_Whole",
			seeds: []planparser.Seed{{Ref: "cs/Lib"}},
			want:  Scope{Whole: true, Fallback: "cs/Lib names neither a file nor a type"},
		},
		{
			name:  "UnreadableCsFile_Whole",
			extra: map[string]string{"cs/Lib/Locked.cs": "class Locked { }"},
			lock:  "cs/Lib/Locked.cs",
			seeds: []planparser.Seed{{Ref: "cs/Lib/Circle.cs", File: "cs/Lib/Circle.cs"}},
			want:  Scope{Whole: true, Fallback: "scan failed: open {worktree}/cs/Lib/Locked.cs: permission denied"},
		},
	}
	for _, tt := range tests {
		// A mode-0 file stays readable on Windows, so Windows generates no subtest for a lock row.
		if tt.lock != "" && runtime.GOOS == "windows" {
			continue
		}
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if tt.lock != "" && os.Geteuid() == 0 {
				t.Skip("a mode-0 file stays readable to root")
			}
			files := csTree()
			for rel, content := range tt.extra {
				files[rel] = content
			}
			worktree := plankit.Repo(t, files)
			if tt.lock != "" {
				if err := os.Chmod(filepath.Join(worktree, filepath.FromSlash(tt.lock)), 0); err != nil {
					t.Fatalf("Chmod(%s) failed: %v", tt.lock, err)
				}
			}
			tt.want.Fallback = strings.ReplaceAll(tt.want.Fallback, "{worktree}", filepath.ToSlash(worktree))

			got, err := DeriveCards(context.Background(), worktree, treeDir, tt.seeds, isMarkdown)
			if err != nil {
				t.Fatalf("DeriveCards() error = %v; want nil", err)
			}
			got.Fallback = filepath.ToSlash(got.Fallback)
			if diff := cmp.Diff(tt.want, got, cmpopts.IgnoreUnexported(Scope{}, Project{})); diff != "" {
				t.Errorf("DeriveCards() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
