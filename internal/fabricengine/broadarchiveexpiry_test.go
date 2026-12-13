// broadarchiveexpiry_test.go drives the expiry of the records store's archive tags on origin, and its local follow-up.
// It runs on a two-repository hub and a one-repository hub.
// It also reads how a reset clone counts a local archive tag that origin's expiry discarded.

package fabricengine_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/configengine"
	"github.com/Knatte18/loomyard/internal/fabricengine"
	"github.com/Knatte18/loomyard/internal/fabriclayout"
	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/hubforge"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// The tags the expiry flow makes: old ones past the retention, young ones inside it,
// and the origin-only ones that only the origin repository holds.
const (
	expiryOldDate        = "2020-01-01T00:00:00Z"
	expiryLocalOldTags   = fabricengine.OriginArchiveTagDeleteBatchForTest + 3
	expiryOriginOnlyTags = 3
	expiryYoungTags      = 3
	expiryKeptTags       = 3
	// expiryBatches is how many leased batches the old tags fill, one batch holding the batch size and the rest the next.
	expiryBatches = 2
)

// TestExpireOriginArchiveTags_DeletesOldTagsOnOriginAndTheirLocalCopies expires the records store's tags on origin.
// Old tags go in leased batches, including those only origin holds, which are dated by fetching their commits.
// An annotated tag goes too, leased on the tag object origin's ref holds.
// Young tags and the tags of a slug with a records branch on origin stay, whatever prefix the branch was made under.
// A tag moved on origin after it was read is refused and kept.
// With the origin retention on, a pair's removal then drops the local copies of the tags origin expired.
// It keeps the copy of a slug with a pending teardown and the copy of a tag origin still holds.
func TestExpireOriginArchiveTags_DeletesOldTagsOnOriginAndTheirLocalCopies(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	t.Run("TwoRepositories", func(t *testing.T) {
		t.Parallel()
		expireOriginArchiveTagsFlow(t, newBroadHub(t))
	})
	t.Run("OneRepository", func(t *testing.T) {
		t.Parallel()
		expireOriginArchiveTagsFlow(t, newBroadOneRepoHub(t))
	})
}

