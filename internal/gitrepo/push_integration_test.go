// push_integration_test.go drives the pushes, remote deletes, fetches and pulls of one clone.
// The clone has two bare remotes on disk, whose pre-receive hooks count and refuse pushes where a step asks for it.

package gitrepo_test

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Knatte18/loomyard/internal/gitkit"
	"github.com/Knatte18/loomyard/internal/gitrepo"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/testkit/filekit"
	"github.com/Knatte18/loomyard/internal/testkit/tiergate"
)

// recordsNamespace maps branches and tags to ref names outside git's own prefixes.
var recordsNamespace = gitrepo.RefNamespace{Heads: "refs/lym/heads/", Tags: "refs/lym/tags/"}

// pushClone is a clone with main checked out and pushed to origin.
// Its other remote, second, starts empty.
type pushClone struct {
	*gitrepo.Repo
	dir string
	// origin and second are the bare remotes' paths.
	origin, second string
	// missing is a path that holds no repository.
	missing string
}

func TestPushAndFetch(t *testing.T) {
	tiergate.Require(t, 1)
	t.Parallel()

	container := t.TempDir()
	c := &pushClone{origin: newBareRemote(t, container), second: newBareRemote(t, t.TempDir()), missing: filepath.Join(container, "missing.git")}
	c.dir, c.Repo = newRepoWithRemote(t, container, "clone", c.origin)

	// The steps run in order over the same clone, each on branches of its own.
	steps := []struct {
		name string
		run  func(t *testing.T)
	}{
		{"AFirstPushRecordsItsTrackingRefAndUpstream", c.firstPush},
		{"ADefaultPushGoesToTheRemoteTheSettingsPick", c.defaultDestinations},
		{"ARejectedPushTouchesNothing", c.rejectedPush},
		{"AnAuthRefusalIsNeitherRetriedNorARejection", c.authRefusal},
		{"ALeasedUpdateMovesOnlyTheExpectedTip", c.leasedUpdates},
		{"ADeleteRemovesOnlyTheNamedRef", c.remoteDeletes},
		{"EachLeasedTagDeleteIsAnsweredItsOwnOutcome", c.leasedTagDeletes},
		{"QueuedPushesShareARound", c.pushRounds},
		{"ALandedPushSucceedsWithoutItsRecord", c.unrecordedPushes},
		{"APushByHandRunsOnlyOnceItsSourcesAreAdmitted", c.handPush},
		{"DropRemoteTracking", c.dropTracking},
		{"FetchAndPull", c.fetchAndPull},
	}
	for _, step := range steps {
		if !t.Run(step.name, step.run) {
			return
		}
	}
}

// installPreReceive gives bare a pre-receive hook that logs each push it receives and then runs body.
// It returns a read of how many pushes the hook has logged; the hook is gone when the test ends.
func installPreReceive(t *testing.T, bare, body string) (received func() int) {
	t.Helper()

	log := filepath.Join(t.TempDir(), "received")
	hook := filepath.Join(bare, "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho ran >> '"+filepath.ToSlash(log)+"'\n"+body), 0o755); err != nil {
		t.Fatalf("write the pre-receive hook: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(hook) })
	return func() int {
		logged, err := os.ReadFile(log)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("read the hook's log: %v", err)
		}
		return strings.Count(string(logged), "ran")
	}
}

// requireRemoteRef reports an error unless ref in bare is at want, or absent when want is empty.
func requireRemoteRef(t *testing.T, bare, ref, want string) {
	t.Helper()

	if got := bareBranchSHA(t, bare, ref); got != want {
		t.Errorf("%s on the remote = %q; want %q", ref, got, want)
	}
}

// requireTracking reports an error unless the tracking ref of branch on remote is at want, or absent when want is empty.
func (c *pushClone) requireTracking(t *testing.T, remote, branch, want string) {
	t.Helper()

	if got := branchSHA(t, c.dir, "refs/remotes/"+remote+"/"+branch); got != want {
		t.Errorf("tracking ref %s/%s = %q; want %q", remote, branch, got, want)
	}
}

