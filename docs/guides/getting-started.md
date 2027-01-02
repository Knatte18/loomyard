# Getting started

How to build `lym`, make a hub for a project and start working in it.
[How a task runs](how-a-task-runs.md) explains the main words this page uses.

## What you need

- [Claude Code](https://claude.ai/code), logged in.
- Go (the version in `go.mod`) and a C toolchain, since `lym` links tree-sitter grammars through cgo.
- git and tmux at the version floors in [`internal/toolfloor`](../../internal/toolfloor/toolfloor.go).
- A GitHub token for pull requests and issue intake: `GH_TOKEN`, `GITHUB_TOKEN` or an authenticated `gh`.

## Build and make a hub

A hub needs your project's repository on a remote, and a home for LoomYard's records.
The records go in a second empty-or-existing repository, or in the project's own repository.

From a checkout of this repository, install the plugin once, then build `lym`:

```bash
claude plugin marketplace add ./     # registers this checkout as the loomyard marketplace
claude plugin install ly@loomyard
./update-plugins.sh                  # builds lym into your Go bin dir and refreshes the installed plugin
lym fabric clone --shortname <short> <records-url> <project-url>
```

`update-plugins.sh` only refreshes a plugin that is already installed;
it skips any other and prints its install command.

Install [Scribe](https://github.com/Knatte18/scribe) too, once per machine.
It holds the rules the agents follow for text, code and tests, and without it they work without those rules:

```bash
claude plugin marketplace add Knatte18/scribe
claude plugin install scribe@scribe
```

Once `lym` is built, run `lym machine setup` in a terminal.
Run it again after each `lym fabric clone`, since a hub's languages add programs.
It reports what this machine lacks for `lym` and its hubs, the two plugins included.
It shows the commands for what it knows how to install,
and after you answer `y` it runs them, asking for `sudo`'s password for the apt packages.
`--language <row>` adds a language's programs before the first clone of a hub in it.

The first clone of a two-repository hub expects a records repository that is empty or already holds LoomYard's records.
It refuses one that holds anything else, such as a README, to catch swapped URLs.
When the order is right, add `--force-bootstrap`.

For one repository, seed the hub from the project's URL alone:

```bash
lym fabric clone --single-repo --shortname <short> <project-url>
```

The records and the board then live in the project's repository under `refs/lym/heads/` and `refs/lym/tags/`,
and the board is the branch `main` there.
The archive tags of removed code branches live beside them, under `refs/lym/code-tags/`.
On another machine, a plain `lym fabric clone <project-url>` joins such a hub.

`update-plugins.sh` is the route to production.
It refuses a dirty tree, and a `HEAD` that is not on `origin/main`.
`./deploy-dev` builds the working tree into `.dev-bin` instead, to try a change without touching production.
Try it in a hub that `creel.sandbox_hubs` of this hub lists, or in a harden sandbox of the worktree it was built in:
in any other hub, this one included, a dev build starts no beam and brings no config, stencils or specs up to date.
For a monorepo, `lym fabric clone` takes `--subpath`.

### Hazards of one repository

- GitHub's branch and tag lists do not show `refs/lym/`.
- Branch protection and rulesets do not cover `refs/lym/`.
- A `git push --mirror` from either store deletes the other's refs on origin.
- A `git clone --mirror` carries the records along with the code.
- A bare `git push` in the records store pushes every local tag into the namespace.
- `--single-repo` over the code repository of an existing two-repository hub starts a separate hub.

## Choose what is reported to LoomYard

Agents that meet a bug in `lym` can report it to LoomYard's public GitHub repository, `Knatte18/loomyard`.
A new hub sends nothing.
The hub-wide setting `selfreport.agent_issues` takes one of three values:

- `off`, the default: no agent files an issue, and no agent is started to look for bugs in the notes of finished runs.
- `ask`: each report becomes a `user` note on the hub's own board,
  with the exact title and text and the command that files it.
  The note is pushed to your records repository with the rest of the board.
  In a one-repository hub, that is the project's own repository.
  Nothing goes to LoomYard before you run the command, from a shell of your own.
- `send`: agents file the issues at once, with the GitHub token above and without asking you.
  Each issue is public and stands under that token's account.
  It holds a title, a text and a label.
  The text can quote `lym`'s output.

Before a report is sent or becomes a note, `lym` searches it and refuses one that holds a known form of secret,
a path in a home directory, your login name, or the name of your repository, its owner or a board entry.
Your code, and private content in plain words, are kept out only by the rule agents are told to follow,
which `lym selfreport content-rule` prints.

```bash
lym config selfreport --set agent_issues=ask   # from the hub's prime worktree
```

The setting binds agents' sessions only: you can always file an issue yourself with `lym selfreport create`.
There a secret is still refused, and the other finds are warnings beside the filed issue.
`loom.friction.model` chooses the model of the agent that reads the notes of finished runs, not whether anything is sent.
An empty value starts no such agent.

## Work

```bash
cd <hub>/<project>
lym s                                # adopt the prime if another machine owns it, bring up dobby and orch, then attach
```

First ask the orch to set up your project's [language and tests](../languages/README.md).
Until that is done, `lym` runs no tests before a task lands.

Then tell the orch what you want, or file a task yourself and release it, here with an invented task:

```bash
lym board upsert '{"slug":"fix-login","title":"Fix the login redirect","brief":"Redirect loops after logout","body":"After logout, the login page redirects to itself without end. Send the user to the front page instead.","kind":"task","labels":["bug"]}'
lym board set-status '{"slug":"fix-login","status":null}'   # clear the draft status, which releases the task
```

`brief` is the entry's one-line summary, and `body` says in full what is wanted.
A longer body goes in from a file with `--body-file`.
The agent that does a task with no body has only the title and the brief to go by.
Run `lym --help` for the full command list;
every command takes `--help`, and `--json` to print that help as JSON without running the command.
Commands print a JSON envelope, `{"ok":true, ...}` or `{"ok":false,"error":"..."}`.
On a terminal, an operator command shows it as a short summary instead, and `--envelope` keeps the JSON.
