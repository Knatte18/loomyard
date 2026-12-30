// changedtests_test.go tests the finder of a diff's changed test functions over in-memory file sets,
// and the count of the tests the head's files declare per package.

package testreach_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testreach"
)

func TestChangedTests(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	module := testreach.Module{Dir: "/w/mod", Rel: "mod", Path: "ex.com/m"}
	tests := []struct {
		name string
		base testreach.FileSet
		head testreach.FileSet
		// baseHelpers and headHelpers are each side's helper packages by import path.
		baseHelpers, headHelpers map[string]testreach.FileSet

		want []testreach.ChangedTest
		// wantCounts is what TestCounts returns for head.
		wantCounts map[string]int
		wantErr    string
	}{
		{
			name: "NewTestAndChangedTestAreFoundSortedByPackageAndName",
			base: testreach.FileSet{
				"mod/sub/s_test.go": []byte("package sub\n\nfunc TestKeep(t *testing.T) {}\n\nfunc TestBody(t *testing.T) { _ = 1 }\n"),
			},
			head: testreach.FileSet{
				"mod/sub/s_test.go": []byte("package sub\n\nfunc TestKeep(t *testing.T) {}\n\nfunc TestBody(t *testing.T) { _ = 2 }\n"),
				"mod/a_test.go": []byte("package p_test\n\nfunc TestFresh(t *testing.T) {\n" +
					"\tfor _, row := range []string{\"a\", \"b\", \"c\"} {\n\t\tt.Run(row, func(t *testing.T) {})\n\t}\n}\n"),
			},
			want: []testreach.ChangedTest{
				{Package: "ex.com/m", File: "a_test.go", Name: "TestFresh", New: true},
				{Package: "ex.com/m/sub", File: "s_test.go", Name: "TestBody"},
			},
			wantCounts: map[string]int{"ex.com/m": 2, "ex.com/m/sub": 2},
		},
		{
			name: "HelpersMethodsTestMainAndLowerCaseSuffixesAreNoTests",
			base: testreach.FileSet{},
			head: testreach.FileSet{"mod/a_test.go": []byte("package p\n\nfunc helper(t *testing.T) { t.Run(\"named\", check); _ = cmd.Run() }\n\n" +
				"func TestMain(m *testing.M) {}\n\n" +
				"func Testify(t *testing.T) {}\n\nfunc (s suite) TestOnSuite(t *testing.T) {}\n\nfunc Test(t *testing.T) {}\n\nfunc Test_x(t *testing.T) {}\n")},
			want: []testreach.ChangedTest{
				{Package: "ex.com/m", File: "a_test.go", Name: "Test", New: true},
				{Package: "ex.com/m", File: "a_test.go", Name: "Test_x", New: true},
			},
			wantCounts: map[string]int{"ex.com/m": 3},
		},
		{
			name: "ATwoArgumentRunCountsOnlyWhenItStartsASubtest",
			base: testreach.FileSet{"mod/a_test.go": []byte("package p\n\nfunc TestA(t *testing.T) {}\n")},
			head: testreach.FileSet{"mod/a_test.go": []byte("package p\n\nfunc TestA(t *testing.T) {\n" +
				"\trunner.Run(args, dir)\n\ts.Run(\"literal\", func(t *testing.T) {})\n\tt.Run(\"named\", check)\n}\n\n" +
				"func bench(b *testing.B) { func() { b.Run(\"enclosed\", body) }() }\n")},
			want:       []testreach.ChangedTest{{Package: "ex.com/m", File: "a_test.go", Name: "TestA"}},
			wantCounts: map[string]int{"ex.com/m": 4},
		},
		{
			name:       "TestMovedVerbatimToAnotherFileIsNotFound",
			base:       testreach.FileSet{"mod/a_test.go": []byte("package p\n\nfunc TestA(t *testing.T) {}\n")},
			head:       testreach.FileSet{"mod/b_test.go": []byte("package p\n\nfunc TestA(t *testing.T) {}\n")},
			wantCounts: map[string]int{"ex.com/m": 1},
		},
		{
			name: "ARowAddedToATableOutsideTheFunctionChangesTheTestsThatNameIt",
			base: testreach.FileSet{
				"mod/a_test.go":    []byte("package p\n\nfunc TestRows(t *testing.T) { _ = rows }\n\nfunc TestOwn(t *testing.T) { _ = 1 }\n"),
				"mod/rows_test.go": []byte("package p\n\nvar (\n\trows = []int{1}\n\tother = 1\n)\n"),
			},
			head: testreach.FileSet{
				"mod/a_test.go":    []byte("package p\n\nfunc TestRows(t *testing.T) { _ = rows }\n\nfunc TestOwn(t *testing.T) { _ = 1 }\n"),
				"mod/rows_test.go": []byte("package p\n\nvar (\n\trows = []int{1, 2}\n\tother = 2\n)\n"),
			},
			want:       []testreach.ChangedTest{{Package: "ex.com/m", File: "a_test.go", Name: "TestRows"}},
			wantCounts: map[string]int{"ex.com/m": 2},
		},
		{
			name: "ARowAddedInAHelperChangesTheTestsThatReachItAlone",
			base: testreach.FileSet{
				"mod/a_test.go": []byte("package p\n\nfunc TestFlow(t *testing.T) { newRig(t).steps() }\n\nfunc TestOwn(t *testing.T) { newRig(t); t.Log(1) }\n"),
				"mod/rig_test.go": []byte("package p\n\ntype rig struct{}\n\nfunc newRig(t *testing.T) *rig { return &rig{} }\n\nfunc (r *rig) steps() { check(r) }\n\n" +
					"func (r *rig) other() { _ = 1 }\n\nfunc check(r *rig) { _ = []int{1}; r.steps() }\n\ntype fake struct{}\n\nfunc (fake) Log(int) { _ = 1 }\n"),
			},
			head: testreach.FileSet{
				"mod/a_test.go": []byte("package p\n\nfunc TestFlow(t *testing.T) { newRig(t).steps() }\n\nfunc TestOwn(t *testing.T) { newRig(t); t.Log(1) }\n"),
				"mod/rig_test.go": []byte("package p\n\ntype rig struct{}\n\nfunc newRig(t *testing.T) *rig { return &rig{} }\n\nfunc (r *rig) steps() { check(r) }\n\n" +
					"func (r *rig) other() { _ = 2 }\n\nfunc check(r *rig) { _ = []int{1, 2}; r.steps() }\n\ntype fake struct{}\n\nfunc (fake) Log(int) { _ = 2 }\n"),
			},
			want:       []testreach.ChangedTest{{Package: "ex.com/m", File: "a_test.go", Name: "TestFlow"}},
			wantCounts: map[string]int{"ex.com/m": 2},
		},
		{
			name: "AChangeInAHelperPackageChangesTheTestsThatReachItThroughAnImport",
			base: testreach.FileSet{},
			head: testreach.FileSet{},
			// A row with helpers gets the same test files on both sides, so only the helpers differ.
			baseHelpers: map[string]testreach.FileSet{"ex.com/m/kit": {"mod/kit/kit.go": []byte("package kitpkg\n\nfunc Rows() []int { return []int{1} }\n\n" +
				"type Rig struct{}\n\nfunc New() *Rig { return nil }\n\nfunc (r *Rig) Steps() { _ = 1 }\n"),
				"mod/kit/zz_gen.go": []byte("//go:build ignore\n\npackage main\n")}},
			headHelpers: map[string]testreach.FileSet{"ex.com/m/kit": {"mod/kit/kit.go": []byte("package kitpkg\n\nfunc Rows() []int { return []int{1, 2} }\n\n" +
				"type Rig struct{}\n\nfunc New() *Rig { return nil }\n\nfunc (r *Rig) Steps() { _ = 2 }\n"),
				// A generator that a build constraint leaves out does not rename the package.
				"mod/kit/zz_gen.go": []byte("//go:build ignore\n\npackage main\n")}},
			want: []testreach.ChangedTest{
				{Package: "ex.com/m", File: "alias_test.go", Name: "TestAlias"},
				{Package: "ex.com/m", File: "dot_test.go", Name: "TestDot"},
				{Package: "ex.com/m", File: "alias_test.go", Name: "TestMethod"},
				{Package: "ex.com/m", File: "name_test.go", Name: "TestPackageName"},
				{Package: "ex.com/m", File: "alias_test.go", Name: "TestThroughATestHelper"},
				{Package: "ex.com/m/kit", File: "kit_test.go", Name: "TestOwnRows"},
			},
			wantCounts: map[string]int{"ex.com/m": 6, "ex.com/m/kit": 1},
		},
		{
			name: "SameNameInTwoFilesIsMatchedPerFile",
			base: testreach.FileSet{
				"mod/x_linux_test.go": []byte("package p\n\nfunc TestPlat(t *testing.T) { _ = 1 }\n"),
				"mod/x_other_test.go": []byte("package p\n\nfunc TestPlat(t *testing.T) { _ = 2 }\n"),
			},
			head: testreach.FileSet{
				"mod/x_linux_test.go": []byte("package p\n\nfunc TestPlat(t *testing.T) { _ = 10 }\n"),
				"mod/x_other_test.go": []byte("package p\n\nfunc TestPlat(t *testing.T) { _ = 2 }\n"),
			},
			want:       []testreach.ChangedTest{{Package: "ex.com/m", File: "x_linux_test.go", Name: "TestPlat"}},
			wantCounts: map[string]int{"ex.com/m": 2},
		},
		{
			name:       "DeletedTestIsNotFound",
			base:       testreach.FileSet{"mod/a_test.go": []byte("package p\n\nfunc TestA(t *testing.T) {}\n")},
			head:       testreach.FileSet{"mod/a_test.go": []byte("package p\n")},
			wantCounts: map[string]int{"ex.com/m": 0},
		},
		{
			name: "ProductionFilesAndFilesOutsideTheModuleArePassedOver",
			base: testreach.FileSet{},
			head: testreach.FileSet{
				"mod/a.go":                []byte("package p\n\nfunc TestLike(t *testing.T) {}\n"),
				"other/o_test.go":         []byte("package o\n\nfunc TestO(t *testing.T) {}\n"),
				"mod/testdata/d_test.go":  []byte("package d\n\nfunc TestD(t *testing.T) {}\n"),
				"mod/_hidden/h_test.go":   []byte("package h\n\nfunc TestH(t *testing.T) {}\n"),
				"mod/.dotted/dot_test.go": []byte("package dot\n\nfunc TestDot(t *testing.T) {}\n"),
			},
			wantCounts: map[string]int{},
		},
		{
			name:    "UnparsableTestFileIsAnErrorNamingIt",
			base:    testreach.FileSet{},
			head:    testreach.FileSet{"mod/bad_test.go": []byte("package p\n\nfunc TestA( {\n")},
			wantErr: "mod/bad_test.go",
		},
	}
	importingTests := testreach.FileSet{
		"mod/alias_test.go": []byte("package p\n\nimport k \"ex.com/m/kit\"\n\nfunc TestAlias(t *testing.T) { k.Rows() }\n\n" +
			"func TestMethod(t *testing.T) { k.New().Steps() }\n\nfunc TestThroughATestHelper(t *testing.T) { rows() }\n\n" +
			"func rows() { k.Rows() }\n\n" +
			"func TestSameNameElsewhere(t *testing.T) { var other fake; other.Rows() }\n"),
		"mod/dot_test.go":     []byte("package p\n\nimport . \"ex.com/m/kit\"\n\nfunc TestDot(t *testing.T) { Rows() }\n"),
		"mod/name_test.go":    []byte("package p\n\nimport \"ex.com/m/kit\"\n\nfunc TestPackageName(t *testing.T) { kitpkg.Rows() }\n"),
		"mod/kit/kit_test.go": []byte("package kitpkg\n\nfunc TestOwnRows(t *testing.T) { Rows() }\n"),
	}
	for _, tt := range tests {
		if tt.headHelpers != nil {
			tt.base, tt.head = importingTests, importingTests
		}
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := testreach.ChangedTests(module,
				testreach.Sources{Tests: tt.base, Helpers: tt.baseHelpers}, testreach.Sources{Tests: tt.head, Helpers: tt.headHelpers})
			counts, countErr := testreach.TestCounts(module, tt.head)
			if tt.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
					t.Errorf("ChangedTests() error = %v; want one naming %q", err, tt.wantErr)
				}
				if countErr == nil || !strings.Contains(countErr.Error(), tt.wantErr) {
					t.Errorf("TestCounts() error = %v; want one naming %q", countErr, tt.wantErr)
				}
				return
			}
			if err != nil || countErr != nil {
				t.Fatalf("ChangedTests() error = %v, TestCounts() error = %v; want nil", err, countErr)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("ChangedTests() = %+v; want %+v", got, tt.want)
			}
			if !reflect.DeepEqual(counts, tt.wantCounts) {
				t.Errorf("TestCounts() = %v; want %v", counts, tt.wantCounts)
			}
		})
	}
}
