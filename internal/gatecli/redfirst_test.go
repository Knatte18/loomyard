// redfirst_test.go tests the pure parts of the red-first check:
// reading the changed tests, the base overlay and the verdict.

package gatecli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/Knatte18/loomyard/internal/gateslot"
	"github.com/Knatte18/loomyard/internal/testkit/plankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/Knatte18/loomyard/internal/testreach"
)

// memoryTree is an in-memory tree of worktree-relative slash paths and their contents.
type memoryTree map[string][]byte

func (m memoryTree) file(rel string) ([]byte, bool, error) {
	data, found := m[rel]
	return data, found, nil
}

func (m memoryTree) goFiles(dir string) ([]string, error) {
	var names []string
	for rel := range m {
		if filepath.ToSlash(filepath.Dir(rel)) == dir && strings.HasSuffix(rel, ".go") {
			names = append(names, filepath.Base(rel))
		}
	}
	slices.Sort(names)
	return names, nil
}

// failingTree is a tree whose file reads and listings fail with the errors it holds when set,
// and otherwise behave as the tree it embeds.
type failingTree struct {
	memoryTree
	goFilesError error
	fileError    error
}

// file returns the error in fileError when it is set, and otherwise what the embedded tree returns for rel.
func (f failingTree) file(rel string) ([]byte, bool, error) {
	if f.fileError != nil {
		return nil, false, f.fileError
	}
	return f.memoryTree.file(rel)
}

// goFiles returns the error in goFilesError when it is set, and otherwise what the embedded tree returns for dir.
func (f failingTree) goFiles(dir string) ([]string, error) {
	if f.goFilesError != nil {
		return nil, f.goFilesError
	}
	return f.memoryTree.goFiles(dir)
}

