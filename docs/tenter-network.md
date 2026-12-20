# The network a tent reaches

A tented program reaches the network through tenter's proxy alone.
This page holds the network part of `_tenter/grants.yaml` for a hub whose repositories are on GitHub.
Merge the block's `env` and `network` entries into the `env` and `network` sections of the shipped agent policy,
`internal/tenting/agentpolicy/grants.yaml`, once it is copied into `_tenter/`, rather than adding them beside it as new top-level keys.
Skip the block's `placeholders` key, since the shipped policy already declares `account_dir` and `login_file`.
The block holds no filesystem grants.

Every `<...>` in the block is filled by hand, since tenter takes no placeholder in an `allow` pattern or the events path:

- `<hub>`: the hub's name, which names its events file and daily key.
- `<port>`: the proxy's port, the same in every place it appears.
- `<owner>`: the owner of the hub's repositories.
- `<code-repo>` and `<records-repo>`: the names of the hub's code origin and records origin.
- `<github-git-credential-file>` and `<github-api-credential-file>`: the files that hold the two `Authorization` values.

lym fills the placeholders `account_dir` and `login_file` at each start.
`account_dir` is the config directory the session runs on, which holds a stand-in login lym writes before the start;
`login_file` is the account's real login, which no grant reaches and the `anthropic` route reads at each request.

```yaml
placeholders:
  account_dir: {kind: dir}
  login_file: {kind: file}

env:
  keep: [PATH, HOME, USER, LOGNAME, SHELL, TERM, COLORTERM, LANG, LC_*, TZ, LYM_*,
    XDG_STATE_HOME, XDG_CONFIG_HOME, XDG_CACHE_HOME, XDG_DATA_HOME, MSBUILDDISABLENODEREUSE, DOTNET_CLI_USE_MSBUILD_SERVER,
    GOPATH, GOFLAGS, GOTOOLCHAIN]
  set:
    ANTHROPIC_BASE_URL: http://127.0.0.1:<port>/anthropic
    DISABLE_AUTOUPDATER: "1"
    LYM_GITHUB_API_URL: http://127.0.0.1:<port>/github-api
    GIT_CONFIG_COUNT: "1"
    GIT_CONFIG_KEY_0: url.http://127.0.0.1:<port>/github/.insteadOf
    GIT_CONFIG_VALUE_0: https://github.com/

network:
  access: proxy
  local_tcp: allow
  proxy:
    port: <port>
    events: ~/.local/state/tenter/<hub>-events.jsonl
    untrusted:
      ports: [443]
      mode: enforce
      budgets: {host_bytes: 262144, session_bytes: 1048576, new_hosts: 100, daily_bytes: 16777216}
      daily: {key: <hub>, state: ~/.local/state/tenter/daily.json}
    trusted:
      anthropic:
        upstream: api.anthropic.com
        credential: {header: Authorization, file: "${login_file}", field: claudeAiOauth.accessToken, scheme: Bearer}
        headers: [anthropic-version, anthropic-beta]
        allow: ["POST /v1/messages", "POST /v1/messages/count_tokens"]
        deny_body:
          - mcp_servers
          - "tools[].type=web_fetch*"
          - "messages[].content[].source.type=url"
          - "messages[].content[].content[].source.type=url"
          - "messages[].content[].source.content[].source.type=url"
          - "messages[].content[].content[].source.content[].source.type=url"
      github:
        upstream: github.com
        credential: {header: Authorization, file: <github-git-credential-file>}
        headers: [Git-Protocol]
        allow:
          - "GET /<owner>/<code-repo>/info/refs"
          - "GET /<owner>/<code-repo>.git/info/refs"
          - "POST /<owner>/<code-repo>/git-upload-pack"
          - "POST /<owner>/<code-repo>.git/git-upload-pack"
          - "GET /<owner>/<records-repo>/info/refs"
          - "GET /<owner>/<records-repo>.git/info/refs"
          - "POST /<owner>/<records-repo>/git-upload-pack"
          - "POST /<owner>/<records-repo>.git/git-upload-pack"
      github-api:
        upstream: api.github.com
        credential: {header: Authorization, file: <github-api-credential-file>}
        allow:
          - "GET /user"
          - "GET /repos/<owner>/<code-repo>/pulls"
          - "GET /repos/<owner>/<code-repo>/pulls/*"
          - "GET /repos/<owner>/<code-repo>/pulls/*/reviews"
          - "GET /repos/<owner>/<code-repo>/issues"
          - "GET /repos/<owner>/<code-repo>/issues/*"
          - "GET /repos/<owner>/<code-repo>/issues/*/comments"
          - "GET /repos/<owner>/<code-repo>/rules/branches/**"
          - "GET /repos/<owner>/<code-repo>/commits/**/check-runs"
          - "GET /repos/<owner>/<code-repo>/commits/**/status"
          - "GET /repos/<owner>/<records-repo>/pulls"
          - "GET /repos/<owner>/<records-repo>/pulls/*"
          - "GET /repos/<owner>/<records-repo>/pulls/*/reviews"
          - "GET /repos/<owner>/<records-repo>/issues"
          - "GET /repos/<owner>/<records-repo>/issues/*"
          - "GET /repos/<owner>/<records-repo>/issues/*/comments"
          - "GET /repos/<owner>/<records-repo>/rules/branches/**"
          - "GET /repos/<owner>/<records-repo>/commits/**/check-runs"
          - "GET /repos/<owner>/<records-repo>/commits/**/status"
```

