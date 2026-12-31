# Threat model

What lym defends against, what it does not, and which risks are accepted.
The rules themselves stand in the places this page names.

lym runs as one user on machines that user owns, and everything running as that user counts as inside.
Its agents are trusted to mean well and expected to make mistakes.

## What lym defends against

**Mistakes by its own agents**

- A shell command that would do harm, or go around a lym verb, is refused with a way forward: `internal/shellguard`.
- A push of code, records or the board that would publish a private key,
  or a GitHub, Slack, Anthropic or npm registry token, is refused,
  and so is a code push of a file with a secret's name:
  `internal/secretform`, `internal/secretpath`, `internal/fabricengine/secretfiles.go`.
  `internal/fabricengine/publish.go` makes that check before each send, and a source guard holds other files to it.
  A raw `git push` is refused in every session, and `lym fabric git-push` makes the same check for a push by hand.
- A pull request's title and body, and the message of its merge on GitHub, are refused when they hold such a key or token:
  `internal/pullrequest/text.go`.
- An uncommitted file with a secret's name is not sent along with a test run on another machine,
  nor is an uncommitted `.npmrc`, `.yarnrc.yml`, `nuget.config` or `appsettings.*.json`, which may hold a secret:
  `internal/gatecli/farmtree.go`.
- Beyond the worktree, its toolchain and its dependencies, a test run on another machine is sent from the user's home
  only the directories that `gate.tiers.<tier>.farm_data` lists in the hub's last config commit,
  without a file with a secret's name and with no link that leads out of them:
  `internal/gatecli/farmdata.go`, `lymnet/farmcaller/datadirs.go`.
- A program named in a worktree's tracked config does not start:
  lym refuses such keys there (`ValidateWorktree` in `internal/configengine`),
  reads no `.env` file of a hub's worktree when it loads config (`Environment` in the same package),
  and overrides most of git's own (Repository config in `internal/gitexec/doc.go`, with its bounds).
- Every agent session is refused a `--set` or `--unset` of `board.intake_trusted_logins`
  and any write of the `action` and `tent` modules.
  A task session is also refused every other hub-wide config write, bar those to a sandbox hub other than of `creel`,
  while the hub's orch may make them from the prime worktree: Guards in `internal/configcli/doc.go`.
- An agent's report of a bug in lym reaches LoomYard's public GitHub repository only as `selfreport.agent_issues` of its hub allows:
  - `off`, the default: `lym selfreport create` is refused in every agent session, and nothing is sent.
  - `ask`: the call is refused too, and the report becomes a `user` note on the hub's own board,
    which is pushed only to the hub's records repository.
    In a one-repository hub, that is the project's own repository.
    The operator reads the exact title and text there and runs the command that files it.
  - `send`: the agent files the issue with the user's GitHub token, and no person reads it first.
    It holds the title, the text and the label, and can quote lym's output.

  Under `ask` and `send`, the title, text, labels and attachments are searched first (`internal/selfreportcli/contentcheck.go`).
  An agent's report is refused when it holds a secret in a form `internal/secretform` knows, a path in a home directory,
  the user's login name, the name of the hub's repository or its owner, or a slug of the hub's board.
  In the operator's own shell a secret is refused, and the other finds are warnings.
  The search finds only what has a known form.
  It finds a name however its words are joined: by dashes, underscores, white space, a line break or a change of case.
  A slug of one word is found only where it stands alone.
  A name, or a spelling of one, that also stands in lym's own public texts passes, whatever it means in the hub.
  Private content in plain words is left to the rule that `lym selfreport content-rule` prints and agents are told to follow.

  The setting and the search guard `lym selfreport create`, not a raw GitHub call by an agent (`internal/selfreportcli/cli.go`).

**Text from strangers**

- An issue that an account the hub does not trust wrote or commented on stays off the board until the operator has vetted it,
  and a comment added or a text edited after the operator's reading needs a new vetting:
  `internal/hubissues`, `internal/intakeagent`, `internal/boardcli/doc.go`.
