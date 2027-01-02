# The first hour with LoomYard, from the docs alone

```yaml
date: 2026-12-31
commit: c65337f8f
by: first-hour-walkthrough, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; the seven choices wait for an answer, and five faults are filed as bug notes.
```

Can someone who has never seen `lym` install it, set up a hub and land a first task from the README and the guides alone?

**Not from the text alone.**
Making a hub works at the first try, and most messages lead on.
Two things stop a stranger, and the text names neither:

- `lym` does not use the Claude login the guide asks for.
  It wants an account registered and logged in with two commands of its own.
- Go and C# have no setup to follow for their tests,
  so the first tasks land untested or the stranger writes the config by guess.

Someone who runs `lym machine setup` and reads all of it gets past the first. Nothing gets them past the second.

## How it was done

The installed `lym`, built from `2d24b5fe8`, ran in an empty home directory with no login.
Its `PATH` held no `gh`, tmux, Claude or desktop program.
Two invented projects, one in Go and one in C#, had local bare repositories as their remotes.
Old versions of git and tmux were played by small scripts that print an old version line.
No command ran at a terminal, so the messages were read as JSON and not in their short form.

| Step in the guide | How it was followed |
|---|---|
| Install the two plugins, run `./update-plugins.sh` | read in the code; it changes the machine's own install |
| `lym machine setup` | run; the install after `y` was read |
| `lym fabric clone`, with two repositories and with one | run |
| `lym claude account register 1` | run |
| `lym claude login 1` | run without Claude only |
| `lym s` | its first step run; the start of the background program, the tmux server and the orch was read |
| Ask the orch to set up language and tests | the config was written by hand and loaded; no tests were run through it |
| File and release a task | run |
| The run, the pull request and the landing | read |

## Where the text was not enough

In the order a stranger meets it.

1. **Which systems work.** No page a stranger reads first says that `lym` needs Linux.
   On macOS it does not compile: `internal/proc` lacks functions there, tried with `GOOS=darwin go build ./internal/proc`.
   A reader with a Mac has git, tmux, Go and a C toolchain, and so everything the README asks for.
2. **Which versions.** The guide links to a Go file for the oldest git and tmux, which are 2.43.0 and 3.4.
   `lym machine setup` checks them, but only once `lym` is built.
3. **What the build needs.** The build links the C library statically.
   A distribution that packages the static library apart needs that package too. This was read, not tried.
4. **What a stranger can skip.** The section that builds `lym` and makes a hub has 418 words.
   Development builds, sandbox hubs and archive tags stand among its commands.
   The next section, on what is reported to LoomYard, has 307 words, and its default is that nothing is sent.
5. **One repository or two.** The first command shown needs a second, empty repository the reader has not made yet.
   The form that needs none comes 28 lines later.
6. **The Claude account.** "Claude Code, logged in" is true of a login `lym` never uses.
   Every session runs on a numbered account of its own, as `docs/reference/claude-accounts.md` says.
   No guide links to that page or names the two commands.
   `lym machine setup` does: ``run `lym claude account register 1`, then `lym claude login 1` ``.
7. **Scribe.** The guide says to install it, but `lym machine setup` checks neither it nor the `ly` plugin.
   When a skill is missing, the run goes on and only a log line says so (`settleLoadTurn` in `internal/shuttleengine/firstprompt.go`).
8. **Tests for Go.** There is a guide for .NET, Python, TypeScript and Rust, and none for Go.
   `lym config preset go` answers that Go has no preset.
   No page shows a Go test tier.
   The trial's guess was `go test {targets}` with counter `go-json`.
   It loads, but lacks the `-json` this repository's own tier has.
9. **Tests for C#.** `docs/languages/dotnet-hub.md` has about 5,000 words and opens with 917 on how tests are picked.
   There is no preset, and no line says which keys are the least that works.
   The trial needed two: the build under `gate.languages.dotnet` and `gate.tiers.tier0`.
   They were pieced together from two sections, and they load.
10. **Asking the orch instead.** The README tells the reader to ask the orch to set up language and tests.
    The orch's role text (`contracts/orchrole/orch-role.md`) does not say how.
    The language guides lie in LoomYard's repository, not in the reader's hub, and no command prints them.
11. **The example task.** The guide's task has a title and a one-line brief but no body.
    A run makes its goal from the body alone, so this one would start with an empty goal.

## The usual mistakes

