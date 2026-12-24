# PATTERN-github-auth

Calling GitHub: auth and gh only via internal/githubclient;
only lym selfreport create files an issue;
only PR-Review, Finalize, `lym beam pr`, `lym beam ready` and pair teardown import `internal/pullrequest`, reads too,
or open, reopen, merge or close a PR;
no beam verb merges.

## Auth and gh

Rule: Resolving a GitHub token or running the `gh` CLI: only in `internal/githubclient`,
which owns the one bounded `gh auth token` shell-out.

## Issues

Rule: Filing a GitHub issue: only through `lym selfreport create`.

## Pull requests

Rule: Opening, reopening, editing, merging or closing a pull request:
only PR-Review, Finalize, `lym beam pr`, `lym beam ready` under the `review` pull request mode, and pair teardown;
neither beam verb merges.

- go-github's mutating pull request calls appear only in `internal/pullrequest`.
- Closing an issue through go-github appears only there and in `internal/hubissues`,
  since closing a pull request's issue closes the pull request.

Rule: Importing `internal/pullrequest`:
only the packages behind those callers, with the wiring and the test fakes that serve them,
whatever the call, a read-only one included;
the rule holds for tests too.
The guard in `cmd/lym/ghguard_test.go` reads production files alone, so review holds a test to the rule.

- The dobby's landing step reads a beam's recorded pull request through the `lym beam ready` code in `internal/beamcli`.
- A read-only pull request call anywhere else, such as a head lookup, reads GitHub through `githubclient` directly.
- A package that reads the run's pull-request record through `landingshed`, such as the hub view,
  seeds it in its tests through `prkit`'s record seed, which writes through the record's own writer,
  and never imports `internal/pullrequest`.
