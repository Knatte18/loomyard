package loomcli

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/lymcwd"
	"github.com/Knatte18/loomyard/internal/shedrun"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// TestDriverReportPath asserts the composed report path under a fixed clock and rand seam.
// It also asserts the shape of the production random source.
//
//testtiming:keep pins the report path composed under the drive-reports directory with a timestamp ahead of the random part, differing across two calls under a frozen clock, and the production random source returning four lowercase hex characters; the covering integration test only runs the composer
func TestDriverReportPath(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	l := &lymcwd.Location{}
	now := func() time.Time { return time.Date(2026, 9, 20, 12, 0, 0, 0, time.UTC) }

	// Two calls under a frozen clock must produce two different paths.
	// A test that advances the clock between calls would prove only that the timestamp varies:
	// it would pass against a composer with no random component at all.
	// This is the only case that can fail against a composer missing the random half,
	// and the collision it guards fires under the automated relaunch.
	seq := []string{"aaaa", "bbbb"}
	i := 0
	stubRand := func() string {
		v := seq[i]
		i++
		return v
	}
	if got1, got2 := driverReportPath(l, "self", now, stubRand), driverReportPath(l, "self", now, stubRand); got1 == got2 {
		t.Errorf("driverReportPath() under a frozen clock produced the same path twice: %q -- a same-second relaunch would collide against Spec.validate's pre-existing-file refusal", got1)
	}

	want := filepath.Join(shedrun.DriveReportsDir(l, "self"), "drive-report-20260920-120000-cafe.md")
	if got := driverReportPath(l, "self", now, func() string { return "cafe" }); got != want {
		t.Errorf("driverReportPath() = %q; want %q", got, want)
	}

	if got := newDriverReportRand()(); len(got) != 4 || strings.Trim(got, "0123456789abcdef") != "" {
		t.Errorf("newDriverReportRand()() = %q; want four lowercase hex characters", got)
	}
}
