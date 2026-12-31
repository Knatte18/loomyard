// Package pullrequest holds a run's pull request: its record on disk and the GitHub calls on it.
//
// Record is the run's one JSON file about its pull request.
// It lives in the run's records directory, tracked with the run's other records,
// so it reaches another machine with the pair's push.
// A key a newer binary wrote survives a rewrite of the record.
// An absent file reads as not found.
// UpdateRecord on an absent record returns ErrNoRecord and writes nothing.
// RemoveRecord of an absent file is no error.
//
// A Client is bound to one repository.
// Open authenticates the Client it returns; NewWithClient binds a told client.
// The API interface lists the GitHub calls on a run's pull request, so a test fakes GitHub behind it.
// Besides the caller's context, each request of a Client from Open has its own time bound.
// A pull request is opened, edited and merged with a Text, its title and body.
// NewText refuses a title or body that holds a secret of a known form, naming its kind and, in the body, its line.
// Bound: the text of a comment is not searched.
// The branch rules reads take GitHub's 403 for a repository whose plan has no rules as no rules,
// whatever the token.
// A reviewer's standing review is the latest of their approvals, change requests and dismissals,
// so a later comment changes nothing.
// An approval counts only from an account GitHub says may push to the repository, since anyone may review a public one.
// Only an open pull request reads as approved.
// ReadMergeState judges whether GitHub would merge a pull request now, naming each cause when it would not;
// it waits up to MergeRetryWindow, on the told clock, for a mergeable_state GitHub has not yet computed.
// SortedComments reads the comments on a pull request and sorts them by whether their author is trusted,
// so a stranger's comment is never handed on as the operator's.
// A merge GitHub refuses with HTTP 405 or 409 returns a MergeRefusal.
// Its kind is RefusalMethod, RefusalPending or RefusalOther.
//
// The package files no issue: filing LoomYard bugs is another package's alone.
package pullrequest