// expireOriginArchiveTagsFlow runs the expiry scenario on h.
func expireOriginArchiveTagsFlow(t *testing.T, h *hubforge.Hub) {
	t.Helper()

	recordsRoot := mustRecordsRepoRoot(t, h.Location)
	bare := h.RecordsBare
	originRefs := func(branch, tag string) (branchRef, tagRef string) {
		t.Helper()
		branchRef, tagRef, err := fabricengine.OriginRefNamesAt(recordsRoot, branch, tag)
		if err != nil {
			t.Fatalf("OriginRefNamesAt(%s, %s) error = %v", branch, tag, err)
		}
		return branchRef, tagRef
	}
	originTagRef := func(tag string) string {
		_, ref := originRefs("unused", tag)
		return ref
	}

	oldTags := numberedArchiveTags("old", expiryLocalOldTags)
	youngTags := numberedArchiveTags("young", expiryYoungTags)
	keptTags := []string{"archive/kept-slug/1", "archive/kept-slug/2", "archive/prefixed-slug/1"}
	originOnlyTags := numberedArchiveTags("origin-only", expiryOriginOnlyTags)
	keptBranch := fabriclayout.RecordsBranchName("kept-slug")
	prefixedBranch := "team/" + fabriclayout.RecordsBranchName("prefixed-slug")

	oldCommit := tagDatedCommit(t, recordsRoot, oldTags[0], expiryOldDate, "HEAD^{tree}")
	createRefs(t, recordsRoot, oldCommit, localTagRefs(append(oldTags[1:], keptTags...))...)
	youngCommit := tagDatedCommit(t, recordsRoot, youngTags[0], time.Now().UTC().Add(-time.Hour).Format(time.RFC3339), "HEAD^{tree}")
	createRefs(t, recordsRoot, youngCommit, localTagRefs(youngTags[1:])...)

	pushArgs := []string{"push", "--quiet", "origin"}
	for _, tag := range oldTags {
		pushArgs = append(pushArgs, "refs/tags/"+tag+":"+originTagRef(tag))
	}
	for _, tag := range youngTags {
		pushArgs = append(pushArgs, "refs/tags/"+tag+":"+originTagRef(tag))
	}
	for _, tag := range keptTags {
		pushArgs = append(pushArgs, "refs/tags/"+tag+":"+originTagRef(tag))
	}
	for _, branch := range []string{keptBranch, prefixedBranch} {
		branchRef, _ := originRefs(branch, "unused")
		pushArgs = append(pushArgs, oldCommit+":"+branchRef)
	}
	mustGit(recordsRoot, pushArgs...)

	// The commit exists in origin's repository alone, so the expiry must fetch it by its SHA to date it.
	emptyTree := gitWithInput(t, bare, "", nil, "hash-object", "-t", "tree", "-w", "--stdin")
	originOnlyCommit := gitWithInput(t, bare, "", datedCommitEnv(expiryOldDate), "commit-tree", "-m", "origin only", emptyTree)
	originOnlyRefs := make([]string, 0, len(originOnlyTags))
	for _, tag := range originOnlyTags {
		originOnlyRefs = append(originOnlyRefs, originTagRef(tag))
	}
	annotated := "object " + originOnlyCommit + "\ntype commit\ntag annotated\ntagger expiry <expiry@example.invalid> 0 +0000\n\nannotated\n"
	createRefs(t, bare, gitWithInput(t, bare, annotated, nil, "mktag"), originOnlyRefs[0])
	createRefs(t, bare, originOnlyCommit, originOnlyRefs[1:]...)

	moved := oldTags[0]
	calls := 0
	proceed := func() error {
		calls++
		if calls == 1 {
			gitWithInput(t, bare, "", nil, "update-ref", originTagRef(moved), youngCommit)
		}
		return nil
	}

	got, err := fabricengine.ExpireOriginArchiveTags(h.Location, time.Now(), 30*24*time.Hour, proceed)
	if err != nil {
		t.Fatalf("ExpireOriginArchiveTags() error = %v; want nil", err)
	}
	want := fabricengine.OriginArchiveTagExpiry{
		Listed:  true,
		Deleted: expiryLocalOldTags + expiryOriginOnlyTags - 1,
		Kept:    expiryYoungTags + expiryKeptTags,
		Refused: 1,
	}
	if got != want {
		t.Errorf("ExpireOriginArchiveTags() = %+v; want %+v", got, want)
	}
	if calls != expiryBatches {
		t.Errorf("ExpireOriginArchiveTags() asked to proceed %d times; want %d, one per batch", calls, expiryBatches)
	}

	requireOriginTags := func(step string, tags []string, wantCommit string) {
		t.Helper()
		for _, tag := range tags {
			if got := refAt(t, bare, originTagRef(tag)); got != wantCommit {
				t.Errorf("%s: origin's tag %s = %q; want %q", step, tag, got, wantCommit)
			}
		}
	}
	requireOriginTags("after the expiry", oldTags[1:], "")
	requireOriginTags("after the expiry", originOnlyTags, "")
	requireOriginTags("after the expiry", []string{moved}, youngCommit)
	requireOriginTags("after the expiry", youngTags, youngCommit)
	requireOriginTags("after the expiry", keptTags, oldCommit)
	if got := refAt(t, recordsRoot, "refs/tags/"+originOnlyTags[0]); got != "" {
		t.Errorf("local tag %s = %q after the expiry; want none, since dating a tag writes no local tag", originOnlyTags[0], got)
	}

	// A teardown that did not finish may hold the only copy of its tip, so its slug's local tag outlives origin's expiry.
	const pendingSlug = "pending-slug"
	pendingTag := "archive/" + pendingSlug + "/1"
	pendingCommit := tagDatedCommit(t, recordsRoot, pendingTag, expiryOldDate, "HEAD^{tree}")
	writeFile(t, filepath.Join(fabriclayout.HubScratchDir(h.Path), fabriclayout.TeardownLockDirName, pendingSlug+".pending.json"), "{}")

	seedFabricConfig(t, h, "origin_archive_tag_retention_days: 30\n")
	cfg, err := fabricengine.LoadConfig(fabricengine.ConfigDirs(h.Location))
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	h.Topology = fabricengine.NewTopology(cfg)
	const removed = "expiry-removed"
	addBroadPair(t, h, removed)
	if _, err := h.Topology.Remove(h.Location, removed, false, true, ""); err != nil {
		t.Fatalf("Remove(%s) error = %v", removed, err)
	}

	for _, tag := range oldTags[1:] {
		if got := refAt(t, recordsRoot, "refs/tags/"+tag); got != "" {
			t.Errorf("local tag %s = %q after Remove; want it dropped, since origin expired it", tag, got)
		}
	}
	for _, kept := range []struct{ tag, commit string }{
		{pendingTag, pendingCommit},
		{moved, oldCommit},
		{youngTags[0], youngCommit},
	} {
		if got := refAt(t, recordsRoot, "refs/tags/"+kept.tag); got != kept.commit {
			t.Errorf("local tag %s = %q after Remove; want %q kept", kept.tag, got, kept.commit)
		}
	}
}

