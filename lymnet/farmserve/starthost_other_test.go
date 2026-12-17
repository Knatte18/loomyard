//go:build !unix

// starthost_other_test.go stands in for the test host where no farm mode can be served.

package farmserve_test

// serveFarmMode serves no mode: the job stand-in a farm mode needs builds on unix alone.
func serveFarmMode([]string) (int, bool) {
	return 0, false
}
