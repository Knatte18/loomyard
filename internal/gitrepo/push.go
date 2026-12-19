// push.go implements the push surface: pushes, remote-branch moves and deletions, and tracking-ref removal.
// Each push sends to the remote's push URL outside the remote-refs lock.
// Every push goes out in the repository's push round, with the other pushes queued for the same URL.
// That covers a tag push, a remote-branch delete and a leased update.
// The one exception is UpdateRemoteBranchLeasedUnderHeldLocks, for a caller that holds both locks.
// It transfers under the remote-refs lock and outside the push round.
// Git writes no remote-tracking ref while the transfer runs.
// Once the transfer succeeded, the push records the result in the tracking ref under the lock.
// The tracking-ref drop runs wholly under the lock.
// Committing is always the caller's separate StageAndCommit or StageAllAndCommit call.

package gitrepo

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"

	"github.com/Knatte18/loomyard/internal/dotgit"
	"github.com/Knatte18/loomyard/internal/gitexec"
	"github.com/Knatte18/loomyard/internal/lock"
	"github.com/Knatte18/loomyard/internal/logger"
)

// ErrPushRejected is matched with errors.Is against the error PushRebaseFree returns when the remote rejects the push.
// The rejection is a non-fast-forward push or a remote reason such as a declining hook.
// A rejection alone does not show that origin holds commits the branch lacks; a caller that must know fetches and compares.
var ErrPushRejected = errors.New("gitrepo: push rejected")

// ErrLeaseRejected is matched with errors.Is against the error that a leased remote-branch update or delete returns.
// It is reported when the remote branch no longer sits at the expected SHA, not as a failure of the push itself.
var ErrLeaseRejected = errors.New("gitrepo: lease rejected (remote branch moved)")

// leaseRejectedTrigger is the git-push stderr substring meaning a --force-with-lease expectation no longer held.
// Git words it `! [rejected] <ref> (stale info)`, untranslated, so a translated git locale defeats the match.
const leaseRejectedTrigger = "stale info"

// PushLockFileName is the name of the single-pusher lock file that a coalesced push takes in the checkout's git dir.
const PushLockFileName = "lym-push.lock"

// PushLockPath returns the path of the single-pusher lock file, which lives in the checkout's own git dir.
// No commit can stage a file there.
// A caller that must keep a coalesced push off the checkout while it works takes the same file.
func (r *Repo) PushLockPath() (string, error) {
	gitDir, err := r.GitDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(gitDir, PushLockFileName), nil
}

// rebaseRetryTriggers are the git-push stderr substrings that mean the remote has commits this checkout lacks.
var rebaseRetryTriggers = []string{"non-fast-forward", "rejected", "fetch first"}

// ErrPushAuthRefused is matched with errors.Is against the error a push returns when the remote refuses it.
// Retrying cannot clear the refusal, which is neither a rejection nor a transport failure.
// The error also carries git's refusal line.
var ErrPushAuthRefused = errors.New("gitrepo: push refused for authentication or permission")

// authRefusalTriggers match git-push stderr that says the remote refused for want of authentication or permission.
// They use GitHub's wording, untranslated, so a translated git locale defeats the match.
var authRefusalTriggers = []string{"Permission to", "denied to", "returned error: 403", "Authentication failed", "could not read Username"}

// Push runs git push, and after one non-fast-forward rejection runs pull --rebase and retries.
// The branch lands under the origin ref name ns maps it to.
// The worktree must be clean.
// Callers must re-read CurrentSHA after Push if SHAs were captured beforehand.
func (r *Repo) Push(ns RefNamespace) error {
	return r.pushWithRebaseRetry(ns)
}

// ErrPullRebaseFailed is matched with errors.Is against the error a push returns when its recovery rebase was aborted.
// It tells a replayable conflict from every other push failure.
var ErrPullRebaseFailed = errors.New("gitrepo: pull --rebase failed")

// abortedRebaseError carries the failed rebase's message unchanged and unwraps to ErrPullRebaseFailed.
type abortedRebaseError struct {
	message string
}

// Error returns the failed rebase's message.
func (e abortedRebaseError) Error() string { return e.message }

