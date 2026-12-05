// junit_test.go covers reading the JUnit XML results files of a pytest invocation into counts and failed tests.
// It reads recordings and a temporary file and starts no process.

package gatecli

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestReadJUnitResults(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	notXML := filepath.Join(t.TempDir(), "not-xml.xml")
	if err := os.WriteFile(notXML, []byte("this is not xml"), 0o644); err != nil {
		t.Fatal(err)
	}
	bareSuite := filepath.Join(t.TempDir(), "bare-suite.xml")
	if err := os.WriteFile(bareSuite, []byte(`<testsuite name="pytest"><testcase classname="a" name="b"><failure message="boom" /></testcase></testsuite>`), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name         string
		path         string
		wantCounts   tierCounts
		wantFailures []runFailure
		wantErr      bool
	}{
		{"Passed", "testdata/junit/passed.xml", tierCounts{discovered: 3, passed: 2, skipped: 1}, nil, false},
		{
			"Failed", "testdata/junit/failed.xml", tierCounts{discovered: 2, passed: 1, failed: 1},
			[]runFailure{{test: "test_failing.test_breaks", lines: []string{
				"AssertionError: first line of the message",
				"second line of the message",
				"assert False",
				"def test_breaks():",
				">       assert False, \"first line of the message\\nsecond line of the message\"",
				"E       AssertionError: first line of the message",
				"E         second line of the message",
				"E       assert False",
				"test_failing.py:6: AssertionError",
			}}},
			false,
		},
		{
			"CollectionError", "testdata/junit/collection-error.xml", tierCounts{discovered: 1, failed: 1},
			[]runFailure{{test: "test_broken", lines: []string{
				"collection failure",
				"ImportError while importing test module '/work/test_broken.py'.",
				"Hint: make sure your test modules/packages have valid Python names.",
				"Traceback:",
				"test_broken.py:1: in <module>",
				"import module_that_does_not_exist",
				"E   ModuleNotFoundError: No module named 'module_that_does_not_exist'",
			}}},
			false,
		},
		{"NoTests", "testdata/junit/no-tests.xml", tierCounts{}, nil, false},
		{"BareTestsuiteRoot", bareSuite, tierCounts{discovered: 1, failed: 1}, []runFailure{{test: "a.b", lines: []string{"boom"}}}, false},
		{"NoXML", notXML, tierCounts{}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := readJUnitResults(tt.path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("readJUnitResults(%s) error = %v; want error %v", tt.path, err, tt.wantErr)
			}
			if got.counts != tt.wantCounts {
				t.Errorf("readJUnitResults(%s) counts = %+v; want %+v", tt.path, got.counts, tt.wantCounts)
			}
			if diff := cmp.Diff(tt.wantFailures, got.failures, cmp.AllowUnexported(runFailure{})); diff != "" {
				t.Errorf("readJUnitResults(%s) failures mismatch (-want +got):\n%s", tt.path, diff)
			}
		})
	}
}
