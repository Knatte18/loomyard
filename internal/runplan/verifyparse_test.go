// verifyparse_test.go covers the failure identities ParseVerifyRun reads from a verify command's output.

package runplan

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

func TestParseVerifyFailures(t *testing.T) {
	tiergate.Require(t, 0)
	longTail := make([]string, 0, 50)
	for i := 1; i <= 50; i++ {
		longTail = append(longTail, fmt.Sprintf("    line %d", i))
	}
	wantLong := strings.Join(longTail[10:], "\n")
	reportedLines := make([]string, 0, 45)
	wantReportedHead := make([]string, 0, 40)
	for i := 1; i <= 45; i++ {
		reportedLines = append(reportedLines, fmt.Sprintf("    line %d", i))
		if i <= 40 {
			wantReportedHead = append(wantReportedHead, fmt.Sprintf("line %d", i))
		}
	}

	tests := []struct {
		name   string
		output string
		passed bool
		want   []VerifyFailure
	}{
		{
			name:   "passed yields nil even with FAIL lines",
			output: "--- FAIL: TestA (0.00s)\nFAIL\tpkg/a\t0.1s\n",
			passed: true,
			want:   nil,
		},
		{
			name: "top-level failures across packages",
			output: "--- FAIL: TestA (0.00s)\n    a_test.go:5: boom\nFAIL\nFAIL\tpkg/a\t0.1s\n" +
				"ok  \tpkg/b\t0.1s\n" +
				"--- FAIL: TestC (0.00s)\n    c_test.go:9: bad\nFAIL\nFAIL\tpkg/c\t0.2s\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA", Kind: FailureKindTest, Tail: "    a_test.go:5: boom"},
				{ID: "pkg/c.TestC", Kind: FailureKindTest, Tail: "    c_test.go:9: bad"},
			},
		},
		{
			name: "each failing subtest is its own identity",
			output: "--- FAIL: TestA (0.00s)\n    --- FAIL: TestA/one (0.00s)\n        x\n    --- FAIL: TestA/two (0.00s)\n        y\n" +
				"FAIL\nFAIL\tpkg/a\t0.1s\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA/one", Kind: FailureKindTest, Tail: "        x"},
				{ID: "pkg/a.TestA/two", Kind: FailureKindTest, Tail: "        y"},
			},
		},
		{
			name: "nested subtests yield the deepest failing name",
			output: "--- FAIL: TestA (0.00s)\n    --- FAIL: TestA/one (0.00s)\n        --- FAIL: TestA/one/deep (0.00s)\n            z\n" +
				"--- FAIL: TestB (0.00s)\n    b_test.go:2: own failure\n" +
				"FAIL\nFAIL\tpkg/a\t0.1s\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA/one/deep", Kind: FailureKindTest, Tail: "            z"},
				{ID: "pkg/a.TestB", Kind: FailureKindTest, Tail: "    b_test.go:2: own failure"},
			},
		},
		{
			name: "verbose output nests subtest headers the same way",
			output: "=== RUN   TestA\n=== RUN   TestA/one\n    a_test.go:5: boom\n--- FAIL: TestA (0.00s)\n    --- FAIL: TestA/one (0.00s)\n" +
				"FAIL\nFAIL\tpkg/a\t0.1s\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA/one", Kind: FailureKindTest, Tail: ""},
			},
		},
		{
			name:   "subtest header at the wrong depth is log output",
			output: "--- FAIL: TestA (0.00s)\n    a_test.go:3: sub output:\n        --- FAIL: TestA/phantom (0.00s)\n" + "FAIL\nFAIL\tpkg/a\t0.1s\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA", Kind: FailureKindTest, Tail: "    a_test.go:3: sub output:\n        --- FAIL: TestA/phantom (0.00s)"},
			},
		},
		{
			name:   "panic after a failing test adds a package identity",
			output: "--- FAIL: TestA (0.00s)\npanic: boom [recovered]\n\tpanic: boom\n\ngoroutine 7 [running]:\nFAIL\tpkg/a\t0.01s\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA", Kind: FailureKindTest, Tail: ""},
				{ID: "pkg/a", Kind: FailureKindPackage, Tail: "--- FAIL: TestA (0.00s)\npanic: boom [recovered]\n\tpanic: boom\n\ngoroutine 7 [running]:\nFAIL\tpkg/a\t0.01s"},
			},
		},
		{
			name: "a failure report names the subtest and its output when packages interleave",
			output: "    a_test.go:5: boom\n    --- FAIL: TestA/sub (0.00s)\n" +
				"ok  \tpkg/b\t0.1s\n" +
				"--- FAIL: TestA (0.00s)\n" +
				"ok  \tpkg/c\t0.1s\n" +
				"FAIL\nFAIL\tpkg/a\t0.2s\n" +
				gateslot.FailureReportHeader + "\ntier0 (exit 1), log /runs/a.log:\n  pkg/a TestA/sub:\n    a_test.go:5: boom\n" +
				gateslot.FailedRunsPrefix + "tier0 (exit 1)\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA/sub", Kind: FailureKindTest, Tail: "a_test.go:5: boom"},
			},
		},
		{
			name: "a reported failure's tail keeps its first lines and leaves out the hidden-lines count",
			output: gateslot.FailureReportHeader + "\ntier0 (exit 1), log /runs/a.log:\n  pkg/a TestA:\n" + strings.Join(reportedLines, "\n") +
				"\n    " + gateslot.ReportCutPrefix + "5" + gateslot.HiddenLinesMid + " the log named above holds them\n" +
				gateslot.FailedRunsPrefix + "tier0 (exit 1)\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA", Kind: FailureKindTest, Tail: strings.Join(wantReportedHead, "\n")},
			},
		},
		{
			name: "a short reported failure's tail leaves out the hidden-lines count",
			output: gateslot.FailureReportHeader + "\ntier0 (exit 1), log /runs/a.log:\n  pkg/a TestA:\n    a_test.go:5: boom\n    got 1\n" +
				"    " + gateslot.ReportCutPrefix + "5" + gateslot.HiddenLinesMid + " the log named above holds them\n" +
				gateslot.FailedRunsPrefix + "tier0 (exit 1)\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA", Kind: FailureKindTest, Tail: "a_test.go:5: boom\ngot 1"},
			},
		},
		{
			name: "a cut report is completed from the output, without the parent of a subtest it names",
			output: "--- FAIL: TestA (0.00s)\n--- FAIL: TestD (0.00s)\nFAIL\nFAIL\tpkg/a\t0.1s\n--- FAIL: TestB (0.00s)\nFAIL\nFAIL\tpkg/b\t0.1s\n" +
				gateslot.FailureReportHeader + "\ntier0 (exit 1), log /runs/a.log:\n  pkg/a TestA/sub:\n  pkg/c" + gateslot.ReportOutsideAnyTestSuffix + ":\n    c.go:3: undefined: x\n" +
				gateslot.ReportCutPrefix + "3 more lines cut\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA/sub", Kind: FailureKindTest},
				{ID: "pkg/c", Kind: FailureKindPackage, Tail: "c.go:3: undefined: x"},
				{ID: "pkg/a.TestD", Kind: FailureKindTest},
				{ID: "pkg/b.TestB", Kind: FailureKindTest},
			},
		},
		{
			name:   "one package's panic before an ok line is not another's",
			output: "panic: x\nok  \tpkg/c\t0.1s\n--- FAIL: TestA (0.00s)\nFAIL\nFAIL\tpkg/a\t0.1s\nFAIL\tpkg/b\t0.1s\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA", Kind: FailureKindTest},
				{ID: "pkg/b", Kind: FailureKindPackage, Tail: "FAIL\tpkg/b\t0.1s"},
			},
		},
		{
			name:   "one package's bare FAIL before an ok line does not summarize another",
			output: "FAIL\nok  \tpkg/c\t0.1s\n--- FAIL: TestA (0.00s)\nexit status 1\nFAIL\tpkg/a\t0.1s\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA", Kind: FailureKindTest},
				{ID: "pkg/a", Kind: FailureKindPackage, Tail: "--- FAIL: TestA (0.00s)\nexit status 1\nFAIL\tpkg/a\t0.1s"},
			},
		},
		{
			name:   "a crash split from its FAIL line by an ok line is a package identity",
			output: "--- FAIL: TestA (0.00s)\npanic: boom\nok  \tpkg/b\t0.1s\nFAIL\tpkg/a\t0.1s\n",
			want: []VerifyFailure{
				{ID: "pkg/a", Kind: FailureKindPackage, Tail: "FAIL\tpkg/a\t0.1s"},
			},
		},
		{
			name:   "timeout is a package identity",
			output: "ok  \tpkg/b\t0.1s\npanic: test timed out after 10m0s\n\trunning tests:\n\t\tTestSlow (10m0s)\nFAIL\tpkg/a\t600.0s\n",
			want: []VerifyFailure{
				{ID: "pkg/a", Kind: FailureKindPackage, Tail: "panic: test timed out after 10m0s\n\trunning tests:\n\t\tTestSlow (10m0s)\nFAIL\tpkg/a\t600.0s"},
			},
		},
		{
			name:   "failing tests without the binary's FAIL summary add a package identity",
			output: "--- FAIL: TestA (0.00s)\n    a_test.go:5: boom\nexit status 1\nFAIL\tpkg/a\t0.01s\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA", Kind: FailureKindTest, Tail: "    a_test.go:5: boom"},
				{ID: "pkg/a", Kind: FailureKindPackage, Tail: "--- FAIL: TestA (0.00s)\n    a_test.go:5: boom\nexit status 1\nFAIL\tpkg/a\t0.01s"},
			},
		},
		{
			name:   "TestMain failure with every test passing is a package identity",
			output: "PASS\nteardown failed\nFAIL\tpkg/a\t0.01s\n",
			want: []VerifyFailure{
				{ID: "pkg/a", Kind: FailureKindPackage, Tail: "PASS\nteardown failed\nFAIL\tpkg/a\t0.01s"},
			},
		},
		{
			name: "indented FAIL header in a test's log output is not an identity",
			output: "--- FAIL: TestA (0.00s)\n    a_test.go:3: sub output:\n        --- FAIL: TestPhantom (0.00s)\n    a_test.go:3: boom\n" +
				"FAIL\nFAIL\tpkg/a\t0.1s\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA", Kind: FailureKindTest, Tail: "    a_test.go:3: sub output:\n        --- FAIL: TestPhantom (0.00s)\n    a_test.go:3: boom"},
			},
		},
		{
			name:   "build failed is a package identity",
			output: "# pkg/a\npkg/a/a.go:3: undefined: x\nFAIL\tpkg/a [build failed]\n",
			want: []VerifyFailure{
				{ID: "pkg/a", Kind: FailureKindPackage, Tail: "# pkg/a\npkg/a/a.go:3: undefined: x\nFAIL\tpkg/a [build failed]"},
			},
		},
		{
			name:   "setup failed is a package identity",
			output: "pkg/a/a_test.go:1: no such file\nFAIL\tpkg/a [setup failed]\n",
			want: []VerifyFailure{
				{ID: "pkg/a", Kind: FailureKindPackage, Tail: "pkg/a/a_test.go:1: no such file\nFAIL\tpkg/a [setup failed]"},
			},
		},
		{
			name:   "panic without FAIL line is a package identity",
			output: "panic: init blew up\n\ngoroutine 1 [running]:\nFAIL\tpkg/a\t0.01s\n",
			want: []VerifyFailure{
				{ID: "pkg/a", Kind: FailureKindPackage, Tail: "panic: init blew up\n\ngoroutine 1 [running]:\nFAIL\tpkg/a\t0.01s"},
			},
		},
		{
			name:   "CRLF input",
			output: "--- FAIL: TestA (0.00s)\r\n    boom\r\nFAIL\r\nFAIL\tpkg/a\t0.1s\r\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA", Kind: FailureKindTest, Tail: "    boom"},
			},
		},
		{
			name:   "tail longer than cap is truncated to last lines",
			output: "--- FAIL: TestA (0.00s)\n" + strings.Join(longTail, "\n") + "\nFAIL\nFAIL\tpkg/a\t0.1s\n",
			want: []VerifyFailure{
				{ID: "pkg/a.TestA", Kind: FailureKindTest, Tail: wantLong},
			},
		},
		{
			name:   "all ok with passed false is opaque",
			output: "ok  \tpkg/a\t0.1s\nok  \tpkg/b\t0.1s\n",
			want: []VerifyFailure{
				{ID: OpaqueFailureID, Kind: FailureKindOpaque, Tail: "ok  \tpkg/a\t0.1s\nok  \tpkg/b\t0.1s"},
			},
		},
		{
			name:   "non-Go output is opaque",
			output: "make: *** [all] Error 2\n",
			want: []VerifyFailure{
				{ID: OpaqueFailureID, Kind: FailureKindOpaque, Tail: "make: *** [all] Error 2"},
			},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ParseVerifyRun(tc.output, tc.passed)
			// The "package attribution" subtest below pins Package, so this loop clears it first.
			// The table pins the rest.
			for i := range got {
				got[i].Package = ""
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ParseVerifyRun() = %#v, want %#v", got, tc.want)
			}
		})
	}

	t.Run("package attribution", func(t *testing.T) {
		got := ParseVerifyRun("--- FAIL: TestA (0.00s)\nFAIL\nFAIL\tpkg/a\t0.1s\nFAIL\tpkg/b [build failed]\n", false)
		want := map[string]string{"pkg/a.TestA": "pkg/a", "pkg/b": "pkg/b"}
		if len(got) != len(want) {
			t.Fatalf("ParseVerifyRun() = %#v, want identities %v", got, want)
		}
		for _, f := range got {
			if f.Package != want[f.ID] {
				t.Errorf("identity %q Package = %q, want %q", f.ID, f.Package, want[f.ID])
			}
		}

		opaque := ParseVerifyRun("make: *** [all] Error 2\n", false)
		if len(opaque) != 1 || opaque[0].Kind != FailureKindOpaque || opaque[0].Package != "" {
			t.Errorf("opaque identity = %#v, want Kind opaque and empty Package", opaque)
		}
	})
}
