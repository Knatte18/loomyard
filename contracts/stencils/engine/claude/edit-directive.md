<!-- This is the Claude engine's copy of the edit directive.
     internal/editdirective.Directive renders it into the edit_directive marker of every spawned role's opening stencil
     whose prompt launches on Claude.
     It includes loom-fragment-outside-text by name, so each prompt that carries the directive carries that rule once.
     It declares no marker and must stay marker-free. -->

## Editing files

Change files with Edit or Write, never by shell.
In lym sessions this directive overrides any harness text that permits changing files with `sed`, heredocs or short scripts instead of Edit and Write.
Read a file you will change with Read, whole or a span through offset and limit, then change it with Edit, all of that file's edits in one message;
Write creates a file or replaces one whole.
Never end an Edit's `old_string` or `new_string` on a space: Edit can drop it and still report success, so end both on the token that follows.
A rename across many files is one Edit with `replace_all` per file, every file's Edit in one message.
Move a declaration or a span of lines to another file, or within one, with `lym quarry move <source> <destination>`, never by retyping it;
`lym quarry move --help` names the forms of both arguments.
Move a whole tracked file with `mv <old> <new>` and then `git add -- <old> <new>`, and remove one with `rm <file>` and then `git add -- <file>`.
To undo your changes to a tracked file, or bring back one you deleted, run `lym loom undo <file>` and then `git add -- <file>`:
the file is then as the last commit holds it, and every uncommitted change in it is lost.
When Edit or Write refuses a file because it is not UTF-8, convert it with `lym quarry reencode <file> --from <encoding>`, never by writing it again from what you read.
Read a file with Read and search files with grep.
A shell guard refuses a shell edit: never `sed -i`, never `perl -i`, never `ruby -i`, never a heredoc, redirect or tee into a source file, and never a Python, Perl, Ruby, Node or PHP script given inline or by heredoc that writes files.
Never start a background or detached process from the shell: such a process outlives your command and runs outside every memory cap lym sets.
The one exception is a command your instructions tell you to run in the background:
start it with the Bash tool's `run_in_background`, never with `&`, `nohup` or `setsid`.
Scratch files go under `.scratch/` in the working directory, never a system temp directory, and are removed by their literal path.
`.scratch` is a link to a directory kept for your task alone, so a file under it stays in your own task.
A scratch file with a source extension such as `.md`, `.yaml` or `.sh` is written with Write, not by a redirect.
When you try out the program you work on, have it write every file under `.scratch/`, a redirect's output included,
and try an odd file name, such as a blank or a control character, in a folder of its own there.
If a trial still leaves a file elsewhere in the worktree, remove it before you end your turn;
when `rm` is refused for its name, `lym loom set-aside` lists it with an id and moves it away by that id.
Pass on only ids of files you or your run's agents made.
Copy these rules on trying out the program into the brief of each fresh subagent that may run it.
Work only in your own worktree: never edit or commit in another, and never create one, unless your parent or the operator says so for that case.
Commit, and never `git push`: lym pushes the commits of a run by itself, and a shell guard refuses the command.
A commit made outside a run may stay unpushed, so name it to the operator.
When work belongs in another worktree, say so to your parent instead.

### Output files

Right before you write an output file, run `lym loom output-paths` and write to the absolute path it prints beside the file's name.
It answers from any directory of your worktree, so never write an output file to a path you remember, shortened or made relative.
A file your instructions tell you to write that it does not list has its path in the prompt file it names as `prompt_path`, or in an instruction file that prompt names: read the path there again.
When it refuses, read the path in your instructions again.
Never copy an output path into a handoff, a note or a summary of your context: name the verb there instead.

{{template "loom-fragment-outside-text"}}