func TestChangedTestsAt_ComparesTheTestFilesOfEachPackageHoldingAChangedOne(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	// The helper package's importers are read from disk, the compared files from the two trees.
	const kitImport = "package e\n\nimport k \"example.com/m/kit\"\n\n"
	const callers = kitImport + "func TestCallsHelper(t *testing.T) { k.Rows() }\n\nfunc TestCallsNoHelper(t *testing.T) {}\n"
	moduleDir := t.TempDir()
	plankit.WriteTree(t, moduleDir, map[string]string{
		"go.mod":        "module example.com/m\n\ngo 1.22\n\nreplace example.com/n => ./nested\n",
		"nested/go.mod": "module example.com/n\n\ngo 1.22\n",
		"kit/kit.go":    "package kit\n",
		"e/e_test.go":   callers,
		"kitmore/m.go":  "package kitmore\n\nimport \"example.com/m/kit\"\n",
		"f/f_test.go":   "package f\n\nimport \"example.com/m/kitmore\"\n",
		// g is a module the root does not build with, so its test is left out.
		"g/go.mod":    "module example.com/g\n\ngo 1.22\n",
		"g/g_test.go": callers,
	})
	module := goModule{dir: moduleDir, rel: "sub", path: "example.com/m"}
	base := memoryTree{
		"sub/nested/d/d_test.go": []byte("package d\n\nfunc TestNested(t *testing.T) { _ = 1 }\n"),
		"sub/a/a_test.go":        []byte("package a\n\nfunc TestKept(t *testing.T) {}\n\nfunc TestFixed(t *testing.T) { _ = 1 }\n"),
		"sub/a/a.go":             []byte("package a\n"),
		"sub/b/b_test.go":        []byte("package b\n\nfunc TestUntouched(t *testing.T) { _ = 1 }\n"),
		"sub/testdata/x_test.go": []byte("package x\n"),
		"sub/c/c_test.go":        []byte("package c\n\nfunc TestCovered(t *testing.T) { _ = 1 }\n"),
		"sub/kit/kit.go":         []byte("package kit\n\nfunc Rows() []int { return []int{1} }\n"),
		"sub/e/e_test.go":        []byte(callers),
		"sub/kitmore/m.go":       []byte("package kitmore\n\nimport \"example.com/m/kit\"\n\nfunc All() []int { return kit.Rows() }\n"),
		"sub/f/f_test.go":        []byte("package f\n\nimport \"example.com/m/kitmore\"\n\nfunc TestThroughAnotherHelper(t *testing.T) { kitmore.All() }\n"),
	}
	head := memoryTree{
		"sub/kit/kit.go":         []byte("package kit\n\nfunc Rows() []int { return []int{1, 2} }\n"),
		"sub/e/e_test.go":        []byte(callers),
		"sub/kitmore/m.go":       base["sub/kitmore/m.go"],
		"sub/f/f_test.go":        base["sub/f/f_test.go"],
		"sub/g/g_test.go":        []byte(callers),
		"sub/nested/d/d_test.go": []byte("package d\n\nfunc TestNested(t *testing.T) { _ = 2 }\n"),
		"sub/c/c_test.go":        []byte("package c\n\nfunc TestCovered(t *testing.T) { _ = 2 }\n"),
		"sub/a/a_test.go":        []byte("package a\n\nfunc TestKept(t *testing.T) {}\n\nfunc TestFixed(t *testing.T) { _ = 2 }\n"),
		"sub/a/other_test.go":    []byte("package a\n\nfunc TestFresh(t *testing.T) {}\n"),
		"sub/a/a.go":             []byte("package a\n\nfunc Fix() {}\n"),
		"sub/b/b_test.go":        []byte("package b\n\nfunc TestUntouched(t *testing.T) { _ = 2 }\n"),
		"sub/testdata/x_test.go": []byte("package x\n\nfunc TestData(t *testing.T) {}\n"),
	}
	// sub/b's test differs on the head, but no changed path names it, so the case leaves it out.
	// sub/c has a changed test file and no changed production file.
	// sub/nested is a module of its own, with its own import path.
	changed := []string{"sub/a/a_test.go", "sub/a/other_test.go", "sub/a/a.go", "sub/testdata/x_test.go", "sub/c/c_test.go", "sub/nested/d/d_test.go", "sub/kit/kit.go"}
	kept := map[string]bool{"sub/kit": true, "sub/kitmore": true}

	got, err := changedTestsAt(base, head, module, changed, kept)
	if err != nil {
		t.Fatalf("changedTestsAt() error = %v; want nil", err)
	}
	want := []testreach.ChangedTest{
		{Package: "example.com/m/a", File: "a_test.go", Name: "TestFixed"},
		{Package: "example.com/m/a", File: "other_test.go", Name: "TestFresh", New: true},
		{Package: "example.com/m/c", File: "c_test.go", Name: "TestCovered"},
		{Package: "example.com/m/e", File: "e_test.go", Name: "TestCallsHelper"},
		{Package: "example.com/m/f", File: "f_test.go", Name: "TestThroughAnotherHelper"},
		{Package: "example.com/n/d", File: "d_test.go", Name: "TestNested"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("changedTestsAt() mismatch (-want +got):\n%s", diff)
	}
}

func TestBaseOverlay_ReplacesTheFilesOfTheModuleTheBasesBuildReads(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	module := goModule{dir: "/w/sub", rel: "sub", path: "example.com/m"}
	const baseText = "the base\n"
	// sub/a's production file has an embed directive of each form the cases use; its test file embeds fixture.json.
	// The package sub/a/inner embeds nothing.
	baseFiles := map[string]string{
		"sub/a/a.go": "package a\n\nimport _ \"embed\"\n\n" +
			"//go:embed data.json all:embedded \"q*.txt\" plain testdata/golden.json\n" +
			"//go:embed inner/*.txt\n" +
			"//go:embed `back*.txt` \"my file.txt\"\n" +
			"//go:embed\ttabbed.txt\n" +
			"var data string\n",
		"sub/a/a_test.go":  "package a\n\nimport _ \"embed\"\n\n//go:embed fixture.json\nvar fixture string\n",
		"sub/a/inner/i.go": "package inner\n",
		"sub/kit/kit.go":   "package kit\n\nimport _ \"embed\"\n\n//go:embed golden.json\nvar golden string\n",
	}
	support := map[string]bool{"sub/kit": true}
	tests := []struct {
		name         string
		rel          string
		baseHolds    bool
		wantReplaced bool
		// wantCopy is the text of the copy the file maps to.
		// It is empty when the file maps to no copy.
		wantCopy string
	}{
		{name: "ProductionFileTheBaseHoldsMapsToACopyOfTheBaseText", rel: "sub/a/a.go", baseHolds: true, wantReplaced: true, wantCopy: baseText},
		{name: "ProductionFileTheBaseLacksMapsToNoCopy", rel: "sub/a/new.go", wantReplaced: true},
		{name: "TestFileIsLeftAsTheWorkingTreeHoldsIt", rel: "sub/a/a_test.go", baseHolds: true},
		{name: "FileOfAPackageThatServesTestsAloneIsLeftAlone", rel: "sub/kit/more.go"},
		{name: "NonGoFileOnlyAPackageThatServesTestsAloneEmbedsIsLeftAlone", rel: "sub/kit/golden.json", baseHolds: true},
		{name: "FileOutsideTheModuleIsLeftAlone", rel: "other/x.go", baseHolds: true},
		{name: "NonGoFileAProductionFileEmbedsMapsToACopyOfTheBaseText", rel: "sub/a/data.json", baseHolds: true, wantReplaced: true, wantCopy: baseText},
		{name: "NonGoFileUnderAnEmbeddedDirectoryMapsToACopy", rel: "sub/a/embedded/deep/data.json", baseHolds: true, wantReplaced: true, wantCopy: baseText},
		{name: "NonGoFileAQuotedGlobEmbedsMapsToACopy", rel: "sub/a/q1.txt", baseHolds: true, wantReplaced: true, wantCopy: baseText},
		{name: "NonGoFileAPackageAboveEmbedsMapsToACopy", rel: "sub/a/inner/embedded.txt", baseHolds: true, wantReplaced: true, wantCopy: baseText},
		{name: "EmbeddedNonGoFileTheBaseLacksMapsToNoCopy", rel: "sub/a/embedded/new.json", wantReplaced: true},
		{name: "NonGoFileNoGoFileEmbedsIsLeftAlone", rel: "sub/a/notes.md", baseHolds: true},
		{name: "NonGoFileOnlyATestFileEmbedsIsLeftAlone", rel: "sub/a/fixture.json", baseHolds: true},
		{name: "NonGoFileWithNoGoFileAtOrAboveItIsLeftAlone", rel: "sub/notes/readme.md", baseHolds: true},
		{name: "FileUnderTestdataIsLeftAlone", rel: "sub/a/testdata/x.go", baseHolds: true},
		{name: "NonGoFileUnderTestdataNoGoFileEmbedsIsLeftAlone", rel: "sub/a/testdata/data.json", baseHolds: true},
		{name: "NonGoFileUnderTestdataAProductionFileEmbedsMapsToACopy", rel: "sub/a/testdata/golden.json", baseHolds: true, wantReplaced: true, wantCopy: baseText},
		{name: "NonGoFileUnderAPlainDirectoryMapsToACopy", rel: "sub/a/plain/ok.json", baseHolds: true, wantReplaced: true, wantCopy: baseText},
		{name: "DotNamedFileUnderAPlainDirectoryIsLeftAlone", rel: "sub/a/plain/.hidden.json", baseHolds: true},
		{name: "UnderscoreNamedFileUnderAPlainDirectoryIsLeftAlone", rel: "sub/a/plain/_x.json", baseHolds: true},
		{name: "FileUnderADotNamedSubdirectoryOfAPlainDirectoryIsLeftAlone", rel: "sub/a/plain/.d/x.json", baseHolds: true},
		{name: "UnderscoreNamedFileUnderAnAllPrefixedDirectoryMapsToACopy", rel: "sub/a/embedded/_x.json", baseHolds: true, wantReplaced: true, wantCopy: baseText},
		{name: "NonGoFileABacktickQuotedGlobEmbedsMapsToACopy", rel: "sub/a/back1.txt", baseHolds: true, wantReplaced: true, wantCopy: baseText},
		{name: "NonGoFileADoubleQuotedNameWithASpaceEmbedsMapsToACopy", rel: "sub/a/my file.txt", baseHolds: true, wantReplaced: true, wantCopy: baseText},
		{name: "NonGoFileATabSeparatedDirectiveEmbedsMapsToACopy", rel: "sub/a/tabbed.txt", baseHolds: true, wantReplaced: true, wantCopy: baseText},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			base := memoryTree{}
			for rel, text := range baseFiles {
				base[rel] = []byte(text)
			}
			if tt.baseHolds {
				base[tt.rel] = []byte(baseText)
			}
			got, err := baseOverlay(dir, "/w", module, []string{tt.rel}, support, base)
			if err != nil {
				t.Fatalf("baseOverlay() error = %v; want none", err)
			}
			if !tt.wantReplaced {
				if len(got) != 0 {
					t.Errorf("baseOverlay(%s) = %v; want no replacement", tt.rel, got)
				}
				return
			}
			target, named := got[filepath.Join("/w", filepath.FromSlash(tt.rel))]
			if !named || len(got) != 1 {
				t.Fatalf("baseOverlay(%s) = %v; want the one working-tree path of the file", tt.rel, got)
			}
			if tt.wantCopy == "" {
				if target != "" {
					t.Errorf("baseOverlay(%s) maps to %q; want %q, which deletes the file", tt.rel, target, "")
				}
				return
			}
			if filepath.Dir(target) != dir {
				t.Errorf("baseOverlay(%s) maps to %q; want a copy in %s", tt.rel, target, dir)
			}
			data, err := os.ReadFile(target)
			if err != nil {
				t.Fatal(err)
			}
			if string(data) != tt.wantCopy {
				t.Errorf("baseOverlay(%s) copy = %q; want %q", tt.rel, data, tt.wantCopy)
			}
		})
	}
}

