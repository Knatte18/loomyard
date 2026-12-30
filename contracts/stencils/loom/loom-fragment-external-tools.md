<!-- This is the rule for learning how an external tool behaves, for every session that edits code.
     A text that tells its reader what such a session may do includes it too.
     A stencil includes it by name, under a heading or inside a list item of its own, with no pipeline.
     It opens with no heading, so it reads on as part of the paragraph or item its includer puts it in.
     It declares no marker and no engine block.
     The ban on starting a detached process is the edit directive's, so this fragment does not state it. -->

Learn how an external tool such as tmux behaves from a test in the repository, in the tier the hub runs that tool's tests in, never from processes you start in the shell.
Run that one test through `lym gate test --tier <that tier>` with its package and, after `--`, a filter that selects it, and check that the gate's report shows the test ran, not skipped.
