// gitrepoboundary_test.go enforces the gitrepo Client Boundary Invariant of `PATTERN-gitrepo-client-boundary`.
// Only the pinned methods of internal/gitrepo's Repo type may call one of its runners, r.run, r.runChecked and their kin.
// The runners are the package's CLI choke points.
// The package's non-test source holds exactly one gitexec call per runner, each inside that runner's body.
// The go-git and CLI backends are both plain method bodies, so the boundary is otherwise invisible.
// Without this guard, a CLI call could seep back into a method one bugfix at a time.

package main

import (
	"fmt"
	"go/ast"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// gitrepoPinnedRunBoundMethods pins the internal/gitrepo methods whose body calls one of gitrepoRunners directly.
// It is not the set of methods that reach the CLI: a method that does so only through another method is absent.
// Push, for example, delegates to a rebase-retry helper and is absent for that reason.
// The set does not tell the runners apart, so a listed method may call any of them.
var gitrepoPinnedRunBoundMethods = []string{
	"StageAndCommit",
	"CommitEmpty",
	"CommitPathAllowEmpty",
	"StageAllAndCommit",
	"Pull",
	"Fetch",
	"FetchWithArgs",
	"IsAncestor",
	"AheadBehind",
	"ResetHard",
	"ResetKeep",
	"UnstagePaths",
	"CherryPick",
	"CherryPickAbort",
	"pushWithRebaseRetry",
	"pushRequests",
	"resolvePushDestination",
	"recordPush",
	"moveTrackingRef",
	"HasUnpushed",
	"HasUnpulled",
	"DeleteRemoteBranch",
	"DropRemoteTracking",
	"CommitsNotIn",
	"FirstParentsNotIn",
	"AncestorSHAs",
	"BlameLines",
	"mergeWithoutCommit",
	"MergeConclude",
	"ConflictedFiles",
	"MergeHeadPresent",
	"MergeTree",
	"WriteCommitTree",
	"MergeFFOnly",
	"StageResolved",
	"StageTrackedChanges",
	"NewPathsIn",
	"HeadBranchThroughGit",
	"AddedFilesInCommits",
	"FirstParentSHAs",
	"FirstParentPathCommits",
	"FirstParentMessagesContaining",
	"FirstParentChain",
	"ImportChain",
	"ExpireUnreachableReflog",
	"WriteWorktreeTar",
	"ExcludePatterns",
	"HasUncommittedChanges",
	"Status",
	"ForEachRef",
	"RefTips",
	"BranchCheckouts",
	"BranchUpstreamRef",
	"HeadUpstreamRef",
	"SymbolicRef",
	"Reflog",
	"Config",
	"ConfigEntries",
	"RemoteNames",
	"HasCommit",
	"ReadCommitObject",
	"VerifyCommit",
	"SharesHistory",
	"ListRemote",
	"Commits",
	"CountCommits",
	"RecentMessages",
	"FirstParentMessages",
	"TrailerScan",
	"CommitSubjects",
	"AuthorOf",
	"Worktrees",
	"TreeDirs",
	"TreeHasDir",
	"TreeHasPath",
	"FileAt",
	"FilteredFileAt",
	"TreeFiles",
	"Blob",
	"HashFile",
	"ChangedPaths",
	"StagedPaths",
	"TreeChanges",
	"LineCounts",
	"AddedLines",
	"PatchID",
	"IndexEntriesIn",
	"Files",
	"IgnoredPaths",
	"WorktreeTree",
	"TreePack",
	"treeFiles",
	"WorktreeChanges",
	"CreateTag",
	"SetBranchUpstream",
	"RepairWorktree",
	"AddWorktree",
	"Clone",
	"Init",
	"AddRemoteWithoutTags",
	"SetConfig",
	"AddConfig",
	"WriteRootCommitAs",
	"CreateBranchAt",
	"CreateTrackingBranch",
	"SwitchToNewBranch",
	"FetchUnderHeldRemoteRefs",
	"WriteBlob",
	"WriteFileBlob",
	"WriteTree",
	"CreateAnnotatedTag",
	"Patch",
	"NewFilePatch",
	"ReadTreeIntoIndex",
	"SetIndexEntry",
	"WriteIndexTree",
	"WriteCommitTreeAs",
	"CommitPaths",
	"MovePath",
	"UpdateRefFrom",
	"WriteTreeFromIndex",
	"ReadTreeReset",
	"ReadTreeMove",
	"StageIntoIndex",
	"StageUpdateIntoIndex",
	"HasUnmergedEntries",
	"IndexGitlinks",
	"MergeTreeStages",
	"UpdateIndexInfo",
	"UpdateRemoteBranchLeasedUnderHeldLocks",
}

// gitrepoBoundaryMinScannedFiles is the vacuous-scan floor for this guard's single-directory walk of internal/gitrepo.
// A walk that finds fewer files than this means the directory resolution is misconfigured, not that the package shrank.
const gitrepoBoundaryMinScannedFiles = 5

// TestGitrepoBoundary_PinnedRunCallSites walks internal/gitrepo's non-test .go files and asserts two things.
// First, the methods whose body calls one of gitrepoRunners equal gitrepoPinnedRunBoundMethods exactly.
// Second, the package's non-test source holds exactly one gitexec call expression per runner,
// and each sits inside that runner's own body.
// The first assertion cannot see a new call added inside a method already on the list.
// Such methods, for example `StageAndCommit` and `CommitEmpty`, need their diffs reviewed by hand.
// The second assertion catches a bare gitexec call written directly in a method.
// Such a call would satisfy the first assertion while still violating the CLI/go-git boundary.
// A narrowed gate runs it only when a file of internal/gitrepo or scankit changes; a whole gate always runs it.
//
//lym:guard
//lym:watch internal/gitrepo/*.go internal/testkit/scankit/*.go
func TestGitrepoBoundary_PinnedRunCallSites(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	const dir = "internal/gitrepo"

	runBoundMethods := map[string]bool{}
	var gitexecTotal int
	runnerGitexecCalls := map[string]int{}

	scanned := scankit.Walk(t, scankit.Options{Roots: []string{dir}, Shallow: true}, func(f *scankit.File) {
		file := f.AST(t, scankit.SharedMode)

		for _, decl := range file.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !isRepoPointerMethod(fn) {
				continue
			}
			recvName, named := receiverName(fn.Recv.List[0])
			if !named {
				continue
			}
			for _, runner := range gitrepoRunners {
				if bodyCallsMethodOnReceiver(fn.Body, recvName, runner) {
					runBoundMethods[fn.Name.Name] = true
				}
			}
			if slices.Contains(gitrepoRunners, fn.Name.Name) {
				runnerGitexecCalls[fn.Name.Name] = countGitexecCalls(fn.Body)
			}
		}

		gitexecTotal += countGitexecCalls(file)
	})

	scankit.RequireFloor(t, scanned, gitrepoBoundaryMinScannedFiles, "gitrepo boundary guard")

	pinned := map[string]bool{}
	for _, name := range gitrepoPinnedRunBoundMethods {
		pinned[name] = true
	}
	if diff := diffMethodSets(pinned, runBoundMethods); diff != "" {
		t.Errorf("`PATTERN-gitrepo-client-boundary` violated: runner-calling method set drifted from the pinned list:\n%s", diff)
	}

	for _, runner := range gitrepoRunners {
		calls, found := runnerGitexecCalls[runner]
		if !found {
			t.Fatalf("gitrepo boundary guard: no %s method found on *Repo in %s -- the guard's own assumptions may be stale", runner, dir)
		}
		if calls != 1 {
			t.Errorf("`PATTERN-gitrepo-client-boundary` violated: expected exactly 1 gitexec call expression inside %s's own body, found %d", runner, calls)
		}
	}
	if gitexecTotal != len(gitrepoRunners) {
		t.Errorf("`PATTERN-gitrepo-client-boundary` violated: expected exactly %d gitexec call expressions in internal/gitrepo, one per runner, found %d", len(gitrepoRunners), gitexecTotal)
	}
}