func TestBaseOverlay_ReturnsTheErrorOfAFailedBaseReadWhileFindingEmbeddingFiles(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	module := goModule{dir: "/w/sub", rel: "sub", path: "example.com/m"}
	boom := errors.New("boom")
	baseFiles := memoryTree{"sub/a/a.go": []byte("package a\n\n//go:embed data.json\nvar data string\n")}
	tests := []struct {
		name     string
		base     failingTree
		wantText string
	}{
		{"ListingTheGoFilesFails", failingTree{memoryTree: baseFiles, goFilesError: boom}, "list the Go files of sub/a at the base"},
		{"ReadingAGoFileFails", failingTree{memoryTree: baseFiles, fileError: boom}, "read sub/a/a.go at the base"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got, err := baseOverlay(t.TempDir(), "/w", module, []string{"sub/a/data.json"}, nil, tt.base)
			if !errors.Is(err, boom) || !strings.Contains(err.Error(), tt.wantText) {
				t.Errorf("baseOverlay() error = %v; want it to wrap %v and contain %q", err, boom, tt.wantText)
			}
			if got != nil {
				t.Errorf("baseOverlay() = %v; want a nil replacement map", got)
			}
		})
	}
}

func TestJudgeRedFirst_ReadsTheRunsExitCodeAndFailureReport(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const pkg = "example.com/m/calc"
	clamp := testreach.ChangedTest{Package: pkg, File: "calc_test.go", Name: "TestClamp", New: true}
	scale := testreach.ChangedTest{Package: pkg, File: "calc_test.go", Name: "TestScale"}
	other := testreach.ChangedTest{Package: "example.com/m/other", File: "other_test.go", Name: "TestRun"}
	tests := []testreach.ChangedTest{clamp, scale, other}
	report := func(failureLines ...string) string {
		lines := append([]string{gateslot.FailureReportHeader, "tier0 (exit 1), log /l/tier0.log:"}, failureLines...)
		return "ok  \tsome/pkg\n" + strings.Join(lines, "\n") + "\ngate test: failed runs: tier0 (exit 1)\n"
	}

	rows := []struct {
		name     string
		exitCode int
		captured string
		want     redFirstVerdict
	}{
		{name: "ARunThatPassedIsGreen", exitCode: 0, captured: "ok\n", want: redFirstVerdict{outcome: redFirstGreen}},
		{
			name: "ATestTheReportNamesAsFailedIsRed", exitCode: 1,
			captured: report("  "+pkg+" TestClamp:", "    --- FAIL: TestClamp"),
			want:     redFirstVerdict{outcome: redFirstRed, red: []testreach.ChangedTest{clamp}},
		},
		{
			name: "EveryTestOfAPackageThatFailedOutsideAnyTestIsRed", exitCode: 2,
			captured: report("  " + pkg + gateslot.ReportOutsideAnyTestSuffix + ":"),
			want:     redFirstVerdict{outcome: redFirstRed, red: []testreach.ChangedTest{clamp, scale}},
		},
		{
			name: "APackageWhoseTestBinaryWasKilledJudgedNone", exitCode: 1,
			captured: report("  "+pkg+gateslot.ReportOutsideAnyTestSuffix+":", "    signal: killed"),
			want:     redFirstVerdict{outcome: redFirstUnjudged},
		},
		{
			name: "ATestThatFailedBesideAKilledTestBinaryIsRed", exitCode: 1,
			captured: report("  "+pkg+gateslot.ReportOutsideAnyTestSuffix+":", "    signal: killed", "  "+other.Package+" TestRun:"),
			want:     redFirstVerdict{outcome: redFirstRed, red: []testreach.ChangedTest{other}},
		},
		{name: "ARunWithNoReportJudgedNone", exitCode: 1, captured: "timeout\n", want: redFirstVerdict{outcome: redFirstUnjudged}},
		{
			name: "AFailureOfAnotherTestJudgedNone", exitCode: 1,
			captured: report("  " + pkg + " TestUnrelated:"),
			want:     redFirstVerdict{outcome: redFirstUnjudged},
		},
		{
			name: "AFailureOfTheTestUnderARunThatIsNoTierJudgedNone", exitCode: 1,
			captured: report("vet tier1 (exit 1), log /l/vet.log:", "  "+pkg+" TestClamp:"),
			want:     redFirstVerdict{outcome: redFirstUnjudged},
		},
		{
			name: "ATestTheReportNamesBesideACutLineIsRed", exitCode: 1,
			captured: report("  "+pkg+" TestClamp:", gateslot.ReportCutPrefix+"12 more lines cut (tier0: 12)"),
			want:     redFirstVerdict{outcome: redFirstRed, red: []testreach.ChangedTest{clamp}},
		},
		{
			name: "ATestTheReportNamesBesideAnotherPackagesFailureOutsideAnyTestIsRed", exitCode: 1,
			captured: report("  example.com/m/unrelated"+gateslot.ReportOutsideAnyTestSuffix+":", "  "+pkg+" TestClamp:"),
			want:     redFirstVerdict{outcome: redFirstRed, red: []testreach.ChangedTest{clamp}},
		},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := judgeRedFirst(tt.exitCode, tt.captured, tests)
			if diff := cmp.Diff(tt.want, got, cmp.AllowUnexported(redFirstVerdict{})); diff != "" {
				t.Errorf("judgeRedFirst(%d, ...) mismatch (-want +got):\n%s", tt.exitCode, diff)
			}
		})
	}
}

