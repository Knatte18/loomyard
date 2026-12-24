// uncontainedwrite_test.go bans raw filesystem-write calls in internal/fabricengine's production source,
// outside a per-file allowlist.
// Keep the banned tokens os.-qualified: a bare `WriteFile(` would also match the contained `root.WriteFile(`.
// A raw write added to an allowlisted file is not caught,
// and an entry covers one audited class of call, not a blanket exemption for future writes in that file.

package main

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// uncontainedWriteScanPackages lists the module-relative package subtrees the guard scans.
var uncontainedWriteScanPackages = []string{
	"internal/fabricengine",
}

// uncontainedWriteBannedTokens are the raw substrings a scanned non-test .go file may contain only if allowlisted.
// Each names a raw filesystem-write call.
// Such a call resolves a caller-derived path itself and follows a symlink planted on it.
var uncontainedWriteBannedTokens = []string{
	"os.MkdirAll(",
	"os.Mkdir(",
	"os.WriteFile(",
	"os.Create(",
	"os.OpenFile(",
	"os.Symlink(",
	"os.Link(",
}

// uncontainedWriteAllowlist maps each allowlisted file to the reason its raw writes are safe.
// Keys are module-relative, slash-separated paths.
// Most reasons rest on a git-owned path, never derived from an operator slug,
// or on a directory fabric created from a contained minter.
// A write into such a directory is race-only: a same-UID race after creation could redirect it, never a static pre-plant.
var uncontainedWriteAllowlist = []scankit.Entry{
	{Key: "internal/fabricengine/hook.go", Why: "InstallPostCheckoutHook creates lym's own git hooks directory under the per-user " +
		"lym state directory, a path never derived from an operator slug or a hub, and replaces the hook there through a " +
		"same-directory CreateTemp+Rename; redirecting it would require " +
		"compromising the operator's own state directory, outside the hub-symlink threat model"},
	{Key: "internal/fabricengine/gitexclude.go", Why: "mutateGitExclude's os.MkdirAll(excludeDir) creates the git-owned .git/info directory " +
		"resolved by git rev-parse --git-path info/exclude; the file replacement itself is a same-directory CreateTemp+Rename under " +
		"a repo-wide flock, never a caller-derived path"},
	{Key: "internal/fabricengine/clone.go", Why: "the records store directory of a one-repository hub is made by a bare os.Mkdir " +
		"directly under the hub createExclusiveDir (os.Root) minted in this same CloneHub call — race-only, not statically pre-plantable"},
	{Key: "internal/fabricengine/cloneflow.go", Why: "the hub scratch directory (in the Bolt checkout's .lym) is created in " +
		"the Bolt checkout worktree containedWorktreeAdd just added, not the bare hub createExclusiveDir (os.Root) minted, in this " +
		"same CloneHub call — race-only, not statically pre-plantable"},
	{Key: "internal/fabricengine/codebinding.go", Why: "the code-side binding writer writes the code-side binding file into the Bolt checkout records worktree fabric created via " +
		"containedWorktreeAdd; it is committed onto the records main branch by the caller, and the board directory is fabric-owned, never a " +
		"caller-derived slug path"},
	{Key: "internal/fabricengine/shortnamebinding.go", Why: "WriteShortname writes .lym-shortname into the Bolt checkout records worktree fabric created via " +
		"containedWorktreeAdd; it is committed onto the records main branch by the caller, and the board directory is fabric-owned, never a " +
		"caller-derived slug path"},
	{Key: "internal/fabricengine/recordsgit.go", Why: "the lock-directory helper's os.MkdirAll creates the lock directory inside the records worktree " +
		"root fabric created via containedWorktreeAdd; race-only, not statically pre-plantable"},
	{Key: "internal/fabricengine/junctionnames.go", Why: "BoltLockPath's os.MkdirAll creates the never-tracked lock directory under the Bolt checkout " +
		"root the caller passes, a directory fabric created via containedWorktreeAdd; race-only, not statically pre-plantable"},
	{Key: "internal/fabricengine/originreconcilemoves.go", Why: "tryPrimeLock's os.MkdirAll creates the hub-scoped ephemeral run-lock directory under the prime's .lym, " +
		"the same directory batten's own prime lock creates, so the try-acquire has a file to lock; " +
		"the path is the installed run-lock seam's, shed's prime run-lock path in every lym process and test binary, " +
		"and only the installer and SetRunLocks set that seam"},
	{Key: "internal/fabricengine/junction.go", Why: "seedLymJunction's os.MkdirAll(target) materialises a junction's records-side target inside the " +
		"records worktree fabric created via containedWorktreeAdd, and the code-side junction LINKS route through fslink; race-only " +
		"(add.go refuses a pre-existing worktree path), not statically pre-plantable"},
	{Key: "internal/fabricengine/scratchlink.go", Why: "the scratch step's os.MkdirAll creates the scratch target and its parent inside the pair's records " +
		"worktree, built from RecordsWorktreePath, and the root link itself goes through fslink, as junction.go's seedLymJunction does; " +
		"race-only, not statically pre-plantable"},
}

// uncontainedWriteMinScannedFiles is the floor on the files the guard must scan.
// It sits comfortably below the package's production file count and above zero.
// It catches a misconfigured walk without tracking file-count churn.
const uncontainedWriteMinScannedFiles = 30

//lym:guard
//lym:watch internal/fabricengine/*.go internal/fabricengine/*/*.go internal/testkit/scankit/*.go
func TestNoUncontainedWrite_FabricengineProductionSource(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	allow := scankit.NewAllowlist(uncontainedWriteAllowlist)

	var scanned int
	var failures []string

	for _, pkgRel := range uncontainedWriteScanPackages {
		scanned += scankit.Walk(t, scankit.Options{Roots: []string{pkgRel}}, func(f *scankit.File) {
			if allow.Allowed(f.Rel) {
				return
			}
			content := string(f.Data)
			for _, tok := range uncontainedWriteBannedTokens {
				if strings.Contains(content, tok) {
					failures = append(failures, fmt.Sprintf(
						"%s: contains raw filesystem-write primitive %q — a write to a hub-relative or caller-derived path must route through an os.Root rooted at the hub (see internal/fabricengine/hubworkspace_write.go's writeHubWorkspace), or add a uncontainedWriteAllowlist entry in cmd/lym/uncontainedwrite_test.go with a reason if this is a new audited safe site",
						f.Rel, tok,
					))
				}
			}
		})
	}

	scankit.RequireFloor(t, scanned, uncontainedWriteMinScannedFiles, "uncontained-write guard")
	allow.RequireNoStale(t)

	if len(failures) > 0 {
		t.Errorf("write-side containment guard violated — raw filesystem-write primitive outside the os.Root chokepoint:\n%s", strings.Join(failures, "\n"))
	}
}
