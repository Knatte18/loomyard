// rawgitmutation_test.go machine-checks the Fabric Git Invariant of `PATTERN-fabric-boundary`.
// It covers internal/weaverengine.
// Its production source never constructs a raw gitrepo handle or calls gitexec.Run directly.
// The grandfathered read-only exemptions are on this file's allowlist.
//
// The guard bans the tokens `gitrepo.New(`, `gitrepo.NewBare(` and `gitexec.Run(`, not per-verb method names.
// A verb-name ban would flag legitimate calls to mutating verbs, such as `.ResetHard(` on an engine-declared interface.
// It would also miss a raw `gitexec.Run(` bypass, which carries no method token.

package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// rawGitMutationScanPackages lists the module-relative package subtrees this guard walks.
var rawGitMutationScanPackages = []string{
	"internal/weaverengine",
}

// rawGitMutationBannedTokens lists the raw substrings that a non-test .go file in the scanned packages must not contain.
// A file is exempt only when it is on the allowlist.
var rawGitMutationBannedTokens = []string{
	"gitrepo.New(",
	"gitrepo.NewBare(",
	"gitexec.Run(",
}

// rawGitMutationAllowlist maps the module-relative, slash-separated path of each exempt file to its reason.
// Its entries are the read-only exemptions to the Fabric Git Invariant in internal/weaverengine.
var rawGitMutationAllowlist = []scankit.Entry{
	{Key: "internal/weaverengine/gitreads.go", Why: "grandfathered read-only exemptions — via gitrepo.New and the checked gitexec.Run it only reads commits, trees, the index and the working tree, for the questions its Git interface declares"},
	{Key: "internal/weaverengine/verify.go", Why: "cardHint reads the files changed since a commit through gitrepo.New, and mutates nothing"},
}

// rawGitMutationMinScannedFiles is the floor below which a scan counts as vacuous.
// A count under it means the walk is misconfigured, not that the package shrank.
const rawGitMutationMinScannedFiles = 4

// TestNoRawGitMutation_WeaverProductionSource walks the non-test .go files of internal/weaverengine.
// It fails if one contains the raw substring "gitrepo.New(", "gitrepo.NewBare(" or "gitexec.Run(" and is not allowlisted.
// Those tokens are the construction and call forms a raw, fabric-bypassing git mutation carries.
// A narrowed gate runs it only when a file under internal/weaverengine or scankit changes; a whole gate always runs it.
//
//lym:guard
//lym:watch internal/weaverengine/*.go internal/weaverengine/*/*.go internal/testkit/scankit/*.go
func TestNoRawGitMutation_WeaverProductionSource(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	allow := scankit.NewAllowlist(rawGitMutationAllowlist)

	var scanned int
	var failures []string

	for _, pkgRel := range rawGitMutationScanPackages {
		scanned += scankit.Walk(t, scankit.Options{Roots: []string{pkgRel}}, func(f *scankit.File) {
			if allow.Allowed(f.Rel) {
				return
			}
			content := string(f.Data)
			for _, tok := range rawGitMutationBannedTokens {
				if strings.Contains(content, tok) {
					failures = append(failures, fmt.Sprintf(
						"%s: contains banned raw-git-mutation token %q — mutating git in this package must dispatch through internal/fabricengine's code-side methods (see `PATTERN-fabric-boundary`), or add a rawGitMutationAllowlist entry in cmd/lym/rawgitmutation_test.go with a reason if this is a new grandfathered read-only exemption",
						f.Rel, tok,
					))
				}
			}
		})
	}

	scankit.RequireFloor(t, scanned, rawGitMutationMinScannedFiles, "raw git mutation guard")
	allow.RequireNoStale(t)

	if len(failures) > 0 {
		t.Errorf("`PATTERN-fabric-boundary` violated:\n%s", strings.Join(failures, "\n"))
	}
}