func TestJoinRedFirstReports_OneLanguageDecidesForTheCall(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	red := languageReport{"a", redFirstJudged("abc", []string{"a.One", "a.Two"}, []string{"a.One"}, 1, map[string]any{"build_errors": []string{"a: broken"}})}
	green := languageReport{"b", redFirstJudged("abc", []string{"b.One"}, nil, 0, nil)}
	unjudged := languageReport{"c", redFirstCannotJudge("no tier")}
	refused := languageReport{"d", redFirstRefusal("no build")}
	noTest := languageReport{"e", redFirstNoTest("abc")}
	tests := []struct {
		name    string
		reports []languageReport
		want    redFirstReport
	}{
		{"NoLanguageHasNoTest", nil, redFirstNoTest("abc")},
		{"OneLanguageKeepsItsReport", []languageReport{unjudged}, unjudged.redFirstReport},
		{"ARedTestDecidesAndNamesWhatWasNotJudged", []languageReport{green, refused, unjudged, red, noTest}, redFirstReport{
			base: "abc", labels: []string{"b.One", "a.One", "a.Two"}, red: []string{"a.One"},
			extra: map[string]any{"build_errors": []string{"a: broken"}, "unjudged": []string{"d: no build", "c: no tier"}},
		}},
		{"ARefusalDecidesOverUnjudgedTests", []languageReport{unjudged, refused, green}, redFirstReport{exit: 1, base: "abc", labels: []string{"b.One"}, reason: "d: no build"}},
		{"UnjudgedTestsDecideOverGreenOnes", []languageReport{green, unjudged, noTest}, redFirstReport{
			exit: gateslot.RedFirstUnjudgedExit, base: "abc", labels: []string{"b.One"}, reason: "c: no tier",
		}},
		{"GreenTestsDecideOverNoTest", []languageReport{noTest, green}, redFirstReport{exit: gateslot.RedFirstGreenExit, base: "abc", labels: []string{"b.One"}}},
	}
	for _, tt := range tests {
		if diff := cmp.Diff(tt.want, joinRedFirstReports("abc", tt.reports), cmp.AllowUnexported(redFirstReport{})); diff != "" {
			t.Errorf("%s: joinRedFirstReports() mismatch (-want +got):\n%s", tt.name, diff)
		}
	}
}