// firstPush pushes main for the first time and then adds the second remote.
func (c *pushClone) firstPush(t *testing.T) {
	head := commitFiles(t, c.dir, map[string]string{"a.txt": "committed\n"})
	if err := c.PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
		t.Fatalf("PushRebaseFree() error = %v; want nil", err)
	}
	requireRemoteRef(t, c.origin, "refs/heads/main", head)

	// The record is the bytes git itself writes.
	gitDir := filepath.Join(c.dir, ".git")
	config, err := os.ReadFile(filepath.Join(gitDir, "config"))
	if want := "[branch \"main\"]\n\tremote = origin\n\tmerge = refs/heads/main\n"; err != nil || !strings.HasSuffix(string(config), want) {
		t.Errorf("config after the first push = (%q, %v); want it to end with %q", config, err, want)
	}
	reflog, err := os.ReadFile(filepath.Join(gitDir, "logs", "refs", "remotes", "origin", "main"))
	want := regexp.MustCompile(`^0{40} ` + head + ` Test <test@test\.com> [0-9]+ [+-][0-9]{4}\tupdate by push\n$`)
	if err != nil || !want.Match(reflog) {
		t.Errorf("reflog of the tracking ref = (%q, %v); want one entry matching %q", reflog, err, want)
	}
	c.requireTracking(t, "origin", "main", head)
	for _, file := range []string{"config.lock", "refs/remotes/origin/main.lock"} {
		if _, err := os.Stat(filepath.Join(gitDir, file)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("stat %s after the push = %v; want no lock file left", file, err)
		}
	}
	gitkit.Git(t, c.dir, "remote", "add", "second", c.second)
}

// handPush pushes and deletes a branch by git's own arguments, refused first and then admitted.
func (c *pushClone) handPush(t *testing.T) {
	const ref = "refs/heads/by-hand"
	tip := newBranch(t, c.dir, "by-hand")
	refused := errors.New("refused")
	push := []string{"origin", "by-hand"}
	if _, err := c.PushArgs(push, func([]string) error { return refused }); !errors.Is(err, refused) {
		t.Errorf("PushArgs() with a refusal error = %v; want the refusal", err)
	}
	requireRemoteRef(t, c.origin, ref, "")

	for _, args := range [][]string{
		{"--no-dry-run", "origin", "by-hand"},
		{"--recurse-submodules=on-demand", "origin", "by-hand"},
		{"origin", "HEAD^{tree}:refs/tags/by-tree"},
	} {
		_, err := c.PushArgs(args, func([]string) error {
			t.Errorf("PushArgs(%v) asked for admission; want it refused first", args)
			return nil
		})
		if err == nil {
			t.Errorf("PushArgs(%v) error = nil; want a refusal", args)
		}
	}
	requireRemoteRef(t, c.origin, ref, "")
	requireRemoteRef(t, c.origin, "refs/tags/by-tree", "")

	moved := gitkit.Git(t, c.dir, "commit-tree", "HEAD^{tree}", "-p", tip, "-m", "made during the check")
	if _, err := c.PushArgs(push, func([]string) error { gitkit.Git(t, c.dir, "update-ref", ref, moved); return nil }); err == nil {
		t.Error("PushArgs() of a branch that moved during the check error = nil; want a refusal")
	}
	requireRemoteRef(t, c.origin, ref, "")
	gitkit.Git(t, c.dir, "update-ref", ref, tip)

	var asked []string
	if _, err := c.PushArgs([]string{"origin", ":/commit on by-hand:refs/heads/by-text"}, func(sources []string) error { asked = sources; return nil }); err != nil || !slices.Equal(asked, []string{tip}) {
		t.Errorf("PushArgs() of a :/text source = %v with the sources %v; want nil with %v", err, asked, tip)
	}
	requireRemoteRef(t, c.origin, "refs/heads/by-text", tip)

	for _, step := range []struct {
		args    []string
		sources []string
		want    string
		tip     string
	}{
		{push, []string{tip}, ref + ":" + ref, tip},
		{[]string{"origin", "--delete", "by-hand"}, nil, ":" + ref, ""},
	} {
		var sources []string
		pushed, err := c.PushArgs(step.args, func(asked []string) error { sources = asked; return nil })
		if err != nil || !slices.Equal(pushed, []string{step.want}) || !slices.Equal(sources, step.sources) {
			t.Errorf("PushArgs(%v) = %v, %v with the sources %v; want %s with %v", step.args, pushed, err, sources, step.want, step.sources)
		}
		requireRemoteRef(t, c.origin, ref, step.tip)
		c.requireTracking(t, "origin", "by-hand", step.tip)
	}
}