// Unwrap returns ErrPullRebaseFailed.
func (e abortedRebaseError) Unwrap() error { return ErrPullRebaseFailed }

// pushWithRebaseRetry pushes the checked-out branch.
// On a rebaseRetryTriggers match it runs git pull --rebase once, retries, and aborts the rebase if it fails.
// A first push establishes tracking.
// A rebase that failed and was aborted returns an error satisfying errors.Is(err, ErrPullRebaseFailed).
func (r *Repo) pushWithRebaseRetry(ns RefNamespace) error {
	err := r.pushPlainWithRetry("", "", "", ns)
	if err == nil {
		return nil
	}
	// An exhausted retry is a plain push failure.
	// Its remote-rejected lines match rebaseRetryTriggers, so the rebase must not run for it.
	if errors.Is(err, ErrPushRetriesExhausted) {
		return fmt.Errorf("gitrepo: git push: %w", err)
	}

	var gitErr *gitexec.GitError
	if !errors.As(err, &gitErr) || !containsAny(gitErr.Stderr, rebaseRetryTriggers) {
		return fmt.Errorf("gitrepo: git push: %w", err)
	}

	rebaseErr := r.withRemoteRefs(func() error {
		_, err := r.runChecked("pull", "--rebase")
		return err
	})
	if rebaseErr != nil {
		// Branch on the error's type, not its message: only a *GitError means git ran and rejected the rebase.
		// That justifies the rebase --abort below.
		// Any other error means git never ran, so an abort would be wrong, and this returns at once.
		var rebaseGitErr *gitexec.GitError
		if !errors.As(rebaseErr, &rebaseGitErr) {
			return rebaseErr
		}

		_, abortErr := r.runChecked("rebase", "--abort")
		var abortGitErr *gitexec.GitError
		switch {
		case abortErr == nil:
		case errors.As(abortErr, &abortGitErr):
			if !strings.Contains(strings.ToLower(abortGitErr.Stderr), "no rebase in progress") {
				return fmt.Errorf("gitrepo: git pull --rebase: %s (and rebase --abort failed, repository may be left mid-rebase: %s)", rebaseGitErr.Stderr, abortGitErr.Stderr)
			}
		default:
			return fmt.Errorf("gitrepo: git pull --rebase: %s (and rebase --abort could not run, repository may be left mid-rebase: %v)", rebaseGitErr.Stderr, abortErr)
		}
		return abortedRebaseError{message: fmt.Sprintf("gitrepo: git pull --rebase: %s", rebaseGitErr.Stderr)}
	}

	err = r.pushPlainWithRetry("", "", "", ns)
	if err != nil {
		return fmt.Errorf("gitrepo: git push (retry after rebase): %w", err)
	}
	return nil
}

// pushPlainWithRetry runs the plain push through PushWithRetry.
// Each attempt goes out in the repository's push round.
// Every attempt and backoff runs outside the remote-refs lock.
// Once an attempt succeeds, the pushed commit is recorded in the branch's tracking ref under the lock.
// With both remote and branch empty, it pushes the checked-out branch to the default push remote.
// It pushes to the branch of the same name there, and a branch with no upstream takes that branch as its upstream.
// With a named branch it pushes source to the origin ref name ns maps the branch to on remote.
// An empty source means refs/heads/<branch>, and the branch need not be checked out.
// The commit recorded is the one source names when the push starts.
func (r *Repo) pushPlainWithRetry(remote, source, branch string, ns RefNamespace) error {
	if branch == "" {
		current, err := r.CurrentBranch()
		if err != nil {
			return err
		}
		branch = current
	}
	if source == "" {
		source = "refs/heads/" + branch
	}
	dest, err := r.resolvePushDestination(remote, branch, ns)
	if err != nil {
		return err
	}
	sha, err := r.ResolveSHA(source)
	if err != nil {
		return err
	}
	err = PushWithRetry(func() error {
		return r.pushInRound(dest.url, source+":"+ns.Branch(branch), "")
	}, branch, ns, PushBackoffDelays(), r.pushSleep)
	if err != nil {
		return err
	}
	r.recordLandedPush(dest, sha, true)
	return nil
}

