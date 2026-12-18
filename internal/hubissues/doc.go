// Package hubissues reads, comments on and closes the GitHub issues of the repository a hub works on.
// It serves `lym board intake`.
//
// A Repo is bound to one repository.
// Open parses a remote URL into its owner and name and authenticates through githubclient.
// The hub's own repository comes from `fabricengine.HubRepoURL`, its recorded binding or else its origin remote.
// Each hub's intake therefore reads its own repository.
//
// ReadIssue and ReadOpenIssues read issues with their comments and a trust verdict.
// An issue is untrusted when the issue or a comment has an author the Repo does not trust.
// It trusts the token's own login, which githubclient reads fresh, and the logins its caller names.
// Intake names those `board.intake_trusted_logins` lists.
// An author GitHub does not name is never trusted.
// Intake keeps an untrusted issue open and off the board until the operator vets it.
// The verdict always comes from the read that fetched the text.
// ReadOpenIssues fetches no comments of an issue an untrusted account opened, since it reads untrusted whatever they say.
//
// The package never files an issue: filing LoomYard bugs belongs to selfreportengine, and intake never goes through it.
// Each request carries its own deadline, so a call that spans pages gives each page a fresh one.
// A failed call is logged and returned as an operator-facing error.
// The error tells an unresolvable token, an API rejection and an unreachable GitHub apart.
package hubissues
