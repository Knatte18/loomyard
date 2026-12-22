// pushdestination.go resolves where a push lands.
// It yields the URL git sends to and the remote-tracking ref that records the branch locally.
// It also records a finished push in that ref and in the branch's upstream setting, under the remote-refs lock.
// Both are written in process where they can be written as git writes them.

package gitrepo

import (
	"errors"
	"fmt"
	"strings"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"

	"github.com/Knatte18/loomyard/internal/gitexec"
)

// defaultPushRemote is the remote a default push goes to.
// It applies when neither the branch nor the repository names a push remote.
const defaultPushRemote = "origin"

// PushReflogSubject is the reflog subject of a remote-tracking ref a recorded push moves.
// A push's own recording writes it, and a reader of the reflog finds the last push boundary by it.
const PushReflogSubject = "update by push"

// pushDestination is where a push of one branch lands and how this repository records it.
// url is what git pushes to.
// A URL writes no remote-tracking ref, so the transfer runs outside the remote-refs lock.
// trackingRef is the ref the remote's fetch refspecs map the branch to.
// It is empty when the remote is not configured or no refspec maps the branch.
// setUpstream is set for a default push of a branch with no upstream yet.
// Such a push takes the remote's branch as its upstream, as git's push.autoSetupRemote does.
// namespace maps the branch to its ref name on the remote.
type pushDestination struct {
	remote      string
	branch      string
	url         string
	trackingRef string
	setUpstream bool
	namespace   RefNamespace
}

// resolvePushDestination returns where a push of branch to remote lands.
// An empty remote means the default push of the checked-out branch.
// Its remote is, in order: the branch's push remote, the repository's push default, the upstream remote, or origin.
// A remote that is not a configured remote is pushed to as a URL or path, and records nothing.
// The tracking ref is the one the remote's fetch refspecs map the branch's origin ref name under ns to.
func (r *Repo) resolvePushDestination(remote, branch string, ns RefNamespace) (pushDestination, error) {
	dest, err := readGoGit(r, func(repo *git.Repository) (pushDestination, error) {
		cfg, err := repo.Config()
		if err != nil {
			return pushDestination{}, err
		}
		facts := pushDestinationFacts{
			remote:           remote,
			branchRef:        plumbing.ReferenceName(ns.Branch(branch)),
			branchPushRemote: cfg.Raw.Section("branch").Subsection(branch).Option("pushRemote"),
			pushDefault:      cfg.Raw.Section("remote").Option("pushDefault"),
			remoteFetch:      map[string][]config.RefSpec{},
		}
		if upstream := cfg.Branches[branch]; upstream != nil {
			facts.upstreamRemote = upstream.Remote
			facts.upstreamMerge = upstream.Merge.String()
		}
		for name, remoteConfig := range cfg.Remotes {
			facts.remoteFetch[name] = remoteConfig.Fetch
		}
		answer := choosePushDestination(facts)
		dest := pushDestination{
			remote:      answer.remote,
			branch:      branch,
			trackingRef: answer.trackingRef,
			setUpstream: answer.setUpstream,
			namespace:   ns,
		}
		if !answer.configured {
			dest.url = dest.remote
		}
		return dest, nil
	})
	if err != nil {
		return pushDestination{}, fmt.Errorf("gitrepo: resolve the push destination of branch %q on remote %q in %s: %w", branch, remote, r.path, err)
	}
	if dest.url != "" {
		return dest, nil
	}
	// A handle that runs git through a wrapper always asks it, since the wrapper may give git another environment.
	var url string
	if r.wrapped == nil {
		url, err = gitexec.ConfiguredRemoteURL(r.gitDirArgs, r.path, dest.remote, true)
	}
	if r.wrapped != nil || errors.Is(err, gitexec.ErrRemoteURLNeedsGit) {
		url, err = r.runChecked("remote", "get-url", "--push", dest.remote)
		url = strings.TrimSpace(url)
	}
	if err != nil {
		return pushDestination{}, fmt.Errorf("gitrepo: read the push URL of remote %s in %s: %w", dest.remote, r.path, err)
	}
	dest.url = url
	return dest, nil
}

// recordPush records a finished push to dest in one hold of the remote-refs lock.
// The tracking ref moves to sha, or is deleted when sha is empty,
// and the branch takes its upstream when dest asks for one.
// With keepNewer set, a tracking ref already at a descendant of sha stays there.
// A fetch that ran after the push reads origin past sha, which is why the newer ref is kept.
// A destination with nothing to record takes no lock.
// Its callers log a failure and never return it, since the transfer it records has already landed.
func (r *Repo) recordPush(dest pushDestination, sha string, keepNewer bool) error {
	if !recordsPush(dest.trackingRef, dest.setUpstream) {
		return nil
	}
	return r.withRemoteRefs(func() error {
		if dest.trackingRef != "" {
			if err := r.moveTrackingRef(dest.trackingRef, sha, keepNewer); err != nil {
				return fmt.Errorf("gitrepo: record the push of %s in %s: %w", dest.branch, dest.trackingRef, err)
			}
		}
		if !dest.setUpstream {
			return nil
		}
		return r.SetBranchUpstream(dest.branch, dest.remote, dest.namespace.Branch(dest.branch))
	})
}

// moveTrackingRef moves trackingRef to sha, or deletes it when sha is empty; the caller holds the remote-refs lock.
// With keepNewer set, a ref already at a descendant of sha stays where it is.
// A move is written in process where it can be written as git writes it, and a delete always runs git.
func (r *Repo) moveTrackingRef(trackingRef, sha string, keepNewer bool) error {
	current, err := r.RefSHA(trackingRef)
	absent := errors.Is(err, ErrRefNotFound)
	if err != nil && !absent {
		return err
	}
	facts := trackingRefFacts{sha: sha, current: current, absent: absent, keepNewer: keepNewer}
	move := chooseTrackingRefMove(facts)
	if move == trackingRefReadAncestry {
		facts.currentDescends, err = r.IsAncestor(sha, current)
		if err != nil {
			return err
		}
		facts.ancestryRead = true
		move = chooseTrackingRefMove(facts)
	}
	switch move {
	case trackingRefNothing, trackingRefKeep:
		return nil
	case trackingRefDelete:
		_, err := r.runChecked("update-ref", "-m", PushReflogSubject, "-d", trackingRef)
		return err
	}
	if written, err := r.updateTrackingRefInProcess(trackingRef, sha); written || err != nil {
		return err
	}
	_, err = r.runChecked("update-ref", "-m", PushReflogSubject, trackingRef, sha)
	return err
}