// traceLandedPush leaves a trace line naming the checkout, the remote ref a push moved and its new tip, "" for a delete,
// so the process that moved a remote ref can be found from the logs.
func (r *Repo) traceLandedPush(dest pushDestination, sha string) {
	logger.Info("gitrepo: push landed", "repo", r.path, "remote", dest.remote, "ref", dest.namespace.Branch(dest.branch), "tip", sha)
}

// recordLandedPush records a push whose transfer already landed, sha being the remote ref's new tip, "" for a delete.
// It first leaves the push's trace line.
// It logs a failure of the record instead of returning it.
// The remote has changed, so reporting the push as failed would be wrong.
// A fetch corrects a tracking ref that the push moved.
// A ref that a delete left behind stays until something drops it, so the warning names that ref.
func (r *Repo) recordLandedPush(dest pushDestination, sha string, keepNewer bool) {
	r.traceLandedPush(dest, sha)
	if err := r.recordPush(dest, sha, keepNewer); err != nil {
		logger.Warn("gitrepo: push landed but its tracking ref was not recorded", "branch", dest.branch, "trackingRef", dest.trackingRef, "error", err)
	}
}

// PushBranch pushes the local branch to the same-named branch on the named remote, without rebasing or forcing;
// the branch need not be checked out.
// A rejection returns an error wrapping ErrPushRejected with git's rejection line.
// A refusal for want of authentication or permission wraps ErrPushAuthRefused.
// A retryable remote refusal that outlasts the bounded retry wraps ErrPushRetriesExhausted.
// The transfer runs outside the remote-refs lock, and the branch's remote-tracking ref is written under it afterwards.
func (r *Repo) PushBranch(remote, branch string, ns RefNamespace) error {
	return mapPlainPushError(r.pushPlainWithRetry(remote, "", branch, ns))
}

// PushCommit pushes the commit sha to the branch on the named remote, without rebasing or forcing.
// It needs no local branch.
// It records the push in the branch's remote-tracking ref and returns the classified push errors.
func (r *Repo) PushCommit(remote, sha, branch string, ns RefNamespace) error {
	return mapPlainPushError(r.pushPlainWithRetry(remote, sha, branch, ns))
}

// PushTag pushes the local tag to the named remote, under the origin ref name ns maps the tag to, in one attempt.
// The push goes out in the repository's push round.
// It never forces, takes no remote-refs lock and writes no local ref.
func (r *Repo) PushTag(remote, tag string, ns RefNamespace) error {
	dest, err := r.resolvePushDestination(remote, tag, ns)
	if err != nil {
		return fmt.Errorf("gitrepo: push tag %s to %s: %w", tag, remote, err)
	}
	if err := r.pushInRound(dest.url, "refs/tags/"+tag+":"+ns.Tag(tag), ""); err != nil {
		return fmt.Errorf("gitrepo: push tag %s to %s: %w", tag, remote, err)
	}
	return nil
}

// configKeyNotSetExit is the exit code `git config --unset` answers when the key is absent.
const configKeyNotSetExit = 5

// DropRemoteTracking deletes the remote-tracking ref refs/remotes/<remote>/<branch>.
// It unsets branch.<branch>.remote and branch.<branch>.merge, all in one hold of the remote-refs lock.
// An absent tracking ref and an absent upstream setting are no error, so a repeated call succeeds; any other git failure is returned.
// A setting that a read in process finds absent costs no git process.
// Neither does an absent tracking ref, where this handle's reads run in process.
// It touches no remote and no local branch.
func (r *Repo) DropRemoteTracking(remote, branch string) error {
	return r.withRemoteRefs(func() error {
		trackingRef := "refs/remotes/" + remote + "/" + branch
		if _, err := r.RefSHA(trackingRef); !r.readsInProcess() || !errors.Is(err, ErrRefNotFound) {
			if _, err := r.runChecked("update-ref", "-d", trackingRef); err != nil {
				return fmt.Errorf("gitrepo: drop remote-tracking ref %s/%s: %w", remote, branch, err)
			}
		}
		keys := []string{"branch." + branch + ".remote", "branch." + branch + ".merge"}
		held, answered := r.localConfigHolds(keys)
		for _, key := range keys {
			if answered && !held[key] {
				continue
			}
			_, err := r.runChecked("config", "--unset", key)
			var gitErr *gitexec.GitError
			if err != nil && !(errors.As(err, &gitErr) && gitErr.ExitCode == configKeyNotSetExit) {
				return fmt.Errorf("gitrepo: unset %s: %w", key, err)
			}
		}
		return nil
	})
}

