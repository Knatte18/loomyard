// Package reviewtask files the board task that reviews a branch origin already holds.
// It also reads whether such a task still has something to review.
//
// # Filing
//
// File takes a branch name or a pull request number.
// A pull request is read from GitHub.
// The task runs the sampler recipe and names the branch in its origin_branch field.
// A pull request goes into review_pull_request.
// Its slug defaults to the branch name's last segment, made fit for a slug.
// Its body says what the operator was asked to review, with the pull request's title and description.
// File releases the task to be started ahead of the release queue.
// It never changes an entry that already holds the slug, also one filed while File runs.
//
// # Standing
//
// Standing tells whether the review's pair is still needed: origin holds the branch, or the pull request is open.
// A failed read is an error, never a no, so no pair is removed on a guess.
//
// The package opens, edits, merges and closes no pull request.
package reviewtask
