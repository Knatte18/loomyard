// destructiveguard_test.go guards internal/fabricengine against destructive primitive calls outside destroy.go.
// The Fabric Destruction Chokepoint Invariant permits one there alone, bar the audited calls of the exempted files.
// It enforces `PATTERN-fabric-boundary`.
//
// The guard scans the module-relative packages it lists for raw-substring banned tokens.
// Its per-file scankit allowlist is keyed by module-relative, slash-separated path, and the value is the reason.
// It also enforces a minimum-scanned-files floor.
// scankit supplies the module root and the production-file walk.
//
// Two banned-token choices are easy to get wrong, so each states its reason.
//
// The bare "RemoveAll(" is banned rather than "os.RemoveAll(", because the bare form is a superset.
// It catches the qualified call, as in the allowlisted probe-clone teardown in internal/fabricengine.
// It also catches the method-call spelling `root.RemoveAll(` that destroy.go uses to remove through os.Root.
// The narrower "os.RemoveAll(" would miss that spelling.
//
// The two raw per-side handle forms of `.ResetHard(` are banned, not `.ResetHard(` itself.
// The broad form would flag correctly migrated callers.
// The gated reset is a method call on the pair handle, as in `f.ResetHard(rec, ...)` in pull.go.
// Banning the raw handles targets reaching past the gate to the underlying repo field.
// It needs no leading dot, so it matches under any receiver name.
//
// The allowlist is per-file, so a new raw removal added inside an allowlisted file goes uncaught.
// The junction.go entry is a whole-file allowlist for its audited call sites.
// It is not a blanket exemption for later removals in that file.
//
// Three exemption mechanisms answer three different questions:
// destructiveGuardAllowlist asks whether one file's one audited call site is safe.
// destructiveGuardExcludedDirs asks whether a whole subdirectory is a different package outside the invariant's subject.
// destructiveGuardTokenExemptions asks whether one file may hold one named token while every other token stays barred.
// They are not interchangeable.
// A directory exclusion skips a whole subtree at the walk level;
// per-file allowlist rows cannot do that for a package scope.
//
// The tokens in destructiveGuardAlwaysScannedTokens are checked in every scanned file, allowlisted ones included.
// A whole-file allowlist row never exempts them; only a destructiveGuardTokenExemptions row does.
// Each token exemption row must name an existing file that still holds its token, or the guard fails as stale.
//
// The guard also keeps the sending of commits to origin in internal/fabricengine/publish.go.
// That file checks them for secrets.
// The tokens in publishGuardTokens are gitrepo's push methods.
// They too are checked in every scanned file, and only a destructiveGuardTokenExemptions row admits one.
// A push method taken as a value, with no call parenthesis after it, goes unseen.
//
// This file also carries TestMutationRecord_FabricengineProductionSource, the Mutation Record Invariant's guard.
// It pins two shapes by raw source inspection alone.
// Both check internal/fabricengine/destroy.go and the mutating result types' declarations:
// every executor in destroy.go declares a leading `rec *Mutations` parameter,
// and every mutating verb's result type embeds MutationRecord while the read-only verbs' result types do not.
// Its blind spots: it never inspects an executor's body for a `rec.Append`/`rec.AppendRef` call,
// so it cannot tell a correctly recording executor from one whose parameter is a dead letter,
// and it cannot tell a real recording call from one sitting inside a comment.
// Whether each body's recording call is present and correct is a review obligation, not something this guard proves.
// A new Kind added to the layout's mutation.go with no recording site anywhere is caught by nothing here either.

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/Knatte18/loomyard/internal/testkit/scankit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// destructiveGuardScanPackages lists the module-relative package subtrees this guard walks.
// The destructive primitives live in internal/fabricengine.
var destructiveGuardScanPackages = []string{
	"internal/fabricengine",
}

