// Package pollkit polls a condition for a test until it holds or a timeout passes.
//
// WaitFor fails the test when the time passes; Until reports it and leaves the verdict to the test.
// A test that polls takes the loop from one of them, never from a ticker or a timer in a select.
// Until waits between checks in time.Sleep, which the cost measurement samples as the run's sleep time;
// a goroutine blocked on a timer in a select or a channel receive goes uncounted.
// The kit imports the standard library only.
package pollkit

import (
	"testing"
	"time"
)

// WaitFor calls done every interval until it reports true, and fails the test at once when timeout passes first.
// what names the awaited condition in that failure, such as "the server to exit".
func WaitFor(tb testing.TB, timeout, interval time.Duration, what string, done func() bool) {
	tb.Helper()
	if !Until(timeout, interval, done) {
		tb.Fatalf("timed out after %s waiting for %s", timeout, what)
	}
}

// Until calls done every interval until it reports true, and reports whether it did before timeout passed.
// It calls done once more after the last wait, so a timeout of zero makes one check and no wait.
func Until(timeout, interval time.Duration, done func() bool) bool {
	deadline := time.Now().Add(timeout)
	for !done() {
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(interval)
	}
	return true
}