## Setup

1. Move each of the hub's origins from ssh to HTTPS, and run `gh auth setup-git`.
   `gh` then serves as the host-side credential helper of lym's unconfined pusher.
2. Make a fine-grained GitHub token limited to the hub's own repositories, read-only on contents, pull requests and issues.
3. Write the token into two files that no grant reaches, since tenter refuses a start where a grant covers one:
   each holds one `Authorization` value, read once at the start and trimmed of its final newline.
   The git file holds `Basic ` and then the base64 of `x-access-token:<token>`.
   The REST file holds `Bearer ` and then the token.
4. Approve the changed policy with `lym tenter approve` from a host shell.

## What the block bounds

- Only bytes a tented program sends to an untrusted host count against a budget.
  A package download costs its request heads alone, so package registries need no entry.
- tenter's proxy events of the `lym-agent` policy on 2026-12-18 and 2026-12-19 show tented .NET restores
  opening up to 16 tunnels to `api.nuget.org` at once.
  A tunnel the budget left open mostly sent about 1.9 KB, so 16 of them would send about 31 KB.
  No start that opened many tunnels sent that much, because the `session_bytes` budget of 16384 cut each first:
  a write past the budget closes its tunnel, and every later untrusted tunnel is refused.
  21 of the 27 starts cut this way ended with status 0.
  The other 6 began during the test runs that [a trial](research/trial-step3-rer-1b9c97-decisions.md) records
  as failing on a refused loopback bind.
  [Cold restores with an empty user cache](benchmarks/cold-restore-bytes.md) were measured since;
  the largest, Go's, sent 163 239 bytes, well past the old budget of 16384.
  The shipped policy now sets `session_bytes` to 1048576, tenter v0.16.0's figure,
  which leaves room for the 16 parallel NuGet tunnels it measured.
- A download a budget refuses shows as tenter's budget event, which the prime's dobby sends to the orch.
  The operator raises the budget in the hub's `_tenter/` copy from a host shell and approves it again on each machine.
  No language has a trusted route for a credentialed feed, so a hub whose restore needs one keeps `shuttle.tenting` off.
- A tented Claude Code session sent about 2 KB to untrusted hosts on those two days,
  and at most about 4.2 KB in the same proxy events file from 2026-12-13 on.
- The budgets bound a rate, not a total: at 16 MiB a day, a 25 MB compressed tree takes two days.
- lym alerts the orchestrating session when a session's budget or the day's budget is spent,
  and when the first host budget of a kind is spent each day.
  Every hub whose policy names the same events file writes to it,
  so lym labels each start `<hub>/<strand>` for a session and `<hub>/<worktree>` for a code run,
  and each hub's prime alerts on its own hub's starts alone.
  An alert names tenter's id of the start, the strand or worktree, the hub and the events file.
  A start with no label, such as one an older lym made, is alerted on by every hub,
  and its alert says the start may be another hub's.
- `lym gate test` runs read the same `_tenter/`, so this section covers what test runs reach.

A tented program:

- reaches Anthropic's messages API with its own account's token alone;
- reads the hub's own GitHub repositories under the operator's token, and writes to none of them through a route;
- reaches any public host on port 443 within the budgets.

A trusted route has no budget and the hub repository is public, so no route allows a GitHub write.
The block's routes allow no `git-receive-pack` and no `POST`, `PATCH`, `PUT` or `DELETE` on the REST API.

Server-side `web_search` stays allowed.
Server-side `web_fetch`, MCP servers and URL-sourced image and document blocks are refused,
since each has Anthropic fetch a URL of the program's choosing, unbudgeted.
A nesting of image or document blocks that the Messages API adds later passes until this page lists it.

A tented program reaches no host loopback, LAN or metadata address through tenter's proxy, which vets every address.
`local_tcp: allow` opens TCP on the program's own `lo` alone.
That `lo` lies in its network namespace and holds none of the host's loopback services.

## What tenting disables

The operator carries these out from a host shell:

- `lym board intake close` refuses inside a tent.
- `lym board intake import` writes the board, and leaves the issue's comment and close to a host shell.
  Its error carries the `close` payload.
- A PR-Review or Finalize step that would push the task branch or write a pull request halts the run `blocked`.
  The operator runs `lym loom step --until-stop` from a host shell in the task worktree.
- `lym beam pr open`, `lym beam pr update` and `lym beam pr close` refuse.
  `lym beam ready` refuses when it would open or update the beam's pull request,
  and `lym beam describe` records the description and refuses the pull request update that follows.
  The operator runs the verb the refusal names from a host shell.
- Pair teardown leaves an open pull request open and logs a warning.
  The operator closes it with `gh pr close` from a host shell.
- `lym selfreport create` refuses, and the report goes as a board note.

A detached push refuses nothing inside a tent: no pusher starts there, and the push waits for a start outside the tent.
The commit of a run's pull request record is not pushed inside a tent either, and the pair's next push carries it.