// destructiveGuardBannedTokens are the raw substrings a non-test .go file in the scanned packages may not contain.
// They name the destructive calls and the reset and remote-branch primitives.
// They also name the literals that construct the gate's tokens.
// The token literals are banned because this guard, not the type system, keeps the tokens unforgeable.
// A file on destructiveGuardAllowlist is exempt from every token except destructiveGuardAlwaysScannedTokens.
var destructiveGuardBannedTokens = []string{
	"RemoveAll(",
	"os.Remove(",
	`"worktree", "remove"`,
	`"branch", "-D"`,
	"code.ResetHard(",
	"records.ResetHard(",
	"fslink.Remove(",
	"createdToken{",
	"createdBranchToken{",
	".DeleteRemoteBranch(",
	".UpdateRemoteBranchLeased(",
	".UpdateRemoteBranchLeasedUnderHeldLocks(",
	".ResetKeep(",
	".DeleteRemoteTagsLeased(",
}

// destructiveGuardAlwaysScannedTokens are the banned tokens checked in every scanned file, allowlisted ones included.
// Only a destructiveGuardTokenExemptions row exempts a file from one of them.
var destructiveGuardAlwaysScannedTokens = []string{
	".DeleteRemoteTagsLeased(",
}

// publishGuardTokens are the calls of gitrepo's methods that send commits, checked in every scanned file.
// Only a destructiveGuardTokenExemptions row exempts a file from one of them.
var publishGuardTokens = []string{
	".PushCommit(",
	".PushTag(",
	".PushArgs(",
	".UpdateRemoteBranchLeased(",
}

// destructiveGuardTokenExemptions exempts one file from one banned token, leaving every other token barred in it.
// Each row gives the reason the file's use of the token is safe.
// The file must exist and contain the token, or the guard reports the row as stale.
var destructiveGuardTokenExemptions = []struct{ file, token, why string }{
	{
		file:  "internal/fabricengine/housekeeping.go",
		token: ".DeleteRemoteTagsLeased(",
		why: "its one call is the leased, batched delete of the records store's archive tags on origin past the hub-wide retention; " +
			"git refuses a tag that moved off the commit the verb read",
	},
	{
		file:  "internal/fabricengine/publish.go",
		token: ".PushCommit(",
		why:   "the one push of a commit onto a branch, made once the commit is checked for secrets",
	},
	{
		file:  "internal/fabricengine/publish.go",
		token: ".PushTag(",
		why:   "the one push of an archive tag, made once the tagged commit is checked for secrets",
	},
	{
		file:  "internal/fabricengine/publish.go",
		token: ".UpdateRemoteBranchLeased(",
		why: "the one leased move of a pair's branch, made once the commit is checked for secrets; " +
			"only destroy.go's updateRemoteBranch calls it, after the gate",
	},
	{
		file:  "internal/fabricengine/boltsquash.go",
		token: ".UpdateRemoteBranchLeased(",
		why: "the board squash rewrites history origin already holds under new commit names, " +
			"so a check would read all of it again and could refuse over text origin has",
	},
	{
		file:  "internal/fabricengine/destroy.go",
		token: ".UpdateRemoteBranchLeased(",
		why: "the seed of a new clone and its restore; refuseSecretSeed checks the seed beforehand with a refusal text of its own, " +
			"and a failed seed is rolled back",
	},
	{
		file:  "internal/fabricengine/handpush.go",
		token: ".PushArgs(",
		why:   "the push by hand, which checks each commit its own arguments name",
	},
}