// gitrepoRunners names the *Repo methods that run git, each through one gitexec call in its own body:
// the raw run, the checked run, and the checked runs that feed stdin, add to the environment or bound a remote command.
var gitrepoRunners = []string{"run", "runChecked", "runCheckedStdin", "runCheckedEnv", "runCheckedWithin"}

// gitexecEntryPoints names the internal/gitexec functions that spawn git.
var gitexecEntryPoints = []string{"Run", "RunContext", "RunGit", "RunGitContext", "RunStdin", "RunWithEnv", "RunWithin", "RunWithinContext"}

// countGitexecCalls counts the *ast.CallExpr nodes under n whose callee is one of gitexecEntryPoints.
// It counts call nodes rather than text.
// A substring count would also match `var gitErr *gitexec.GitError` declarations.
func countGitexecCalls(n ast.Node) int {
	count := 0
	ast.Inspect(n, func(node ast.Node) bool {
		call, ok := node.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		ident, ok := sel.X.(*ast.Ident)
		if !ok || ident.Name != "gitexec" {
			return true
		}
		if slices.Contains(gitexecEntryPoints, sel.Sel.Name) {
			count++
		}
		return true
	})
	return count
}

// isRepoPointerMethod reports whether fn is a method with a pointer-to-Repo receiver.
func isRepoPointerMethod(fn *ast.FuncDecl) bool {
	if fn.Recv == nil || len(fn.Recv.List) != 1 {
		return false
	}
	star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	ident, ok := star.X.(*ast.Ident)
	return ok && ident.Name == "Repo"
}

// receiverName returns the receiver variable name for field, or false if unnamed.
func receiverName(field *ast.Field) (string, bool) {
	if len(field.Names) == 0 || field.Names[0].Name == "" || field.Names[0].Name == "_" {
		return "", false
	}
	return field.Names[0].Name, true
}

// bodyCallsMethodOnReceiver reports whether body calls recvName.methodName anywhere.
func bodyCallsMethodOnReceiver(body *ast.BlockStmt, recvName, methodName string) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if found {
			return false
		}
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		sel, ok := call.Fun.(*ast.SelectorExpr)
		if !ok || sel.Sel.Name != methodName {
			return true
		}
		if ident, ok := sel.X.(*ast.Ident); ok && ident.Name == recvName {
			found = true
		}
		return true
	})
	return found
}

// diffMethodSets returns a description of how got differs from want, or "" if identical.
func diffMethodSets(want, got map[string]bool) string {
	var missing, unexpected []string
	for name := range want {
		if !got[name] {
			missing = append(missing, name)
		}
	}
	for name := range got {
		if !want[name] {
			unexpected = append(unexpected, name)
		}
	}
	if len(missing) == 0 && len(unexpected) == 0 {
		return ""
	}
	sort.Strings(missing)
	sort.Strings(unexpected)

	var b strings.Builder
	if len(missing) > 0 {
		fmt.Fprintf(&b, "  pinned but no longer r.run-bound: %s\n", strings.Join(missing, ", "))
	}
	if len(unexpected) > 0 {
		fmt.Fprintf(&b, "  r.run-bound but not pinned: %s\n", strings.Join(unexpected, ", "))
	}
	return b.String()
}
