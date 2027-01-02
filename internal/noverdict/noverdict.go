// Package noverdict declares the line a test prints when an outside service kept it from a verdict on the code.
// It is the line's sole renderer and sole finder.
//
// The package imports the standard library only.
package noverdict

import "strings"

// Cause is why an outside service kept a test from a verdict.
// It is one of the declared causes.
type Cause string

const (
	// QuotaUsedUp means the service refused the test for a used-up quota.
	QuotaUsedUp Cause = "quota used up"
	// ServiceDown means the service answered with a server error or did not answer.
	ServiceDown Cause = "service down"
)

// Line returns the notice that cause kept the top-level test named test from a verdict.
// detail says on one line what the service did, such as which quota is used up and when it resets.
func Line(cause Cause, test, detail string) string {
	return "no verdict, " + string(cause) + ": " + test + ": " + detail
}

// Find returns the cause and the detail of the last notice of the top-level test named test in log.
// It returns false when log holds none.
// A test runner may have printed its own text ahead of the notice on its line.
func Find(log, test string) (cause Cause, detail string, ok bool) {
	last := -1
	for _, candidate := range []Cause{QuotaUsedUp, ServiceDown} {
		opening := Line(candidate, test, "")
		if at := strings.LastIndex(log, opening); at > last {
			last = at
			cause = candidate
			detail, _, _ = strings.Cut(log[at+len(opening):], "\n")
		}
	}
	return cause, strings.TrimSpace(detail), last >= 0
}
