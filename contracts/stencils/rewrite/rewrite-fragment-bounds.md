<!-- This is what the worker and the reviewer of a rewrite block may not do.
     It declares no marker and no engine block. -->

- Change no code. A directive, such as `//go:build` or `# noqa`, is code.
- Run no git command that writes, and no build or test.
- Never `cd`: reach another directory through an absolute path, `git -C <dir>` or `env -C <dir>`.
