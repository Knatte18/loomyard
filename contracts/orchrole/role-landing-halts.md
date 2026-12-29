<!-- This is the orch role's on-demand file for a halt at Finalize, rendered beside the role by RenderRoleFile (internal/orchengine/prompt.go). It carries no markers. -->
# Landing halts

Finalize fixes its own merge and test failures with the merge fixer.
A parent that moved, a conflict or a large merge does not send a task run back:
Finalize merges the parent in place, resolves a conflict and gates the merged tree.
A conflict the conflict session cannot settle halts it, such as one whose two sides ask for different results, since you decide which holds.

A landing halt reaches you with the status marked `hand_back`.
Never answer one with a goto to Plan-Bouncer.

- **A landing-stop halt** has one of these causes.
  The fixer spent its cap or failed.
  The fixer's attempt record was undecodable.
  Finalize's fix reviews ran out of rounds without approving the fixer's change.
  The halt's reason says which, and names the commits the fixer kept.
  Read the commits and decide what the run needs.
  Record it with `lym loom decision add <slug> --by parent`, then run `lym loom resume` in the task worktree.
  A failure the parent branch has too is a landing stop with its own bullet, below.
- **A failure the parent branch has too:** the reason names the tests, the parent commit and the log.
  No fixer works on it, and commits an earlier fixer turn made stay on the task branch.
  Fix the tests on the parent branch with a task of their own, or on the task branch,
  then run `lym loom resume` in the task worktree; a resume with nothing fixed halts again.
  A reason saying the tests got no verdict on the parent commit needs only the resume.
- **An open conflict with the parent:** the reason gives the conflict session's account:
  what the task and the parent branch each ask for, or what it could not find out or lacked.
  Nothing was merged.
  Decide which result holds and take the way forward the reason names.
- **An undecodable attempt record:** remove that record by the path the reason names, which grants the entry a fresh cap.
- **Finalize's fix reviews out of rounds:** the reason names the open findings.
  Either accept the change as it stands or have the findings fixed on the task branch by the run's agents.
  Accepting is `lym loom circling accept <slug>`, which writes those findings into the change description.
  Then run `lym loom resume`, which without an acceptance runs the fix reviews afresh.
- **A fixer that escalated a decision** on a loom run halts with the landing-escalate prefix instead.
  It reaches you only as the arbiter's hand-on.
  Record the deciding decision with `lym loom decision add`, then `lym loom resume`.
- **A beam** lands through its Finalize, which merges the beam's pull request on GitHub.
  It halts when GitHub refuses:
  a pending check, a dismissed review, a refused merge method or a pull request closed on GitHub.
  Read the pull request with `lym beam pr status <slug>`.
  Settle on GitHub what the halt's message names, which for a closed one is the operator reopening it.
  Then run `lym loom resume` in the beam's worktree, and never `lym batten cancel <slug>`.
