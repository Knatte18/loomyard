// Package hubissues reads, comments on and closes the GitHub issues of the repository a hub works on.
//
// A Repo is bound to one repository, which a remote URL can name, and reaches it through an authenticated client.
// It reads issues with their comments and a trust verdict.
// An issue is untrusted when the issue or a comment has an author the Repo does not trust.
// It trusts the token's own login and the logins its caller names.
// An author GitHub does not name is never trusted.
// The verdict always comes from the read that fetched the text.
// A read of all open issues fetches no comments of an issue an untrusted account opened,
// since that issue reads untrusted whatever they say.
// Such a read is dated by GitHub's clock.
// IssueEdits tells when the title, the body and each comment of an issue were last edited, by the same clock.
//
// The package never files an issue.
package hubissues
