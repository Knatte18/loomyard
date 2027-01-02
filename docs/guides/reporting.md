# Reporting to LoomYard

Agents that meet a bug in `lym` can report it to LoomYard's public GitHub repository, `Knatte18/loomyard`.
A new hub sends nothing.
The hub-wide setting `selfreport.agent_issues` takes one of three values:

- `off`, the default: no agent files an issue, and no agent is started to look for bugs in the notes of finished runs.
- `ask`: each report becomes a `user` note on the hub's own board,
  with the exact title and text and the command that files it.
  The note is pushed to your records repository with the rest of the board.
  In a one-repository hub, that is the project's own repository.
  Nothing goes to LoomYard before you run the command, from a shell of your own.
- `send`: agents file the issues at once, with your GitHub token and without asking you.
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
