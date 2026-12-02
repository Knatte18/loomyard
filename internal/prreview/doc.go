// Package prreview checks out a colleague's pull request in a review pair of its own and opens a review agent in it.
//
// # Review
//
// Review reads the pull request from GitHub and refuses one that is closed, merged or comes from a fork.
// It makes the pair `pr-<number>` over the pull request's head branch as origin holds it.
// The pair's code branch tracks origin's branch at its head, so no branch is forked and the add pushes none.
// The pair's records branch is named after the head branch.
// It is adopted when origin holds one of that name.
// The pair is removed with `lym pr remove <number>`, a local removal that pushes neither branch to origin;
// an ordinary fabric removal would push the records branch under the author's name.
// Nothing pushes to the author's code branch unless the operator does.
// It records the pair in the hub's review-pair record before making the pair, and a failed add drops the entry again.
// It then opens the review agent through `lym shuttle open` in the pair.
// The agent's strand role is `pr-<number>-review`, and it loads the skills the hub gives its pull request reviewer.
// A failed agent open leaves the pair standing and names the open to run by hand.
//
// # Review-pair record
//
// The record is machine-local JSON under the hub's never-tracked directory, one entry per review pair by slug.
// A write drops the entries whose pair no longer stands, so a pair the operator removed leaves it.
// OpenReviews tells, for the dobby, which recorded pairs still serve an open pull request:
// such a pair is no orphan, and one whose pull request closed or merged is torn down as an orphan is.
// A failed GitHub read counts the pull request as open, so no pair is torn down on a guess.
// The reads of one pass share one timeout, and a pull request left unread when it ends counts as open.
//
// The GitHub reads go through githubclient and go-github's read of one pull request;
// the package opens, edits, merges and closes no pull request.
package prreview
