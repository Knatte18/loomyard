// lostchecks_test.go compares changes in each language of the shipped table with the checks they take away.

package lostchecks_test

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/Knatte18/loomyard/internal/langtable"
	"github.com/Knatte18/loomyard/internal/lostchecks"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// goAdds and goParses are two Go tests that read nothing alike.
// goAddsEitherSign is goAdds rewritten as a loop over more cases.
const (
	goAddsEitherSign = `func TestAddsNumbersOfEitherSign(t *testing.T) {
	t.Parallel()
	for _, sum := range []struct{ left, right, want int }{{1, 2, 3}, {-1, -2, -3}, {-4, 4, 0}} {
		if got := Add(sum.left, sum.right); got != sum.want {
			t.Errorf("Add(%d, %d) = %d; want %d", sum.left, sum.right, got, sum.want)
		}
	}
}
`
	goAdds = `func TestAdds(t *testing.T) {
	t.Parallel()
	if got := Add(1, 2); got != 3 {
		t.Errorf("Add(1, 2) = %d; want 3", got)
	}
}
`
	goParses = `func TestParsesEachField(t *testing.T) {
	t.Parallel()
	record, err := ParseRecord("name=rain;station=42")
	if err != nil {
		t.Fatalf("ParseRecord() error = %v", err)
	}
	if record.Station != 42 {
		t.Errorf("Station = %d", record.Station)
	}
	if record.Name != "rain" {
		t.Errorf("Name = %q", record.Name)
	}
}
`
)

// goFile returns a Go test file of tests.
func goFile(tests ...string) string {
	return "package p\n\n" + strings.Join(tests, "\n")
}

