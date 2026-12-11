// verifiedtree_test.go enforces `PATTERN-gate-slot`:
// every plan-verify site goes through verifytree.Verify.
// That keeps any site from verifying a dirty tree or skipping without the record.
// It is a tripwire over production source: it scans each line for a substring and skips comment-only lines.
// It catches a site that bypasses verifytree.Verify or brings back the retired verify-pending marker.
// It does not catch every way a verify could be spelled.

package main

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// planVerifySites are the production files that run the plan's verify command, each of which must call verifytree.Verify.
var planVerifySites = []string{
	"internal/websterengine/verifygate.go",
	"internal/loomshed/verifygate.go",
	"internal/webstercli/verify.go",
	"internal/landingshed/verifygate.go",
	"internal/loomshed/redfirstgate.go",
	"internal/weaverengine/strand.go",
	"internal/weaverengine/verify.go",
}

// verifyRunAllowed names the files outside internal/verifytree that may call verifyrun.Run, each with its reason.
var verifyRunAllowed = map[string]string{
	"internal/cardverify/runner.go":          "reruns a card's own **Verify:** command, which is not a plan-verify site",
	"internal/battencli/land.go":             "runs the landing config's deploy command in the prime after a pull and the Command rows' commands, neither of which verifies a tree",
	"internal/languageconfig/renamecheck.go": "runs the language config's rename check commands, which prove a rename tool runs and verify no tree",
	"internal/sourceformat/format.go":        "runs a language's formatting program over named files, which verifies no tree",
}

const retiredMarkerName = "verify-pending"

// codeLines returns data's lines that are not comment-only.
func codeLines(data []byte) []string {
	var lines []string
	for _, l := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "//") {
			continue
		}
		lines = append(lines, l)
	}
	return lines
}

// callsAny reports whether any of data's code lines contains token.
func callsAny(data []byte, token string) bool {
	for _, l := range codeLines(data) {
		if strings.Contains(l, token) {
			return true
		}
	}
	return false
}

// TestVerifiedTree_PlanVerifySitesCallVerify fails when a plan-verify site does not call or hold verifytree.Verify.
// It also fails a site whose code lines contain neither `Hold:` nor `.Hold =`,
// so a site that drops its pause hold trips it.
// A narrowed gate runs it only when a plan-verify site or scankit changes; a whole gate always runs it.
//
//lym:guard
//lym:watch internal/websterengine/verifygate.go internal/loomshed/verifygate.go internal/webstercli/verify.go
//lym:watch internal/landingshed/verifygate.go internal/loomshed/redfirstgate.go internal/testkit/scankit/*.go
func TestVerifiedTree_PlanVerifySitesCallVerify(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	seen := map[string]bool{}
	scankit.Walk(t, scankit.Options{Roots: []string{"internal"}}, func(f *scankit.File) {
		for _, site := range planVerifySites {
			if f.Rel == site {
				seen[site] = true
				// The token has no paren, so a site holding verifytree.Verify as a seam value also passes.
				if !callsAny(f.Data, "verifytree.Verify") {
					t.Errorf("`PATTERN-gate-slot` violated: %s is a plan-verify site and does not call verifytree.Verify", site)
				}
				if !callsAny(f.Data, "Hold:") && !callsAny(f.Data, ".Hold =") {
					t.Errorf("`PATTERN-gate-slot` violated: %s is a plan-verify site and does not pass a Hold to verifytree.Verify", site)
				}
			}
		}
	})
	for _, site := range planVerifySites {
		if !seen[site] {
			t.Errorf("plan-verify site %s was not found; update planVerifySites if it moved", site)
		}
	}
}

// TestVerifiedTree_NoOtherVerifyRunCaller fails when a production file outside internal/verifytree calls verifyrun.Run.
//
//lym:guard
//lym:only darn-guards parent-align finalize
func TestVerifiedTree_NoOtherVerifyRunCaller(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	allowedSeen := map[string]bool{}
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal", "cmd"}}, func(f *scankit.File) {
		if strings.HasPrefix(f.Rel, "internal/verifytree/") || !callsAny(f.Data, "verifyrun.Run(") {
			return
		}
		if _, ok := verifyRunAllowed[f.Rel]; ok {
			allowedSeen[f.Rel] = true
			return
		}
		t.Errorf("`PATTERN-gate-slot` violated: %s calls verifyrun.Run; a plan verify goes through verifytree.Verify", f.Rel)
	})
	scankit.RequireFloor(t, scanned, 20, "verified-tree verifyrun scan")
	for rel := range verifyRunAllowed {
		if !allowedSeen[rel] {
			t.Errorf("verifyRunAllowed names %s, which no longer calls verifyrun.Run; drop the entry", rel)
		}
	}
}

// TestVerifiedTree_NoRetiredMarker fails when a production file names the retired verify-pending marker.
//
//lym:guard
//lym:only darn-guards parent-align finalize
func TestVerifiedTree_NoRetiredMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scanned := scankit.Walk(t, scankit.Options{Roots: []string{"internal", "cmd"}}, func(f *scankit.File) {
		if callsAny(f.Data, retiredMarkerName) {
			t.Errorf("`PATTERN-gate-slot` violated: %s names the retired %s marker", f.Rel, retiredMarkerName)
		}
	})
	scankit.RequireFloor(t, scanned, 20, "verified-tree retired-marker scan")
}

// TestVerifiedTree_ScanHelpersFireOnOffendingStayQuietOnCompliant proves the scan helpers fire on offending source.
// It also proves they stay quiet on compliant or commented source.
//
//testtiming:keep proves the scan helpers of the TestVerifiedTree_* guards fire on an offending source and stay quiet on a compliant or commented one
func TestVerifiedTree_ScanHelpersFireOnOffendingStayQuietOnCompliant(t *testing.T) {
	tiergate.Require(t, 0)
	tests := []struct {
		name  string
		src   string
		token string
		want  bool
	}{
		{name: "direct call", src: "code, err := verifyrun.Run(ctx, cmd, dir, w)\n", token: "verifyrun.Run(", want: true},
		{name: "comment-only mention", src: "// calls verifyrun.Run( for a card\n", token: "verifyrun.Run(", want: false},
		{name: "retired marker in code", src: "name := \"verify-pending\"\n", token: retiredMarkerName, want: true},
		{name: "retired marker in a comment", src: "\t// the retired verify-pending marker\n", token: retiredMarkerName, want: false},
	}
	for _, tt := range tests {
		if got := callsAny([]byte(tt.src), tt.token); got != tt.want {
			t.Errorf("%s: callsAny = %v; want %v", tt.name, got, tt.want)
		}
	}
}
