# Claude Code's OAuth refresh margin, read from the installed program

```yaml
date: 2026-12-11
commit: 817786c1e
by: tented-token-ren-followup-53dc8a, darn writer on claude-opus-5-5
status: open
outcome: >-
  open; nothing has yet acted on the study.
```

## Question

The login renewers in `internal/shuttleengine/loginrestart.go` and `internal/dobbyengine/logins.go` renew a login
once its access token expires within `loginRenewAhead`, 15 minutes.
They run `claude auth status` on the account's config directory and then judge by the credentials file.
If Claude Code refreshes the access token only inside a margin shorter than 15 minutes,
or if `claude auth status` never refreshes it, the renewers start the command every 30 to 60 s until that margin.

The study asks two things:

1. Inside what margin before `expiresAt` does Claude Code refresh its OAuth access token?
2. Does `claude auth status` go through that refresh?

## Method

One input: the newest installed version, `~/.local/share/claude/versions/2.1.345`, read as data.
`claude` was not run, and no file under a Claude config directory was read.
Its printable strings were extracted with `strings -n 8` (ASCII, 378958 lines) and `strings -el -n 6` (UTF-16LE, 55315 lines),
and searched with `grep` for the credential field names, time constants and refresh messages.

## Findings

### The program logic is compiled bytecode

The binary is a Bun single-file executable whose application code is compiled to JavaScriptCore bytecode.
Its embedded modules carry the headers `// @bun @bytecode` and `// @bun @bytecode @bun-cjs`.
In that form string literals and identifier names stay readable,
but numeric constants and the comparisons between them do not.

The searches bear this out:

- `expiresAt` occurs 7 times in the ASCII strings and none in UTF-16;
  every occurrence belongs to the Files API documentation or the file-upload code, none to the OAuth credentials.
- `claudeAiOauth`, the credentials file's key, occurs once, in an identifier table, with no surrounding source.
- `Date.now()` occurs 38 times, all in bundled third-party source; no occurrence sits near a token expiry.
- Of the five-minute literals, `300000` occurs only as HTTP request timeouts,
  and `3e5` only inside certificate data and hex blobs.

So the margin, a number compared against `expiresAt`, is not in the program as text.

### Strings that show a proactive refresh exists

Messages in the binary show that Claude Code refreshes its own OAuth token before expiry and across processes,
without giving the margin:

- `auth: scheduling proactive refresh in`, a log line whose delay is not in the text.
- `auth: token still valid (cross-process refresh or not yet due)`
- `auth: proactive refresh failed, retrying in ~60s (token still valid)`
- `Failed to refresh OAuth token: another Claude Code process is refreshing it or exited mid-refresh.`

The `auth:` prefix and their neighbours, such as `daemon-auth-status.json` and `daemon-auth-cooldown`,
place the first three in a background daemon's scheduler, not in the `auth status` command.

Two strings name a margin, but neither is the account's access token:

- `The child's current token has expired or is within a minute of expiring` belongs to the remote runner's child session tokens.
- `not due for a refresh; checking the credential store for a newer one` sits among MCP OAuth messages (`XAA:`, `Step-up pending`).

### `claude auth status`

The strings name the command (`To see whether you are logged in, run claude auth status`)
and an event `cli_auth_status`,
but nothing in them ties the command to a refresh, or rules one out.
The nearest statement, `` `ant auth status` sends no request ``, is about the separate `ant` CLI.

## Result

The margin was not found, and whether `claude auth status` refreshes the token was not settled.
How sure: certain that the margin is absent from the program's text, since its code is bytecode;
the proactive-refresh strings show such a refresh exists, but not its margin or its trigger.
`loginRenewAhead` stays at 15 minutes in both files: no code changed.

Settling either question needs one of:

- disassembling the bytecode of the OAuth module, outside a plain `strings` and `grep` read;
- observing the credentials file's `expiresAt` across a `claude auth status` run on an account whose token expires within 15 minutes,
  which needs a live account.
