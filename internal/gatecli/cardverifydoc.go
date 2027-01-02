// cardverifydoc.go holds the package documentation's section on `lym gate card-verify`.

// # Card verify
//
// `lym gate card-verify [--restart] <card id>` runs a card's `**Verify:**` line.
// It carries the role audience annotation.
// An id is a card's number or its `N-slug`, read from the plan at the anchor's plan directory;
// an unknown id and a worktree with no plan are refused.
// A card with no `**Verify:**` line passes with a message saying so.
// The line's output passes through and the verb exits with the line's own code.
// A line that timed out or did not start exits 1.
// Inside a hub a line that is not a `--wait` gate call takes one slot of the hub's pool.
// While `tent.gates` is on, a line of nothing but some `lym gate` calls runs outside a tent.
// They are `test`, `red-first` and `card-verify`, and each makes its own tents.
// The calls are joined by `&&`, name no other directory, and hold no comment and nothing the shell expands.
// Any other line runs in one tent, where it finds no `lym`.
//
// The verb has no `--wait`, so a call from an agent strand is capped as a `lym gate test` call is,
// and the line runs in a detached runner the call starts or joins.
// The key is the verb, the worktree and the matched card's `N-slug` id, so `4` and `4-<slug>` share one run.
// A cancelled line's process group gets SIGTERM and then SIGKILL,
// and a front that supersedes a run whose runner is not live first kills the group `line.json` records.
// The runner removes `line.json` once the line ended, so only a line whose runner died while it ran is killed.
// Bound: a job that cannot be held on Windows is logged and the line runs without it,
// so the runner's death leaves the line's tree to its own end.
// Bound: on Linux a dead runner's line runs on until a front supersedes it.
// It runs to its own end when no front comes, or when its run was removed as old first.
// Bound: the key is the card's id,
// so a call after an edit of the card's `**Verify:**` line joins the run of the old line while its lease holds.
package gatecli