// destructiveGuardAllowlist exempts files from this guard, keyed by module-relative, slash-separated path.
// Each entry gives the reason the file's audited destructive call sites are safe.
var destructiveGuardAllowlist = []scankit.Entry{
	{Key: "internal/fabricengine/destroy.go", Why: "the gate's own file — the one file the invariant permits to perform a destructive primitive"},
	{Key: "internal/fabricengine/boltsquash.go", Why: "its one .UpdateRemoteBranchLeased( call is the leased push of the board's squashed history, " +
		"which git refuses whenever origin moved off the tip the verb read and verified"},
	{Key: "internal/fabricengine/pendingflags.go", Why: "takePending's os.Remove(taken) deletes the pending-push flag file it renamed to a name private to the call one line earlier, " +
		"a fabric-internal marker in the records worktree's untracked lock directory, never operator content"},
	{Key: "internal/fabricengine/recordsprobe.go", Why: "the binding probe's os.RemoveAll(probeDir) removes the throwaway probe clone directory the " +
		"same function created moments earlier"},
	{Key: "internal/fabricengine/resetsubpathcheck.go", Why: "checkSubpathBeforeReset's os.RemoveAll(stageDir) removes the throwaway staging directory the " +
		"same function created moments earlier"},
	{Key: "internal/fabricengine/mergestate.go", Why: "deleteMergeState's os.Remove(path) deletes fabric's own merge-state record inside the " +
		"records-side gitdir, fabric-internal metadata, never operator content"},
	{Key: "internal/fabricengine/junction.go", Why: "two audited sites, both removing a directory the same call just emptied by rename and " +
		"both using os.Remove rather than RemoveAll, so the OS itself refuses the moment anything is left inside: " +
		"adoptDotLymContent's os.Remove(link) for the code-side `.lym` root, and mergeAdoptionTree's os.Remove(srcPath) for each " +
		"source subdirectory the recursive merge has just drained — whole-file allowlist for exactly these two, not a blanket exemption"},
	{Key: "internal/fabricengine/failedpush.go", Why: "ClearPushFailure's os.Remove(path) deletes fabric's own failed-push record under the hub's machine-local " +
		"scratch directory, a fabric-internal marker of a push origin refused, never operator content"},
	{Key: "internal/fabricengine/pendingteardown.go", Why: "removePendingRecord's os.Remove, reached from clearPendingTeardown and the runner runPendingClear, " +
		"deletes fabric's own pending-teardown record beside the teardown lock under the hub's machine-local scratch directory, " +
		"fabric-internal metadata, never operator content"},
	{Key: "internal/fabricengine/moverecord.go", Why: "RemoveMoveRecord's os.Remove deletes fabric's own move record in the records worktree's lock directory, " +
		"fabric-internal metadata, never operator content"},
	{Key: "internal/fabricengine/detach.go", Why: "RemoveDetachMarker's os.Remove deletes fabric's own detach marker under the worktree's never-tracked directory, " +
		"fabric-internal metadata, never operator content"},
}

// destructiveGuardMinScannedFiles is the vacuous-scan floor for the walk over the scanned packages.
// It sits below the packages' production file count and above zero,
// so it catches a misconfigured walk without tracking the packages' size as files are added or removed.
const destructiveGuardMinScannedFiles = 30

// destructiveGuardExcludedDirs are module-relative, slash-separated directories the walk skips (filepath.SkipDir).
// Each value gives the reason the directory lies outside the scanned package.
// It nests under internal/fabricengine on disk, so the path alone does not show this.
var destructiveGuardExcludedDirs = map[string]string{}

// destructiveGuardRecordingExecutors lists the destroy.go executors that must take a leading `rec *Mutations` parameter.
// Each row pairs the executor with the raw declaration-line prefix the guard matches against the source.
// repointLink records nothing of its own, since there is no link_repointed kind;
// its row pins the leading rec parameter it passes straight through to removeLink.
var destructiveGuardRecordingExecutors = []struct {
	name       string
	declPrefix string
}{
	{"removePath", "func removePath(rec *Mutations, "},
	{"removeGitWorktree", "func removeGitWorktree(rec *Mutations, "},
	{"removeWorktreeLeftover", "func removeWorktreeLeftover(rec *Mutations, "},
	{"removeLink", "func removeLink(rec *Mutations, "},
	{"repointLink", "func repointLink(rec *Mutations, "},
	{"deleteBranch", "func deleteBranch(rec *Mutations, "},
	{"deleteRemoteBranch", "func deleteRemoteBranch(rec *Mutations, "},
	{"updateRemoteBranch", "func updateRemoteBranch(rec *Mutations, "},
	{"createExclusiveDir", "func createExclusiveDir(rec *Mutations, "},
	{"createGitWorktree", "func createGitWorktree(rec *Mutations, "},
	{"resetHardTo", "func resetHardTo(rec *Mutations, "},
	{"DropLocal", "func DropLocal(rec *Mutations, "},
}

