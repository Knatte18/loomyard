# Board policy — a session opened for board work

> **Status: Contract — pinned.** This doc is the one statement of how a session the prime's `board` status-bar button opens does its work.
> `lym board policy session` prints it. Every other text points here and restates none of it.

A session from the prime's `board` status-bar button serves one or a few cases; the board holds all its state.

- Read the board, and the code a case needs, yourself.
- Talk each case through with the operator before writing it, then act on it as the rest of the board policy says.
- Split a Sketch only by promoting it to its raddle task.
  Split another entry on the operator's approval: each part a task with its own body and `depends_on`,
  no two parallel parts changing the same package.
  A discussed entry's part carries in its body the part of the decision record it builds (`lym board get --record`);
  each part still runs its own Discussion.
- Send a case about a task a run holds, or about a run in flight, back to the operator, naming the orch of the task's worktree.
- When the cases are written, say so in one line; the operator closes the session, with nothing to hand off.
