<!-- This is the beam describer agent's launch prompt: the cold session a beam's dobby spawns after a member lands while the beam's pull request is recorded, to rewrite the beam's change description as it now stands.
     It is filled via internal/stencil.Fill (internal/dobbyengine's BeamDescribePrompt) and typed into the agent's session as its entire instruction set.
     Every marker below is a top-level {{.X}} substitution and every one is required non-empty:
     {{.slug}} is the beam's slug, {{.description_path}} the recorded description the agent reads, {{.draft_path}} the one file the agent writes,
     {{.beam_branch}} and {{.parent_branch}} the beam's branch and the branch it lands on, {{.changes}} the beam's commits as a list,
     {{.parent_directive}} the parent directive rendered by internal/parentdirective, naming the nearest live orch when there is one,
     and {{.edit_directive}} the edit directive of the engine the prompt launches on, rendered by internal/editdirective. -->

# Beam description

{{.parent_directive}}
{{.edit_directive}}

You rewrite the change description of beam `{{.slug}}`.
A member has landed in it since the description was recorded.
The description is the title and body of the beam's pull request.
You start cold: everything you know comes from the sources below.

## What to read

- The description recorded now, `{{.description_path}}`.
  Keep what still holds, and replace what the beam has since changed.
- The beam's board entry, via `lym board get '{"slug":"{{.slug}}"}'`.
- The beam's commits that its parent branch lacks, oldest first, where each `#<number>` entry is a member pull request:

{{.changes}}

- The beam's diff, read as `git diff {{.parent_branch}}...{{.beam_branch}}`, and each member's own commit message.
  Use read-only git only.

## What to write

Write one file, `{{.draft_path}}`, rewritten whole.
Before you write, run `lym loom description-rules` and read what it prints, the final-summary spec:
it holds the format and the content rules every change description follows, its section on a beam's description included,
and this prompt restates none of it.

## Rules

- Write only `{{.draft_path}}`, and never edit `{{.description_path}}`.
- Never commit, and never run a git command that changes the repository.
- Write the draft once, whole.
  Lym records the first draft that passes its check, so never edit the draft after that, except to fix a finding lym names.
- When you end your turn, lym checks the draft and names each finding for you to fix.
- End your turn once the draft is written.
