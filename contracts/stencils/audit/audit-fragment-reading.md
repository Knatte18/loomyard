<!-- How the writer of an audit task reads what the computed figures point at.
     The marker read_cap is the most moments one audit reads. -->
Read what the figures point at, and nothing they do not.
Read at most {{.read_cap}} moments in all.
A moment is one span of at most 30 turns of one session's transcript,
or one stencil, heddle passage or section of `CLAUDE.local.md` that a span showed an agent acting on.
A session's transcript is `<session>.jsonl` under the directory of the worktree it ran in, in `~/.claude/projects`
or in a numbered account's `~/.claude-account<n>/projects`, and one worktree's sessions can be split over several of them;
a fork's lies under `<session>/subagents/`.
When several accounts hold a copy of one transcript, read the most recently written, which is the one the figures count.
Read a span with `jq`, never the whole file.