// destructiveGuardRecordingExecutorsMin is the vacuous-scan floor for the recording-executor table.
// It sits below the table's row count, so a table that silently stopped matching fails loudly.
// A rename that broke every declPrefix at once would otherwise pass on zero found declarations.
const destructiveGuardRecordingExecutorsMin = 5

// destructiveGuardMutatingResultTypes is the table of the mutating verbs' result types that must embed MutationRecord.
// Each row pairs the type with the module-relative file it is declared in.
var destructiveGuardMutatingResultTypes = []struct {
	name string
	file string
}{
	{"AddResult", "internal/fabriclayout/verbresults.go"},
	{"RemoveResult", "internal/fabriclayout/verbresults.go"},
	{"CheckoutResult", "internal/fabriclayout/verbresults.go"},
	{"PruneResult", "internal/fabricengine/prune.go"},
	{"CleanupResult", "internal/fabricengine/cleanup.go"},
	{"UnwireVerbResult", "internal/fabriclayout/verbresults.go"},
	{"UnwireResult", "internal/fabricengine/junction.go"},
	{"ReconcileResult", "internal/fabriclayout/verbresults.go"},
	{"CommitResult", "internal/fabriclayout/verbresults.go"},
	{"PullResult", "internal/fabriclayout/verbresults.go"},
	{"CloneResult", "internal/fabricengine/clone.go"},
	{"PushResult", "internal/fabriclayout/pushtypes.go"},
	{"MergeResult", "internal/fabriclayout/verbresults.go"},
	{"StageResult", "internal/fabriclayout/verbresults.go"},
	{"BoltWriteResult", "internal/fabriclayout/verbresults.go"},
	{"DropLocalResult", "internal/fabricengine/destroy.go"},
	{"BoltSquashResult", "internal/fabricengine/boltsquash.go"},
}

// destructiveGuardReadOnlyResultTypes is the table of read-only verbs' result types that must not embed MutationRecord.
// The table is machine-checked, so which verbs record is not left to convention.
//
// A verb that returns a bare slice has no result type to pin, so it has no row by construction, not by omission.
// StatusResult belongs to the pairs verb and DiffResult to diff, so the rows do not follow the verb names.
var destructiveGuardReadOnlyResultTypes = []struct {
	name string
	file string
}{
	{"StatusResult", "internal/fabricengine/status.go"},
	{"DiffResult", "internal/fabriclayout/readtypes.go"},
}

// TestNoDestructiveBypass_FabricengineProductionSource walks internal/fabricengine's non-test .go files.
// It fails if any of them, other than an allowlisted file, contains one of destructiveGuardBannedTokens.
// Each token marks a destructive call or token construction reached outside the gate.
// It also fails if one of them sends commits with a call of publishGuardTokens and has no exemption row for it.
// A narrowed gate runs it only when a file under internal/fabricengine or scankit changes; a whole gate always runs it.
//
//lym:guard
//lym:watch internal/fabricengine/*.go internal/fabricengine/*/*.go internal/testkit/scankit/*.go
func TestNoDestructiveBypass_FabricengineProductionSource(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	allow := scankit.NewAllowlist(destructiveGuardAllowlist)

	var scanned int
	var failures []string
	matchedExemptions := make([]bool, len(destructiveGuardTokenExemptions))

	for _, pkgRel := range destructiveGuardScanPackages {
		scanned += scankit.Walk(t, scankit.Options{Roots: []string{pkgRel}}, func(f *scankit.File) {
			for excluded := range destructiveGuardExcludedDirs {
				if strings.HasPrefix(f.Rel, excluded+"/") {
					return
				}
			}
			content := string(f.Data)
			for i, row := range destructiveGuardTokenExemptions {
				if f.Rel == row.file && strings.Contains(content, row.token) {
					matchedExemptions[i] = true
				}
			}
			failures = append(failures, destructiveGuardFailures(f.Rel, content, allow.Allowed(f.Rel))...)
		})
	}

	scankit.RequireFloor(t, scanned, destructiveGuardMinScannedFiles, "destructive bypass guard")
	allow.RequireNoStale(t)
	for i, row := range destructiveGuardTokenExemptions {
		if !matchedExemptions[i] {
			failures = append(failures, fmt.Sprintf(
				"destructiveGuardTokenExemptions row %s / %q is stale: the file is missing or no longer contains the token",
				row.file, row.token,
			))
		}
	}

	if len(failures) > 0 {
		t.Errorf("`PATTERN-fabric-boundary` violated:\n%s", strings.Join(failures, "\n"))
	}
}

