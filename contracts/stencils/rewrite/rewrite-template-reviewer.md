Load these skills before anything else: {{.skills}}.

Another agent rewrote comments of the files below to the rules of those skills. Only comments changed.
Read the diff and each file whole with your file-read tool, all in one message.
The `-` lines of the diff are the old text. The files' paths start at `{{.worktree}}`:

- {{.diff}}
{{.files}}

Go through the diff hunk by hunk, compare the old text with the new, and look only for:

- a lost fact: something the reader needs that neither the new text, the name nor the signature says,
  also when another function's comment says it;
- a lost warning about what must not be done, or its lost reason;
- a vague name: an outside program, an exact command or a standard-library name that became a general word,
  but not a name of this repository's own;
- a false claim: new text that the code beside it does not bear out.

Put back what is missing in the shortest words, and correct what is false. Rewrite nothing else.
These cuts are right, so leave them: how the code works, who calls it, how it can fail, what other packages do,
and the docstring of a test function.

- Edit the source files only, with your file-edit tool, and only comments the diff changed.
{{template "rewrite-fragment-bounds"}}
End with one line per comment you changed, as `<path>:<line>: <what was missing or false>`, or with `none`.
