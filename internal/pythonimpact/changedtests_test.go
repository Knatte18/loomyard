// changedtests_test.go covers ChangedTests: the pytest test functions a diff adds or changes.
// It reads two trees held in memory.

package pythonimpact

import (
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// treeReader returns a reader of files, the texts of a tree by worktree-relative path.
func treeReader(files map[string]string) func(rel string) ([]byte, bool, error) {
	return func(rel string) ([]byte, bool, error) {
		text, found := files[rel]
		return []byte(text), found, nil
	}
}

func TestChangedTests(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const (
		file     = "tests/test_calc.py"
		baseCalc = "import pytest\n\n\ndef test_adds():\n    assert 1 + 1 == 2\n\n\n" +
			"@pytest.mark.parametrize(\"x\", [1, 2])\ndef test_scales(x):\n    assert x * 2 > x\n"
	)
	tests := []struct {
		name    string
		changed []string
		base    map[string]string
		head    map[string]string
		want    []ChangedTest
	}{
		{
			name:    "AnAddedModuleLevelTestIsChanged",
			changed: []string{file},
			base:    map[string]string{file: baseCalc},
			head:    map[string]string{file: baseCalc + "\n\nasync def test_waits():\n    assert True\n"},
			want:    []ChangedTest{{File: file, Name: "test_waits"}},
		},
		{
			name:    "AChangedBodyChangesItsTest",
			changed: []string{file},
			base:    map[string]string{file: baseCalc},
			head:    map[string]string{file: "import pytest\n\n\ndef test_adds():\n    assert 1 + 2 == 3\n\n\n@pytest.mark.parametrize(\"x\", [1, 2])\ndef test_scales(x):\n    assert x * 2 > x\n"},
			want:    []ChangedTest{{File: file, Name: "test_adds"}},
		},
		{
			name:    "AChangedDecoratorChangesItsTest",
			changed: []string{file},
			base:    map[string]string{file: baseCalc},
			head:    map[string]string{file: "import pytest\n\n\ndef test_adds():\n    assert 1 + 1 == 2\n\n\n@pytest.mark.parametrize(\"x\", [1, 3])\ndef test_scales(x):\n    assert x * 2 > x\n"},
			want:    []ChangedTest{{File: file, Name: "test_scales"}},
		},
		{
			name:    "ARowAddedToATableOutsideTheFunctionChangesTheTestsThatNameIt",
			changed: []string{file},
			base: map[string]string{file: "ROWS = [\n    1,\n]\nTYPED: list[int] = [1]\nGROWN = [1]\nOTHER = 1\n\n\n@pytest.mark.parametrize(\"x\", ROWS)\ndef test_rows(x):\n    pass\n\n\n" +
				"@pytest.mark.parametrize(\"x\", TYPED)\ndef test_typed(x):\n    pass\n\n\n@pytest.mark.parametrize(\"x\", GROWN)\ndef test_grown(x):\n    pass\n\n\ndef test_own():\n    pass\n"},
			head: map[string]string{file: "ROWS = [\n    1,\n    2,\n]\nTYPED: list[int] = [1, 2]\nGROWN = [1]\nGROWN += [2]\nOTHER = 2\n\n\n@pytest.mark.parametrize(\"x\", ROWS)\ndef test_rows(x):\n    pass\n\n\n" +
				"@pytest.mark.parametrize(\"x\", TYPED)\ndef test_typed(x):\n    pass\n\n\n@pytest.mark.parametrize(\"x\", GROWN)\ndef test_grown(x):\n    pass\n\n\ndef test_own():\n    pass\n"},
			want: []ChangedTest{{File: file, Name: "test_rows"}, {File: file, Name: "test_typed"}, {File: file, Name: "test_grown"}},
		},
		{
			name:    "ARowAddedInAHelperChangesTheTestsThatReachItAlone",
			changed: []string{file},
			base: map[string]string{file: "@pytest.fixture\ndef sizes():\n    return [1]\n\n\ndef run_steps():\n    check()\n\n\ndef check():\n    for x in [1]:\n        run_steps\n\n\n" +
				"def test_flow():\n    run_steps()\n\n\ndef test_sized(sizes):\n    pass\n\n\nclass Base:\n    def rows(self):\n        return [1]\n\n\nclass Other:\n    def own(self):\n        return [1]\n\n\n" +
				"class TestCalc(Base):\n    def test_rows(self):\n        self.rows()\n\n    def test_own(self):\n        self.own()\n" +
				"\n\nfrom steps import (other, run_steps as aliased)\n\n\ndef test_aliased():\n    aliased()\n"},
			head: map[string]string{file: "@pytest.fixture\ndef sizes():\n    return [1, 2]\n\n\ndef run_steps():\n    check()\n\n\ndef check():\n    for x in [1, 2]:\n        run_steps\n\n\n" +
				"def test_flow():\n    run_steps()\n\n\ndef test_sized(sizes):\n    pass\n\n\nclass Base:\n    def rows(self):\n        return [1, 2]\n\n\nclass Other:\n    def own(self):\n        return [1, 2]\n\n\n" +
				"class TestCalc(Base):\n    def test_rows(self):\n        self.rows()\n\n    def test_own(self):\n        self.own()\n" +
				"\n\nfrom steps import (other, run_steps as aliased)\n\n\ndef test_aliased():\n    aliased()\n"},
			want: []ChangedTest{
				{File: file, Name: "test_flow"}, {File: file, Name: "test_sized"}, {File: file, Classes: []string{"TestCalc"}, Name: "test_rows"},
				{File: file, Name: "test_aliased"},
			},
		},
		{
			name:    "ACommentOrABlankLineChangesNoTest",
			changed: []string{file},
			base:    map[string]string{file: baseCalc},
			head:    map[string]string{file: "import pytest\n\n\ndef test_adds():\n    # one and one\n\n    assert 1 + 1 == 2\n\n\n@pytest.mark.parametrize(\"x\", [1, 2])\ndef test_scales(x):\n    assert x * 2 > x\n"},
		},
		{
			name:    "ANewTestFileChangesEveryTestOfItsTestClassesAndNoneElse",
			changed: []string{file},
			head: map[string]string{file: "class TestCalc:\n    def test_adds(self):\n        def test_inner():\n            pass\n\n" +
				"    class TestNested:\n        def test_deep(self):\n            pass\n\n    def helper(self):\n        pass\n\n\n" +
				"class Helper:\n    def test_hidden(self):\n        pass\n\n\nif True:\n    def test_guarded():\n        pass\n"},
			want: []ChangedTest{
				{File: file, Classes: []string{"TestCalc"}, Name: "test_adds"},
				{File: file, Classes: []string{"TestCalc", "TestNested"}, Name: "test_deep"},
				{File: file, Name: "test_guarded"},
			},
		},
		{
			name:    "AFixtureNamedLikeATestIsNone",
			changed: []string{file},
			head: map[string]string{file: "import pytest\nfrom pytest import fixture\n\n\n@pytest.fixture\ndef test_client():\n    return object()\n\n\n" +
				"@fixture(scope=\"module\")\n@traced\ndef test_server():\n    return object()\n\n\ndef test_uses(test_client, test_server):\n    assert test_client\n"},
			want: []ChangedTest{{File: file, Name: "test_uses"}},
		},
		{
			name:    "AUnittestCaseOfAnyNameIsATestClass",
			changed: []string{file},
			head: map[string]string{file: "import unittest\nfrom unittest import TestCase\n\n\nclass CalcTest(unittest.TestCase):\n    def __init__(self, name):\n        super().__init__(name)\n\n" +
				"    def test_adds(self):\n        pass\n\n    class TestNested:\n        def test_hidden(self):\n            pass\n\n\n" +
				"class CalcTestCase(Mixin, TestCase):\n    def test_scales(self):\n        pass\n\n\nclass Calc(Mixin):\n    def test_hidden(self):\n        pass\n"},
			want: []ChangedTest{
				{File: file, Classes: []string{"CalcTest"}, Name: "test_adds"},
				{File: file, Classes: []string{"CalcTestCase"}, Name: "test_scales"},
			},
		},
		{
			name:    "AClassPytestSkipsHoldsNoTest",
			changed: []string{file},
			head: map[string]string{file: "class TestServer:\n    def test_hidden(self):\n        pass\n\n    def __init__(self):\n        self.port = 1\n\n\n" +
				"class TestBase:\n    __test__ = False\n\n    def test_hidden(self):\n        pass\n\n\nclass TestCalc:\n    def test_adds(self):\n        pass\n"},
			want: []ChangedTest{{File: file, Classes: []string{"TestCalc"}, Name: "test_adds"}},
		},
		{
			name:    "AChangedClassDecoratorChangesEveryTestOfTheClass",
			changed: []string{file},
			base: map[string]string{file: "import pytest\n\n\n@pytest.mark.parametrize(\"x\", [1, 2])\nclass TestCalc:\n    def test_adds(self, x):\n        pass\n\n" +
				"    def test_scales(self, x):\n        pass\n\n\ndef test_free():\n    pass\n"},
			head: map[string]string{file: "import pytest\n\n\n@pytest.mark.parametrize(\"x\", [1, 3])\nclass TestCalc:\n    def test_adds(self, x):\n        pass\n\n" +
				"    def test_scales(self, x):\n        pass\n\n\ndef test_free():\n    pass\n"},
			want: []ChangedTest{
				{File: file, Classes: []string{"TestCalc"}, Name: "test_adds"},
				{File: file, Classes: []string{"TestCalc"}, Name: "test_scales"},
			},
		},
		{
			name:    "AFunctionDefinedTwiceCountsOnceWithItsLastDefinition",
			changed: []string{file},
			base:    map[string]string{file: "def test_twice():\n    assert 1\n"},
			head:    map[string]string{file: "def test_twice():\n    assert 1\n\n\ndef test_twice():\n    assert 2\n"},
			want:    []ChangedTest{{File: file, Name: "test_twice"}},
		},
		{
			name:    "ADeletedTestFileAndAFileNoTestNamesArePassedOver",
			changed: []string{file, "src/calc.py", "src/calc_tests_data.py"},
			base:    map[string]string{file: baseCalc, "src/calc.py": "X = 1\n"},
			head:    map[string]string{"src/calc.py": "def test_not_collected():\n    pass\n", "src/calc_tests_data.py": "def test_no():\n    pass\n"},
		},
		{
			name:    "TestsComeInChangedOrder",
			changed: []string{"b_test.py", "test_a.py"},
			head:    map[string]string{"b_test.py": "def test_b():\n    pass\n", "test_a.py": "def test_a():\n    pass\n"},
			want:    []ChangedTest{{File: "b_test.py", Name: "test_b"}, {File: "test_a.py", Name: "test_a"}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := ChangedTests(tt.changed, nil, treeReader(tt.base), treeReader(tt.head))
			if err != nil {
				t.Fatalf("ChangedTests(%q) error = %v; want nil", tt.changed, err)
			}
			if diff := cmp.Diff(tt.want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("ChangedTests(%q) mismatch (-want +got):\n%s", tt.changed, diff)
			}
		})
	}

	t.Run("AReadErrorNamesThePath", func(t *testing.T) {
		t.Parallel()
		failing := func(string) ([]byte, bool, error) { return nil, false, errors.New("unreadable") }
		if _, err := ChangedTests([]string{file}, nil, treeReader(nil), failing); err == nil || err.Error() != "read tests/test_calc.py: unreadable" {
			t.Errorf("ChangedTests() error = %v; want %q", err, "read tests/test_calc.py: unreadable")
		}
	})

	t.Run("NodeJoinsTheFileTheClassesAndTheName", func(t *testing.T) {
		t.Parallel()
		test := ChangedTest{File: file, Classes: []string{"TestCalc", "TestNested"}, Name: "test_deep"}
		if got, want := test.Node(), "tests/test_calc.py::TestCalc::TestNested::test_deep"; got != want {
			t.Errorf("Node() = %q; want %q", got, want)
		}
	})
}