// destructiveGuardFailures returns one failure message per banned token the file rel may not hold.
// content is the file's source.
// A (file, token) pair in destructiveGuardTokenExemptions is skipped.
// A whole-file allowlisted file is checked against destructiveGuardAlwaysScannedTokens only.
// Any other file is checked against every banned token.
// Each file is checked against publishGuardTokens, and a token on both lists is reported once.
func destructiveGuardFailures(rel, content string, allowlisted bool) []string {
	var failures []string
	for _, tok := range publishGuardTokens {
		reportedAsDestructive := !allowlisted && slices.Contains(destructiveGuardBannedTokens, tok)
		if !strings.Contains(content, tok) || destructiveGuardTokenExempt(rel, tok) || reportedAsDestructive {
			continue
		}
		failures = append(failures, fmt.Sprintf(
			"%s: contains the push call %q — a commit is sent to origin only through internal/fabricengine/publish.go, which checks it for secrets (see `PATTERN-fabric-boundary`), or add a row to destructiveGuardTokenExemptions in cmd/lym/destructiveguard_test.go with a reason",
			rel, tok,
		))
	}
	for _, tok := range destructiveGuardBannedTokens {
		if !strings.Contains(content, tok) || destructiveGuardTokenExempt(rel, tok) {
			continue
		}
		if slices.Contains(destructiveGuardAlwaysScannedTokens, tok) {
			failures = append(failures, fmt.Sprintf(
				"%s: contains banned destructive-bypass token %q, which no whole-file allowlist entry exempts — add a row to destructiveGuardTokenExemptions in cmd/lym/destructiveguard_test.go with a reason if this is a new audited exemption",
				rel, tok,
			))
			continue
		}
		if allowlisted {
			continue
		}
		failures = append(failures, fmt.Sprintf(
			"%s: contains banned destructive-bypass token %q — a destructive primitive must be reached only through internal/fabricengine/destroy.go's gate (see `PATTERN-fabric-boundary`), or add a destructiveGuardAllowlist entry in cmd/lym/destructiveguard_test.go with a reason if this is a new audited exemption",
			rel, tok,
		))
	}
	return failures
}

// destructiveGuardTokenExempt reports whether destructiveGuardTokenExemptions exempts the file rel from the token tok.
func destructiveGuardTokenExempt(rel, tok string) bool {
	for _, row := range destructiveGuardTokenExemptions {
		if row.file == rel && row.token == tok {
			return true
		}
	}
	return false
}