// defaultDestinations checks which remote and ref name a default push goes to under each setting.
func (c *pushClone) defaultDestinations(t *testing.T) {
	tests := []struct {
		branch                                  string
		pushRemote, pushDefault, upstreamRemote string
		wantRemote                              string
	}{
		{branch: "push-remote", pushRemote: "second", wantRemote: "second"},
		{branch: "push-remote-over-default", pushRemote: "second", pushDefault: "origin", wantRemote: "second"},
		{branch: "push-default", pushDefault: "second", wantRemote: "second"},
		{branch: "push-default-over-upstream", pushDefault: "second", upstreamRemote: "origin", wantRemote: "second"},
		{branch: "upstream", upstreamRemote: "second", wantRemote: "second"},
		{branch: "nothing-set", wantRemote: "origin"},
	}
	for _, tt := range tests {
		tip := newBranch(t, c.dir, tt.branch)
		gitkit.Git(t, c.dir, "checkout", "-q", tt.branch)
		if tt.pushRemote != "" {
			gitkit.Git(t, c.dir, "config", "branch."+tt.branch+".pushRemote", tt.pushRemote)
		}
		if tt.upstreamRemote != "" {
			gitkit.Git(t, c.dir, "config", "branch."+tt.branch+".remote", tt.upstreamRemote)
			gitkit.Git(t, c.dir, "config", "branch."+tt.branch+".merge", "refs/heads/"+tt.branch)
		}
		if tt.pushDefault != "" {
			gitkit.Git(t, c.dir, "config", "remote.pushDefault", tt.pushDefault)
		}

		if err := c.PushRebaseFree(gitrepo.RefNamespace{}); err != nil {
			t.Errorf("PushRebaseFree() of %s error = %v; want nil", tt.branch, err)
		}
		for remote, bare := range map[string]string{"origin": c.origin, "second": c.second} {
			want := ""
			if remote == tt.wantRemote {
				want = tip
			}
			requireRemoteRef(t, bare, "refs/heads/"+tt.branch, want)
			c.requireTracking(t, remote, tt.branch, want)
		}
		if tt.pushDefault != "" {
			gitkit.Git(t, c.dir, "config", "--unset", "remote.pushDefault")
		}
	}

	tip := newBranch(t, c.dir, "namespaced")
	gitkit.Git(t, c.dir, "checkout", "-q", "namespaced")
	gitkit.Git(t, c.dir, "config", "remote.origin.fetch", "+refs/lym/heads/*:refs/remotes/origin/*")
	if err := c.PushRebaseFree(recordsNamespace); err != nil {
		t.Errorf("PushRebaseFree() into a namespace error = %v; want nil", err)
	}
	requireRemoteRef(t, c.origin, "refs/lym/heads/namespaced", tip)
	requireRemoteRef(t, c.origin, "refs/heads/namespaced", "")
	c.requireTracking(t, "origin", "namespaced", tip)
	if got := gitkit.Git(t, c.dir, "config", "branch.namespaced.merge"); got != "refs/lym/heads/namespaced" {
		t.Errorf("branch.namespaced.merge = %q; want the namespaced ref", got)
	}
	unpushed, err := c.HasUnpushed()
	requireRead(t, "HasUnpushed() after a namespaced push", unpushed, err, false)
	gitkit.Git(t, c.dir, "config", "remote.origin.fetch", "+refs/heads/*:refs/remotes/origin/*")
	gitkit.Git(t, c.dir, "checkout", "-q", "main")
}

// rejectedPush pushes a diverged branch over a dirty tree and checks that neither side changes.
func (c *pushClone) rejectedPush(t *testing.T) {
	head, sibling := newBranch(t, c.dir, "diverged"), newBranch(t, c.dir, "sibling")
	gitkit.Git(t, c.dir, "push", c.origin, "sibling:refs/heads/diverged")
	gitkit.Git(t, c.dir, "checkout", "-q", "diverged")
	filekit.WriteIn(t, c.dir, "a.txt", "dirty\n")

	if err := c.PushRebaseFree(gitrepo.RefNamespace{}); !errors.Is(err, gitrepo.ErrPushRejected) {
		t.Errorf("PushRebaseFree() of a diverged branch error = %v; want ErrPushRejected", err)
	}
	requireRemoteRef(t, c.origin, "refs/heads/diverged", sibling)
	requireHead(t, "the rejected push", c.Repo, head)
	requireFile(t, c.dir, "a.txt", "dirty\n")
	for _, state := range []string{"rebase-merge", "rebase-apply"} {
		if _, err := os.Stat(filepath.Join(c.dir, ".git", state)); err == nil {
			t.Errorf(".git/%s exists after the rejected push; want no rebase in progress", state)
		}
	}
	gitkit.Git(t, c.dir, "checkout", "-q", "-f", "main")
}