// DeleteRemoteTrackingRef deletes the remote-tracking ref of a branch.
// It is the ref that the remote's fetch refspecs map the branch's ref under ns to.
// The ref is resolved as a push destination resolves its tracking ref, and deleted in one hold of the remote-refs lock.
// It touches no config, so the branch keeps its upstream setting and reads as upstream-set with a pruned ref.
// An absent ref, or a remote whose refspecs map no ref, is no error.
// It touches no remote and no local branch.
func (r *Repo) DeleteRemoteTrackingRef(remote, branch string, ns RefNamespace) error {
	dest, err := r.resolvePushDestination(remote, branch, ns)
	if err != nil {
		return err
	}
	if dest.trackingRef == "" {
		return nil
	}
	return r.withRemoteRefs(func() error {
		if err := r.moveTrackingRef(dest.trackingRef, "", false); err != nil {
			return fmt.Errorf("gitrepo: delete remote-tracking ref %s: %w", dest.trackingRef, err)
		}
		return nil
	})
}

// PushRebaseFree pushes the checked-out branch without rebasing.
// A branch with no upstream gets its remote branch as upstream.
// A rejection returns an error wrapping ErrPushRejected with git's rejection line.
// It covers a non-fast-forward and a remote reason such as a declining hook.
// A remote "(failed)" or "cannot lock ref" refusal is retried a bounded number of times,
// and an exhausted retry wraps ErrPushRetriesExhausted rather than mapping to ErrPushRejected.
// A refusal for want of authentication or permission wraps ErrPushAuthRefused with git's refusal line.
// It is never retried, and it never maps to ErrPushRejected.
// It takes no push-serialising lock of its own;
// the transfer runs outside the repository's remote-refs lock,
// and the tracking ref and upstream are written under it afterwards.
func (r *Repo) PushRebaseFree(ns RefNamespace) error {
	return mapPlainPushError(r.pushPlainWithRetry("", "", "", ns))
}

// mapPlainPushError maps the error of a plain push to the package's classified push errors.
// Nil stays nil.
// An exhausted retry wraps ErrPushRetriesExhausted, and an authentication refusal wraps ErrPushAuthRefused.
// A rejection wraps ErrPushRejected and carries git's rejection line followed by the push's `remote:` lines,
// so a hook's own refusal text reaches the caller.
// Every other failure is wrapped as a git push failure.
func mapPlainPushError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrPushRetriesExhausted) {
		return fmt.Errorf("gitrepo: git push: %w", err)
	}
	var gitErr *gitexec.GitError
	if errors.As(err, &gitErr) {
		// A declined push prints a "rejected" line too, so the auth class is checked before the rejection class.
		if line, found := lastLineHolding(gitErr.Stderr, authRefusalTriggers); found {
			return fmt.Errorf("%w: %s", ErrPushAuthRefused, line)
		}
		if line, found := lastLineHolding(gitErr.Stderr, rebaseRetryTriggers); found {
			detail := line
			for _, remoteLine := range remoteLines(gitErr.Stderr) {
				if remoteLine != line {
					detail += "; " + remoteLine
				}
			}
			return fmt.Errorf("%w: %s", ErrPushRejected, detail)
		}
	}
	return fmt.Errorf("gitrepo: git push: %w", err)
}

// remoteLines returns the trimmed lines of stderr that git relays from the remote, those starting with `remote:`.
func remoteLines(stderr string) []string {
	var lines []string
	for _, line := range strings.Split(stderr, "\n") {
		if trimmed := strings.TrimSpace(line); strings.HasPrefix(trimmed, "remote:") {
			lines = append(lines, trimmed)
		}
	}
	return lines
}

