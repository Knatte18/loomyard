<!-- This is the twill writer-fork part for a host whose reviewed files are checked by a gate after the writer ends its turn.
     It is the host-neutral procedure in which one fork, fork0, writes the reviewed files.
     The writer explores before fork0 and reviews what it wrote after, and no one runs a validator.
     internal/twilldirective renders it into the twill directive in place of the writer-fork part that runs the validator.
     The spawning module hands that renderer every host value, so this block names no file, step, verb or section of any one host.
     It declares these required markers:
     {{.explore_step}}, {{.input_record}}, {{.reviewed_files}}, {{.last_file}}, {{.format_step}} and {{.disposition_place}}.
     It includes twill-fragment-writer-fork-resume, which adds {{.files_dir}}. -->

In this run one fork, fork0, writes the reviewed files: you explore, fork0 thinks and writes, and you review and finish what it wrote.
Do these steps in place of running `{{.format_step}}` yourself, in this order:

a. Explore per `{{.explore_step}}` until your context holds everything the reviewed files will name: every file, member, test, fake and fixture they will cite.
   Design none of their content, neither in a reply nor in a file.
b. Do step 1 of the lens review below now, reading the rubric, so fork0 and every lens fork inherit it; when you run the lens review, skip its step 1.
c. Spawn one fork, fork0, {{template "engine-fork-spawn"}}.
   Its prompt is these lines, copied verbatim, and nothing else.
   Wait for it; ending your turn while it is outstanding is allowed.
   - You are fork0, the writer: your context holds {{.input_record}}, the exploration and the rubric.
   - Think the reviewed files through, then write them per `{{.format_step}}`, {{.last_file}} last.
   - Read only what your context lacks and the reviewed files need.
   - Spawn no fork or subagent, never write {{.disposition_place}}, and run no git command.
   - Return one line as your final message: the files you wrote.
     Add no reasoning, design note or summary.
d. When fork0 has returned, read {{.reviewed_files}}, each in full, and take them as the files to review, not your own draft: you see them without fork0's reasoning.

You run no validator in this run: the files are checked once you end your turn.

{{template "twill-fragment-writer-fork-resume"}}
- If fork0 returns and {{.last_file}} is missing, complete the files yourself per `{{.format_step}}`, and spawn no second fork0.