// authRefusal pushes to a remote that declines with GitHub's 403 wording, so git also prints a rejection line.
func (c *pushClone) authRefusal(t *testing.T) {
	received := installPreReceive(t, c.second,
		"echo \"fatal: unable to access 'https://github.com/acme/records.git/': The requested URL returned error: 403\" >&2\nexit 1\n")
	tip := newBranch(t, c.dir, "refused")
	gitkit.Git(t, c.dir, "config", "branch.refused.pushRemote", "second")
	gitkit.Git(t, c.dir, "checkout", "-q", "refused")
	for call, err := range map[string]error{
		"PushRebaseFree()":           c.PushRebaseFree(gitrepo.RefNamespace{}),
		"UpdateRemoteBranchLeased()": c.UpdateRemoteBranchLeased("second", "refused", tip, "", gitrepo.RefNamespace{}),
	} {
		if !errors.Is(err, gitrepo.ErrPushAuthRefused) {
			t.Errorf("%s error = %v; want ErrPushAuthRefused", call, err)
		}
		for _, other := range []error{gitrepo.ErrPushRejected, gitrepo.ErrPushRetriesExhausted, gitrepo.ErrLeaseRejected} {
			if errors.Is(err, other) {
				t.Errorf("%s error = %v; want it not to match %v", call, err, other)
			}
		}
	}
	if got := received(); got != 2 {
		t.Errorf("pushes the refusing remote received = %d; want one per call", got)
	}
	requireRemoteRef(t, c.second, "refs/heads/refused", "")
	gitkit.Git(t, c.dir, "checkout", "-q", "main")
}

// leasedUpdates moves a remote branch under matching, stale and empty leases.
func (c *pushClone) leasedUpdates(t *testing.T) {
	older := requireCurrentSHA(t, c.Repo)
	newer := newBranch(t, c.dir, "leased")
	for _, ns := range []gitrepo.RefNamespace{{}, recordsNamespace} {
		calls := []struct {
			name, sha, expect string
			wantErr           error
			wantRemote        string
		}{
			{"an empty lease on an absent branch", newer, "", nil, newer},
			{"a move backwards from the expected tip", older, newer, nil, older},
			{"a stale lease", newer, newer, gitrepo.ErrLeaseRejected, older},
			{"an empty lease on a present branch", newer, "", gitrepo.ErrLeaseRejected, older},
		}
		for _, call := range calls {
			if err := c.UpdateRemoteBranchLeased("origin", "leased", call.sha, call.expect, ns); !errors.Is(err, call.wantErr) {
				t.Errorf("UpdateRemoteBranchLeased() with %s error = %v; want %v", call.name, err, call.wantErr)
			}
			requireRemoteRef(t, c.origin, ns.Branch("leased"), call.wantRemote)
		}
	}
}

