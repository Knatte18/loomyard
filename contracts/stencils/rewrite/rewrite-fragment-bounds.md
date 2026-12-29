<!-- This is what the worker and the reviewer of a rewrite block may not do.
     It declares no marker and no engine block. -->

- Change no code. A directive, such as `//go:build` or `# noqa`, is code.
  The comment directly above `import "C"` in a Go file is code too, C comments inside it included.
  So are the `>>>` examples of a Python docstring, with their output, and the code blocks of a Rust doc comment.
- Run no git command that writes, and no build or test.
- Never `cd`: reach another directory through an absolute path, `git -C <dir>` or `env -C <dir>`.
