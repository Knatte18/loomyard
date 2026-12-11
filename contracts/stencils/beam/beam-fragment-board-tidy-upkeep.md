<!-- This is the board-tidy prompt's upkeep step for the prime's agent, whose worktree is on the main branch.
     internal/dobbyengine's TidyPrompt fills upkeep_calls, one list item per gate call rendered from the hub's gate config,
     and puts the step in the board-tidy stencil's upkeep marker. -->

3. Run the upkeep checks on this worktree, each of these calls in turn:
{{.upkeep_calls}}
   A call of the upkeep key runs the tests that need not stop a task; a call of the adopt key runs the whole tree, since each landing's gate runs only over what its change reaches.
   When a call answers `done: false`, run the same command again in a turn that does nothing else.
   A result whose stderr says the tree changed since the run started, is for the earlier tree, so run the same command again for the current one.
   A line naming tests skipped for a program or host capability the farm lacks is no failure of its own, whatever it advises:
   do not run the call again with another `--host`, and file no note for it but the one a bullet below may ask for.
   File a board note for each failure they report, through `lym board upsert` with `kind` `note`, after you search the board with `lym board find`:
   a failure that an open note already names gets no second note.
   - A test that names dead code, such as a production function no `main` reaches, gets one note per function it names.
     The note names the function, its file and the test, and asks for the function's removal or its first caller.
     Its type label is `enhancement`, never `bug`: removing dead code fixes no fault.
   - Any other failing test gets one `bug` note naming the test and the first lines of its failure.
   - A run that failed because its tests skipped for a program the farm run carries gets one `bug` note holding the line that says the run fails.
   - A call refused because no test is marked for it has nothing to check and gets no note.
     Any other refused call ran no check, and gets one `bug` note holding the refusal.
   Pick each note's labels with `lym board labels`.
