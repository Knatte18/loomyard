# Moving a hub

`lym hub move` gives a hub another place on the same machine and filesystem.
The hub keeps its folder name, and its agents' sessions can be resumed in the new place.

1. Let every run finish, or end one for good with `lym batten cancel <slug>`.
   Let a running action end too, or stop it with `lym action stop <slug>`:
   the stop in step 2 leaves its script running, and the move refuses while it runs.
2. Stop the hub: run `lym beam stop --all` in its prime worktree.
   When the hub has a `_tenter` folder, run `tenter down` in the hub's folder too.
3. Close the editors and terminals that work in the hub's folder, and the pages of [the hub view](hub-view.md).
4. From a folder outside the hub, in a shell outside any lym session, run:

   ```
   lym hub move ~/Code/shop-LYMHUB ~/Projects
   ```

   The new parent folder must exist.
   When the command refuses, it has changed nothing and names what to do.
5. Read what it prints.
   `left` lists what still names the old place, with the way forward for each.
   Follow it, and run the same command again when it says so.
   Among them are the build folders in the worktrees that work only in the old place:
   - a Python virtual environment whose scripts or editable packages name it;
   - a Rust `target` folder with code that kept a path cargo handed it,
     such as `CARGO_MANIFEST_DIR` or `CARGO_BIN_EXE_<name>`.
6. Start the hub: run `lym s` in the prime worktree in its new place.
   Claude asks once more whether you trust the folder.

Repeat the command with the same arguments when it was cut off or one of its steps failed.
Until it has finished, `lym s` refuses to start the hub and names the command to run.
When you already moved the folder by hand, run it with the folder the hub stood in and the folder it is in now.

## What it leaves

- Claude's own settings files, such as `~/.claude.json`, `~/.claude/settings.json`
  and a worktree's `.claude/settings.local.json`.
  The command names those that hold the old path.
  Change a permission rule or hook of yours that names it by hand.
- Logs, gate records, transcripts and reports, which keep the old path as it was.
- A setting of your own that holds the hub's path, in lym or in another program.
- The build folders of your projects.
  The command names only the Python and Rust ones above.
- A session folder of Claude that lym cannot tell is the hub's alone, or whose new name is taken or too long.
  This also happens when you move a hub twice and have not resumed a session in between.