- A comment on a run's pull request reaches the review session sorted by its author:
  one by an account the hub does not trust comes as data, with the author named (`internal/loomcli/prcomments.go`),
  and a raw `gh` read of comments is refused there (`internal/shellguard/publish.go`).
- Mail from another hub or machine carries authority only when it comes from an orch the operator trusts,
  and is otherwise marked as data: Mail across hubs and Mail across machines in `internal/creelengine/doc.go`.
- In Slack, only the operator's own messages reach an orch as the operator's words: `internal/slackengine`.
- A web page of another site cannot act through the hub view: [Trust boundary](guides/hub-view.md#trust-boundary).

**Machines that are not approved peers**

- Only the operator opts a machine in, and every connection proves its key:
  `lymnet/peerengine/doc.go`, `lymnet/peerservice/doc.go`.
- A peer's test run is confined on the machine that runs it: `lymnet/farmserve/doc.go`.
- Another machine's lym installs only as a signed, newer release:
  `lymnet/lymrelease/doc.go`, `lymnet/peerservice/doc.go`.

## What it does not defend against

- **An agent that works against the user.**
  An agent and whatever it runs itself has the user's own rights, files, logins and network,
  unless `tent.agents` names its kind.
  A tent has gaps of its own ([What a tent does not stop](guides/gates-in-tents.md#what-a-tent-does-not-stop)).
  What lym runs of an agent's code is confined only while `tent.gates` is on.
  The shell guards read the text of a command and are guardrails, not a barrier (`internal/shellguard/doc.go`).
  The checks that ask which session is calling stop a mistake, not a determined agent.
- **Another process of the same user**, for the same reason.
- **A dependency that turns hostile.**
- **A compromised provider.**

## Accepted risks

The operator has accepted these.

- **Agents run with the user's own rights, for now, and so does what they build while `tent.gates` is off.**
  Source: the board project `goal-driven-projects`, in the design the operator decided on 2026-12-25 and 2026-12-26.
  `tent.agents` is empty by default, and only the agents whose kind it names start in tents, the orch and its helpers included.
  No Claude session has been tried in one.
  With `tent.gates` on, the tests, builds, formatters and verify lines that lym starts on this machine run in tents
  ([Running gates and agents in tents](guides/gates-in-tents.md)).
  The tiers that `tent.outside_tiers` names still run with the user's rights.
  So does each start that `cmd/lym/tentstart_test.go` lists with its reason.
  A program in a tent can have only the `lym` commands of `internal/tentdoor/table.go` run outside, for its own agent's work,
  which for an orch is every run of its hub, and only once the operator has said yes to the door
  ([Let the tents have lym commands run outside](guides/gates-in-tents.md#let-the-tents-have-lym-commands-run-outside)).

The source of each of the following is the operator's decision of 2026-12-26 on the board note
`accept-open-security-risks`.

- **Landing with no human reader.**
  With `beam.pull_request` set to `off`, no person reads a change before it reaches the main branch:
  agents' reviews and the tests decide.
  Only a change to a file that an editor, direnv, Claude Code or Codex runs on its own,
  such as `.claude/settings.json`, `.mcp.json` or a skill that declares a hook, halts until the operator approves it
  (`internal/landingshed/doc.go`, with the list in `internal/autorunfiles`).
  Where `landing.deploy` installs lym, a landed change also becomes the next lym.
- **Credentials an agent can read.**
  The GitHub and Slack tokens and the release key lie unencrypted in the user's files (`internal/githubclient/doc.go`).
  Whoever holds the release key can sign a lym that linked machines install.
- **Acting as the operator.**
  A process of the user can use the hub view's token ([Trust boundary](guides/hub-view.md#trust-boundary)),
  or claim to be one of lym's programs in creel, mail from another machine included.
  Outside every tent and pane, it can also pass in creel as an agent that is no orch.
  Off Linux, creel takes a sender's identity from the environment alone (Sender identity in `internal/creelengine/doc.go`).
- **Action scripts.**
  A script runs with the operator's rights and passes as the operator.
  Unless it sets `operator_release`, an orch can release it even when agents change the code it calls (`62668cacc`).
  The operator's release, `%lym deploy` in Slack included, stops an agent that errs, not one that sets out to forge it,
  since an agent runs as the same user ([Deploying from Slack](guides/slack-app.md#deploying-from-slack)).
- **The word of a relay.**
  Two machines linked through a relay trust it for who the other one is
  (Through a relay in `lymnet/peerservice/doc.go`).
- **Readable files on an own-user farm.**
  A peer's run can read files outside the user's home that every user may read,
  and the mode confines the runs, not the server (Own-user mode in `lymnet/farmserve/doc.go`).
- **Announcements on a local network.**
  They show that a machine runs lym, and a forged one can hide a machine from a join by name
  ([Finding machines on the local network](guides/gate-farm.md#finding-machines-on-the-local-network)).
- **The orch's config writes.**
  The hub's orch can widen which hubs are trusted and change the commands lym runs,
  such as with `creel.trusted_hubs`, `landing.deploy` and the gate's commands.
  An orch in a tent makes no config write.
- **A hostile dependency.**
  On the user's own machine a build or test runs it with the user's rights, unless it runs in a tent.
- **Trusted providers.**
  GitHub, Slack, Tailscale and the model's provider are trusted.
- **Script in a dev-mode hub view.**
  A script an agent writes into the view's directory can read every panel and carry it off
  ([Dev mode](guides/hub-view.md#dev-mode)).

## Open risks

The operator refused these on 2026-12-26 and wants them closed.
Of the risk from a Windows port proxy, the refused part was key files without limit;
their number is bounded now, and the item says what is left.

- **Unmarked text.**
  Web pages, dependencies and command output reach an agent with no mark.
  Only a rule in its prompt tells it that such text is data and that an instruction found there is reported, not followed
  (`contracts/stencils/loom/loom-fragment-outside-text.md`), and nothing in code holds an agent to it.
  A session started with `lym shuttle run` gets a hand-written prompt without the rule.
  A pull request comment comes unmarked too in a session without the publish guard, such as the orch's,
  and when read around the guard, such as from the pull request's web page.
  A comment is trusted by the account that posted it,
  so nothing in code tells a stranger's words quoted there from that account's own.
- **Edits after vetting.**
  An edit is judged against the time lym first named the issue as waiting.
  After a refusal for an edit, the operator's own import, and an agent's that passes `reread_since`,
  are judged against that refusal's time instead.
  An operator who read the issue before the time judged against has not seen an edit made in between,
  and it passes as vetted.
  So does an edit when an orch passes `reread_since` with no new reading by the operator,
  or when the operator runs an import at a terminal, with no new reading, after an agent's was refused for it.
  A comment deleted and replaced by a new one keeps the number of comments,
  and is seen only when GitHub's timeline of the issue lists the deletion.
- **Secrets the push check does not know.**
  The check finds only the forms `internal/secretform` lists, so a password or another service's token is pushed,
  a run's records included, and a records repository may be public.
  It reads the lines a commit adds, not commit messages or files git takes as binary.
  It reads the commits origin lacks, whatever remote the push names,
  so what a private origin holds can be pushed by hand to a public second remote unchecked.
  A `git push` around the shell guard, such as one in a script file, or one in the operator's own shell, passes no check
  (`internal/shellguard/doc.go`).
- **Peers behind a Windows port proxy.**
  In WSL without its own Tailscale, lym cannot tell who connects.
  An unknown caller gets no link, but learns what the greeting holds:
  the machine's name, its key for the name the caller gave and the release key it trusts.
  Many such callers can push out the key made for a machine not yet learned, which may then have to be linked anew,
  but never a known peer's
  (`lymnet/peerengine/pending.go`).
  Key files that callers which proved a key left before the bound existed carry no mark,
  so they stay and are not counted.
