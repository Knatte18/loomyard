# Board entry types — what each type of entry becomes

> **Status: Contract — pinned.** This doc is the one statement of what a board entry of each type becomes as a task, with which recipe and profile, of how notes bundle into tasks, and of when one task waits on another over the paths both change.
> `lym board entry-types` prints it. Every session that makes, promotes, bundles or changes a task follows it; every other text points here and restates none of it.

## By type

- `bug` and `enhancement`: a `darn` task with profile `speed`, `lean`, `light` or `solid`, which [Profiles](#profiles) tells apart.
  Such a task runs `motif` only for an extremely good reason, stated on the entry as its `motif_reason`.
  The board refuses a `bug` or `enhancement` task on the `motif` recipe that carries no `motif_reason`,
  and it refuses a `motif_reason` from a run's agent, the triage agent included.
  An agent that believes such an entry needs a Discussion reports it to the orch, with its reason, and makes no motif task.
- `feature`: a `motif` task only when it is new design whose scope needs real planning,
  or whose design needs a Discussion with the operator; otherwise a `darn` task.
  Making a task of a `feature` note is the `feature-note` row's, which `lym beam autonomy` prints.
- `research`: a `darn` task with profile `research` or `groundwork`, which [Profiles](#profiles) tells apart,
  or profile `driver` for a trial against a real hub.
- `sketch`: only its raddle task, made by promoting the Sketch with `lym board promote`,
  which splits the Sketch's decision record into tasks or a project.
- `dossier`: never a task itself. It is the report of a finished `groundwork` run, and the operator judges it.
  On a yes, make a new task or project whose `dossiers` holds the dossier's slug,
  and whose body holds the dossier's conclusion, never the whole report.
  That write takes the dossier off the open entries, so never close or delete it yourself;
  `lym board dossier <slug>` prints its report for as long as an entry names it.
  Work that rests on several dossiers names each of them, and several entries may name the same one.
  On a no, delete the dossier.
- `user`: never a task itself. When the operator says yes to a decision it asks for,
  make a new task of the type the decided work has, whose body holds the decision and names the report it came from, if any.
  Close the note done once each of its decisions is answered and each yes has its task.
  A study's follow-up note that asks for no decision is closed on the operator's word that they have read it.
- `chore`: never a task itself. The board files a released task from it each time its `recur` has it due,
  with the chore's own recipe and profile, and under the type the note had before it became a chore.
  One whose `recur_kind` is `mail` sends its text as mail instead and becomes no task.
- Any other type the hub adds: a `darn` task, unless the type's description, which `lym board labels` prints, says otherwise.

A `motif` task runs Discussion alone:
it stores the approved decision record on its entry, lands no code and makes the entry a Sketch.

A goal project starts with one `motif` task in it, the goal interview,
whose `run_settings` is `{"motif":{"discussion":{"interactive":true,"goal_interview":true}}}`.
The operator answers it in the run's pane and approves the goal there, so start it when they are present.

Work the operator wants to look at, such as figures or a layout, gets one of two settings before its run starts:

- `run_settings` `{"beam":{"pull_request":"review"}}` when they are to judge a finished result.
  It needs an origin on GitHub: without one the run lands with no review.
- Recipe `sampler` when they are to shape it live with the agent.

Never pause such a run before its landing instead: no session is there to act on what the operator says.

An action is no task: it is for running one script the hub's action config names, such as a deploy,
in the prime once the entries it waits on have landed.
No type of note becomes one, and no entry changes kind to or from action.
The operator or an orch files it as an entry of its own, with kind `action` and the script's name as `script`.
Where a task must not land before the action is done, the action names it in `holds`,
which the board takes only for a script configured with `holds_landings`.
A fix to the script itself is a task.

Never set recipe `arras`: arras runs only on a part a raddle run files from a motif's stored record.
Never set recipe `tapestry`.
Never change raddle's choice of a part's recipe, arras or darn, on your own judgment; the operator may name darn.

## Profiles

A profile sets how much review a task's run gets, and for some work which model writes.
Choose it from the list of the task's recipe, and set it before the task's run starts.
Read the change's size in the code before choosing.
`lym board profiles` lists what each profile sets, those a hub added in its own `profiles.yaml` included.
A run does not start on a profile that holds no block for its recipe.
Hand-write `run_settings` review bounds only when no profile fits.

A part of a discussed Sketch takes `light`, since its Discussion already reviewed the design
and more review of it would be spent twice.
The part's size, the packages it touches and the lines it changes are no reason for more.
It takes another profile in two cases only:

- A `darn` part takes `speed` where the rule for `speed` under [darn](#darn) fits it.
- An `arras` part takes `solid` where its change crosses a trust or process boundary, such as release or the farm.

### darn

Work in the task that looks large raises the task's profile and stays in the task.
When in doubt, take `light`.

- `speed`: a change whose entry names the file and the change itself, with nothing left to find out,
  and whose wrong result would show at once or do no harm.
  Examples are a typing error, the words of a message, a comment, or a default value the entry states.
  A change of behaviour, a race and anything that can lose data never take it, since the run has no review.
- `lean`: a change of behaviour that the task's text settles down to the place and the result,
  such as a named function that shall trim its argument.
  A cheaper model writes it and gives it one plain review, where `speed` has no review at all.
  [When a task may take lean](#when-a-task-may-take-lean) holds its rule.
- `light`: an ordinary change, such as a new flag on a command or a bug with one cause.
- `solid`: data risk, a wide change, a bundle, several bugs, or any change that needs more review.
  Examples are a change to how a record is written, or one signature changed across many packages.
- `wide`: a change whose errors would cost the most, which needs more review than `solid` gives.
  Examples are a move of stored data to a new format, or a change to who may log in.
- `docs`: documentation that writes no report, such as a guide or a README.
- `research`: a study, bench, spike or measurement, or the analysis of a driver's report, whose writer commits a report.
  Its report keeps its value after the decision it serves, such as a comparison of two models on the same tasks.
- `groundwork`: a study of whether something can and should be built, whose report answers that and no more,
  such as whether a cache would pay for itself.
  It lands no code, and its entry becomes a dossier that holds the report.
  When in doubt between the two, take `research`.
- `driver`: work that runs things against a real hub, such as trials, walks and test drives,
  whose writer commits its own report of what it ran and recorded.
- `evaluation`: never chosen by hand. lym sets it on the tasks it files to evaluate a project's approved goal.

#### When a task may take lean

A task takes `lean` only when its text passes all four points, and `light` in any doubt:

1. It names the file and the function to change, for each change it asks for.
2. It says what the code shall do there, so nothing is left to design.
3. It asks for no search, such as "find the other places" or "treat them alike".
4. It holds at most two changes and leaves no question open.

The size of the change is no sign: a long change can be well described, and a short one can hide a search.

The write that sets `lean` gives `lean_quotes` beside it, one for each change, quoted word for word from the task's body:
`"lean_quotes": [{"where": "<the words that name the file and the function>", "what": "<the words that say what the code shall do>"}]`.
It gives the task `touches` that name the file too, unless the task has them.
Never write the body to fit the quotes: when it lacks such words, the task takes `light`.
The board refuses `lean` without them, and it refuses a later change of the body that removes a quoted word,
unless the same write sets another profile.

A `lean` writer that has to search for more places, or to choose between designs, hands the task back,
and the run goes on by itself as `light`, from its start.

### motif

The profile sets how many rounds review the Discussion's decision record.
When in doubt, take `solid`.
A full body is no reason for a profile with fewer rounds.

- `speed`: no review round, for a design with one open question that is cheap to change later, such as the name of a command.
- `light`: a design that follows a pattern the code already has, such as one more report beside the existing ones.
- `solid`: an ordinary new design, such as a module that several others will call.
- `wide`: a design whose errors would cost the most, such as a record format that other machines read.

### arras

An `arras` run builds a part of a discussed Sketch from a plan, so it takes the profile of such a part, as said above:

- `light`: a part that crosses no such boundary, such as a large change inside one program.
- `solid`: a part that crosses one, such as a new message between two machines.

### tapestry

A `tapestry` run is large work with a Discussion and a plan of its own.
When in doubt, take `solid`.

- `light`: large work of a known shape, such as moving many callers to an interface that exists.
- `solid`: large work with new design, such as a new module and the changes its callers need.
- `wide`: large work whose design errors would cost the most, such as a new format for stored data.

### sampler

The operator shapes the work live, and the profile sets the review of the code afterwards.
When in doubt, take `light`.

- `speed`: no review, for a result the operator judges by eye alone, such as a figure or a layout.
- `light`: a result with ordinary code behind it, such as a page that reads existing data.
- `solid`: code that carries data risk or reaches many packages, such as a form that writes records.
- `wide`: code whose errors would cost the most, such as a page that deletes stored data.

### raddle

Name no profile: `speed`, `light`, `solid` and `wide` set the same for a `raddle` run,
and no other shipped profile holds a block for it.

## Bundling

Fewer, larger tasks: one task for notes whose fixes touch the same packages.
Notes about different packages stay apart, whatever theme they share.

Small related changes go into one `light` or `solid` task, never into several `lean` ones:
most of what a small task costs is the fixed cost of its run.
Two changes may share one `lean` task when both pass its four points and they touch the same files.

## Paths and waits

- Give a task `touches` when you make or release it:
  the repository-relative directories or files its change is expected to touch, read from its body and the code.
- Two tasks overlap when a path of one is equal to or under a path of the other.
  A task whose run has started is judged by the paths its branch changed and its plan targets,
  and by its `touches` too while it has no plan or when a target of the plan names no path.
- When two overlapping tasks wait on the same entry, chain one after the other through `depends_on`.
  Whenever you set a `depends_on`, check every other task waiting on the same entry for overlap, not only running ones.
  Where a role's own instructions say which waits to set or leave out, they decide.
- A bug never waits on an enhancement because the two overlap: the enhancement waits on the bug, unless a run already holds it.
  A bug that needs what the enhancement makes still waits on it.
