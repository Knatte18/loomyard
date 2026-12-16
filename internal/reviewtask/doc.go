// Package reviewtask files the board task that reviews a branch origin already holds.
// It also reads whether such a task still has something to review.
//
// # Filing
//
// File takes a branch name or a pull request number.
// A pull request is read from GitHub and refused when it is closed, merged or from a fork, whose branch origin lacks.
// The task runs the sampler recipe and names the branch in its origin_branch field.
// A pull request goes into review_pull_request.
// Its slug defaults to the branch name's last segment, made fit for a slug.
// Its body says what the operator was asked to review, with the pull request's title and description.
// File releases the task, and the dobby starts it ahead of its release queue.
// Nothing is filed for a branch origin lacks, a branch the hub holds a local copy of, or a slug the board holds.
//
// # Standing
//
// Standing tells whether the review's pair is still needed: origin holds the branch, or the pull request is open.
// A failed read is an error, never a no, so no pair is removed on a guess.
//
// The GitHub reads go through githubclient and go-github's read of one pull request;
// the package opens, edits, merges and closes no pull request.
package reviewtask