func TestDestructiveGuardFailures(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	const deleteTags = "err := repo.DeleteRemoteTagsLeased(ctx, tags)\n"
	tests := []struct {
		name        string
		rel         string
		content     string
		allowlisted bool
		wantCount   int
		wantMention string
		wantAbsent  string
	}{
		{"DeleteTagsInUnlistedFileFails", "internal/fabricengine/prune.go", deleteTags, false, 1,
			"destructiveGuardTokenExemptions", ""},
		{"DeleteTagsInAllowlistedFileFailsNamingTokenExemptions", "internal/fabricengine/boltsquash.go", deleteTags, true, 1,
			"destructiveGuardTokenExemptions", "destructiveGuardAllowlist"},
		{"DeleteTagsInHousekeepingPasses", "internal/fabricengine/housekeeping.go", deleteTags, false, 0, "", ""},
		{"RemoveInHousekeepingFails", "internal/fabricengine/housekeeping.go", "os.Remove(path)\n", false, 1,
			"destructiveGuardAllowlist", ""},
		{"LeasedBranchUpdateInHousekeepingFails", "internal/fabricengine/housekeeping.go", "repo.UpdateRemoteBranchLeased(ctx)\n", false, 1,
			"destructiveGuardAllowlist", ""},
		{"RemoveInAllowlistedFilePasses", "internal/fabricengine/boltsquash.go", "os.Remove(path)\n", true, 0, "", ""},
		{"PushInUnlistedFileFails", "internal/fabricengine/runners.go", "repo.PushCommit(remote, sha, branch, ns)\n", false, 1,
			"publish.go", ""},
		{"PushInAllowlistedFileFails", "internal/fabricengine/destroy.go", "repo.PushTag(remote, tag, ns)\n", true, 1,
			"publish.go", ""},
		{"LeasedBranchUpdateInAllowlistedFileWithNoExemptionFails", "internal/fabricengine/junction.go", "repo.UpdateRemoteBranchLeased(ctx)\n", true, 1,
			"publish.go", ""},
		{"PushInPublishPasses", "internal/fabricengine/publish.go", "repo.PushCommit(remote, sha, branch, ns)\n", false, 0, "", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			got := destructiveGuardFailures(tt.rel, tt.content, tt.allowlisted)
			if len(got) != tt.wantCount {
				t.Fatalf("destructiveGuardFailures(%q) = %d failures %q; want %d", tt.rel, len(got), got, tt.wantCount)
			}
			if tt.wantCount == 0 {
				return
			}
			if !strings.Contains(got[0], tt.wantMention) {
				t.Errorf("destructiveGuardFailures(%q) = %q; want it to name %q", tt.rel, got[0], tt.wantMention)
			}
			if tt.wantAbsent != "" && strings.Contains(got[0], tt.wantAbsent) {
				t.Errorf("destructiveGuardFailures(%q) = %q; want it not to name %q", tt.rel, got[0], tt.wantAbsent)
			}
		})
	}
}

