// checkedcall_test.go enforces the gitexec Checked-Call Invariant for non-test source under internal/ and cmd/.
// A raw gitexec.RunGit or r.run( call there must carry an adjacent //gitexec:raw marker.
// See `PATTERN-gitrepo-client-boundary`.

package main

import (
	"fmt"
	"path"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
	"github.com/google/go-cmp/cmp"
)

// checkedCallRawTokens are the raw substrings a non-test .go file under internal/ or cmd/ may contain.
// Each line with one needs an adjacent //gitexec:raw marker.
// gitexec.RunGit has no trailing paren, so a doc-comment mention also counts as a site needing acknowledgement.
// r.run( keeps its paren because the checked method, runChecked, contains r.run as a substring.
// The longer spellings match only the raw calls; a shorter gitexec.Run or r.run would also match the checked calls.
// The scan is a raw-substring match, not an AST walk, so it misses a call whose token is split across lines.
// It also cannot tell a new raw call a few lines inside an already marked region from the call the marker justifies,
// so a diff touching such a region needs a manual review.
var checkedCallRawTokens = []string{
	"gitexec.RunGit",
	"r.run(",
}

// checkedCallPinnedRawSites pins the number of raw sites this invariant permits in each package.
// It is keyed by module-relative, slash-separated package directory.
// A package with no entry may hold no raw site.
var checkedCallPinnedRawSites = map[string]int{
	"internal/gitrepo":     5, // run's own body, Pull, Fetch's plain call, Fetch's pruning call, ExcludePatterns' config read
	"internal/commentlint": 1, // changedGoFiles' cat-file probe of an untracked path at the base

	"internal/gitrepo/internal/gitoracle": 6, // CurrentSHA, SHAExists, ChangedFilesSince, CurrentBranch, HeadRef, verifyQuiet
}

// checkedCallScanRoots are the module-relative directories this guard walks.
// cmd/ is walked too, though it is meant to carry no pinned raw sites.
// A command package that calls gitexec.RunGit or a bespoke r.run( helper bypasses the checked entry point.
var checkedCallScanRoots = scankit.SourceRoots()

// checkedCallMinScannedFiles is the minimum file count this guard's walk of the scan roots must reach.
// It sits far below the non-test .go file count under those roots and above zero,
// so a misconfigured walk fails loudly rather than passing on a near-empty scan.
const checkedCallMinScannedFiles = 200

//lym:guard
//lym:only darn-guards finalize
func TestCheckedCallInvariant_RawSitesMarkedAndPinned(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	var markerFailures []string
	pkgRawCounts := map[string]int{}

	scanned := scankit.Walk(t, scankit.Options{Roots: checkedCallScanRoots}, func(f *scankit.File) {
		pkg := path.Dir(f.Rel)
		lines := strings.Split(string(f.Data), "\n")

		for i, line := range lines {
			// A comment-only line that names a token in prose is not a call site and needs no marker.
			if strings.HasPrefix(strings.TrimSpace(line), "//") {
				continue
			}

			matchedToken := ""
			for _, tok := range checkedCallRawTokens {
				if strings.Contains(line, tok) {
					matchedToken = tok
					break
				}
			}
			if matchedToken == "" {
				continue
			}

			markerHere := strings.Contains(line, "//gitexec:raw")
			markerAbove := i > 0 && strings.Contains(lines[i-1], "//gitexec:raw")
			if !markerHere && !markerAbove {
				markerFailures = append(markerFailures, fmt.Sprintf(
					"%s:%d: contains raw token %q with no adjacent //gitexec:raw marker (same line or the line immediately above) — mark it with the justification if the raw form is correct here, or migrate the call to the checked entry point",
					f.Rel, i+1, matchedToken,
				))
				continue
			}

			pkgRawCounts[pkg]++
		}
	})

	scankit.RequireFloor(t, scanned, checkedCallMinScannedFiles, "checked-call guard")

	sort.Strings(markerFailures)
	if len(markerFailures) > 0 {
		t.Errorf("`PATTERN-gitrepo-client-boundary` violated: unmarked raw call site(s):\n%s", strings.Join(markerFailures, "\n"))
	}

	if diff := cmp.Diff(checkedCallPinnedRawSites, pkgRawCounts); diff != "" {
		t.Errorf("`PATTERN-gitrepo-client-boundary` violated: per-package raw-site count drifted from the pinned map (-pinned +found):\n%s\nif a new raw site is deliberate, add its //gitexec:raw marker and add or update its package's entry in checkedCallPinnedRawSites", diff)
	}
}

//testtiming:keep proves the TestCheckedCallInvariant_RawSitesMarkedAndPinned guard's token spellings stay distinct from the three token guards it is contrasted with
func TestCheckedCallInvariant_TokenSpellingsDoNotCollide(t *testing.T) {
	tiergate.Require(t, 0)
	if strings.Contains("r.runChecked(msg)", "r.run(") {
		t.Error(`the "r.run(" token unexpectedly matches an r.runChecked( call — this would demand a //gitexec:raw marker at every migrated gitrepo call site`)
	}
	if strings.Contains("gitexec.Run(args, cwd)", "gitexec.RunGit") {
		t.Error(`the "gitexec.RunGit" token unexpectedly matches a gitexec.Run( call — this would demand a //gitexec:raw marker at every migrated call site`)
	}
}