// remoteDeletes deletes remote branches, plain and leased, beside refs that must stay.
func (c *pushClone) remoteDeletes(t *testing.T) {
	stale := requireCurrentSHA(t, c.Repo)
	tip := newBranch(t, c.dir, "doomed")
	for _, ns := range []gitrepo.RefNamespace{{}, recordsNamespace} {
		// The first two refs share a tail, so a delete by a short name could take the wrong one.
		doomed, sameTail, leased := ns.Branch("doomed"), ns.Branch("y/doomed"), ns.Branch("doomed-leased")
		gitkit.Git(t, c.dir, "push", c.origin, tip+":"+doomed, tip+":"+sameTail, tip+":"+leased)

		for _, wantDeleted := range []bool{true, false} {
			deleted, err := c.DeleteRemoteBranch("origin", "doomed", ns)
			requireRead(t, "DeleteRemoteBranch()", deleted, err, wantDeleted)
			requireRemoteRef(t, c.origin, doomed, "")
			requireRemoteRef(t, c.origin, sameTail, tip)
		}

		if err := c.DeleteRemoteBranchLeased("origin", "doomed-leased", stale, ns); !errors.Is(err, gitrepo.ErrLeaseRejected) {
			t.Errorf("DeleteRemoteBranchLeased() with a stale lease error = %v; want ErrLeaseRejected", err)
		}
		requireRemoteRef(t, c.origin, leased, tip)
		if err := c.DeleteRemoteBranchLeased("origin", "doomed-leased", tip, ns); err != nil {
			t.Errorf("DeleteRemoteBranchLeased() at the tip error = %v; want nil", err)
		}
		requireRemoteRef(t, c.origin, leased, "")
		if err := c.DeleteRemoteBranchLeased("origin", "doomed-leased", tip, ns); err == nil {
			t.Error("DeleteRemoteBranchLeased() of an absent branch error = nil; want an error")
		}
	}
	if deleted, err := c.DeleteRemoteBranch(c.missing, "doomed", gitrepo.RefNamespace{}); err == nil || deleted {
		t.Errorf("DeleteRemoteBranch() on an unreachable remote = (%v, %v); want an error", deleted, err)
	}
}

// leasedTagDeletes deletes more tags than one push carries, the first moved and the second absent.
func (c *pushClone) leasedTagDeletes(t *testing.T) {
	expect := requireCurrentSHA(t, c.Repo)
	moved := newBranch(t, c.dir, "tag-target")
	tags := []gitrepo.TagLease{{Name: "moved", Expect: expect}, {Name: "gone", Expect: expect}}
	push := []string{"push", c.origin, moved + ":" + recordsNamespace.Tag("moved")}
	for i := range gitrepo.MaxRefsPerPush {
		tag := gitrepo.TagLease{Name: fmt.Sprintf("tag-%03d", i), Expect: expect}
		tags = append(tags, tag)
		push = append(push, expect+":"+recordsNamespace.Tag(tag.Name))
	}
	gitkit.Git(t, c.dir, push...)
	received := installPreReceive(t, c.origin, "")

	errs := c.DeleteRemoteTagsLeased("origin", tags, recordsNamespace)
	if len(errs) != len(tags) {
		t.Fatalf("DeleteRemoteTagsLeased() returned %d errors; want %d", len(errs), len(tags))
	}
	for i, err := range errs {
		var want error
		if i < 2 {
			want = gitrepo.ErrLeaseRejected
		}
		if !errors.Is(err, want) {
			t.Errorf("DeleteRemoteTagsLeased() for %s = %v; want %v", tags[i].Name, err, want)
		}
	}
	if got, want := gitkit.Git(t, c.dir, "ls-remote", c.origin, "refs/lym/tags/*"), moved+"\t"+recordsNamespace.Tag("moved"); got != want {
		t.Errorf("tags left on origin = %q; want %q", got, want)
	}
	if got := received(); got != 2 {
		t.Errorf("pushes origin received = %d; want 2", got)
	}
}

// queuedPushDeadline bounds the wait for a round's pushes to queue behind the held round lock.
const queuedPushDeadline = 30 * time.Second