// lastLineHolding returns the last line of stderr that holds one of triggers, trimmed.
func lastLineHolding(stderr string, triggers []string) (line string, found bool) {
	lines := strings.Split(stderr, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if candidate := strings.TrimSpace(lines[i]); containsAny(candidate, triggers) {
			return candidate, true
		}
	}
	return "", false
}

// DeleteRemoteBranch deletes the origin ref ns maps branch to on the named remote via `git push --delete`.
// It first lists that exact ref with `git ls-remote`, because git deletes a missing full-name ref silently.
// An absent remote ref returns (false, nil) and pushes nothing, an idempotent success.
// The executors in fabric's destruction gate are idempotent for an already-absent target,
// and the common case is a branch that was never pushed.
// deleted is returned separately from err so the caller's mutation record can tell a removal from an absent ref.
// The deletion runs outside the remote-refs lock,
// and the branch's remote-tracking ref is deleted under it afterwards.
func (r *Repo) DeleteRemoteBranch(remote, branch string, ns RefNamespace) (deleted bool, err error) {
	dest, err := r.resolvePushDestination(remote, branch, ns)
	if err != nil {
		return false, err
	}
	remoteRef := ns.Branch(branch)
	listing, err := r.runChecked("ls-remote", dest.url, remoteRef)
	if err != nil {
		return false, fmt.Errorf("gitrepo: git ls-remote %s: %w", remoteRef, err)
	}
	if !listsRef(listing, remoteRef) {
		return false, nil
	}
	if err = r.pushInRound(dest.url, ":"+remoteRef, ""); err != nil {
		return false, fmt.Errorf("gitrepo: git push --delete: %w", err)
	}
	r.recordLandedPush(dest, "", false)
	return true, nil
}

// listsRef reports whether an ls-remote listing holds a line for exactly the ref name ref.
func listsRef(listing, ref string) bool {
	for _, line := range strings.Split(listing, "\n") {
		if _, name, found := strings.Cut(strings.TrimSpace(line), "\t"); found && name == ref {
			return true
		}
	}
	return false
}

// DeleteRemoteBranchLeased deletes the origin ref ns maps branch to on the named remote via `git push --delete`.
// It deletes by the full name, under a force-with-lease.
// The lease succeeds only while the remote branch still sits at expectSHA.
// expectSHA must be a valid hex object name, or ErrInvalidSHA is returned before any git spawn.
// An already-absent remote ref is a failed lease, not an idempotent success:
// the lease names the SHA the caller saw, so a branch that moved or vanished since then fails it.
// A failed lease returns an error matching ErrLeaseRejected under errors.Is and naming expectSHA;
// every other failure returns the wrapped git error and never matches it.
// The deletion runs outside the remote-refs lock,
// and the branch's remote-tracking ref is deleted under it afterwards.
func (r *Repo) DeleteRemoteBranchLeased(remote, branch, expectSHA string, ns RefNamespace) error {
	if !validSHA(expectSHA) {
		return ErrInvalidSHA
	}

	dest, err := r.resolvePushDestination(remote, branch, ns)
	if err != nil {
		return err
	}
	remoteRef := ns.Branch(branch)
	lease := "--force-with-lease=" + remoteRef + ":" + expectSHA
	err = r.pushInRound(dest.url, ":"+remoteRef, lease)
	if err == nil {
		r.recordLandedPush(dest, "", false)
		return nil
	}
	var gitErr *gitexec.GitError
	if errors.As(err, &gitErr) && strings.Contains(gitErr.Stderr, leaseRejectedTrigger) {
		return fmt.Errorf("gitrepo: git push --delete (leased at %s): %w", expectSHA, ErrLeaseRejected)
	}
	return fmt.Errorf("gitrepo: git push --delete (leased at %s): %w", expectSHA, err)
}

