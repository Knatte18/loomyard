//go:build !linux

// probe_other_test.go refuses the probe on a platform that runs no area.

package areacli_test

import "fmt"

// runProbe reports that no probe runs here.
func runProbe([]string) int {
	fmt.Println("no area runs on this platform")
	return 1
}
