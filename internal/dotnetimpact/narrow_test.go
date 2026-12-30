// narrow_test.go covers the type-name closure, test class selection, project grouping and filter terms of narrow.

package dotnetimpact

import (
	"sort"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// baseCorpus is a production library with two types, and a test project of three fixtures.
// One fixture names Circle, one names Shape, and one names neither.
var baseCorpus = map[string]string{
	"Lib/Circle.cs":            "namespace Lib; class Circle { }",
	"Lib/Shape.cs":             "namespace Lib; class Shape { Circle c; }",
	"Lib/Unused.cs":            "namespace Lib; class Unused { }",
	"Lib.Tests/CircleTests.cs": "[TestFixture] class CircleTests { [Test] void M() { new Circle(); } }",
	"Lib.Tests/ShapeTests.cs":  "namespace Lib.Tests; [TestFixture] class ShapeTests { [Test] void M() { new Shape(); } }",
	"Lib.Tests/OtherTests.cs":  "[TestFixture] class OtherTests { [Test] void M() { } }",
}

var baseProjects = []string{"Lib/Lib.csproj", "Lib.Tests/Lib.Tests.csproj"}

func TestNarrow(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	circleProject := Scope{Projects: []Project{{
		Path:  "Lib.Tests/Lib.Tests.csproj",
		Terms: []string{"FullyQualifiedName~CircleTests", "FullyQualifiedName~Lib.Tests.ShapeTests"},
	}}}
	tests := []struct {
		name     string
		extra    map[string]string
		projects []string
		files    []string
		types    []string
		want     Scope
	}{
		{
			name:  "ChangedProductionType_SelectsTransitiveNamers",
			files: []string{"Lib/Circle.cs"},
			want:  circleProject,
		},
		{
			name:  "SeededTypeWithoutFile_SelectsSameClasses",
			types: []string{"Circle"},
			want:  circleProject,
		},
		{
			name:  "ChangedTestFile_SelectedWithoutNamingChangedType",
			files: []string{"Lib.Tests/OtherTests.cs"},
			want:  Scope{Projects: []Project{{Path: "Lib.Tests/Lib.Tests.csproj", Terms: []string{"FullyQualifiedName~OtherTests"}}}},
		},
		{
			name: "AbstractBase_SelectsDerivedFixtureWithItsOwnTerm",
			extra: map[string]string{
				"Lib.Tests/BaseTests.cs":    "abstract class BaseTests { [Test] void M() { new Circle(); } }",
				"Lib.Tests/DerivedTests.cs": "namespace Derived; class DerivedTests : Common.BaseTests<int> { }",
			},
			files: []string{"Lib/Circle.cs"},
			want: Scope{Projects: []Project{{
				Path: "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{
					"FullyQualifiedName~CircleTests",
					"FullyQualifiedName~Derived.DerivedTests",
					"FullyQualifiedName~Lib.Tests.ShapeTests",
				},
			}}},
		},
		{
			name: "RecordClasses_SelectedAsClassesAre",
			extra: map[string]string{
				"Lib.Tests/PriceTests.cs":   "public record PriceTests { [Fact] public void M() { new Unused(); } }",
				"Lib.Tests/RecordBase.cs":   "public abstract record RecordBase(int Size) { [Fact] public void M() { new Unused(); } }",
				"Lib.Tests/DerivedTests.cs": "public record class DerivedTests() : RecordBase(1);",
			},
			files: []string{"Lib/Unused.cs"},
			want: Scope{Projects: []Project{{
				Path:  "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{"FullyQualifiedName~DerivedTests", "FullyQualifiedName~PriceTests"},
			}}},
		},
		{
			name: "NestedTestClass_JoinsOuterWithPlus",
			extra: map[string]string{
				"Lib.Tests/NestedTests.cs": "namespace N; class Outer { class Middle { [TestFixture] class Inner { [Test] void M() { new Unused(); } } } }",
			},
			files: []string{"Lib/Unused.cs"},
			want:  Scope{Projects: []Project{{Path: "Lib.Tests/Lib.Tests.csproj", Terms: []string{"FullyQualifiedName~N.Outer+Middle+Inner"}}}},
		},
		{
			name: "ExtensionMethod_SelectsCallersThatNeverNameItsClass",
			extra: map[string]string{
				"Lib/SlugExtensions.cs":  "namespace Lib; static class SlugExtensions { public static string Slugify<T>([NotNull] this T s) where T : new() => s.ToString(); }",
				"Lib/Title.cs":           "namespace Lib; class Title { string Slug() => Text().Slugify(); }",
				"Lib.Tests/CallTests.cs": "[TestFixture] class CallTests { [Test] void M() { Check(\"a\".Slugify()); } }",
				"Lib.Tests/ViaTests.cs":  "[TestFixture] class ViaTests { [Test] void M() { new Title(); } }",
			},
			files: []string{"Lib/SlugExtensions.cs"},
			want: Scope{Projects: []Project{{
				Path:  "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{"FullyQualifiedName~CallTests", "FullyQualifiedName~ViaTests"},
			}}},
		},
		{
			name: "AttributeClass_SelectsTestsUnderItsShortAndFullName",
			extra: map[string]string{
				"Lib/RetryAttribute.cs":   "namespace Lib; class RetryAttribute : Attribute { }",
				"Lib.Tests/ShortTests.cs": "[TestFixture] class ShortTests { [Test, Retry(3)] void M() { } }",
				"Lib.Tests/FullTests.cs":  "[TestFixture] class FullTests { [Test, RetryAttribute(3)] void M() { } }",
			},
			files: []string{"Lib/RetryAttribute.cs"},
			want: Scope{Projects: []Project{{
				Path:  "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{"FullyQualifiedName~FullTests", "FullyQualifiedName~ShortTests"},
			}}},
		},
		{
			name: "ExtensionBlock_SelectsUsersOfItsMethodsAndProperties",
			extra: map[string]string{
				"Lib/SlugExtensions.cs": "namespace Lib; static class SlugExtensions { extension<T>(T s) where T : new() { " +
					"public (int, int) Bounds() { return (0, 1); } public bool IsSlug => true; public int Words { get { return 1; } } } }",
				"Lib.Tests/BoundsTests.cs": "[TestFixture] class BoundsTests { [Test] void M() { Check(\"a\".Bounds()); } }",
				"Lib.Tests/IsSlugTests.cs": "[TestFixture] class IsSlugTests { [Test] void M() { Check(\"a\".IsSlug); } }",
				"Lib.Tests/WordsTests.cs":  "[TestFixture] class WordsTests { [Test] void M() { Check(\"a\".Words); } }",
			},
			types: []string{"SlugExtensions"},
			want: Scope{Projects: []Project{{
				Path:  "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{"FullyQualifiedName~BoundsTests", "FullyQualifiedName~IsSlugTests", "FullyQualifiedName~WordsTests"},
			}}},
		},
		{
			name: "GlobalUsingStatic_SelectsEveryClassOfItsProjectAlone",
			extra: map[string]string{
				"A.Tests/GlobalUsings.cs": "global using Lib;\nglobal using static Lib.Unused;",
				"A.Tests/SquareTests.cs":  "class SquareTests { [Fact] void M() { Square(2); } }",
			},
			projects: []string{"A.Tests/A.csproj", "Lib/Lib.csproj", "Lib.Tests/Lib.Tests.csproj"},
			files:    []string{"Lib/Unused.cs"},
			want:     Scope{Projects: []Project{{Path: "A.Tests/A.csproj", Terms: []string{"FullyQualifiedName~SquareTests"}}}},
		},
		{
			name: "GlobalUsingAlias_SelectsEveryClassOfItsProjectAlone",
			extra: map[string]string{
				"A.Tests/GlobalUsings.cs": "global using Amount = Lib.Unused;",
				"A.Tests/AmountTests.cs":  "class AmountTests { [Fact] void M() { new Amount(); } }",
			},
			projects: []string{"A.Tests/A.csproj", "Lib/Lib.csproj", "Lib.Tests/Lib.Tests.csproj"},
			files:    []string{"Lib/Unused.cs"},
			want:     Scope{Projects: []Project{{Path: "A.Tests/A.csproj", Terms: []string{"FullyQualifiedName~AmountTests"}}}},
		},
		{
			name: "Delegate_PassesTheTypesItNamesOn",
			extra: map[string]string{
				"Lib/Rule.cs":            "namespace Lib; public delegate (Unused, T) Rule<T>(int quantity) where T : class;",
				"Lib/Shop.cs":            "namespace Lib; class Shop(Rule<int> rule) { Action a = delegate { }; }",
				"Lib.Tests/ShopTests.cs": "class ShopTests { [Fact] void M() { new Shop(q => default); } }",
			},
			files: []string{"Lib/Unused.cs"},
			want:  Scope{Projects: []Project{{Path: "Lib.Tests/Lib.Tests.csproj", Terms: []string{"FullyQualifiedName~ShopTests"}}}},
		},
		{
			name: "TopLevelStatements_DeclareProgram",
			extra: map[string]string{
				"Lib/Program.cs":        "\uFEFFusing Lib;\nusing var host = Build(args);\nhost.Add<Unused>();",
				"Lib.Tests/ApiTests.cs": "class ApiTests(WebApplicationFactory<Program> factory) { [Fact] void M() { factory.CreateClient(); } }",
			},
			files: []string{"Lib/Unused.cs"},
			want:  Scope{Projects: []Project{{Path: "Lib.Tests/Lib.Tests.csproj", Terms: []string{"FullyQualifiedName~ApiTests"}}}},
		},
		{
			name: "RequestHandler_SelectsTheTestsThatSendItsRequest",
			extra: map[string]string{
				"Lib/GetPrice.cs":              "namespace Lib; public record GetPrice(int Id) : IRequest<int>;",
				"Lib/GetPriceHandler.cs":       "namespace Lib; class GetPriceHandler(Unused rates) : Handler(new Options { Seed = true }), MediatR.IRequestHandler<GetPrice, int> { }",
				"Lib.Tests/PriceTests.cs":      "class PriceTests { [Fact] void M() { sender.Send(new GetPrice(1)); } }",
				"Lib.Tests/DbFixture.cs":       "class DbFixture { }",
				"Lib.Tests/RateTests.cs":       "class RateTests : IClassFixture<DbFixture> { [Fact] void M() { new Unused(); } }",
				"Lib.Tests/OtherTablesTest.cs": "class OtherTablesTest : IClassFixture<DbFixture> { [Fact] void M() { } }",
			},
			files: []string{"Lib/Unused.cs"},
			want: Scope{Projects: []Project{{
				Path:  "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{"FullyQualifiedName~PriceTests", "FullyQualifiedName~RateTests"},
			}}},
		},
		{
			name: "CollectionFixture_SelectsTheTestsOfItsCollections",
			extra: map[string]string{
				"Lib.Tests/DbFixture.cs":       "class DbFixture { Unused rows; }",
				"Lib.Tests/DbCollection.cs":    "[CollectionDefinition(\"Db\", DisableParallelization = true)] class DbCollection : ICollectionFixture<DbFixture> { }",
				"Lib.Tests/CacheCollection.cs": "[CollectionDefinition(nameof(CacheCollection))] class CacheCollection : ICollectionFixture<DbFixture> { }",
				"Lib.Tests/RowTests.cs":        "[Collection(\"Db\")] class RowTests { [Fact] void M() { } }",
				"Lib.Tests/CacheTests.cs":      "[Collection(\"CacheCollection\")] class CacheTests { [Fact] void M() { } }",
				"Lib.Tests/ConstantTests.cs":   "[Collection(Names.Db)] class ConstantTests { [Fact] void M() { } }",
				"Lib.Tests/QueueTests.cs":      "[Collection(\"Queue\")] class QueueTests { [Fact] void M() { } }",
			},
			files: []string{"Lib/Unused.cs"},
			want: Scope{Projects: []Project{{
				Path:  "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{"FullyQualifiedName~CacheTests", "FullyQualifiedName~ConstantTests", "FullyQualifiedName~RowTests"},
			}}},
		},
		{
			name: "CollectionNamedByAConstant_SelectsTheTestsOfEveryCollection",
			extra: map[string]string{
				"Lib.Tests/DbCollection.cs": "[CollectionDefinition(Names.Db)] class DbCollection : ICollectionFixture<Unused> { }",
				"Lib.Tests/RowTests.cs":     "[Collection(\"Db\")] class RowTests { [Fact] void M() { } }",
			},
			files: []string{"Lib/Unused.cs"},
			want:  Scope{Projects: []Project{{Path: "Lib.Tests/Lib.Tests.csproj", Terms: []string{"FullyQualifiedName~RowTests"}}}},
		},
		{
			name: "SetUpFixture_SelectsTheClassesOfItsNamespace",
			extra: map[string]string{
				"Lib.Tests/Base.cs":  "namespace Shop.Infra; [SetUpFixture] public abstract class InfraSetUp { [OneTimeSetUp] public void Up() => Unused.Run(); }",
				"Lib.Tests/SetUp.cs": "namespace Shop.Db; public class SetUp : InfraSetUp { }",
				"Lib.Tests/Db.cs": "namespace Shop.Db { class RowTests { [Test] void M() { } } }\n" +
					"namespace Shop.Infra { class InfraTests { [Test] void M() { } } }\n" +
					"namespace Shop.Db.Sql { class QueryTests { [Test] void M() { } } }\nnamespace Shop.DbLess { class CartTests { [Test] void M() { } } }",
			},
			files: []string{"Lib/Unused.cs"},
			want: Scope{Projects: []Project{{
				Path:  "Lib.Tests/Lib.Tests.csproj",
				Terms: []string{"FullyQualifiedName~Shop.Db.RowTests", "FullyQualifiedName~Shop.Db.Sql.QueryTests"},
			}}},
		},
		{
			name: "SetUpFixtureWithoutNamespace_SelectsTheClassesOfItsProject",
			extra: map[string]string{
				"A.Tests/SetUp.cs":  "[SetUpFixture] class SetUp { [OneTimeSetUp] void Up() => Unused.Run(); }",
				"A.Tests/ATests.cs": "namespace A; class ATests { [Test] void M() { } }",
			},
			projects: []string{"A.Tests/A.csproj", "Lib/Lib.csproj", "Lib.Tests/Lib.Tests.csproj"},
			files:    []string{"Lib/Unused.cs"},
			want:     Scope{Projects: []Project{{Path: "A.Tests/A.csproj", Terms: []string{"FullyQualifiedName~A.ATests"}}}},
		},
		{
			name: "TwoTestProjects_EachGetsItsOwn",
			extra: map[string]string{
				"A.Tests/ATests.cs": "[TestFixture] class ATests { [Test] void M() { new Circle(); } }",
				"B.Tests/BTests.cs": "[TestFixture] class BTests { [Test] void M() { new Circle(); } }",
			},
			projects: []string{"B.Tests/B.csproj", "A.Tests/A.csproj", "Lib/Lib.csproj", "Lib.Tests/Lib.Tests.csproj"},
			files:    []string{"Lib/Circle.cs"},
			want: Scope{Projects: []Project{
				{Path: "A.Tests/A.csproj", Terms: []string{"FullyQualifiedName~ATests"}},
				{Path: "B.Tests/B.csproj", Terms: []string{"FullyQualifiedName~BTests"}},
				circleProject.Projects[0],
			}},
		},
		{
			name: "ConditionalBranchesOfDifferentDepth_RunTheProjectWhole",
			extra: map[string]string{
				"A.Tests/ATests.cs": "namespace N;\n#if X\nclass Outer {\n#endif\nclass ATests { [Fact] void M() { new Unused(); } }\n#if X\n}\n#endif",
			},
			projects: []string{"A.Tests/A.csproj", "Lib/Lib.csproj", "Lib.Tests/Lib.Tests.csproj"},
			files:    []string{"Lib/Unused.cs"},
			want:     Scope{Projects: []Project{{Path: "A.Tests/A.csproj"}}},
		},
		{
			name: "NamespacePickedByOneConditionalGroup_RunsTheProjectOfAnotherWhole",
			extra: map[string]string{
				"A.Tests/ATests.cs": "#if NUNIT\nnamespace Shop.NUnit;\n#else\nnamespace Shop.Xunit;\n#endif\n" +
					"#if NET8_0_OR_GREATER\nclass ATests { [Fact] void M() { new Unused(); } }\n#endif",
			},
			projects: []string{"A.Tests/A.csproj", "Lib/Lib.csproj", "Lib.Tests/Lib.Tests.csproj"},
			files:    []string{"Lib/Unused.cs"},
			want:     Scope{Projects: []Project{{Path: "A.Tests/A.csproj"}}},
		},
		{
			name: "NamespaceSplitByAConditionalGroup_RunsTheProjectOfAnotherWhole",
			extra: map[string]string{
				"A.Tests/ATests.cs": "namespace Shop\n#if NUNIT\n.NUnit;\n#else\n.Xunit;\n#endif\n" +
					"#if NET8_0_OR_GREATER\nclass ATests { [Fact] void M() { new Unused(); } }\n#endif",
			},
			projects: []string{"A.Tests/A.csproj", "Lib/Lib.csproj", "Lib.Tests/Lib.Tests.csproj"},
			files:    []string{"Lib/Unused.cs"},
			want:     Scope{Projects: []Project{{Path: "A.Tests/A.csproj"}}},
		},
		{
			name: "SetUpFixtureOverAnUnsettledFile_RunsItsProjectWhole",
			extra: map[string]string{
				"A.Tests/SetUp.cs": "[SetUpFixture] class SetUp { [OneTimeSetUp] void Up() => Unused.Run(); }",
				"A.Tests/ATests.cs": "#if NUNIT\nnamespace Shop.NUnit;\n#else\nnamespace Shop.Xunit;\n#endif\n" +
					"#if NET8_0_OR_GREATER\nclass ATests { [Test] void M() { } }\n#endif",
			},
			projects: []string{"A.Tests/A.csproj", "Lib/Lib.csproj", "Lib.Tests/Lib.Tests.csproj"},
			files:    []string{"Lib/Unused.cs"},
			want:     Scope{Projects: []Project{{Path: "A.Tests/A.csproj"}}},
		},
		{
			name:  "SeedFileWithoutProject_Whole",
			files: []string{"Loose/Thing.cs"},
			want:  Scope{Whole: true, Fallback: "no .csproj holds Loose/Thing.cs"},
		},
		{
			name: "SelectedClassWithoutProject_Whole",
			extra: map[string]string{
				"Orphan/OrphanTests.cs": "[TestFixture] class OrphanTests { [Test] void M() { new Circle(); } }",
			},
			files: []string{"Lib/Circle.cs"},
			want:  Scope{Whole: true, Fallback: "no .csproj holds Orphan/OrphanTests.cs"},
		},
		{
			name:     "NearestDirectoryWithTwoProjects_Whole",
			projects: []string{"Lib/Lib.csproj", "Lib.Tests/A.csproj", "Lib.Tests/B.csproj"},
			files:    []string{"Lib/Circle.cs"},
			want:     Scope{Whole: true, Fallback: "Lib.Tests holds more than one .csproj"},
		},
		{
			name:  "SeedSelectingNothing_NoTestClass",
			files: []string{"Lib/Unused.cs"},
			want:  Scope{NoTestClass: true, Unselected: []string{"Lib/Unused.cs"}},
		},
		{
			name:  "ChangesThatSelectNothingBesideOneThatDoes_NamedAsUnselected",
			extra: map[string]string{"Lib.Tests/IdleBase.cs": "abstract class IdleBase { [Test] void M() { } }"},
			files: []string{"Lib/Circle.cs", "Lib/Unused.cs", "Lib.Tests/IdleBase.cs"},
			want:  Scope{Projects: circleProject.Projects, Unselected: []string{"Lib.Tests/IdleBase.cs", "Lib/Unused.cs"}},
		},
		{
			name: "EmptySeed_EmptyScope",
			want: Scope{},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			files := map[string]string{}
			for rel, content := range baseCorpus {
				files[rel] = content
			}
			for rel, content := range tt.extra {
				files[rel] = content
			}
			var sources []sourceFile
			for rel, content := range files {
				sources = append(sources, parseSource(rel, []byte(content)))
			}
			sort.Slice(sources, func(i, j int) bool { return sources[i].Rel < sources[j].Rel })
			projects := tt.projects
			if projects == nil {
				projects = baseProjects
			}
			changes := seeds{}
			for _, file := range tt.files {
				changes.at(file).Files[file] = true
			}
			for _, name := range tt.types {
				changes.at(name).Types[name] = true
			}
			if diff := cmp.Diff(tt.want, narrow(sources, emptyProjects(projects...), nil, changes), cmpopts.IgnoreUnexported(Scope{}, Project{})); diff != "" {
				t.Errorf("narrow() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}
