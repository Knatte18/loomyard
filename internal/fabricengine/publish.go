// publish.go sends commits to origin: onto a branch, as an archive tag, or as a leased move of a branch.
// Each send looks up where the repository keeps its refs on origin and checks the commit for secrets first.
// A commit is sent from no other file, bar the exceptions the package's destructive guard lists.

package fabricengine

import (
	"errors"
	"fmt"

	"github.com/Knatte18/loomyard/internal/gitrepo"
)

// branchPublication is a commit to send onto a branch of a remote.
type branchPublication struct {
	// dir is the hub's checkout the commit is sent from.
	dir string
	// remote is empty for the default push, which gives a branch with no upstream its upstream.
	remote string
	branch string
	// commit is a full commit name, so that a branch that moves meanwhile changes nothing of what is sent.
	commit string
}

// notSentError is the error of a send that was given up before it reached for origin.
type notSentError struct {
	cause error
}

// Error returns the cause's text.
func (e *notSentError) Error() string { return e.cause.Error() }

// Unwrap returns the cause.
func (e *notSentError) Unwrap() error { return e.cause }

// neverSent reports whether err is that of a send given up before it reached for origin, over a secret or a failed read.
func neverSent(err error) bool {
	var notSent *notSentError
	return errors.As(err, &notSent)
}

// publishBranch sends the commit of p to its branch, fast-forward only.
// A commit that would publish a secret is not sent, and returns an error wrapping ErrSecretFile.
func publishBranch(reader *snapshotReader, p branchPublication) error {
	ns, err := admitPublication(reader, p)
	if err != nil {
		return err
	}
	return reader.repo(p.dir).PushCommit(p.remote, p.commit, p.branch, ns)
}

// publishMove moves the branch of p to its commit, also backwards, while the branch still sits at lease.
// A branch that has left lease returns an error wrapping gitrepo.ErrLeaseRejected.
// A commit that would publish a secret is not sent, and returns an error wrapping ErrSecretFile.
func publishMove(reader *snapshotReader, p branchPublication, lease string) error {
	ns, err := admitPublication(reader, p)
	if err != nil {
		return err
	}
	return reader.repo(p.dir).UpdateRemoteBranchLeased(p.remote, p.branch, p.commit, lease, ns)
}

// admitPublication returns the namespace p is sent under, once its commit is found to publish no secret.
func admitPublication(reader *snapshotReader, p branchPublication) (gitrepo.RefNamespace, error) {
	ns, err := originNamespaceAt(reader.repo(p.dir), p.dir)
	if err == nil {
		err = refuseSecretFiles(reader, p.dir, p.commit)
	}
	if err != nil {
		return gitrepo.RefNamespace{}, &notSentError{cause: err}
	}
	return ns, nil
}

// publishCheckout sends the tip of the branch checked out at dir to origin, by the default push.
// A tip that would publish a secret is not sent, and returns an error wrapping ErrSecretFile.
func publishCheckout(reader *snapshotReader, dir string) error {
	repo := reader.repo(dir)
	branch, err := repo.CurrentBranch()
	if err != nil {
		return err
	}
	tip, err := localBranchTip(repo, branch)
	if err != nil {
		return err
	}
	return publishBranch(reader, branchPublication{dir: dir, branch: branch, commit: tip})
}

// publishArchiveTag sends the local tag named tag of the repository at dir to origin, under the store's archive prefix.
// Some push refusals are retried over the archive delay schedule.
// Those are a bare "(failed)", "cannot lock ref" and "missing necessary objects".
// A tag that would publish a secret is not sent, and returns an error wrapping ErrSecretFile.
func publishArchiveTag(reader *snapshotReader, dir, tag string) error {
	repo := reader.repo(dir)
	ns, err := archiveTagNamespaceAt(reader, dir)
	if err != nil {
		return &notSentError{cause: err}
	}
	tagRef := "refs/tags/" + tag
	tagged, found, err := repo.RefObject(tagRef)
	if err == nil && !found {
		err = fmt.Errorf("the repository at %s holds no such tag", dir)
	}
	if err == nil {
		err = refuseSecretFiles(reader, dir, tagged)
	}
	if err != nil {
		return &notSentError{cause: err}
	}
	// The tag goes out by name, since a refusal is retried only when git's report of it names the tag as its source.
	push := func() error { return repo.PushTag(originRemoteName, tag, ns) }
	return gitrepo.PushWithRetryReasons(push, tagRef, ns, archiveTagPushDelays(), nil, []string{"missing necessary objects"})
}

// leaseLostError is the refusal of a remote branch move whose lease no longer holds.
// It wraps gitrepo.ErrLeaseRejected so a caller tells it from a failed move.
type leaseLostError struct {
	message string
}

// Error returns the divergence advice.
func (e *leaseLostError) Error() string { return e.message }

// Unwrap returns gitrepo.ErrLeaseRejected.
func (e *leaseLostError) Unwrap() error { return gitrepo.ErrLeaseRejected }
