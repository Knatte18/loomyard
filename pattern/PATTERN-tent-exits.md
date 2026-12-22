# PATTERN-tent-exits

A tented program reaches outside only through tenter's proxy, holds no lym credential, spends a budget on what it posts to Slack,
and writes to no GitHub repository, with one exception: the host's push of the caller's own branch for a `webster-reset` run.

## Network

Rule: Reaching the network from a tent: only through tenter's proxy, over the policy's `network` section;
the credentials sit in the proxy's trusted routes, never in the tent's files or environment.

- The section's trusted routes are `anthropic` and, where a hub's policy adds them, `github` and `github-api`; the tent's `ANTHROPIC_BASE_URL`, git rewrite and `LYM_GITHUB_API_URL` point at them.
- A tented `githubclient` sends its calls to the base URL `LYM_GITHUB_API_URL` names, sets no `Authorization` header and never runs `gh`.
- The shipped policy's `anthropic` route refuses, through its `deny_body`,
  `mcp_servers` and the `web_fetch` and `web_search` tools.

Held by `TestNew_InsideATentUsesThePolicyRoute` in `internal/githubclient/githubclient_test.go`
and, for the shipped policy, `TestAgentPolicy_MatchesTenterLymAgentTestData` in `internal/tenting/agentpolicy_test.go`.

## Routes and the older lym's write

Rule: The proxy's trusted routes hold the tokens; the one exception to no lym credential readable is an older lym on the machine writing a token file into the config directory mid-session, until the next start's check moves it or refuses.

The routes are the Network section's, and the window is the Credentials section's.

## Credentials

Rule: lym's credentials in a tent: none readable;
GitHub's token cache and the Slack token file live only in `lym-credentials` under lym's per-user state directory, which a start refuses a tent able to read;
the one window is an older lym on the machine writing a token file into the config directory mid-session,
which a tent granted that directory reads until the next start's check moves it or refuses.

- Outside a tent, resolving the credential directory moves the token files an older lym left in the config directory:
  a file the new place lacks moves, a newer old-place file replaces the new one, and an older one is removed.
- Inside a tent, resolving it reads neither place and creates nothing.
- Each start's check probes the credential directory, the token files still at the old place and gh's `hosts.yml` for reading, and any readable path refuses the start.
  A file a failed move leaves at the old place is probed at every start.
- Each start's check also probes for reading the `etc/npmrc` and `lib/node_modules/npm/npmrc` of every Node install fnm keeps, which can hold a registry token, and a readable one refuses the start.

Held by `TestCredentialDir_MovesOldPlaceTokens`, `TestCredentialDir_UnreadableOldPlace` and `TestCredentialDir_LinkedOldPlaceTokens`
in `internal/githubclient/credentialdir_test.go`,
and `TestCheckStart_RefusesATentThatCanReadCredentials` in `internal/shuttleengine/tentcredentials_test.go`.

## Slack and mail

Rule: What a tent sends through creel: a tented strand's posts to `<shortname>:SLACK` or `<machine>::<name>` stay within `creel.tented_slack_daily_bytes` a hub and UTC day,
and no mail reaches an untented strand but an orch of the tented sender's own hub.

- A post that would pass the budget is refused, naming the key; the orch's reply hook warns once a day.
- A post signed as a program, or from EXTERNAL, counts as a tented strand's when its sender is tented; a program sender outside every tent counts for nothing.
- The prime's dobby sends each tenter budget event to the orch and, with its slack button on, to Slack, and cuts the host a line names to 253 bytes.
- The rule for mail to an untented strand, and how tented is judged, is in `PATTERN-agent-addressing`.

Held by `TestStore_TentedSlackBudget` in `internal/creelengine/tenting_test.go`,
`TestAlertTenterBudgets` in `internal/dobbyengine/tenterbudget_test.go`,
and the tests `PATTERN-agent-addressing` names for mail to an untented strand.

## GitHub writes

Rule: Writing to GitHub from a tent: none but the host's `webster-reset` push;
a `github` route a hub's policy adds allows no `git-receive-pack`, and a `github-api` route it adds allows only `GET`;
and the verbs that would push or write refuse inside a tent: `lym board intake close`, the close of `lym board intake import`, Finalize's push and pull-request writes, and `lym selfreport create`.

The one exception is the host's leased push of the caller's own branch in a `webster-reset` run, which `lym webster reset --to report-head` asks for inside a tent.
It is the one push a tent requests and the one that can rewind origin's branch.
The host refuses it while origin's branch holds commits that the local branch lacks.

- `lym board intake close` refuses before any GitHub call; `import` writes the board and leaves the comment and close to a host shell, with the `close` payload in its error.
- Finalize halts the run `blocked` before it pushes or writes a pull request; a local landing with no GitHub call still lands.
- `lym selfreport create` refuses before it reads anything, and the report goes as a board note.
- PR-Review's push and pull-request writes, `lym beam pr`, `lym beam ready`, `lym beam pr close` and pair teardown's pull-request close have no guard of their own;
  a `github` route a hub's policy adds refuses their push, and their REST calls do not go through a `github-api` route.

Held by the rows `TentedCloseTouchesNoGitHub` and `UnclosedImportReportsShortResultAndClosePayload` of `TestIntakeFlow` in `internal/boardcli/intake_test.go`,
`TestFinalize_PullRequest` in `internal/landingshed/finalize_pr_test.go`,
`TestCommand_RefusedBeforeTransport` in `internal/selfreportcli/cli_test.go`,
and `TestResetVerbFlow` in `internal/webstercli/resetflow_test.go`.
No test holds the two routes' `allow` lists, since the shipped policy declares neither route.