// TestCloneHub_ResetCountsOnlyTheArchiveTagsOriginExpiryDiscarded reads what a reset clone counts as work origin lacks.
// A local archive tag past the origin retention that origin does not hold counts as no work.
// It counts as work with the retention off, with a pending teardown of its slug, and with the fabric config unreadable.
func TestCloneHub_ResetCountsOnlyTheArchiveTagsOriginExpiryDiscarded(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	h := newBroadHub(t)
	recordsRoot := mustRecordsRepoRoot(t, h.Location)
	// Unpushed work in the code store keeps every reset refused, so the hub stands for each count.
	writeUntracked(t, h.PrimeWorktree(), "stray.txt", "work origin lacks\n")
	options := fabriclayout.CloneOptions{
		WeftURL:   filepath.ToSlash(h.RecordsBare),
		WarpURL:   filepath.ToSlash(h.CodeBare),
		Shortname: hubforge.TestShortname,
		Reset:     true,
	}
	countLacking := func(step string) int {
		t.Helper()
		_, err := fabricengine.CloneHub(h.Container, options)
		if err == nil {
			t.Fatalf("%s: CloneHub(reset) error = nil; want a refusal naming the work", step)
		}
		pattern := regexp.MustCompile(`(\d+) commit\(s\) of ` + regexp.QuoteMeta(recordsRoot) + ` that origin lacks`)
		found := pattern.FindStringSubmatch(err.Error())
		if found == nil {
			return 0
		}
		count, convErr := strconv.Atoi(found[1])
		if convErr != nil {
			t.Fatalf("%s: parse the commit count %q: %v", step, found[1], convErr)
		}
		return count
	}

	seedFabricConfig(t, h, "origin_archive_tag_retention_days: 0\n")
	lacking := countLacking("without the tag")
	tagDatedCommit(t, recordsRoot, "archive/discarded-slug/1", expiryOldDate, "HEAD^{tree}")
	if got := countLacking("retention off"); got != lacking+1 {
		t.Errorf("commits of the records store origin lacks, retention off = %d; want %d, the tag's commit counted", got, lacking+1)
	}

	seedFabricConfig(t, h, "origin_archive_tag_retention_days: 30\n")
	if got := countLacking("retention on"); got != lacking {
		t.Errorf("commits of the records store origin lacks, retention on = %d; want %d, the discarded tag not counted", got, lacking)
	}

	pending := filepath.Join(fabriclayout.HubScratchDir(h.Path), fabriclayout.TeardownLockDirName, "discarded-slug.pending.json")
	writeFile(t, pending, "{}")
	if got := countLacking("pending teardown"); got != lacking+1 {
		t.Errorf("commits of the records store origin lacks, pending teardown = %d; want %d, the tag's commit counted", got, lacking+1)
	}
	if err := os.Remove(pending); err != nil {
		t.Fatalf("remove the pending teardown record: %v", err)
	}

	writeFile(t, configengine.ConfigFile(fabriclayout.BoltDir(h.Path), "fabric"), "origin_archive_tag_retention_days: [30\n")
	if got := countLacking("unreadable config"); got != lacking+1 {
		t.Errorf("commits of the records store origin lacks, unreadable config = %d; want %d, the tag's commit counted", got, lacking+1)
	}
}

// seedFabricConfig commits yaml as the hub-wide fabric config and pushes the board, so the board stays level with origin.
func seedFabricConfig(t *testing.T, h *hubforge.Hub, yaml string) {
	t.Helper()
	board := h.BoardDir()
	rel, err := filepath.Rel(board, configengine.ConfigFile(board, "fabric"))
	if err != nil {
		t.Fatalf("Rel() of the fabric config error = %v", err)
	}
	commitFile(t, board, filepath.ToSlash(rel), yaml)
	if _, err := fabricengine.NewBolt(board).Push(fabricengine.SyncOptions{}); err != nil {
		t.Fatalf("Push() of the board error = %v", err)
	}
}

// numberedArchiveTags returns count archive tag names of the slugs prefix-00, prefix-01 and on.
// Each name has the tip segment 1.
func numberedArchiveTags(prefix string, count int) []string {
	tags := make([]string, count)
	for i := range tags {
		tags[i] = "archive/" + prefix + "-" + strconv.Itoa(i/10) + strconv.Itoa(i%10) + "/1"
	}
	return tags
}

// localTagRefs returns the full ref names of the tags.
func localTagRefs(tags []string) []string {
	refs := make([]string, len(tags))
	for i, tag := range tags {
		refs[i] = "refs/tags/" + tag
	}
	return refs
}

// createRefs makes each of refs in the repository at dir name commit, in one git process.
func createRefs(t *testing.T, dir, commit string, refs ...string) {
	t.Helper()
	var script strings.Builder
	for _, ref := range refs {
		script.WriteString("create " + ref + " " + commit + "\n")
	}
	gitWithInput(t, dir, script.String(), nil, "update-ref", "--stdin")
}

// datedCommitEnv returns the environment that gives a commit an identity and date as both author and committer.
func datedCommitEnv(date string) []string {
	return []string{
		"GIT_AUTHOR_NAME=expiry", "GIT_AUTHOR_EMAIL=expiry@example.invalid", "GIT_AUTHOR_DATE=" + date,
		"GIT_COMMITTER_NAME=expiry", "GIT_COMMITTER_EMAIL=expiry@example.invalid", "GIT_COMMITTER_DATE=" + date,
	}
}

// gitWithInput runs git with args in the repository at dir, with stdin and the extra environment env.
// It returns git's output.
// A bare repository is named explicitly.
func gitWithInput(t *testing.T, dir, stdin string, env []string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", gitArgsFor(dir, args)...)
	cmd.Dir = dir
	cmd.Env = append(append(os.Environ(), gitkit.FixtureGitEnv+"=1"), env...)
	cmd.Stdin = strings.NewReader(stdin)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s in %s: %v; %s", strings.Join(args, " "), dir, err, stderr.String())
	}
	return strings.TrimSpace(string(out))
}