func TestRedFirstCallRun_JudgesTheTierRunsOfTheChangedTestsOnTheBase(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const pkg = "example.com/m/calc"
	clamp := testreach.ChangedTest{Package: pkg, File: "calc_test.go", Name: "TestClamp", New: true}
	redReport := gateslot.FailureReportHeader + "\ntier0 (exit 1), log /l/tier0.log:\n  " + pkg + " TestClamp:\n"

	const nestedPkg = "example.com/n/calc"

	rows := []struct {
		name         string
		tierExit     int
		tierOutput   string
		wantExit     int
		wantContains []string
		// nested moves the test to a module nested in the root one.
		nested bool
	}{
		{
			name: "ATestThatFailedOnTheBaseExitsZeroNamingIt", tierExit: 1, tierOutput: redReport,
			wantExit: 0, wantContains: []string{`"ok":true`, pkg + ".TestClamp"},
		},
		{
			name: "ATestOfANestedModuleRunsInThatModule", tierExit: 1, nested: true,
			tierOutput: gateslot.FailureReportHeader + "\ntier0 (exit 1), log /l/tier0.log:\n  " + nestedPkg + " TestClamp:\n",
			wantExit:   0, wantContains: []string{`"ok":true`, nestedPkg + ".TestClamp"},
		},
		{
			name: "ATestThatPassedOnTheBaseExitsWithTheGreenCodeNamingBothWaysForward", tierExit: 0, tierOutput: "ok\n",
			wantExit: gateslot.RedFirstGreenExit,
			wantContains: []string{
				"does not show the bug", "when the change fixes a bug", "when it fixes no bug",
				"under a title opening", gateslot.NoBugFixedTitle,
			},
		},
		{
			name: "ARunThatJudgedNoneExitsOne", tierExit: 1, tierOutput: "timeout\n",
			wantExit: 1, wantContains: []string{"judged none of"},
		},
	}
	for _, tt := range rows {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			plankit.WriteTree(t, root, map[string]string{
				"go.mod":        "module example.com/m\n\ngo 1.22\n\nreplace example.com/n => ./nested\n",
				"nested/go.mod": "module example.com/n\n\ngo 1.22\n",
			})
			test, wantDir := clamp, root
			if tt.nested {
				test.Package, wantDir = nestedPkg, filepath.Join(root, "nested")
			}
			module := goModule{dir: root, rel: ".", path: "example.com/m"}
			modules, err := goModulesWithNested(module)
			if err != nil {
				t.Fatalf("goModulesWithNested() error = %v; want nil", err)
			}
			call := redFirstCall{
				redFirstDiff: redFirstDiff{root: root, base: "abc123", baseTree: memoryTree{}},
				module:       module,
				modules:      modules,
				tests:        []testreach.ChangedTest{test},
				runTiers: func(_ context.Context, out io.Writer, request testRequest) int {
					if request.dir != wantDir || !slices.Equal(request.targets, []string{"./calc"}) {
						t.Errorf("tier run of %s in %q; want ./calc in %q", request.targets, request.dir, wantDir)
					}
					_, _ = io.WriteString(out, tt.tierOutput)
					return tt.tierExit
				},
			}
			var out bytes.Buffer
			code := call.run(context.Background()).print(&out)
			if code != tt.wantExit {
				t.Errorf("run() = exit %d, output %q; want exit %d", code, out.String(), tt.wantExit)
			}
			for _, want := range tt.wantContains {
				if !strings.Contains(out.String(), want) {
					t.Errorf("run() output = %q; want it to contain %q", out.String(), want)
				}
			}
		})
	}
}
