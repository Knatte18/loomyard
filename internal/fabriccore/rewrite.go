// rewrite.go holds the rules that judge how origin moved a branch past this machine's tip.
// They read the values of a remote-tracking ref's reflog and decide a rewind, a rewrite or an unpushed commit.

package fabriccore

import (
	"slices"
	"strings"
)

// RewriteKind is how origin moved a branch past this machine's tip.
type RewriteKind int

// The ways origin moved a branch past this machine's tip.
const (
	// RewriteNone is any move that is neither a rewind nor a rewrite.
	RewriteNone RewriteKind = iota
	// RewriteRewound is origin resetting the branch back past commits this machine holds.
	RewriteRewound
	// RewriteRewritten is origin replacing the branch's history with commits this machine never held.
	RewriteRewritten
)

// TrackingEntry is one entry of a remote-tracking ref's reflog: the commit it set and its subject.
type TrackingEntry struct {
	Value   string
	Subject string
}

// TrackingValues returns the values of a remote-tracking ref's reflog, newest last.
// entries is the reflog newest first.
// The values start at the entry whose subject begins with pushSubject, the last push this machine recorded.
// That entry's value is included.
// Entries holding no such entry return every value they hold.
// Consecutive equal values collapse to one, and an entry without a value is skipped.
func TrackingValues(entries []TrackingEntry, pushSubject string) []string {
	var values []string
	for _, entry := range entries {
		if entry.Value == "" {
			continue
		}
		values = append(values, entry.Value)
		if strings.HasPrefix(entry.Subject, pushSubject) {
			break
		}
	}
	slices.Reverse(values)
	return slices.Compact(values)
}

// ClassifyRewrite judges how origin's head relates to the earlier values of the tracking ref.
// localTip is the local tip of the same branch.
// relation reports for a pair of commits whether the first is an ancestor of, or equal to, the second.
// It also reports whether the second is an ancestor of, or equal to, the first.
// isAncestor reports whether its first commit is an ancestor of, or equal to, its second.
// commitsNotIn lists the commits reachable from its first commit and not from its second.
// The result is RewriteRewound when origin's head is an ancestor of an earlier value that origin's head does not contain.
// The commits of that value that localTip holds and origin's head lacks are returned as dropped.
// It is RewriteRewritten when every local commit that origin's head lacks is reachable from an earlier value.
// That also needs origin's head to be an ancestor of none of the earlier values.
// The two never overlap, since whether origin's head is an ancestor of an earlier value separates them.
// Every other move is RewriteNone.
// The first error any of the three functions returns ends the judgment and is returned unchanged.
func ClassifyRewrite(
	localTip, originHead string,
	earlier []string,
	relation func(a, b string) (aInB, bInA bool, err error),
	isAncestor func(commit, of string) (bool, error),
	commitsNotIn func(tip, base string) ([]string, error),
) (kind RewriteKind, dropped []string, err error) {
	earlier = slices.DeleteFunc(slices.Clone(earlier), func(value string) bool { return value == originHead })
	if len(earlier) == 0 {
		return RewriteNone, nil, nil
	}

	originBelowEarlier := false
	for _, value := range slices.Backward(earlier) {
		inOrigin, originAbove, err := relation(value, originHead)
		if err != nil {
			return RewriteNone, nil, err
		}
		originBelowEarlier = originBelowEarlier || originAbove
		if inOrigin || !originAbove {
			continue
		}
		onlyInValue, err := commitsNotIn(value, originHead)
		if err != nil {
			return RewriteNone, nil, err
		}
		for _, commit := range onlyInValue {
			held, err := isAncestor(commit, localTip)
			if err != nil {
				return RewriteNone, nil, err
			}
			if held {
				dropped = append(dropped, commit)
			}
		}
		if len(dropped) > 0 {
			return RewriteRewound, dropped, nil
		}
	}
	if originBelowEarlier {
		return RewriteNone, nil, nil
	}

	localOnly, err := commitsNotIn(localTip, originHead)
	if err != nil {
		return RewriteNone, nil, err
	}
	if len(localOnly) == 0 {
		return RewriteNone, nil, nil
	}
	unreached, err := FirstUnreached(localOnly, earlier, isAncestor)
	if err != nil {
		return RewriteNone, nil, err
	}
	if unreached != "" {
		return RewriteNone, nil, nil
	}
	return RewriteRewritten, nil, nil
}

// FirstUnreached returns the first of localOnly that no value of earlier reaches, empty when every commit is reached.
// A value reaches a commit when the commit is an ancestor of, or equal to, the value.
// isAncestor reports whether its first commit is an ancestor of, or equal to, its second.
// The first error isAncestor returns ends the walk and is returned unchanged.
func FirstUnreached(localOnly, earlier []string, isAncestor func(commit, of string) (bool, error)) (string, error) {
	for _, commit := range localOnly {
		reached := false
		for _, value := range earlier {
			ok, err := isAncestor(commit, value)
			if err != nil {
				return "", err
			}
			if ok {
				reached = true
				break
			}
		}
		if !reached {
			return commit, nil
		}
	}
	return "", nil
}
