// verifiedtree_test.go enforces `PATTERN-gate-slot`: every plan-verify site goes through verifytree.Verify,
// so that no site verifies a dirty tree or skips without the record.
// It is a tripwire for a bypass or the retired verify-pending marker, not for every way a verify could be spelled.

package main

import (
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// planVerifySites are the production files that run the plan's verify command, each of which must call verifytree.Verify.
var planVerifySites = []string{
	"internal/loomshed/verifygate.go",
	"internal/landingshed/verifygate.go",
	"internal/loomshed/redfirstgate.go",
	"internal/weaverengine/strand.go",
	"internal/weaverengine/verify.go",
}

// verifyRunAllowed gives the reason of each file outside internal/verifytree that may call verifyrun.Run or RunIn.
var verifyRunAllowed = map[string]string{
	"internal/cardverify/runner.go":          "reruns a card's own **Verify:** command, which is not a plan-verify site",
	"internal/battencli/land.go":             "runs the landing config's deploy command in the prime after a pull and the Command rows' commands, neither of which verifies a tree",
	"internal/languageconfig/renamecheck.go": "runs the language config's rename check commands, which prove a rename tool runs and verify no tree",
	"internal/sourceformat/tool.go":          "runs a program that rewrites named source files, which verifies no tree",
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

//lym:guard
//lym:watch internal/weaverengine/strand.go internal/weaverengine/verify.go internal/loomshed/verifygate.go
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
				if !callsAny(f.Data, "GateConfig:") {
					t.Errorf("`PATTERN-gate-slot` violated: %s is a plan-verify site and does not pass a GateConfig to verifytree.Verify", site)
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

//lym:guard
//lym:only darn-guards finalize
func TestVerifiedTree_NoOtherVerifyRunCaller(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	allowedSeen := map[string]bool{}
	scanned := scankit.Walk(t, scankit.Options{Roots: scankit.SourceRoots()}, func(f *scankit.File) {
		if strings.HasPrefix(f.Rel, "internal/verifytree/") || !callsAny(f.Data, "verifyrun.Run(") && !callsAny(f.Data, "verifyrun.RunIn(") {
			return
		}
		if _, ok := verifyRunAllowed[f.Rel]; ok {
			allowedSeen[f.Rel] = true
			return
		}
		t.Errorf("`PATTERN-gate-slot` violated: %s calls verifyrun.Run or RunIn; a plan verify goes through verifytree.Verify", f.Rel)
	})
	scankit.RequireFloor(t, scanned, 20, "verified-tree verifyrun scan")
	for rel := range verifyRunAllowed {
		if !allowedSeen[rel] {
			t.Errorf("verifyRunAllowed names %s, which no longer calls verifyrun.Run or RunIn; drop the entry", rel)
		}
	}
}

//lym:guard
//lym:only darn-guards finalize
func TestVerifiedTree_NoRetiredMarker(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	scanned := scankit.Walk(t, scankit.Options{Roots: scankit.SourceRoots()}, func(f *scankit.File) {
		if callsAny(f.Data, retiredMarkerName) {
			t.Errorf("`PATTERN-gate-slot` violated: %s names the retired %s marker", f.Rel, retiredMarkerName)
		}
	})
	scankit.RequireFloor(t, scanned, 20, "verified-tree retired-marker scan")
}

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