// TestMutationRecord_FabricengineProductionSource is the Mutation Record Invariant's guard.
// It asserts two things by raw source inspection:
//
//  1. Every executor in destructiveGuardRecordingExecutors declares a leading `rec *Mutations` parameter in destroy.go.
//  2. Every result type named in destructiveGuardMutatingResultTypes embeds MutationRecord,
//     and every result type named in destructiveGuardReadOnlyResultTypes does not.
//
// It inspects declarations only,
// so it does not prove that an executor appends to rec or that what it appends is correct.
// A narrowed gate runs it only when a file of internal/fabricengine or scankit changes; a whole gate always runs it.
//
//testtiming:keep internal/fabricengine/doc.go names this test as the Mutation Record Invariant's guard
//lym:guard
//lym:watch internal/fabricengine/*.go internal/fabriclayout/*.go internal/testkit/scankit/*.go
func TestMutationRecord_FabricengineProductionSource(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()
	moduleRoot := scankit.Root(t)

	destroyPath := filepath.Join(moduleRoot, "internal", "fabricengine", "destroy.go")
	destroyData, readErr := os.ReadFile(destroyPath)
	if readErr != nil {
		t.Fatalf("failed to read %s: %v", destroyPath, readErr)
	}
	destroyContent := string(destroyData)

	var scannedExecutors int
	for _, e := range destructiveGuardRecordingExecutors {
		if !strings.Contains(destroyContent, e.declPrefix) {
			t.Errorf("internal/fabricengine/destroy.go: executor %s does not declare a leading `rec *Mutations` parameter (expected to find %q) — every executor in destroy.go must take a recorder per the mutation record section of fabricengine's package doc", e.name, e.declPrefix)
			continue
		}
		scannedExecutors++
	}
	if scannedExecutors < destructiveGuardRecordingExecutorsMin {
		t.Fatalf("mutation record guard: only matched %d of %d declared recording executors; expected at least %d — the table or destroy.go's declarations may have drifted", scannedExecutors, len(destructiveGuardRecordingExecutors), destructiveGuardRecordingExecutorsMin)
	}

	var scannedResultTypes int
	for _, rt := range destructiveGuardMutatingResultTypes {
		path := filepath.Join(moduleRoot, filepath.FromSlash(rt.file))
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Errorf("failed to read %s for result type %s: %v", rt.file, rt.name, readErr)
			continue
		}
		content := string(data)
		firstField, found := structFirstFieldLine(content, rt.name)
		if !found {
			t.Errorf("%s: does not declare `type %s struct {` — the table entry may be stale", rt.file, rt.name)
			continue
		}
		if !isMutationRecordEmbed(firstField) {
			t.Errorf("%s: mutating result type %s must embed MutationRecord as its first field (see the mutation record section of fabricengine's package doc); found %q", rt.file, rt.name, firstField)
			continue
		}
		scannedResultTypes++
	}
	if scannedResultTypes != len(destructiveGuardMutatingResultTypes) {
		t.Fatalf("mutation record guard: only verified %d of %d declared mutating result types; the table may have drifted", scannedResultTypes, len(destructiveGuardMutatingResultTypes))
	}

	var scannedReadOnlyTypes int
	for _, rt := range destructiveGuardReadOnlyResultTypes {
		path := filepath.Join(moduleRoot, filepath.FromSlash(rt.file))
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			t.Errorf("failed to read %s for result type %s: %v", rt.file, rt.name, readErr)
			continue
		}
		content := string(data)
		firstField, found := structFirstFieldLine(content, rt.name)
		if !found {
			t.Errorf("%s: does not declare `type %s struct {` — the table entry may be stale", rt.file, rt.name)
			continue
		}
		if isMutationRecordEmbed(firstField) {
			t.Errorf("%s: read-only result type %s must NOT embed MutationRecord — the which-verbs-record scope decision is machine-held (see the mutation record section of fabricengine's package doc)", rt.file, rt.name)
			continue
		}
		scannedReadOnlyTypes++
	}
	if scannedReadOnlyTypes != len(destructiveGuardReadOnlyResultTypes) {
		t.Fatalf("mutation record guard: only verified %d of %d declared read-only result types; the table may have drifted", scannedReadOnlyTypes, len(destructiveGuardReadOnlyResultTypes))
	}
}

// isMutationRecordEmbed reports whether a struct's first-field spelling embeds the mutation record carrier.
func isMutationRecordEmbed(firstField string) bool {
	return firstField == "MutationRecord" || firstField == "fabriclayout.MutationRecord"
}

func TestIsMutationRecordEmbed(t *testing.T) {
	tiergate.Require(t, 0)
	t.Parallel()

	tests := []struct {
		firstField string
		want       bool
	}{
		{"MutationRecord", true},
		{"fabriclayout.MutationRecord", true},
		{"fabricengine.MutationRecord", false},
		{"Mutations", false},
		{"", false},
	}
	for _, tt := range tests {
		if got := isMutationRecordEmbed(tt.firstField); got != tt.want {
			t.Errorf("isMutationRecordEmbed(%q) = %t; want %t", tt.firstField, got, tt.want)
		}
	}
}

// structFirstFieldLine returns the trimmed text of the first field line inside typeName's struct body in content.
// It reports whether a `type <typeName> struct {` declaration was found.
// An embedded MutationRecord must occupy that first field position.
func structFirstFieldLine(content, typeName string) (line string, found bool) {
	declPrefix := "type " + typeName + " struct {"
	idx := strings.Index(content, declPrefix)
	if idx < 0 {
		return "", false
	}
	rest := content[idx+len(declPrefix):]
	lines := strings.SplitN(rest, "\n", 3)
	if len(lines) < 2 {
		return "", true
	}
	return strings.TrimSpace(lines[1]), true
}
