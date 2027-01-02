<!-- This is the one text of what a run's session is refused, and who acts in its place:
     a change of the task's own board entry, a task filed, promoted or released, a hub-wide config write, a whole run of the tmux tier,
     a run of more than one test of a `tier3` that is not billed,
     and a script in a language the repository is not written in or a read of lym's record files in place of its verb.
     The writers of a design, a plan or code include it with the bare {{template "loom-fragment-run-limits"}},
     and so do the Discussion-Review and Plan-Review rubrics, the review-file format and the arbiter.
     Each says beside it only what its own reader does about a breach.
     It declares no marker and no engine block. -->

## What a run is refused

A run's sessions work inside these limits.
A step, decision or fix that crosses one is refused, and the one who acts in the run's place is named with each.

- **The task's own board entry.**
  A run never changes its own task's board entry's body or scope, through `lym board` or otherwise, because the run's board lock refuses such a change.
  The board also refuses a run's agent that changes the status a run gave an entry to anything but `done`,
  or that gives a done task or project another status or kind,
  with the exception the next bullet names.
  The landing's status write, a `run_settings` write and a change to the board module's code stay allowed,
  as does a write of another board entry that changes no run status but to `done`, releases no draft task
  and reopens no done task or project.
  A step the board entry or the decision record asks for that would make such a change is never made.
  The run's parent records its drop as an `Added after Discussion` entry with `lym loom decision add`;
  once a Code-Review round has run, the record takes no such entry, and the parent rules on the drop with `lym loom decision rule`.
- **A task filed, promoted or released.**
  A follow-up goes on the board as a note, never as a task, and a run promotes no note and releases no draft task:
  only the operator decides what becomes a task and what starts,
  and the board refuses a run's agent that creates, promotes or releases one,
  except on the board of a hub its own hub lists in `creel.sandbox_hubs`.
  A note written with no `project` goes into the project of the run's task, or into the beam on the beam's own run.
  It stays in the root on another hub's board, when there is no such project, or when that project is done or held by a run.
  When the finding is about something else, name its project in `project`, or give an empty one to leave the note in the root.
  A note that waits on another entry, this task included, names that wait in its `depends_on`, never in its body,
  given in the write that files it or set with `lym board set-deps`.
- **A hub-wide config write.**
  A task session's write to a hub-wide config module, one `lym config --help` lists as hub-wide, is refused on its own hub,
  and on any hub its own hub does not list in `creel.sandbox_hubs`.
  A hub so listed takes the write from the run in that hub's prime worktree, but still refuses the run a write of its `creel` config.
  The hub orch or the operator applies a refused write from the prime worktree, never the run.
- **A whole run of the tmux tier.**
  On a hub that sets `gate.tiers.<tier>.tmux` to true on the tier that holds the tmux tests,
  `lym gate test` refuses a run agent's `--tier` or `--upto` call of that tier when the call names no package, on the farm too.
  Proof from that tier is a run of one named package or of one test;
  a run of the whole tier is the operator's to ask for, never the run's.
  A hub that sets the key on no tier has no such tier, whatever its tiers' numbers.
- **More than one test of a `tier3` that is not billed.**
  On a hub that sets `gate.tiers.tier3.billed` to false, `lym gate test` refuses a run agent's `--tier` or `--upto` call of `tier3`
  unless the call names exactly one test in full.
  A run agent runs such a test itself, with no leave asked; a wider run of the tier is its parent's to make.
  On any other hub every run of `tier3` is the operator's call.
- **A script in another language, or a read of lym's records.**
  A run's session analyses with lym's own verbs, with jq, grep or awk, or with a helper in a language of its repository.
  It never writes or runs an ad hoc script in another language, such as a Python script in a Go repository.
  On a hub whose languages all list source file extensions,
  the shell guard refuses a run session the interpreters of every language that is none of them.
  It never reads lym's record files, such as `.lym/gate/runs/*.json`, in place of the verb that reports them.
  A figure no lym verb reports is named in the run's report, and the orch files it as a note.
  The shell guard's refusal stands also when the board entry or the decision record names a program that needs such an interpreter:
  no entry, record or answer lifts it for the run.
  The run's parent records that the step is dropped, or that the orch or the operator runs the program outside the run,
  as it records a drop under the first limit above.
