// export_test.go exposes the push round's file names and the walk's bound to the package's external tests.
// It also gives them the plain push of a branch by its name.

package gitrepo

// InProcessWalkLimit is the most commits a reachability walk in process visits.
const InProcessWalkLimit = inProcessWalkLimit

// PushRoundLockFileName is the round lock's file name in a repository's common git dir.
const PushRoundLockFileName = pushRoundLockFileName

// PushRoundDirName is the name of the directory in a repository's common git dir that holds queued pushes.
const PushRoundDirName = pushRoundDirName

// MaxRefsPerPush is the most refs one git push of a round sends.
const MaxRefsPerPush = maxRefsPerPush

// RoundRequestSuffix ends the file name of a queued push.
const RoundRequestSuffix = roundRequestSuffix

// PushBranch pushes the local branch to the same-named branch on the named remote, without rebasing or forcing;
// the branch need not be checked out.
// A rejection returns an error wrapping ErrPushRejected with git's rejection line.
// A refusal for want of authentication or permission wraps ErrPushAuthRefused.
// A retryable remote refusal that outlasts the bounded retry wraps ErrPushRetriesExhausted.
// The transfer runs outside the remote-refs lock, and the branch's remote-tracking ref is written under it afterwards.
func (r *Repo) PushBranch(remote, branch string, ns RefNamespace) error {
	return mapPlainPushError(r.pushPlainWithRetry(remote, "refs/heads/"+branch, branch, ns))
}

// PushRebaseFree pushes the checked-out branch without rebasing.
// A branch with no upstream gets its remote branch as upstream.
// A rejection returns an error wrapping ErrPushRejected with git's rejection line.
// It covers a non-fast-forward and a remote reason such as a declining hook.
// A retryable remote refusal that outlasts the bounded retry wraps ErrPushRetriesExhausted, not ErrPushRejected.
// A refusal for want of authentication or permission wraps ErrPushAuthRefused with git's refusal line.
// It is never retried, and it never maps to ErrPushRejected.
// It takes no push-serialising lock of its own;
// the transfer runs outside the repository's remote-refs lock,
// and the tracking ref and upstream are written under it afterwards.
func (r *Repo) PushRebaseFree(ns RefNamespace) error {
	branch, err := r.CurrentBranch()
	if err != nil {
		return mapPlainPushError(err)
	}
	return mapPlainPushError(r.pushPlainWithRetry("", "refs/heads/"+branch, branch, ns))
}
