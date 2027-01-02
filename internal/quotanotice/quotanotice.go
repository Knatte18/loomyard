// Package quotanotice declares the line a test prints when an outside service's used-up quota kept it from a verdict.
// It is the line's sole renderer and sole finder.
//
// The package imports the standard library only.
package quotanotice

import "strings"

// prefix opens the notice; a test runner may print its own text ahead of it on the line.
const prefix = "no verdict, quota used up: "

// Line returns the notice of the top-level test named test.
// quota says on one line which quota is used up and when it resets.
func Line(test, quota string) string {
	return prefix + test + ": " + quota
}

// Find returns what the last notice of the top-level test named test in log says of the quota.
// It returns false when log holds none.
func Find(log, test string) (quota string, ok bool) {
	opening := Line(test, "")
	at := strings.LastIndex(log, opening)
	if at < 0 {
		return "", false
	}
	quota, _, _ = strings.Cut(log[at+len(opening):], "\n")
	return strings.TrimSpace(quota), true
}