// UpdateRemoteBranchLeased moves the origin ref ns maps branch to on the named remote to sha.
// It runs under a force-with-lease on expectSHA.
// sha may be an ancestor of expectSHA, so the branch can move backwards.
// sha and expectSHA must be valid hex object names, or ErrInvalidSHA is returned before any git spawn.
// An empty expectSHA is a lease on absence: the update succeeds only while the remote branch does not exist.
// A branch that moved or vanished since expectSHA was read is a failed lease, returned bare as ErrLeaseRejected;
// every other failure (network, authentication, a hook rejection) returns the wrapped git error and never the sentinel.
// A refusal for want of authentication or permission also wraps ErrPushAuthRefused with git's refusal line.
// It takes its lease from expectSHA alone.
// The transfer runs outside the remote-refs lock,
// and the branch's remote-tracking ref moves to sha under it afterwards.
func (r *Repo) UpdateRemoteBranchLeased(remote, branch, sha, expectSHA string, ns RefNamespace) error {
	if !validSHA(sha) || (expectSHA != "" && !validSHA(expectSHA)) {
		return ErrInvalidSHA
	}

	dest, err := r.resolvePushDestination(remote, branch, ns)
	if err != nil {
		return err
	}
	remoteRef := ns.Branch(branch)
	lease := "--force-with-lease=" + remoteRef + ":" + expectSHA
	err = r.pushInRound(dest.url, sha+":"+remoteRef, lease)
	if err == nil {
		r.recordLandedPush(dest, sha, false)
		return nil
	}
	return leasedPushError(err, expectSHA)
}

// leasedPushError maps the error of a push leased on expectSHA to the errors a leased update answers.
func leasedPushError(err error, expectSHA string) error {
	// ErrLeaseRejected is a sentinel consumers match with errors.Is, so it is returned bare.
	var gitErr *gitexec.GitError
	if errors.As(err, &gitErr) && strings.Contains(gitErr.Stderr, leaseRejectedTrigger) {
		return ErrLeaseRejected
	}
	if gitErr != nil {
		if line, found := lastLineHolding(gitErr.Stderr, authRefusalTriggers); found {
			return fmt.Errorf("gitrepo: git push --force-with-lease (leased at %s): %w: %s: %w", expectSHA, ErrPushAuthRefused, line, err)
		}
	}
	return fmt.Errorf("gitrepo: git push --force-with-lease (leased at %s): %w", expectSHA, err)
}

// containsAny reports whether s contains any substring from substrs.
func containsAny(s string, substrs []string) bool {
	for _, substr := range substrs {
		if strings.Contains(s, substr) {
			return true
		}
	}
	return false
}

// PushCoalesced pushes under a single-pusher lock, giving cross-process coalescing.
// Returns immediately if nothing is unpushed once the lock is acquired.
// The push may run `git pull --rebase` and retry,
// so a SHA the caller read before the call can be stale after it.
func (r *Repo) PushCoalesced(ns RefNamespace) error {
	lockPath, err := r.PushLockPath()
	if err != nil {
		return err
	}
	l, err := lock.AcquireWriteLock(lockPath)
	if err != nil {
		return fmt.Errorf("gitrepo: acquire push lock: %w", err)
	}
	defer l.Release()

	unpushed, err := r.HasUnpushed()
	if err != nil {
		return err
	}
	if !unpushed {
		return nil
	}
	return r.pushWithRebaseRetry(ns)
}

// headAtUpstream reports whether HEAD and its upstream's remote-tracking ref resolve in process to one commit.
// It is false whenever either does not resolve.
func (r *Repo) headAtUpstream() bool {
	upstream, err := r.UpstreamSHA()
	if err != nil {
		return false
	}
	head, err := r.CurrentSHA()
	return err == nil && head == upstream
}

// headOutsideUpstreamInProcess answers, read in process, whether HEAD or its upstream holds a commit the other lacks.
// With headAhead set it asks whether HEAD holds a commit the upstream lacks, and otherwise the reverse.
// answered is false when the upstream does not resolve in process or the walk cannot answer as git would.
// It is also false when no fetch refspec of the upstream's remote maps the upstream, which git then cannot resolve.
func (r *Repo) headOutsideUpstreamInProcess(headAhead bool) (outside, answered bool) {
	upstream, err := r.UpstreamSHA()
	if err != nil || !r.upstreamMappedByRefspec() {
		return false, false
	}
	tip, end := upstream, string(plumbing.HEAD)
	if !headAhead {
		tip, end = end, tip
	}
	reachable, answered := r.reachesInProcess(tip, end)
	return !reachable, answered
}

