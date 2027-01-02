# Getting started

One path from nothing to a first task: build `lym`, make a hub for your project and hand the orch a task.
A **hub** is a folder that holds your project's checkout, its records and a checkout for each task.
[How a task runs](how-a-task-runs.md) explains the other words.

## What you need

- Linux.
- [Claude Code](https://claude.ai/code).
  `lym` runs on a login of its own, which you make in step 2.
- Go 1.26 or newer, and a C toolchain.
- git 2.43.0 or newer, and tmux 3.4 or newer.
- A GitHub token for pull requests and issue intake: `GH_TOKEN`, `GITHUB_TOKEN` or a logged-in `gh`.
- Your project in a repository on a remote.

## 1. Build `lym`

```bash
git clone https://github.com/Knatte18/loomyard
cd loomyard
claude plugin marketplace add ./                # registers this checkout as the loomyard marketplace
claude plugin install ly@loomyard
claude plugin marketplace add Knatte18/scribe   # Scribe holds the rules the agents follow
claude plugin install scribe@scribe
./update-plugins.sh                             # builds lym and refreshes the ly plugin
```

`lym` lands in `go env GOBIN`, or else in `bin` under `go env GOPATH`.
That folder must be on your `PATH`.

## 2. Log in and check the machine

```bash
lym claude account register 1
lym claude login 1     # type /login in the session it opens, then /exit
lym machine setup
```

`lym machine setup` names what the machine lacks.
For what it knows how to install, it shows the commands and runs them after you answer `y`.

## 3. Make a hub

The hub is made in the folder you stand in, so leave the `loomyard` checkout first:

```bash
cd ..
lym fabric clone --single-repo --shortname <short> <project-url>
```

- `<short>` is 2 to 6 lowercase letters and digits that start with a letter, and no other hub's on this machine.
- The hub is the folder `<project>-LYMHUB`.
- The records live in your project's repository, so everyone who can read the project can read them.
  Read [what one repository means](one-repository.md).

To keep the records in a second repository instead, run this in place of the command above:

```bash
lym fabric clone --shortname <short> <records-url> <project-url>
```

- The records repository must be empty or already hold LoomYard's records.
  One that holds anything else, such as a README, is refused, to catch swapped URLs.
  When the order is right, add `--force-bootstrap`.
- For a monorepo, add `--subpath <folder>`.

## 4. Give the orch its first task

```bash
cd <project>-LYMHUB/<project>
lym s     # brings up the orch, the agent you talk to, in your terminal
```

1. Ask the orch to set up your project's [language and tests](../languages/README.md).
   Until that is done, `lym` runs no tests before a task lands.
2. Run `lym machine setup` again in a second terminal, since a hub's languages add programs.
3. Tell the orch what you want done, such as this invented task:

   > Fix the login redirect.
   > After logout, the login page redirects to itself without end. Send the user to the front page instead.

4. The orch puts it on the board, the project's task list, and starts it once you say go.

## Also worth knowing

- A new hub sends nothing to LoomYard.
  [Reporting to LoomYard](reporting.md) says how to change that.
- [Claude accounts](../reference/claude-accounts.md) shows how to add a second login.
- `lym --help` lists the commands.