// awaitQueuedPushes waits until dir holds want queued pushes, failing the test once queuedPushDeadline passes.
func awaitQueuedPushes(t *testing.T, dir string, want int) {
	t.Helper()

	deadline := time.Now().Add(queuedPushDeadline)
	for {
		queued, err := filepath.Glob(filepath.Join(dir, "*"+gitrepo.RoundRequestSuffix))
		if err != nil {
			t.Fatalf("list the queued pushes: %v", err)
		}
		if len(queued) == want {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("queued pushes in %s = %d; want %d", dir, len(queued), want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// pushRounds queues several branch pushes behind a held round lock and releases it.
// One round then pushes them all, and a ref that fails holds back no other and reports its failure.
// A push cancelled while it waits takes its request back and leaves the round to the others.
func (c *pushClone) pushRounds(t *testing.T) {
	tests := []struct {
		name     string
		remote   string
		branches []string
		// cancelled is the branch whose push is cancelled while the round lock is held, empty for none.
		cancelled string
		// wantFailure holds the branches whose push fails, each with the error it matches; nil matches any error.
		wantFailure map[string]error
		wantPushes  int
	}{
		{
			name: "one ref diverged and one deleted while queued", remote: "origin", wantPushes: 1,
			branches:    []string{"round-one", "round-diverged", "round-deleted", "round-two"},
			wantFailure: map[string]error{"round-diverged": gitrepo.ErrPushRejected, "round-deleted": nil},
		},
		// The hook declines the whole push, so each ref is pushed again alone: one push and three.
		{
			name: "one ref declined", remote: "origin", wantPushes: 4,
			branches:    []string{"round-three", "round-declined", "round-four"},
			wantFailure: map[string]error{"round-declined": gitrepo.ErrPushRejected},
		},
		{
			name: "an unreachable remote", remote: c.missing,
			branches:    []string{"round-lost", "round-lost-too"},
			wantFailure: map[string]error{"round-lost": nil, "round-lost-too": nil},
		},
		{
			name: "one push cancelled while queued", remote: "origin", wantPushes: 1,
			branches:    []string{"round-five", "round-cancelled", "round-six"},
			cancelled:   "round-cancelled",
			wantFailure: map[string]error{"round-cancelled": context.Canceled},
		},
	}
	gitkit.Git(t, c.dir, "push", c.origin, newBranch(t, c.dir, "round-sibling")+":refs/heads/round-diverged")
	for _, tt := range tests {
		passed := t.Run(tt.name, func(t *testing.T) {
			received := installPreReceive(t, c.origin,
				"while read old new ref; do\n  if [ \"$ref\" = refs/heads/round-declined ]; then exit 1; fi\ndone\n")
			tips := map[string]string{}
			for _, branch := range tt.branches {
				tips[branch] = newBranch(t, c.dir, branch)
			}
			held, err := lock.AcquireWriteLock(filepath.Join(c.dir, ".git", gitrepo.PushRoundLockFileName))
			if err != nil {
				t.Fatalf("take the round lock: %v", err)
			}
			released := false
			t.Cleanup(func() {
				if !released {
					_ = held.Release()
				}
			})
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			errs := make([]error, len(tt.branches))
			var pushes sync.WaitGroup
			for i, branch := range tt.branches {
				repo := gitrepo.New(c.dir)
				if branch == tt.cancelled {
					repo = gitrepo.NewContext(ctx, c.dir)
				}
				pushes.Go(func() { errs[i] = repo.PushBranch(tt.remote, branch, gitrepo.RefNamespace{}) })
			}
			queueDir := filepath.Join(c.dir, ".git", gitrepo.PushRoundDirName)
			awaitQueuedPushes(t, queueDir, len(tt.branches))
			if tt.cancelled != "" {
				cancel()
				// The cancelled push takes its request back while the round lock is still held.
				awaitQueuedPushes(t, queueDir, len(tt.branches)-1)
			}
			if _, deleted := tips["round-deleted"]; deleted {
				gitkit.Git(t, c.dir, "branch", "-D", "round-deleted")
			}
			released = true
			if err := held.Release(); err != nil {
				t.Fatalf("release the round lock: %v", err)
			}
			pushes.Wait()

			for i, branch := range tt.branches {
				wantErr, failing := tt.wantFailure[branch]
				if !failing {
					if errs[i] != nil {
						t.Errorf("PushBranch(%s) error = %v; want nil", branch, errs[i])
					}
					requireRemoteRef(t, c.origin, "refs/heads/"+branch, tips[branch])
					c.requireTracking(t, "origin", branch, tips[branch])
					continue
				}
				if errs[i] == nil || (wantErr != nil && !errors.Is(errs[i], wantErr)) {
					t.Errorf("PushBranch(%s) error = %v; want a failure matching %v", branch, errs[i], wantErr)
				}
				if bareBranchSHA(t, c.origin, "refs/heads/"+branch) == tips[branch] {
					t.Errorf("origin's %s holds the failed push's tip", branch)
				}
				c.requireTracking(t, "origin", branch, "")
			}
			if got := received(); got != tt.wantPushes {
				t.Errorf("pushes origin received = %d; want %d", got, tt.wantPushes)
			}
		})
		if !passed {
			return
		}
	}
}

// unrecordedPushes lands pushes whose tracking ref is locked by another process, and pushes that have no tracking ref.
func (c *pushClone) unrecordedPushes(t *testing.T) {
	tip := newBranch(t, c.dir, "locked")
	gitkit.Git(t, c.dir, "push", "origin", tip+":refs/heads/locked-doomed")
	for _, branch := range []string{"locked", "locked-doomed"} {
		filekit.WriteIn(t, c.dir, ".git/refs/remotes/origin/"+branch+".lock", "")
	}
	if err := c.PushBranch("origin", "locked", gitrepo.RefNamespace{}); err != nil {
		t.Errorf("PushBranch() with its tracking ref locked error = %v; want nil, since the transfer landed", err)
	}
	requireRemoteRef(t, c.origin, "refs/heads/locked", tip)
	c.requireTracking(t, "origin", "locked", "")
	deleted, err := c.DeleteRemoteBranch("origin", "locked-doomed", gitrepo.RefNamespace{})
	requireRead(t, "DeleteRemoteBranch() with its tracking ref locked", deleted, err, true)
	requireRemoteRef(t, c.origin, "refs/heads/locked-doomed", "")
	c.requireTracking(t, "origin", "locked-doomed", tip)
	for _, branch := range []string{"locked", "locked-doomed"} {
		if err := os.Remove(filepath.Join(c.dir, ".git", "refs", "remotes", "origin", branch+".lock")); err != nil {
			t.Errorf("remove the held lock of %s: %v; want the pushes to have left it in place", branch, err)
		}
	}

	gitkit.Git(t, c.dir, "remote", "add", "-t", "other", "narrow", c.second)
	before := gitkit.Git(t, c.dir, "for-each-ref", "refs/remotes")
	for branch, remote := range map[string]string{"by-path": c.second, "unmapped": "narrow"} {
		tip := newBranch(t, c.dir, branch)
		if err := c.PushBranch(remote, branch, gitrepo.RefNamespace{}); err != nil {
			t.Errorf("PushBranch(%s, %s) error = %v; want nil", remote, branch, err)
		}
		requireRemoteRef(t, c.second, "refs/heads/"+branch, tip)
	}
	if after := gitkit.Git(t, c.dir, "for-each-ref", "refs/remotes"); after != before {
		t.Errorf("tracking refs after pushes no refspec maps = %q; want them unchanged at %q", after, before)
	}
}

// dropTracking drops a branch's tracking ref and upstream settings, twice over.
func (c *pushClone) dropTracking(t *testing.T) {
	newBranch(t, c.dir, "dropped")
	gitkit.Git(t, c.dir, "push", "-u", "origin", "dropped")
	for range 2 {
		if err := c.DropRemoteTracking("origin", "dropped"); err != nil {
			t.Fatalf("DropRemoteTracking() error = %v; want nil", err)
		}
		c.requireTracking(t, "origin", "dropped", "")
		if settings, _, code, err := runGit(t, c.dir, "config", "--get-regexp", `^branch\.dropped\.`); err != nil || code == 0 {
			t.Errorf("settings of the dropped branch = (%q, %v); want none", settings, err)
		}
	}
}

// fetchAndPull follows origin from another clone while the first clone moves and deletes origin's branches.
func (c *pushClone) fetchAndPull(t *testing.T) {
	gitkit.Git(t, c.dir, "push", c.origin, "main:removed", "main:removed-later")
	dir, repo := cloneFromBare(t, t.TempDir(), "follower", c.origin)
	git := func(args ...string) { t.Helper(); gitkit.Git(t, dir, args...) }
	fetch := func(stage string) {
		t.Helper()
		if err := repo.Fetch(); err != nil {
			t.Fatalf("Fetch() %s error = %v; want nil", stage, err)
		}
	}
	requireRef := func(ref, want string) {
		t.Helper()
		if got := branchSHA(t, dir, ref); got != want {
			t.Errorf("%s after Fetch() = %q; want %q", ref, got, want)
		}
	}
	base := requireCurrentSHA(t, repo)

	moved := newBranch(t, c.dir, "moved")
	gitkit.Git(t, c.dir, "push", c.origin, "moved:main", ":removed")
	fetch("of a moved and a deleted branch")
	requireRef("refs/remotes/origin/main", moved)
	requireRef("refs/remotes/origin/removed", "")
	requireHead(t, "Fetch()", repo, base)
	if err := repo.Pull(); err != nil {
		t.Fatalf("Pull() error = %v; want nil", err)
	}
	requireHead(t, "Pull()", repo, moved)

	git("tag", "local-only")
	git("config", "--add", "remote.origin.fetch", "+refs/lym/tags/*:refs/tags/*")
	gitkit.Git(t, c.dir, "push", c.origin, "moved:refs/lym/tags/archived", "moved:refs/tags/followed", ":removed-later")
	fetch("with a refspec that writes local tags")
	requireRef("refs/remotes/origin/removed-later", "")
	requireRef("refs/tags/local-only", moved)
	if err := repo.Pull(); err != nil {
		t.Fatalf("Pull() with a refspec that writes local tags error = %v; want nil", err)
	}
	if _, err := repo.FetchWithArgs("origin", moved); err != nil {
		t.Fatalf("FetchWithArgs(origin, %s) error = %v; want nil", moved, err)
	}
	requireRef("refs/tags/archived", "")
	requireRef("refs/tags/followed", "")
	if _, err := repo.FetchWithArgs("origin", "refs/lym/tags/archived:refs/tags/archived"); err != nil {
		t.Fatalf("FetchWithArgs() of a named tag error = %v; want nil", err)
	}
	requireRef("refs/tags/archived", moved)

	// The tags' commits never reached this clone, as after a gc that pruned them under a fetch.
	for name, fetchAgain := range map[string]func() error{
		"Fetch()":         repo.Fetch,
		"Pull()":          repo.Pull,
		"FetchWithArgs()": func() error { _, err := repo.FetchWithArgs("origin"); return err },
	} {
		tag := "lost-to-" + strings.ToLower(strings.TrimSuffix(name, "()"))
		lost := newBranch(t, c.dir, tag)
		gitkit.Git(t, c.dir, "push", c.origin, lost+":refs/lym/tags/"+tag)
		filekit.WriteIn(t, dir, ".git/refs/tags/"+tag, lost+"\n")
		if err := fetchAgain(); err != nil {
			t.Fatalf("%s with a tag whose object is missing error = %v; want the object restored from origin", name, err)
		}
		git("cat-file", "-e", "refs/tags/"+tag+"^{tree}")
	}
	git("fsck", "--connectivity-only", "--no-dangling")

	const lostEverywhere = "1234567890123456789012345678901234567890"
	filekit.WriteIn(t, dir, ".git/refs/tags/lost-everywhere", lostEverywhere+"\n")
	if err := repo.Fetch(); err == nil {
		t.Error("Fetch() with a tag whose object origin lacks too error = nil; want a failure")
	}
	missing, err := repo.MissingRefTips()
	requireList(t, "MissingRefTips()", missing, err, gitrepo.RefTip{Name: "refs/tags/lost-everywhere", Object: lostEverywhere})
	if err := os.Remove(filepath.Join(dir, ".git", "refs", "tags", "lost-everywhere")); err != nil {
		t.Fatalf("remove the tag whose object nobody holds: %v", err)
	}

	gitkit.Git(t, c.dir, "checkout", "-q", "moved")
	diverged := newBranch(t, c.dir, "moved-again")
	gitkit.Git(t, c.dir, "push", c.origin, "moved-again:main")
	git("commit", "--allow-empty", "-m", "local")
	local := requireCurrentSHA(t, repo)
	if err := repo.Pull(); err == nil || strings.Contains(err.Error(), "fatal:") {
		t.Errorf("Pull() of a diverged branch error = %v; want a refusal without git's raw stderr", err)
	}
	requireHead(t, "the refused Pull()", repo, local)

	git("remote", "add", "second", c.origin)
	git("config", "fetch.all", "true")
	fetch("with fetch.all on")
	requireRef("refs/remotes/second/main", diverged)
	git("config", "fetch.all", "false")

	for url, wantInTransit := range map[string]bool{c.missing: true, t.TempDir(): false} {
		git("remote", "set-url", "origin", url)
		err := repo.Fetch()
		if err == nil || strings.Contains(err.Error(), "fatal:") || errors.Is(err, gitrepo.ErrFetchTransport) != wantInTransit {
			t.Errorf("Fetch() from %s error = %v; want one without git's raw stderr that matches ErrFetchTransport: %v", url, err, wantInTransit)
		}
	}
}