| Mistake | What `lym` says | Does it lead out? |
|---|---|---|
| tmux, `gh`, Claude, a token or an account is missing | `lym machine setup` names each with its fix | Yes |
| tmux is missing at a later command | `exec: "tmux": executable file not found in $PATH` | Yes, though it names no fix |
| git 2.39 | `git 2.39.5 is below lym's minimum 2.43.0: install git 2.43.0 or newer` | Yes |
| tmux 3.2a | the same form; the fix is `sudo apt install tmux` | Partly: an older distribution's package is the old version. The install step sees that and gives the link |
| Claude is missing at `lym claude login` | `install Claude Code, or set claude.binary to its path` | Yes |
| No account has a login when the orch starts (read) | names `lym claude login` and `register` | Yes |
| No GitHub token at the landing (read) | names `gh auth login`, then `lym loom resume` | Yes |
| No git name and email | git's own text, with both commands; the half-made hub is removed | Yes |
| No shortname, or one that is not allowed | the rule and an example, or the rule | Yes; with one repository, only after a full clone |
| A shortname another hub has | nothing; the clone succeeds | **No** |
| The hub's folder exists | work in it, or a command that moves it aside | Yes |
| The two URLs swapped | `check the argument order`, in the words weft and `.lym-anchor` | Yes, but the guide never uses those words |
| A records repository with a README | the same message as for swapped URLs | **No**: it does not name `--force-bootstrap`; the guide does |
| Only the project's URL, without `--single-repo` | asks for a second URL | **No**: it does not name `--single-repo` |
| A wrong URL | git's own error | Yes |
| An empty project repository | nothing; the hub is made | Needs none |
| `lym s` in one's own checkout, with or without a remote | `not initialized here; run "lym fabric reconcile"`, which then calls the folder above a broken hub | **No** |
| A dirty tree at `./update-plugins.sh` (read) | commit or stash first | Yes |
| A dirty tree in the hub's main checkout | nothing when a worktree is added; a landing says to commit or stash (read) | Yes |
| A branch name in use | three ways on | Yes |
| A task name in use | the existing task is changed | As the help says: create or update |
| A task name with a space | nothing; the task is released, and no branch can be made | **No** |

## What a stranger believes after the first page

They would be right about the main things: one agent to talk to, a checkout for each task,
fresh reviewers, and pull requests that wait for them.
They would be wrong about these:

- **That it runs wherever git and tmux do.** It needs Linux.
- **That their Claude login is enough.**
- **That Go and .NET are ready to use.** The page lists them first among the languages that get extra checks.
  They are the two of the five with no preset.
- **That it costs about what a normal session does.** The page says nothing of what a run uses.
  In [one-shot-comparison](one-shot-comparison.md), one plain session cost 4.7 times less over three tasks,
  and its results were ranked lower.
- **That it is something to install.** There is no release, and the only way in is to build it from a checkout.
- **That they can start soon.** "Start" is the third section from the end, on line 232 of 269.

## Faults filed

Each is a `bug` note in the project `harness-checkup`.

- `plain-checkout-read-as-hub`: an ordinary checkout is read as part of a broken hub.
- `slug-that-names-no-branch`: a task may get a name no branch can have.
- `clone-takes-used-shortname`: two hubs on one machine may get the same shortname.
- `task-without-body-empty-goal`: a task with no body starts with an empty goal.
- `single-repo-late-shortname`: a shortname that is not allowed is refused only after the clone.

## Choices

Ranked by what they give a new user. The sizes are estimates in changed lines, tests included.

1. **Make "Getting started" one path from nothing to a first task.**
   Advice: yes. About 100 lines, and the page gets shorter by about 50.
   - Cut the paragraph on development builds,
     and move the hazards of one repository and the reporting section to pages of their own.
   - Show the one-repository command first and the other second.
     Say there that the records can then be read by everyone who can read the project.
   - Write the versions out, and put the two account commands where "logged in" stands now.
   - Give the example task a body.

   It gives a page whose commands can be run from top to bottom. It also settles the account step an earlier review asked for.

2. **Give Go a preset, and C# a smallest setup.**
   Advice: yes. About 40 lines for Go and 25 for C#.
   Go's test command is the same in nearly every project, so a preset fits it.
   A C# preset cannot know the solution's name, so put the two keys that are needed at the top of `dotnet-hub.md` instead.
   It gives tested landings from the first day in the two languages that now have no short way.

3. **Say on the first page what it runs on and what it uses.**
   Advice: yes. Three lines under "Start": Linux only, built from source,
   and several times the use of one plain session, with a link to the study.
   It spares a Mac user an hour, and nobody is surprised by their usage.

4. **Tell the orch how a language is set up.**
   Advice: yes, after choice 2. About 10 lines in the orch's role: the preset command, and where the language guides are.
   It makes the README's third step true. Without it, the orch has to work the setup out from the config's help.

5. **Let `lym machine setup` check the two plugins.**
   Advice: yes. About 50 lines.
   It gives one command that tells whether the machine is ready.
   Now a machine without Scribe looks ready, and its agents work without their rules.

6. **Use the guide's words in the clone's messages.**
   Advice: yes. About 30 lines.
   Say records repository and project repository, and name `--force-bootstrap` and `--single-repo` where they are the answer.
   It mends two of the five rows marked No above.

7. **Move "Start" up, right below the first figure.**
   Advice: yes, but cut no more of the README now, since it was shortened recently. About 15 moved lines.
   If more is to go later, the sections on Quarry, on Scribe and on several machines hold 718 words
   that a reader needs only after the first task.