// headLacksUpstreamInProcess reports, read in process, whether HEAD has no upstream for `@{u}` to name.
// That holds for a detached HEAD and for a branch no config scope gives a merge ref.
// It is false wherever this handle's reads go through git, and wherever HEAD or the config does not read in process.
func (r *Repo) headLacksUpstreamInProcess() bool {
	if !r.readsInProcess() {
		return false
	}
	branch, detached, err := r.HeadRef()
	if err != nil {
		return false
	}
	if detached {
		return true
	}
	listing, answered := r.configListingInProcess()
	if !answered {
		return false
	}
	mergeKey := "branch." + branch + ".merge"
	return !slices.ContainsFunc(listing, func(entry dotgit.ConfigEntry) bool { return entry.Key == mergeKey })
}

// upstreamMappedByRefspec reports whether a fetch refspec of the upstream remote of HEAD's branch maps its merge ref.
// It is false for a detached HEAD and for a config that does not read in process.
func (r *Repo) upstreamMappedByRefspec() bool {
	mapped, err := readGoGit(r, func(repo *git.Repository) (bool, error) {
		head, err := repo.Reference(plumbing.HEAD, false)
		if err != nil {
			return false, err
		}
		cfg, err := repo.Config()
		if err != nil {
			return false, err
		}
		tracked, found := cfg.Branches[head.Target().Short()]
		if !found {
			return false, nil
		}
		remote, found := cfg.Remotes[tracked.Remote]
		return found && slices.ContainsFunc(remote.Fetch, func(spec config.RefSpec) bool { return spec.Match(tracked.Merge) }), nil
	})
	return err == nil && mapped
}

// HasUnpushed reports whether HEAD is ahead of its upstream.
// No upstream configured is treated as unpushed (true), so the first push still happens.
// A HEAD and an upstream that resolve in process to one commit answer false with no git.
// A HEAD within a few hundred commits of its upstream is answered in process where the read can answer as git would.
// Where reads run in process, a detached HEAD or a branch the config gives no upstream answers true with no git.
// A spawn failure returns (false, err);
// a non-zero git exit folds into (true, nil).
func (r *Repo) HasUnpushed() (bool, error) {
	if r.headAtUpstream() {
		return false, nil
	}
	if unpushed, answered := r.headOutsideUpstreamInProcess(true); answered {
		return unpushed, nil
	}
	if r.headLacksUpstreamInProcess() {
		return true, nil
	}
	stdout, err := r.runChecked("rev-list", "--count", "@{u}..HEAD")
	if err == nil {
		return strings.TrimSpace(stdout) != "0", nil
	}
	var gitErr *gitexec.GitError
	if errors.As(err, &gitErr) {
		return true, nil
	}
	return false, err
}

// HasUnpulled reports whether the upstream, as last fetched, holds commits HEAD lacks.
// It reads the remote-tracking ref without fetching,
// so a caller wanting the remote's current state fetches first.
// No upstream configured is treated as unpulled (true).
// That is the conservative answer for a caller deciding whether a rejection is safe to retry.
// A HEAD and an upstream that resolve in process to one commit answer false with no git.
// An upstream within a few hundred commits of HEAD is answered in process where the read can answer as git would.
// A spawn failure returns (false, err);
// a non-zero git exit folds into (true, nil).
func (r *Repo) HasUnpulled() (bool, error) {
	if r.headAtUpstream() {
		return false, nil
	}
	if unpulled, answered := r.headOutsideUpstreamInProcess(false); answered {
		return unpulled, nil
	}
	stdout, err := r.runChecked("rev-list", "--count", "HEAD..@{u}")
	if err == nil {
		return strings.TrimSpace(stdout) != "0", nil
	}
	var gitErr *gitexec.GitError
	if errors.As(err, &gitErr) {
		return true, nil
	}
	return false, err
}
