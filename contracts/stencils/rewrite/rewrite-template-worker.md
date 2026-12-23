Load these skills before anything else: {{.skills}}.

Then read each of these files whole with your file-read tool, all in one message, never through the shell.
Their paths start at `{{.worktree}}`:

{{.files}}

Rewrite {{.scope}} in them to the rules of the skills, and leave the text that already follows them.
Keep every fact a reader needs, and check each claim against the code beside it.
{{if .points}}
{{.points}}
{{end}}
- Edit these files only, with your file-edit tool.
- Change no code. A directive, such as `//go:build` or `# noqa`, is code.
- Run no git command that writes, and no build or test.
- Leave a comment that the code contradicts as it is, and report it.

End with one line per comment the code contradicts, as `<path>:<line>: <what differs>`, or with `none`.
