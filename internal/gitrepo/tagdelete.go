// tagdelete.go implements the leased, batched delete of tags on a remote.
// Every tag of one call is queued in the push round before it runs, so the tags share git pushes.

package gitrepo

import (
	"errors"
	"fmt"
	"strings"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// TagLease names one remote tag to delete and the object the caller read its ref at.
type TagLease struct {
	// Name is the tag's short name, as under refs/tags/.
	Name string
	// Expect is the full hex object name the caller read the remote tag ref at:
	// a commit, or the tag object of an annotated tag.
	// The delete succeeds only while the remote ref still sits there.
	Expect string
}

// DeleteRemoteTagsLeased deletes on the named remote the origin ref ns maps each tag to.
// Each delete runs under a force-with-lease on the tag's Expect.
// It returns one error per tag, in order; nil means the tag was deleted.
// A tag whose Expect is not a valid hex object name answers ErrInvalidSHA and is never sent.
// A tag that moved or vanished since Expect was read is a failed lease:
// its error matches ErrLeaseRejected under errors.Is and names the tag, and it holds back no other tag.
// Any other failure answers the wrapped git error.
// The deletes run outside the remote-refs lock, and no local ref is written.
func (r *Repo) DeleteRemoteTagsLeased(remote string, tags []TagLease, ns RefNamespace) []error {
	outcomes := make([]error, len(tags))
	var requests []roundRequest
	var queued []int
	// Every tag goes to the remote's one push URL, so it is resolved once, with no branch.
	dest, destErr := r.resolvePushDestination(remote, "", ns)
	for i, tag := range tags {
		if !validSHA(tag.Expect) {
			outcomes[i] = ErrInvalidSHA
			continue
		}
		if destErr != nil {
			outcomes[i] = fmt.Errorf("gitrepo: delete tags on %s: %w", remote, destErr)
			continue
		}
		remoteRef := ns.Tag(tag.Name)
		requests = append(requests, roundRequest{URL: dest.url, Refspec: ":" + remoteRef, Lease: "--force-with-lease=" + remoteRef + ":" + tag.Expect})
		queued = append(queued, i)
	}
	if len(requests) == 0 {
		return outcomes
	}

	for n, err := range r.pushManyInRound(requests) {
		tag := tags[queued[n]]
		var gitErr *gitexec.GitError
		switch {
		case err == nil:
		case errors.As(err, &gitErr) && strings.Contains(gitErr.Stderr, leaseRejectedTrigger):
			outcomes[queued[n]] = fmt.Errorf("gitrepo: delete tag %s on %s (leased at %s): %w", tag.Name, remote, tag.Expect, ErrLeaseRejected)
		default:
			outcomes[queued[n]] = fmt.Errorf("gitrepo: delete tag %s on %s (leased at %s): %w", tag.Name, remote, tag.Expect, err)
		}
	}
	return outcomes
}
