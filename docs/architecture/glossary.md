# The weaving names in lym

Many of lym's parts take their names from weaving and the textile mill.
This list holds the words that name something in lym today.

lym's other terms, such as board, run and landing, are defined in [lym's glossary](../../internal/heddleengine/glossary.md).
Weaving words that could become names are in the [weaving word list](../reference/weaving-glossary.md).

| Word | In weaving | In lym |
|---|---|---|
| arras | A tapestry hung as a wall covering. | The recipe that plans, builds and lands a task whose decision record is already written. |
| batten | The swinging frame that holds the reed and beats the crosswise thread into place. | The module that takes a task's worktree from its creation, through its run and landing, to its removal. |
| beam | The roller that the lengthwise threads or the finished cloth are wound on. | A long-lived branch, with its worktrees, that tasks fork from and land back into. |
| bolt | A rolled length of finished cloth. | The hub's `_bolt` checkout, which holds the board and what all its worktrees share. |
| burler | The worker who picks knots and loose threads out of finished cloth. | The module that runs one review of a piece of work and one fix of what the review found. |
| creel | The rack that holds the bobbins the threads are drawn from. | The message service that carries mail between the agent sessions. |
| darn | To mend a hole by weaving new thread across it. | The recipe where one agent makes the change straight from the board entry, with no plan. |
| dobby | The mechanism that lifts the loom's shafts in the order of the pattern. | The background program that starts tasks and drives their runs. |
| fabric | The woven cloth. | The module that keeps the project's code and lym's records together as one pair of git checkouts. |
| heddle | The eye that one lengthwise thread passes through, so that it can be lifted. | The module that gives each agent its standing instructions. |
| knock-off | The stopping of a loom, by hand or by itself when a thread breaks. | An item that waits for the operator's word. |
| loom | The frame that cloth is woven on. | The module that drives one task's run through the rows of its recipe. |
| motif | A figure that is repeated in a design. | The recipe that discusses a task and writes its decision record, and lands no code. |
| pawl | The catch that keeps a beam's toothed wheel from turning back. | The recipe of a beam's own run, which brings the beam up, holds it until it is to land, and lands it. |
| perch | The frame that finished cloth is drawn over to be inspected. | A recipe's review loop, where a review row and a fix row repeat until a judge is satisfied. |
| piecer | The mill worker who joins threads that break during spinning. | The agent that gets a stopped or stalled run going again. |
| raddle | The comb that spreads the lengthwise threads as they are wound onto the beam. | The recipe that splits a large discussed piece of work into entries on the board. |
| reed | The comb that keeps the lengthwise threads apart and presses the crosswise thread in. | The module that hosts the agent sessions in tmux windows and panes. |
| sampler | A piece of cloth made to try out patterns and stitches. | The recipe where the operator and one agent make the change together in a session. |
| selvage | The firm edge that keeps cloth from fraying. | The pane with the operator's own shell that every reed session keeps. |
| shed | The opening between raised and lowered threads that the shuttle passes through. | The engine under every recipe, which walks its rows in order and resumes where a run stopped. |
| shuttle | The tool that carries the crosswise thread through the shed. | The module that runs one agent, from its prompt to the files it is to write. |
| strand | One of the threads that are twisted together into yarn. | One process that reed hosts in a pane of its own, most often an agent session. |
| tackler | The mill worker who sets up the looms and keeps them running. | The agent that judges a stop in a run when no fixed rule settles it. |
| tapestry | A woven picture. | The recipe with every step, which is motif followed by arras. |
| tender | The mill worker who minds running machines. | The module that pauses the agents' work and starts it again. |
| twill | A weave with diagonal ribs. | The step where a writer has copies of itself review its finished text, each through a lens of its own. |
| warp | The lengthwise threads, held tight on the loom. | The code side of a fabric pair: the checkout of the project. |
| Weave | To make cloth by crossing threads. | The row of tapestry and arras that carries out the approved plan. |
| Weaver | The person who works the loom. | The module that does the Weave row's work, with a new agent for each batch of the plan's cards. |
| weft | The crosswise thread, woven through the lengthwise ones. | The records side of a fabric pair: the checkout of lym's own files, in a directory that ends in `-weft`. |
