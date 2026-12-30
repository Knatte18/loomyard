// changedtests_test.go covers which head test methods count as added or changed against base.

package dotnetimpact

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestChangedTests(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const unchanged = "namespace N; class T { [Test] void Same() { Run(); } }"
	tests := []struct {
		name string
		base map[string]string
		head map[string]string
		want []ChangedTest
	}{
		{
			name: "NewTestMethod_Returned",
			base: map[string]string{"T.cs": "namespace N; class T { }"},
			head: map[string]string{"T.cs": "namespace N; class T { [Test] void Added() { } }"},
			want: []ChangedTest{{File: "T.cs", Class: "N.T", Method: "Added"}},
		},
		{
			name: "NewFile_Returned",
			head: map[string]string{"T.cs": "namespace N; class T { [Test] void Added() { } }"},
			want: []ChangedTest{{File: "T.cs", Class: "N.T", Method: "Added"}},
		},
		{
			name: "ChangedBody_Returned",
			base: map[string]string{"T.cs": "namespace N; class T { [Test] void M() { A(); } [Test] void Same() { } }"},
			head: map[string]string{"T.cs": "namespace N; class T { [Test] void M() { B(); } [Test] void Same() { } }"},
			want: []ChangedTest{{File: "T.cs", Class: "N.T", Method: "M"}},
		},
		{
			name: "ChangedStringLiteral_Returned",
			base: map[string]string{"T.cs": "namespace N; class T { [Test] void M() { Check(\"a\"); } }"},
			head: map[string]string{"T.cs": "namespace N; class T { [Test] void M() { Check(\"b\"); } }"},
			want: []ChangedTest{{File: "T.cs", Class: "N.T", Method: "M"}},
		},
		{
			name: "UnchangedTest_NotReturned",
			base: map[string]string{"T.cs": unchanged},
			head: map[string]string{"T.cs": unchanged},
		},
		{
			name: "MovedUnchangedToAnotherFile_NotReturned",
			base: map[string]string{"Old.cs": unchanged},
			head: map[string]string{"New.cs": unchanged},
		},
		{
			name: "TestOnlyInBase_NotReturned",
			base: map[string]string{"T.cs": unchanged},
			head: map[string]string{"T.cs": "namespace N; class T { }"},
		},
		{
			name: "Overload_ComparedWithEverySameNamedBaseMethod",
			base: map[string]string{"T.cs": "class T { [Test] void M() { } }"},
			head: map[string]string{"T.cs": "class T { [Test] void M() { } [Test] void M(int x) { } }"},
			want: []ChangedTest{{File: "T.cs", Class: "T", Method: "M"}},
		},
		{
			name: "SameTextInAnotherClass_Returned",
			base: map[string]string{"A.cs": "class A { [Test] void M() { } }"},
			head: map[string]string{"B.cs": "class B { [Test] void M() { } }"},
			want: []ChangedTest{{File: "B.cs", Class: "B", Method: "M"}},
		},
		{
			name: "AbstractClass_ReturnedWithAbstract",
			head: map[string]string{"B.cs": "namespace N; abstract class Base { [Test] void M() { } }"},
			want: []ChangedTest{{File: "B.cs", Class: "N.Base", Method: "M", Abstract: true}},
		},
		{
			name: "NestedClass_JoinedWithPlus",
			head: map[string]string{"T.cs": "namespace N; class Outer { class Inner { [Test] void M() { } } }"},
			want: []ChangedTest{{File: "T.cs", Class: "N.Outer+Inner", Method: "M"}},
		},
		{
			name: "FileScopedDottedNamespace",
			head: map[string]string{"T.cs": "namespace A.B;\nclass T { [Fact] void M() { } }"},
			want: []ChangedTest{{File: "T.cs", Class: "A.B.T", Method: "M"}},
		},
		{
			name: "AttributeOfAnotherLibraryOrTheProject_Returned",
			base: map[string]string{"SmokeAttribute.cs": "class SmokeAttribute : Xunit.FactAttribute { }"},
			head: map[string]string{
				"SmokeAttribute.cs": "class SmokeAttribute : Xunit.FactAttribute { }",
				"T.cs":              "class T { [SkippableFact] void Reads() { } [Smoke] void Starts() { } [Obsolete] void Helper() { } }",
			},
			want: []ChangedTest{
				{File: "T.cs", Class: "T", Method: "Reads", Renamed: true, Others: []string{"Starts"}},
				{File: "T.cs", Class: "T", Method: "Starts", Renamed: true, Others: []string{"Reads"}},
			},
		},
		{
			name: "RowAddedToANamedDataMember_ChangesTheTestsThatNameItAlone",
			base: map[string]string{
				"T.cs": "partial class T : Base { [TestCaseSource(nameof(Rows))] void ByName(int x) { } [Theory, MemberData(\"Own\")] void ByText(int x) { } " +
					"[Theory] [MemberData(nameof(Shared.All), MemberType = typeof(Shared))] void ByType(int x) { } [Theory] [ClassData(typeof(Table))] void ByClass(int x) { } " +
					"[DynamicData(nameof(Inherited))] [TestMethod] void ByBase(int x) { } [TestCaseSource(nameof(Same))] void Kept(int x) { } " +
					"static int[] Own => Values(); static int[] Values() => new[] { 1 }; }",
				"Rows.cs":   "partial class T { public static (int, int)[] Rows = { (1, 1) }; static int[] Same => new[] { 1 }; }",
				"Shared.cs": "class Shared { public static IEnumerable<object[]> All() { yield return 1; } } class Table { int[] rows = { 1 }; } class Base { static int[] Inherited => new[] { 1 }; }",
			},
			head: map[string]string{
				"T.cs": "partial class T : Base { [TestCaseSource(nameof(Rows))] void ByName(int x) { } [Theory, MemberData(\"Own\")] void ByText(int x) { } " +
					"[Theory] [MemberData(nameof(Shared.All), MemberType = typeof(Shared))] void ByType(int x) { } [Theory] [ClassData(typeof(Table))] void ByClass(int x) { } " +
					"[DynamicData(nameof(Inherited))] [TestMethod] void ByBase(int x) { } [TestCaseSource(nameof(Same))] void Kept(int x) { } " +
					"static int[] Own => Values(); static int[] Values() => new[] { 1, 2 }; }",
				"Rows.cs":   "partial class T { public static (int, int)[] Rows = { (1, 1), (2, 2) }; static int[] Same => new[] { 1 }; }",
				"Shared.cs": "class Shared { public static IEnumerable<object[]> All() { yield return 1; yield return 2; } } class Table { int[] rows = { 1, 2 }; } class Base { static int[] Inherited => new[] { 1, 2 }; }",
			},
			want: []ChangedTest{
				// The data of the first two tests is a member of their own class, so its other parts and its base count.
				{File: "T.cs", Class: "T", Method: "ByName", Renamed: true, Others: []string{"ByText", "ByType", "ByClass", "ByBase", "Kept"}, DataFiles: []string{"Rows.cs", "T.cs", "Shared.cs"}},
				{File: "T.cs", Class: "T", Method: "ByText", DataFiles: []string{"Rows.cs", "T.cs", "Shared.cs"}}, {File: "T.cs", Class: "T", Method: "ByType", DataFiles: []string{"Shared.cs"}},
				{File: "T.cs", Class: "T", Method: "ByClass", DataFiles: []string{"Shared.cs"}}, {File: "T.cs", Class: "T", Method: "ByBase", DataFiles: []string{"Shared.cs"}},
			},
		},
		{
			name: "RowAddedInAHelper_ChangesTheTestsThatReachItAlone",
			base: map[string]string{
				"T.cs": "class T : Base { [Test] void Flow() { Steps(); } void Steps() { Check(); } void Check() { Run(new[] { 1 }); Steps(); } " +
					"[Test] void ByBase() { Inherited(); } [Test] void ByCode() { Calc.Add(); } [Test] void Own() { } Task<int> Unused() { Run(new[] { 1 }); } " +
					"[Test] void Branches() { Pick(); } void Pick() {\n#if X\nFirst();\n#else\nSecond();\n#endif\n} void First() { } void Second() { Run(new[] { 1 }); } " +
					"[Test] void Adds() { Adds(1); } void Adds(int x) { Run(new[] { 1 }); } }",
				"Base.cs": "class Base { [Test] void M() { } protected void Inherited() { Run(new[] { 1 }); } } class Other { void Own() { Run(new[] { 1 }); } }",
				"Calc.cs": "class Calc { public static int Add() { return 1; } }",
			},
			head: map[string]string{
				"T.cs": "class T : Base { [Test] void Flow() { Steps(); } void Steps() { Check(); } void Check() { Run(new[] { 1, 2 }); Steps(); } " +
					"[Test] void ByBase() { Inherited(); } [Test] void ByCode() { Calc.Add(); } [Test] void Own() { } Task<int> Unused() { Run(new[] { 1, 2 }); } " +
					"[Test] void Branches() { Pick(); } void Pick() {\n#if X\nFirst();\n#else\nSecond();\n#endif\n} void First() { } void Second() { Run(new[] { 1, 2 }); } " +
					"[Test] void Adds() { Adds(1); } void Adds(int x) { Run(new[] { 1, 2 }); } }",
				"Base.cs": "class Base { [Test] void M() { } protected void Inherited() { Run(new[] { 1, 2 }); } } class Other { void Own() { Run(new[] { 1, 2 }); } }",
				"Calc.cs": "class Calc { public static int Add() { return 2; } }",
			},
			want: []ChangedTest{
				{File: "T.cs", Class: "T", Method: "Flow"}, {File: "T.cs", Class: "T", Method: "ByBase"},
				{File: "T.cs", Class: "T", Method: "Branches"}, {File: "T.cs", Class: "T", Method: "Adds"},
			},
		},
		{
			name: "BracesInABaseConstructorArgument_LeaveTheClassItsTestsAndHelpers",
			base: map[string]string{"T.cs": "class T() : Base(new Options { Seed = true }) { [Fact] void M() { Check(); } [Fact] void Same() { } void Check() { Run(1); } }"},
			head: map[string]string{"T.cs": "class T() : Base(new Options { Seed = true }) { [Fact] void M() { Check(); } [Fact] void Same() { } void Check() { Run(2); } }"},
			want: []ChangedTest{{File: "T.cs", Class: "T", Method: "M"}},
		},
		{
			name: "FixtureThatTakesArguments_ReturnedWithOpen",
			head: map[string]string{
				"T.cs": "[TestFixture(1)] class T { [Test] void M() { } } partial class P { [Test] void N() { } } class G<X> { [Test] void O() { } } " +
					"[TestFixture(2, TestName = \"two\")] class S { [Test] void Q() { } }",
				"P.cs": "[TestFixtureSource(nameof(All))] partial class P { }",
			},
			want: []ChangedTest{
				{File: "T.cs", Class: "T", Method: "M", Open: true},
				{File: "T.cs", Class: "P", Method: "N", Open: true, RenamedFixture: true, OtherClasses: []string{"G", "T"}},
				{File: "T.cs", Class: "G", Method: "O", Open: true},
				{File: "T.cs", Class: "S", Method: "Q", Open: true, RenamedFixture: true, OtherClasses: []string{"G", "T"}},
			},
		},
		{
			name: "BraceInEveryConditionalBranch_LeavesTheClassesBelowTheirNames",
			head: map[string]string{
				"T.cs": "namespace N;\n#if NET8_0_OR_GREATER\nclass T : IDisposable\n{\n#else\nclass T\n{\n#endif\n" +
					"void Help() {\n#if X\nif (a) {\n#elif Y\nif (b) {\n#else\nif (c) {\n#endif\n} }\n[Fact] void M() { }\n}\nclass U { [Fact] void O() { } }",
			},
			want: []ChangedTest{{File: "T.cs", Class: "N.T", Method: "M"}, {File: "T.cs", Class: "N.U", Method: "O"}},
		},
		{
			name: "NonClassKind_Skipped",
			head: map[string]string{"T.cs": "struct S { [Test] void M() { } } interface I { [Test] void N(); } record struct R { [Test] void O() { } }"},
		},
		{
			name: "RecordClass_Returned",
			head: map[string]string{"T.cs": "record R(int Size) { [Fact] void M() { } } record class C { [Fact] void N() { } }"},
			want: []ChangedTest{{File: "T.cs", Class: "R", Method: "M"}, {File: "T.cs", Class: "C", Method: "N"}},
		},
		{
			name: "SortedByFileThenSourceOrder",
			head: map[string]string{
				"b/T.cs": "class T { [Test] void Second() { } [Test] void First() { } }",
				"a/T.cs": "class U { [Test] void Only() { } }",
			},
			want: []ChangedTest{
				{File: "a/T.cs", Class: "U", Method: "Only"},
				{File: "b/T.cs", Class: "T", Method: "Second"},
				{File: "b/T.cs", Class: "T", Method: "First"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			head := parseSources(toBytes(tt.head))
			got := changedTests(parseSources(toBytes(tt.base)), head, testClassFiles(head))
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("changedTests() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestChangedTest_FilterTermAndLabel(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	test := ChangedTest{File: "T.cs", Class: "N.Outer+Inner", Method: "M"}
	if got, want := test.FilterTerm(), "FullyQualifiedName~N.Outer+Inner.M"; got != want {
		t.Errorf("FilterTerm() = %q; want %q", got, want)
	}
	open := ChangedTest{Class: "N.T", Method: "M", Open: true}
	if got, want := open.FilterTerm(), "FullyQualifiedName~N.T"; got != want {
		t.Errorf("FilterTerm() of a fixture that takes arguments = %q; want %q", got, want)
	}
	if got, want := test.Label(), "N.Outer+Inner.M"; got != want {
		t.Errorf("Label() = %q; want %q", got, want)
	}
	for name, want := range map[string]bool{
		"N.T.M": true, "N.T.M(1)": true, "N.T(1).M": true, "N.T(1.5).M(2)": true, "N.T<Int32>.M": true, "N.T.M<Int32>(1)": true,
		"N.T.More": false, "N.T(1).More": false, "N.Tall.M": false, "M": false, "N.T": false,
	} {
		if got := open.NamedBy(name); got != want {
			t.Errorf("NamedBy(%q) = %v; want %v", name, got, want)
		}
	}
	renamed := ChangedTest{Class: "N.T", Method: "M", Open: true, RenamedFixture: true, Renamed: true, Others: []string{"Other"}, OtherClasses: []string{"N.U"}}
	if got, want := renamed.FilterTerm(), "FullyQualifiedName~.M"; got != want {
		t.Errorf("FilterTerm() of a renamed fixture = %q; want %q", got, want)
	}
	for name, want := range map[string]bool{"N.small.M": true, "N.small.M(1)": true, "N.T(1).M": true, "N.small.More": false, "Other.small.M": false, "N.U.M": false} {
		if got := renamed.NamedBy(name); got != want {
			t.Errorf("NamedBy(%q) of a renamed fixture = %v; want %v", name, got, want)
		}
	}
	for name, want := range map[string]bool{
		"N.small.two": true, "N.small.M_zero": true,
		"N.small.M(1)": false, "N.small.Other": false, "N.U.More": false, "X.small.two": false,
	} {
		if got := renamed.NamesRenamedRun(name); got != want {
			t.Errorf("NamesRenamedRun(%q) of a renamed fixture = %v; want %v", name, got, want)
		}
	}
}

// toBytes converts a map of file texts to byte slices.
func toBytes(files map[string]string) map[string][]byte {
	converted := make(map[string][]byte, len(files))
	for rel, text := range files {
		converted[rel] = []byte(text)
	}
	return converted
}
