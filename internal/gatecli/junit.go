// junit.go reads the JUnit XML results file one invocation of a JUnit tier writes, such as pytest's or vitest's.
// The tier's counts and failures come from a file the gate asked for.
// They never come from console text, whose shape plugins and verbosity change.

package gatecli

import (
	"encoding/xml"
	"fmt"
	"os"
)

// junitResults is what one JUnit XML results file reports.
type junitResults struct {
	counts   tierCounts
	failures []runFailure
	// nodes are the names of the test cases that were not skipped, as a failed test's name is, in file order.
	nodes []string
	// cases are the file's test cases, in file order.
	cases []junitTestCase
	// failedSuites are the names of the testsuite elements that record a failure or an error, in file order.
	failedSuites []string
	// rootFailed says that the file's root element counts a failure or an error.
	rootFailed bool
}

// junitFile is the part of a JUnit XML results file the gate reads.
// The root is a testsuites element holding testsuite elements, or a testsuite element itself.
type junitFile struct {
	XMLName  xml.Name
	Failures int             `xml:"failures,attr"`
	Errors   int             `xml:"errors,attr"`
	Suites   []junitSuite    `xml:"testsuite"`
	Cases    []junitTestCase `xml:"testcase"`
}

// junitSuite is one testsuite element of a JUnit XML results file.
// A suite named by its test file's path can count a failure of the file that no test case records.
// It may hold suites of its own.
type junitSuite struct {
	Name     string          `xml:"name,attr"`
	Failures int             `xml:"failures,attr"`
	Errors   int             `xml:"errors,attr"`
	Cases    []junitTestCase `xml:"testcase"`
	Suites   []junitSuite    `xml:"testsuite"`
}

// junitTestCase is one testcase element, the result of one test or of one collection failure.
type junitTestCase struct {
	Classname string        `xml:"classname,attr"`
	Name      string        `xml:"name,attr"`
	Failure   *junitProblem `xml:"failure"`
	Error     *junitProblem `xml:"error"`
	Skipped   *struct{}     `xml:"skipped"`
}

// junitProblem is a failure or error element: the cause a test or a collection failed with.
type junitProblem struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

// foreignRootError is the root element of an XML results file of another format than JUnit's, such as a runner's own.
type foreignRootError string

// Error implements error.
func (e foreignRootError) Error() string {
	return fmt.Sprintf("its root element is <%s>, and a JUnit XML file's is <testsuites> or <testsuite>", string(e))
}

// readJUnitResults returns what the JUnit XML results file at path reports: the test counts, the failed tests,
// and the names of the test cases that were not skipped.
// It also returns the names of the suites that record a failure or an error, and whether the root element counts one.
// A test case holding a failure or error element counts as failed, one holding a skipped element as skipped,
// and any other as passed.
// A failed test is named `<classname>.<name>`.
// When the classname is empty, as pytest writes a collection error, the name is `<name>` alone.
// vitest's classname is the test file's path and its name the test's full title.
// Each failure keeps the first failureKeptLines non-empty lines of the element's message and text,
// and counts the rest as dropped.
// An XML file of another format gives a foreignRootError.
func readJUnitResults(path string) (junitResults, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return junitResults{}, err
	}
	var file junitFile
	if err := xml.Unmarshal(data, &file); err != nil {
		return junitResults{}, fmt.Errorf("decode %s: %w", path, err)
	}
	if root := file.XMLName.Local; root != "testsuites" && root != "testsuite" {
		return junitResults{}, foreignRootError(root)
	}
	results := junitResults{cases: file.Cases, rootFailed: file.Failures > 0 || file.Errors > 0}
	for _, suite := range file.Suites {
		results.addSuite(suite)
	}
	for _, testCase := range results.cases {
		results.counts.discovered++
		if testCase.Skipped == nil {
			results.nodes = append(results.nodes, testCase.node())
		}
		problem := testCase.Failure
		if problem == nil {
			problem = testCase.Error
		}
		switch {
		case problem != nil:
			results.counts.failed++
			lines := nonEmptyLines(problem.Message, problem.Text)
			kept := min(len(lines), failureKeptLines)
			results.failures = append(results.failures, runFailure{test: testCase.node(), lines: lines[:kept], dropped: len(lines) - kept})
		case testCase.Skipped != nil:
			results.counts.skipped++
		default:
			results.counts.passed++
		}
	}
	return results, nil
}

// addSuite adds the test cases of suite and of the suites inside it, and the names of those that record a failure.
func (r *junitResults) addSuite(suite junitSuite) {
	r.cases = append(r.cases, suite.Cases...)
	if suite.Failures > 0 || suite.Errors > 0 {
		r.failedSuites = append(r.failedSuites, suite.Name)
	}
	for _, inner := range suite.Suites {
		r.addSuite(inner)
	}
}

// node returns the name the failure report gives the test case.
func (c junitTestCase) node() string {
	if c.Classname == "" {
		return c.Name
	}
	return c.Classname + "." + c.Name
}
