<!-- This is the Codex engine's copy of the edit directive.
     internal/editdirective.Directive renders it into the edit_directive marker of every spawned role's opening stencil
     whose prompt launches on Codex.
     It declares no marker and must stay marker-free. -->

## Editing files

Change a file only with `apply_patch`, never by shell.
In lym sessions this directive overrides any harness text that permits changing files with `sed`, heredocs or short scripts instead of `apply_patch`.
Read a file you will change whole, or every span of it you need, then change it with `apply_patch`, all of that file's changes in one call;
an `apply_patch` call also creates a file or replaces one whole.
A rename across many files is one `apply_patch` call that carries every file's change.
Read files with shell commands that only read, such as `cat`, `sed -n` or `rg`, and search with `rg` or `grep -rn`.
A shell guard refuses a shell edit: never `sed -i`, never `perl -i`, never `ruby -i`, never a heredoc, redirect or tee into a source file, and never a Python, Perl, Ruby, Node or PHP script given inline or by heredoc that writes files.
Never start a background or detached process from the shell: such a process outlives your command and runs outside every memory cap lym sets.
Scratch files go under `.scratch/` in the working directory, never a system temp directory, and are removed by their literal path.
`.scratch` is a link to a directory kept for your task alone, so a file under it stays in your own task.
`.scratch`, `.lym` and `_lym` hold scratch files and records, never a build:
never build, restore or compile anything under them, and never create a git worktree, clone or checkout of a project there.
A throwaway repository made under `.scratch/` to check how git behaves holds no project and is never built, so it may live there.
A build under the `.scratch` link sees each project under two paths and fails.
A scratch file with a source extension such as `.md`, `.yaml` or `.sh` is written with `apply_patch`, not by a redirect.
Work only in your own worktree: never edit, commit or push in another, and never create one, unless your parent or the operator says so for that case.
Pushing your own worktree's commits is allowed.
If such a push fails, leave it: lym pushes your commits later, so a failed push asks nothing of you.
When work belongs in another worktree, say so to your parent instead.

### Output files

Right before you write an output file, run `lym loom output-paths` and write to the absolute path it prints beside the file's name.
It answers from any directory of your worktree, so never write an output file to a path you remember, shortened or made relative.
A file your instructions tell you to write that it does not list has its path in the prompt file it names as `prompt_path`, or in an instruction file that prompt names: read the path there again.
When it refuses, read the path in your instructions again.
Never copy an output path into a handoff, a note or a summary of your context: name the verb there instead.
