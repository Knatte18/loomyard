// filter_test.go covers which selected classes a test filter expression may select, read from their C# source.

package dotnetimpact

import (
	"slices"
	"sort"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// filterCorpus is one test project whose classes show names, categories and openness in each form the filter reads.
var filterCorpus = map[string]string{
	"Tests/Plain.cs":    "namespace Ns; [TestFixture] class Plain { [Test] void Area() { } }",
	"Tests/Slow.cs":     `namespace Ns; [TestFixture, Category("Slow")] class Slow { [Test] void Run() { } }`,
	"Tests/Ms.cs":       `namespace Ns.Ms; [TestClass] class Ms { [TestMethod, TestCategory("Nightly")] void Check() { } }`,
	"Tests/Xu.cs":       `namespace Ns; class Xu { [Fact] [Trait("Category", "Slow")] void Go() { } }`,
	"Tests/Constant.cs": "namespace Ns; [TestFixture, Category(Cats.Slow)] class Constant { [Test] void M() { } }",
	"Tests/Sourced.cs":  "namespace Ns; class Sourced { [TestCaseSource(nameof(Data))] void M(int x) { } }",
	"Tests/Inherit.cs":  `namespace Ns; [Category("Slow")] abstract class SlowBase { [Test] void Base() { } } class Derived : SlowBase { }`,
	"Tests/Remote.cs":   "namespace Ns; [TestFixture] class Remote : External.Fixture { }",
	"Tests/Cases.cs":    "namespace Ns; class Cases { [TestCase(1)] void Sum(int x) { } }",
	"Tests/Fx.cs":       "namespace Ns; [TestFixture(1)] class Fx { [Test] void M() { } }",
}

func TestProject_TermsUnderFilter(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	every := []string{"Plain", "Slow", "Ms.Ms", "Xu", "Constant", "Sourced", "Derived", "Remote", "Cases", "Fx"}
	slow := []string{"Slow", "Xu", "Constant", "Sourced", "Derived", "Remote"}
	tests := []struct {
		name string
		// extra are files added to the corpus for this row alone.
		extra  map[string]string
		filter string
		// want are the classes kept, by their name under the namespace Ns.
		want []string
	}{
		{
			name:   "CategoryNotEqual_DropsClassesWhoseTestsCarryIt",
			filter: "Category!=Slow",
			want:   []string{"Plain", "Ms.Ms", "Constant", "Sourced", "Remote", "Cases", "Fx"},
		},
		{
			name:   "TestCategoryEqual_ReadsMSTestCategories",
			filter: "TestCategory=Nightly",
			want:   []string{"Ms.Ms", "Constant", "Sourced", "Remote"},
		},
		{
			name:   "CategoryEqual_ReadsNUnitXunitAndInheritedCategories",
			filter: "category=slow",
			want:   slow,
		},
		{
			name:   "CategoryEqual_ReadsNUnitCategoryProperty",
			extra:  map[string]string{"Tests/Prop.cs": `namespace Ns; class Prop { [Test, Property("Category", "Slow")] void M() { } }`},
			filter: "Category=Slow",
			want:   append(slices.Clone(slow), "Prop"),
		},
		{
			name: "CategoryEqual_JoinsThePartsOfAPartialClass",
			extra: map[string]string{
				"Tests/SplitA.cs": `namespace Ns; [Category("Slow")] partial class Split { }`,
				"Tests/SplitB.cs": "namespace Ns; partial class Split { [Test] void M() { } }",
			},
			filter: "Category=Slow",
			want:   append(slices.Clone(slow), "Split"),
		},
		{
			name:   "CategoryNotEqual_KeepsAClassApartFromAGenericOfItsName",
			extra:  map[string]string{"Tests/Gen.cs": `namespace Ns; [Category("A")] class Gen<T> { } class Gen { [Test] void M() { } }`},
			filter: "Category!=A",
			want:   append(slices.Clone(every), "Gen"),
		},
		{
			name:   "CategoryNotEqual_ReadsEveryConditionalBranchAsUnknown",
			extra:  map[string]string{"Tests/Cond.cs": "namespace Ns; class Cond {\n#if X\n[Category(\"A\")]\n#else\n[Category(\"B\")]\n#endif\n[Test] void M() { } }"},
			filter: "Category!=A",
			want:   append(slices.Clone(every), "Cond"),
		},
		{
			name:   "FullyQualifiedNameContains_KeepsNamesTheRunnerExtends",
			filter: "FullyQualifiedName~Ns.Ms",
			want:   []string{"Ms.Ms", "Sourced", "Remote", "Cases", "Fx"},
		},
		{
			name:   "FullyQualifiedNameEqual_MatchesAFixtureWithArgumentsByStart",
			filter: `FullyQualifiedName=Ns.Fx\(1\).M`,
			want:   []string{"Fx"},
		},
		{
			name:   "NameEqual_KeepsATestAnAttributeNames",
			extra:  map[string]string{"Tests/Named.cs": `namespace Ns; class Named { [TestCase(1, TestName = "Nice")] void Sum(int x) { } }`},
			filter: "Name=Nice",
			want:   []string{"Named", "Sourced", "Remote"},
		},
		{
			name:   "NameEqual_KeepsATestWhoseAttributeIsNoFrameworksOwn",
			extra:  map[string]string{"Tests/Ui.cs": `namespace Ns; class Ui { [UITestMethod("Nice")] void M() { } }`},
			filter: "Name=Nice",
			want:   []string{"Ui", "Sourced", "Remote"},
		},
		{
			name:   "CategoryEqual_KeepsATestWhoseAttributeIsNoFrameworksOwn",
			extra:  map[string]string{"Tests/Ui.cs": "namespace Ns; class Ui { [UITestMethod] void M() { } }"},
			filter: "Category=Slow",
			want:   append(slices.Clone(slow), "Ui"),
		},
		{
			name:   "NameEqual_KeepsAClassWhoseBaseIsOutsideTheScan",
			extra:  map[string]string{"Tests/Own.cs": "namespace Ns; class Own : External.Base { [Test] void M() { } }"},
			filter: "Name=Inherited",
			want:   []string{"Own", "Sourced", "Remote"},
		},
		{
			name:   "NameEqual_KeepsAClassShowingNoTestAndADataSourcedTest",
			filter: "Name=Area",
			want:   []string{"Plain", "Sourced", "Remote"},
		},
		{
			name:   "FullyQualifiedNameEqual_MatchesParameterizedTestsByStart",
			filter: `FullyQualifiedName=Ns.Cases.Sum\(1\)`,
			want:   []string{"Cases"},
		},
		{
			name:   "AndBindsTighterThanOr",
			filter: "Name=Run|Name=Area&Category=Slow",
			want:   []string{"Slow", "Sourced", "Remote"},
		},
		{
			name:   "Parentheses_Group",
			filter: "(Name=Run|Name=Area)&Category!=Slow",
			want:   []string{"Plain", "Sourced", "Remote"},
		},
		{
			name:   "BareValue_IsFullyQualifiedNameContains",
			filter: "Plain",
			want:   []string{"Plain", "Sourced", "Remote", "Cases", "Fx"},
		},
		{
			name:   "UnreadProperty_KeepsEvery",
			filter: "Priority=1",
			want:   every,
		},
		{
			name:   "Unparsable_KeepsEvery",
			filter: "(Category=Slow",
			want:   every,
		},
		{
			name:   "CustomCategoryAttributeType_KeepsEvery",
			extra:  map[string]string{"Tests/Custom.cs": "namespace Ns; class IntegrationAttribute : CategoryAttribute { }"},
			filter: "Category!=Slow",
			want:   every,
		},
		{
			name:   "TraitAttributeInterface_KeepsEvery",
			extra:  map[string]string{"Tests/Trait.cs": "namespace Ns; class SlowAttribute : Attribute, ITraitAttribute { }"},
			filter: "Category!=Slow",
			want:   every,
		},
		{
			name:   "AssemblyCategory_KeepsEvery",
			extra:  map[string]string{"Tests/AssemblyInfo.cs": `[assembly: Category("Slow")]`},
			filter: "Category!=Slow",
			want:   every,
		},
		{
			name:   "AssemblyCategoryProperty_KeepsEvery",
			extra:  map[string]string{"Tests/AssemblyInfo.cs": `[assembly: Property("Category", "Slow")]`},
			filter: "Category=Slow",
			want:   every,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			s := seed{Files: map[string]bool{}}
			var sources []sourceFile
			for rel, content := range filterCorpus {
				sources = append(sources, parseSource(rel, []byte(content)))
				s.Files[rel] = true
			}
			for rel, content := range tt.extra {
				sources = append(sources, parseSource(rel, []byte(content)))
				s.Files[rel] = true
			}
			scope := narrow(sources, emptyProjects("Tests/Tests.csproj"), nil, seeds{"every file": s})
			if len(scope.Projects) != 1 {
				t.Fatalf("narrow() = %+v; want one project", scope)
			}
			var want []string
			for _, name := range tt.want {
				want = append(want, "FullyQualifiedName~Ns."+name)
			}
			sort.Strings(want)
			if got := scope.Projects[0].TermsUnderFilter(tt.filter); !slices.Equal(got, want) {
				t.Errorf("TermsUnderFilter(%q) = %q; want %q", tt.filter, got, want)
			}
		})
	}
}
