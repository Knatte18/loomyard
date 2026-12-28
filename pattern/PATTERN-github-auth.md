# PATTERN-github-auth

## Auth and gh

Resolving a GitHub token or running the `gh` CLI: only in `internal/githubclient`,
which owns the one bounded `gh auth token` shell-out.

## Issues

Filing a GitHub issue: only through `lym selfreport create`.

An agent's session files one only when `selfreport.agent_issues` of its hub is `send`.
Under `ask` it files a user note on the hub's board through `lym selfreport propose`, and under `off`, the default, nothing.
Code that starts an agent to file issues starts none under `off`.

Both verbs search the report for private content before it leaves, and an agent has no flag to pass the search.
What a report may hold stands in the spec `lym selfreport content-rule` prints, and nowhere else.

## Pull requests

Opening, reopening, editing, merging or closing a pull request:
only PR-Review, Finalize, `lym beam pr`, `lym beam ready` under the `review` pull request mode, and pair teardown.
No beam verb merges.

- go-github's mutating pull request calls appear only in `internal/pullrequest`.
- Closing an issue through go-github appears only there and in `internal/hubissues`,
  since closing a pull request's issue closes the pull request.

Importing `internal/pullrequest`: only the packages behind those callers, with the wiring and test fakes that serve them,
whatever the call, a read-only one included, and in tests too.

- The dobby's landing step reads a beam's recorded pull request through the `lym beam ready` code in `internal/beamcli`.
- A read-only pull request call anywhere else, such as a head lookup, reads GitHub through `githubclient` directly.
- A package that reads the run's pull-request record through `landingshed`, such as the hub view,
  seeds it in its tests through `prkit`'s record seed and never imports `internal/pullrequest`.

## Enforcement

In `cmd/lym`: `TestGHGuard_NoShellOutOutsideGithubclient` for the `gh` shell-out,
`TestAgentFiledIssues_NoCreateIssueOutsideSelfreport` for issues, with the agents' setting and the search for private content held by the tests of `internal/selfreportcli`,
and `TestPullRequestGuard_OnlyLandingAndTeardown` for the pull request calls and imports.
The last reads production files alone, so review holds a test to the import rule.
