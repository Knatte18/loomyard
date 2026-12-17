// Package tiercheck selects at run time which tiers' tests a test binary of this module runs.
// The module has a check of its own because it is a module apart from lym and cannot import lym's internal packages.
//
// The selection comes from the environment variable EnvVar names:
// one tier number, such as `1`, or an inclusive range, such as `0-2`.
// An unset or empty variable selects tier0 alone, the offline tier a plain `go test` runs.
// Every Test, Benchmark and Fuzz function opens with Require, which skips it when the selection does not hold its tier.
package tiercheck

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
)

// EnvVar names the environment variable that carries the tier selection.
const EnvVar = "LYM_TEST_TIER"

// Require skips t unless the selection holds tier, and fails it when the selection does not parse.
func Require(t testing.TB, tier int) {
	t.Helper()
	low, high, err := selected()
	if err != nil {
		t.Fatal(err)
	}
	if tier < low || tier > high {
		t.Skipf("tier%d test; %s selects %d-%d", tier, EnvVar, low, high)
	}
}

// selected returns the inclusive range of tiers EnvVar names, tier0 alone when it is unset or empty.
// A value is an error when it is neither a tier number nor a range `<low>-<high>` with low at most high.
// The error names the variable and its value.
func selected() (low, high int, err error) {
	value := strings.TrimSpace(os.Getenv(EnvVar))
	if value == "" {
		return 0, 0, nil
	}
	lowText, highText, isRange := strings.Cut(value, "-")
	if !isRange {
		highText = lowText
	}
	low, lowErr := strconv.Atoi(lowText)
	high, highErr := strconv.Atoi(highText)
	if lowErr != nil || highErr != nil || low < 0 || high < low {
		return 0, 0, fmt.Errorf("tiercheck: %s=%q; want a tier number such as 1 or a range such as 0-2", EnvVar, value)
	}
	return low, high, nil
}
