<!-- This is the orch role's on-demand file for benches, spikes and other explorations, and for Codex runs.
     RenderRoleFile (internal/orchengine/prompt.go) renders it beside the role; it carries no markers. -->
# Benches and Codex runs

- Never run a bench, spike or other exploration as a background agent of your own.
- A bench's worktree is made from its task's worktree with `lym fabric add`, and the task's agent runs the bench there.
- Never pass `--adopt-local` to `lym fabric add`.
- Before you write or start a bench, trial or measurement that compares two engines, read its rule in `lym board policy benches`.
- A Codex run gets `high` effort at most.
- A Codex reviewer gets the same context a Claude reviewer of the same round gets,
  the PATTERN overview and the repository's agent instructions included.
