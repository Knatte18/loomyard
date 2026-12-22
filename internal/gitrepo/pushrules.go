// pushrules.go holds the choices a push makes over values already read:
// which remote it goes to, what it records, and how its remote-tracking ref moves.

package gitrepo

import (
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
)

// pushDestinationFacts is what the repository's config says about one push of a branch.
// An empty remote means the default push.
// branchRef is the ref name the branch has on the remote.
// remoteFetch holds the fetch refspecs of each configured remote, and a remote it lacks is not configured.
type pushDestinationFacts struct {
	remote           string
	branchRef        plumbing.ReferenceName
	branchPushRemote string
	pushDefault      string
	upstreamRemote   string
	upstreamMerge    string
	remoteFetch      map[string][]config.RefSpec
}

// pushDestinationAnswer is the remote a push goes to and what the repository records of it.
// A remote that is not configured is a URL or path, which records nothing.
type pushDestinationAnswer struct {
	remote      string
	configured  bool
	setUpstream bool
	trackingRef string
}

// choosePushDestination returns where the push that f describes goes and what it records.
// A default push goes to the branch's push remote, the push default, the upstream remote or origin, in that order,
// and it sets the upstream of a branch that lacks one.
// The tracking ref is the destination of the first fetch refspec that matches the branch ref, and empty when none does.
func choosePushDestination(f pushDestinationFacts) pushDestinationAnswer {
	answer := pushDestinationAnswer{remote: f.remote}
	if f.remote == "" {
		answer.remote = defaultPushRemote
		for _, candidate := range []string{f.branchPushRemote, f.pushDefault, f.upstreamRemote} {
			if candidate != "" {
				answer.remote = candidate
				break
			}
		}
		answer.setUpstream = f.upstreamRemote == "" || f.upstreamMerge == ""
	}
	fetch, configured := f.remoteFetch[answer.remote]
	if !configured {
		answer.setUpstream = false
		return answer
	}
	answer.configured = true
	for _, spec := range fetch {
		if spec.Match(f.branchRef) {
			answer.trackingRef = spec.Dst(f.branchRef).String()
			break
		}
	}
	return answer
}

// recordsPush reports whether a finished push has anything to record: a tracking ref to move or an upstream to set.
func recordsPush(trackingRef string, setUpstream bool) bool {
	return trackingRef != "" || setUpstream
}

// trackingRefFacts is what a recorded push knows about the tracking ref it moves.
// An empty sha means the push deleted the branch.
// current is the ref's object name, empty when absent is set.
// currentDescends is meaningful only once ancestryRead is set.
type trackingRefFacts struct {
	sha             string
	current         string
	absent          bool
	keepNewer       bool
	ancestryRead    bool
	currentDescends bool
}

// trackingRefMove is the next step of recording a push in its tracking ref.
type trackingRefMove int

const (
	// trackingRefNothing leaves a ref that already records the push.
	trackingRefNothing trackingRefMove = iota
	// trackingRefDelete deletes the ref of a deleted branch.
	trackingRefDelete
	// trackingRefReadAncestry asks whether the ref's object descends from the pushed one before the move is chosen.
	trackingRefReadAncestry
	// trackingRefKeep leaves a ref that is past the pushed object.
	trackingRefKeep
	// trackingRefUpdate moves the ref to the pushed object.
	trackingRefUpdate
)

// chooseTrackingRefMove returns how the tracking ref that f describes records the push.
// With keepNewer set, a ref at a descendant of the pushed object stays.
func chooseTrackingRefMove(f trackingRefFacts) trackingRefMove {
	switch {
	case f.sha == "" && f.absent, f.current == f.sha:
		return trackingRefNothing
	case f.sha == "":
		return trackingRefDelete
	case !f.keepNewer || f.absent:
		return trackingRefUpdate
	case !f.ancestryRead:
		return trackingRefReadAncestry
	case f.currentDescends:
		return trackingRefKeep
	}
	return trackingRefUpdate
}