func TestCompare_ListsWhatAChangeTakesAwayAndNoMovedOrRenamedTest(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const (
		file  = "internal/p/p_test.go"
		other = "internal/p/q_test.go"
	)
	skipped := strings.Replace(goAdds, "t.Parallel()", `t.Skip("slow")`, 1)
	lostAdds := lostchecks.LostTest{Test: "TestAdds", Path: file}
	tests := []struct {
		name     string
		files    []lostchecks.File
		trailers []string
		want     lostchecks.Report
	}{
		{name: "ARemovedTest",
			files: []lostchecks.File{{file, goFile(goAdds, goParses), goFile(goParses)}},
			want:  lostchecks.Report{LostTests: []lostchecks.LostTest{lostAdds}}},
		{name: "ADeletedFile",
			files: []lostchecks.File{{file, goFile(goAdds), ""}},
			want:  lostchecks.Report{LostTests: []lostchecks.LostTest{lostAdds}}},
		{name: "ACommentedOutTest",
			files: []lostchecks.File{{file, goFile(goAdds, goParses), goFile("/*\n"+goAdds+"*/\n", goParses)}},
			want:  lostchecks.Report{LostTests: []lostchecks.LostTest{lostAdds}}},
		{name: "ATestReplacedByAnUnrelatedOne",
			files: []lostchecks.File{{file, goFile(goAdds), goFile(goParses)}},
			want:  lostchecks.Report{LostTests: []lostchecks.LostTest{lostAdds}}},
		{name: "ATestOfOneNameInAnotherFileThatReadsNothingAlike",
			files: []lostchecks.File{{file, goFile(goAdds), ""}, {other, "", goFile("func TestAdds(t *testing.T) {\n\tcheckTotals(t, loadLedger(t))\n}\n")}},
			want:  lostchecks.Report{LostTests: []lostchecks.LostTest{lostAdds}}},
		{name: "ARemovedTestNamedByATrailer",
			files:    []lostchecks.File{{file, goFile(goAdds, goParses), goFile(goParses)}},
			trailers: []string{"Loosened-Check: TestAdds — removed — Add is gone"},
			want:     lostchecks.Report{LostTests: []lostchecks.LostTest{{Test: "TestAdds", Path: file, Named: true}}}},
		{name: "ADeletedFileNamedByATrailer",
			files:    []lostchecks.File{{file, goFile(goAdds), ""}},
			trailers: []string{"Loosened-Check: every test of `" + file + "` — removed — the package is gone"},
			want:     lostchecks.Report{LostTests: []lostchecks.LostTest{{Test: "TestAdds", Path: file, Named: true}}}},
		{name: "ATrailerNamingAnotherTestOrTheTestOnlyInItsCause",
			files: []lostchecks.File{{file, goFile(goAdds, goParses), goFile(goParses)}},
			trailers: []string{
				"Loosened-Check: TestAddsNegatives — removed — gone",
				"Loosened-Check: TestParsesEachField — the limit — TestAdds took longer",
			},
			want: lostchecks.Report{LostTests: []lostchecks.LostTest{lostAdds}}},

		{name: "ATrailerNamingOneTestWithItsPath",
			files:    []lostchecks.File{{file, goFile(goAdds, goParses), goFile()}},
			trailers: []string{"Loosened-Check: TestAdds in " + file + " — removed — Add is gone"},
			want: lostchecks.Report{LostTests: []lostchecks.LostTest{
				{Test: "TestAdds", Path: file, Named: true}, {Test: "TestParsesEachField", Path: file}}}},
		{name: "ATrailerNamingATestWhoseNameAnotherTestOpens",
			files:    []lostchecks.File{{"src/p.test.ts", "it('renders', () => { a() })\nit('renders in dark mode', () => { b() })\nit('renders - empty', () => { c() })\n", ""}},
			trailers: []string{"Loosened-Check: renders in dark mode — removed — the theme is gone", "Loosened-Check: renders - empty — removed — the list is gone"},
			want: lostchecks.Report{LostTests: []lostchecks.LostTest{{Test: "renders", Path: "src/p.test.ts"},
				{Test: "renders in dark mode", Path: "src/p.test.ts", Named: true}, {Test: "renders - empty", Path: "src/p.test.ts", Named: true}}}},
		{name: "ARemovedTestWhoseNameOnlyOpensAnUnrelatedOne",
			files: []lostchecks.File{{file,
				goFile("func TestAdd(t *testing.T) {\n\tt.Parallel()\n\tgot, want := Add(1, 2), 3\n\tif got != want {\n\t\tt.Errorf(\"Add() = %d; want %d\", got, want)\n\t}\n}\n"),
				goFile("func TestAddressParses(t *testing.T) {\n\tt.Parallel()\n\tgot, want := ParseAddress(\"localhost:8080\"), \"localhost\"\n\tif got.Host != want {\n\t\tt.Errorf(\"Host = %q; want %q\", got.Host, want)\n\t}\n\tif got.Port != 8080 {\n\t\tt.Errorf(\"Port = %d\", got.Port)\n\t}\n}\n")}},
			want: lostchecks.Report{LostTests: []lostchecks.LostTest{{Test: "TestAdd", Path: file}}}},
		{name: "ATestReplacedUnderANameItsFileHoldsTwice",
			files: []lostchecks.File{{file,
				goFile("func (s *ASuite) TestLoads() {\n\ts.Require().NoError(load())\n}\n", "func (s *BSuite) TestLoads() {\n\ts.Require().Equal(3, count(rows))\n}\n"),
				goFile("func (s *ASuite) TestLoads() {\n\ts.Require().NoError(load())\n}\n", "func (s *BSuite) TestLoads() {\n\tpublish(queue, message, deadline)\n}\n")}},
			want: lostchecks.Report{
				KeptTests: []lostchecks.KeptTest{
					{Test: "TestLoads", Path: file, Relation: lostchecks.Replaced, NowTest: "TestLoads", NowPath: file}},
				DroppedAssertions: []lostchecks.DroppedAssertion{
					{Test: "TestLoads", Path: file, Assertion: "s.Require().Equal(3, count(rows))"}}}},

		{name: "ATestMovedToAnotherFile",
			files: []lostchecks.File{{file, goFile(goAdds, goParses), goFile(goParses)}, {other, "", goFile(goAdds)}},
			want: lostchecks.Report{KeptTests: []lostchecks.KeptTest{
				{Test: "TestAdds", Path: file, Relation: lostchecks.Moved, NowTest: "TestAdds", NowPath: other}}}},
		{name: "ARenamedTest",
			files: []lostchecks.File{{file, goFile(goAdds), goFile(strings.Replace(goAdds, "TestAdds", "TestSumsTwoNumbers", 1))}},
			want: lostchecks.Report{KeptTests: []lostchecks.KeptTest{
				{Test: "TestAdds", Path: file, Relation: lostchecks.Renamed, NowTest: "TestSumsTwoNumbers", NowPath: file}}}},
		{name: "ATestRewrittenUnderALongerName",
			files: []lostchecks.File{{file, goFile(goAdds), goFile(goAddsEitherSign)}},
			want: lostchecks.Report{
				KeptTests: []lostchecks.KeptTest{
					{Test: "TestAdds", Path: file, Relation: lostchecks.Renamed, NowTest: "TestAddsNumbersOfEitherSign", NowPath: file}},
				DroppedAssertions: []lostchecks.DroppedAssertion{
					{Test: "TestAdds", Path: file, Assertion: `t.Errorf("Add(1, 2) = %d; want 3", got)`}}}},
		{name: "ATestMovedAndRenamedWithTheFunctionItTests",
			files: []lostchecks.File{{file, goFile(goAdds), ""}, {other, "", goFile(strings.ReplaceAll(goAdds, "Add", "Sum"))}},
			want: lostchecks.Report{
				KeptTests: []lostchecks.KeptTest{
					{Test: "TestAdds", Path: file, Relation: lostchecks.Renamed, NowTest: "TestSums", NowPath: other}},
				DroppedAssertions: []lostchecks.DroppedAssertion{
					{Test: "TestAdds", Path: file, Assertion: `t.Errorf("Add(1, 2) = %d; want 3", got)`}}}},
		{name: "ATestFoldedIntoAStandingOne",
			files: []lostchecks.File{{file, goFile(goAdds, goParses), goFile(strings.Replace(goParses, "\trecord, err",
				"\tif got := Add(1, 2); got != 3 {\n\t\tt.Errorf(\"Add(1, 2) = %d; want 3\", got)\n\t}\n\trecord, err", 1))}},
			want: lostchecks.Report{KeptTests: []lostchecks.KeptTest{
				{Test: "TestAdds", Path: file, Relation: lostchecks.Carried, NowTest: "TestParsesEachField", NowPath: file}}}},

		{name: "ASkipOnAStandingTest",
			files: []lostchecks.File{{file, goFile(goAdds), goFile(skipped)}},
			want:  lostchecks.Report{NewSkips: []lostchecks.NewSkip{{Test: "TestAdds", Path: file, Skip: `t.Skip("slow")`}}}},
		{name: "ASkipNamedByATrailer",
			files:    []lostchecks.File{{file, goFile(goAdds), goFile(skipped)}},
			trailers: []string{"Loosened-Check: TestAdds — skipped — took 40 s"},
			want:     lostchecks.Report{NewSkips: []lostchecks.NewSkip{{Test: "TestAdds", Path: file, Skip: `t.Skip("slow")`, Named: true}}}},
		{name: "ASkipOnATestThatMoves",
			files: []lostchecks.File{{file, goFile(goAdds), ""}, {other, "", goFile(skipped)}},
			want: lostchecks.Report{
				NewSkips: []lostchecks.NewSkip{{Test: "TestAdds", Path: other, Skip: `t.Skip("slow")`}},
				KeptTests: []lostchecks.KeptTest{
					{Test: "TestAdds", Path: file, Relation: lostchecks.Moved, NowTest: "TestAdds", NowPath: other}}}},
		{name: "ASkippedTestThatMoves",
			files: []lostchecks.File{{file, goFile(skipped), ""}, {other, "", goFile(skipped)}},
			want: lostchecks.Report{KeptTests: []lostchecks.KeptTest{
				{Test: "TestAdds", Path: file, Relation: lostchecks.Moved, NowTest: "TestAdds", NowPath: other}}}},
		{name: "ASkipThatMovesToAnotherStandingTest",
			files: []lostchecks.File{{file, goFile(skipped, goParses), goFile(goAdds, strings.Replace(goParses, "t.Parallel()", `t.Skip("slow")`, 1))}},
			want:  lostchecks.Report{NewSkips: []lostchecks.NewSkip{{Test: "TestParsesEachField", Path: file, Skip: `t.Skip("slow")`}}}},
		{name: "ANewTestThatArrivesSkipped",
			files: []lostchecks.File{{file, goFile(goParses), goFile(goParses, skipped)}},
			want:  lostchecks.Report{}},
		{name: "ASkipInAStringOrAComment",
			files: []lostchecks.File{{file, goFile(goAdds), goFile(strings.Replace(goAdds, "t.Parallel()", "t.Parallel() // never t.Skip()\n\t_ = `t.Skip(\"slow\")`", 1))}},
			want:  lostchecks.Report{}},

		{name: "AnAssertionDroppedFromAStandingTest",
			files: []lostchecks.File{{file, goFile(goParses), goFile(strings.Replace(goParses, "\t\tt.Errorf(\"Name = %q\", record.Name)\n", "", 1))}},
			want: lostchecks.Report{DroppedAssertions: []lostchecks.DroppedAssertion{
				{Test: "TestParsesEachField", Path: file, Assertion: `t.Errorf("Name = %q", record.Name)`}}}},
		{name: "AnAssertionThatAnotherTestTakesOver",
			files: []lostchecks.File{{file, goFile(goAdds, goParses), goFile(
				strings.Replace(goAdds, "\t}\n}", "\t}\n\tt.Errorf(\"Name = %q\", record.Name)\n}", 1),
				strings.Replace(goParses, "\t\tt.Errorf(\"Name = %q\", record.Name)\n", "", 1))}},
			want: lostchecks.Report{}},

		{name: "AFixtureAndAFileOfNoTests",
			files: []lostchecks.File{{"internal/p/testdata/p_test.go", goFile(goAdds), ""}, {"internal/p/p.go", goFile(goAdds), ""}, {"docs/p.md", goAdds, ""}},
			want:  lostchecks.Report{}},
		{name: "ATestInAFolderAnotherLanguagesToolsWriteTo",
			files: []lostchecks.File{{"internal/coverage/p_test.go", goFile(goAdds), ""}},
			want:  lostchecks.Report{LostTests: []lostchecks.LostTest{{Test: "TestAdds", Path: "internal/coverage/p_test.go"}}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := lostchecks.Compare(langtable.Shipped(), tt.files, tt.trailers)
			if diff := cmp.Diff(tt.want, got, cmpopts.EquateEmpty()); diff != "" {
				t.Errorf("Compare() mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

// languageChange is one file of a language, with what a change of it takes away.
// The change removes the test lost, skips each test of skipped by its line and leaves every other test.
type languageChange struct {
	path, base, head string
	lost             []string
	skipped          map[string]string
	dropped          []string
}

func TestCompare_ReadsTheTestFormsOfEachLanguage(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	changes := map[string][]languageChange{
		"go": {{
			path: "p_test.go",
			base: goFile("func (s *StoreSuite) TestLoads() {\n\ts.Require().NoError(s.store.Load())\n}\n", "func FuzzParse(f *testing.F) {\n\tf.Fuzz(check)\n}\n",
				"func ExampleAdd() {\n\tfmt.Println(Add(1, 2))\n}\n", "func TestMain(m *testing.M) {\n\tos.Exit(m.Run())\n}\n", "func TestSaves(tt *testing.T) {\n}\n"),
			head:    goFile("func (s *StoreSuite) TestLoads() {\n\tdecoder.Skip()\n\ts.T().Skipf(\"no store\")\n}\n", "func TestSaves(tt *testing.T) {\n\ttt.Skip()\n}\n"),
			lost:    []string{"FuzzParse", "ExampleAdd"},
			skipped: map[string]string{"TestLoads": `s.T().Skipf("no store")`, "TestSaves": "tt.Skip()"},
			dropped: []string{"s.Require().NoError(s.store.Load())"},
		}},
		"dotnet": {
			{
				path: "src/Ledger/Checks.cs",
				base: `namespace Ledger;
public class Checks
{
    [Fact]
    public void Adds_numbers() => Assert.Equal(3, Sum.Of(1, 2));

    [Theory]
    [InlineData(new[] { 1, 2 }, "a;b}")]
    public async Task Reads_rows(int[] rows, string text)
    {
        var path = $"{root["a"]}/{text}";
        Assert.Equal(2, await Read(rows, path));
    }

    // [Fact] public void Gone() { }
    [SkippableFact, Trait("Kind", "slow")]
    public void Writes_rows()
    {
        Write(@"C:\rows\").Should().BeTrue();
    }
}
`,
				head: `namespace Ledger;
public class Checks
{
    [Theory(Skip = "flaky")]
    [InlineData(new[] { 1, 2 }, "a;b}")]
    public async Task Reads_rows(int[] rows, string text)
    {
        var path = $"{root["a"]}/{text}";
        Assert.Equal(2, await Read(rows, path));
    }

    [SkippableFact, Trait("Kind", "slow")]
    public void Writes_rows()
    {
        var page = new PageRequest { Skip = 10 };
        Write(@"C:\rows\");
    }
}
`,
				lost:    []string{"Adds_numbers"},
				skipped: map[string]string{"Reads_rows": `[Theory(Skip = "flaky")]`},
				dropped: []string{`Write(@"C:\rows\").Should().BeTrue();`},
			},
			{
				path:    "src/Ledger.Tests/Totals.cs",
				base:    "[TestFixture]\npublic class Totals\n{\n    [Test]\n    public void Sums()\n    {\n        Assert.That(Sum(), Is.EqualTo(3));\n    }\n}\n\npublic class Others\n{\n    [Test]\n    public void Stays()\n    {\n        Assert.Pass();\n    }\n}\n",
				head:    "[Ignore(\"later\")]\n[TestFixture]\npublic class Totals\n{\n    [Test]\n    public void Sums()\n    {\n        Assert.That(Sum(), Is.EqualTo(3));\n    }\n}\n\npublic class Others\n{\n    [Test]\n    public void Stays()\n    {\n        Assert.Pass();\n    }\n}\n",
				skipped: map[string]string{"Sums": `[Ignore("later")]`},
			},
		},
		"python": {
			{
				path: "tests/test_ledger.py",
				base: `"""def test_in_a_docstring(): pass"""


def test_adds():
    assert add(1, 2) == 3


class TestRows:
    @pytest.mark.parametrize(
        "rows",
        [1, 2],
    )
    def test_reads(
        self, rows
    ):
        text = """
unindented
"""
        assert read(rows) == text

    async def test_writes(self):
        with pytest.raises(OSError):
            await write()
`,
				head: `"""def test_in_a_docstring(): pass"""


class TestRows:
    @pytest.mark.skipif(True, reason="slow")
    @pytest.mark.parametrize(
        "rows",
        [1, 2],
    )
    def test_reads(
        self, rows
    ):
        text = """
unindented
"""
        assert read(rows) == text

    async def test_writes(self):
        await write()
`,
				lost:    []string{"test_adds"},
				skipped: map[string]string{"test_reads": `@pytest.mark.skipif(True, reason="slow")`},
				dropped: []string{"with pytest.raises(OSError):"},
			},
			{
				path:    "tests/test_group.py",
				base:    "class TestA:\n    def test_one(self):\n        assert one()\n\n\nclass TestB:\n    def test_two(self):\n        assert two()\n",
				head:    "@unittest.skip(\"later\")\nclass TestA:\n    def test_one(self):\n        assert one()\n\n\nclass TestB:\n    def test_two(self):\n        assert two()\n",
				skipped: map[string]string{"test_one": `@unittest.skip("later")`},
			},
			{
				path:    "tests/test_module.py",
				base:    "import sys\n\n\ndef test_three():\n    assert three()\n",
				head:    "import sys\n\nif sys.platform == \"win32\":\n    pytest.skip(\"posix only\", allow_module_level=True)\n\n\ndef test_three():\n    assert three()\n",
				skipped: map[string]string{"test_three": `pytest.skip("posix only", allow_module_level=True)`},
			},
		},
		"typescript": {
			{
				path: "src/ledger.test.ts",
				base: `describe("ledger", () => {
  it("adds two numbers", () => {
    expect(add(1, 2)).toBe(3)
  })

  it.each([
    [1, (2)],
  ])("reads %i rows", (rows) => {
    const quote = /["'` + "`" + `]/
    expect(read(rows, ` + "`${rows[\"a\"]} `" + `)).toMatch(quote)
  })

  // it("is gone", () => {})
  test.concurrent('writes', async () => {
    await expect(write()).resolves.toBe(true)
    done()
  })
})
`,
				head: `describe("ledger", () => {
  it.each([
    [1, (2)],
  ])("reads %i rows", (rows) => {
    const quote = /["'` + "`" + `]/
    expect(read(rows, ` + "`${rows[\"a\"]} `" + `)).toMatch(quote)
    source.pipe(skip(1))
  })

  test.skip('writes', async () => {
    done()
  })
})
`,
				lost:    []string{"adds two numbers"},
				skipped: map[string]string{"writes": "test.skip('writes', async () => {"},
				dropped: []string{"await expect(write()).resolves.toBe(true)"},
			},
			{
				path: "src/group.spec.tsx",
				base: "describe('a', () => {\n  it('one', () => { render(<p>Don't</p>) })\n})\n\ndescribe('b', () => {\n  it('two', () => { expect(2).toBe(2) })\n})\n" +
					"\ndescribe('c', () => {\n  it('three', () => {})\n})\n\nit('four', () => {})\n\nit('five', ({ skip }) => {\n})\n\nit.each([1])('six %i', () => {})\n",
				head: "describe.skip('a', () => {\n  it('one', () => { render(<p>Don't</p>) })\n})\n\ndescribe('b', () => {\n  it('two', () => { expect(2).toBe(2) })\n})\n" +
					"\ndescribe('c', { skip: true }, () => {\n  it('three', () => {})\n})\n\nit('four', { skip: true }, () => {})\n" +
					"\nit('five', ({ skip }) => {\n  skip(process.env.CI === 'true')\n})\n\nit.each([1])('six %i', { skip: true }, () => {})\n",
				skipped: map[string]string{
					"one":    "describe.skip('a', () => {",
					"three":  "describe('c', { skip: true }, () => {",
					"four":   "it('four', { skip: true }, () => {})",
					"five":   "skip(process.env.CI === 'true')",
					"six %i": "it.each([1])('six %i', { skip: true }, () => {})",
				},
			},
			{
				path: "src/plain.test.js",
				base: "it('adds', () => {})\n",
				lost: []string{"adds"},
			},
		},
		"rust": {{
			path: "src/ledger.rs",
			base: `pub fn first<'a>(text: &'a str) -> &'a str { text }

#[cfg(test)]
mod tests {
    #[test]
    fn adds() {
        assert_eq!(add(1, 2), 3);
    }

    /* #[test] /* nested */ fn gone() {} */
    #[tokio::test(flavor = "multi_thread")]
    async fn reads() -> Result<(), Error> {
        let brace = '}';
        assert!(read(r#"a "quoted" } row"#, brace).await?);
        Ok(())
    }

    #[test]
    fn writes() {
        write();
        assert!(written());
    }
}
`,
			head: `pub fn first<'a>(text: &'a str) -> &'a str { text }

#[cfg(test)]
mod tests {
    #[tokio::test(flavor = "multi_thread")]
    #[ignore = "slow"]
    async fn reads() -> Result<(), Error> {
        let brace = '}';
        assert!(read(r#"a "quoted" } row"#, brace).await?);
        Ok(())
    }

    #[test]
    fn writes() {
        write();
    }
}
`,
			lost:    []string{"adds"},
			skipped: map[string]string{"reads": `#[ignore = "slow"]`},
			dropped: []string{"assert!(written());"},
		}},
	}
	// A language added later must show its forms here too.
	for _, row := range langtable.Shipped().Rows() {
		if row.TestForms != nil && len(changes[row.Name]) == 0 {
			t.Errorf("row %q has test forms and no change here; want one that removes, skips and drops", row.Name)
		}
	}
	for language, files := range changes {
		for _, change := range files {
			t.Run(language+" "+change.path, func(t *testing.T) {
				t.Parallel()
				want := lostchecks.Report{}
				for _, name := range change.lost {
					want.LostTests = append(want.LostTests, lostchecks.LostTest{Test: name, Path: change.path})
				}
				for name, skip := range change.skipped {
					want.NewSkips = append(want.NewSkips, lostchecks.NewSkip{Test: name, Path: change.path, Skip: skip})
				}
				got := lostchecks.Compare(langtable.Shipped(), []lostchecks.File{{Path: change.path, Base: change.base, Head: change.head}}, nil)
				var dropped []string
				for _, assertion := range got.DroppedAssertions {
					dropped = append(dropped, assertion.Assertion)
				}
				if diff := cmp.Diff(change.dropped, dropped, cmpopts.EquateEmpty()); diff != "" {
					t.Errorf("Compare() dropped assertions mismatch (-want +got):\n%s", diff)
				}
				got.DroppedAssertions = nil
				// The expected skips come from a map, which has no order.
				byTest := cmpopts.SortSlices(func(a, b lostchecks.NewSkip) bool { return a.Test < b.Test })
				if diff := cmp.Diff(want, got, cmpopts.EquateEmpty(), byTest); diff != "" {
					t.Errorf("Compare() mismatch (-want +got):\n%s", diff)
				}
			})
		}
	}
}
