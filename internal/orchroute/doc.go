// Package orchroute resolves which orch a worktree's agents reach.
// It provides the orch module's paths and the liveness of one worktree's orch.
// A reading of an orch as down names its cause, and the liveness probe logs every down reading with it.
// It also reads the strand name its orch state records and walks up a beam chain to the orch a notice goes to.
// It sits below internal/orchcli, which delegates to it.
// A package that orchcli imports, such as the creel CLI, resolves the same orch through it without importing orchcli.
//
// Asker applies one rule to every caller that needs the orch above a worktree.
// A post to the caller's parent and a hold notice both use it.
// From a pair, the walk starts at the pair's recorded parent.
// From a beam or the prime, the walk starts at that worktree itself.
//
// Destination is the walk's one rule.
// The worktree it starts at takes the notice while reed still holds the strand its orch state records, live or not.
// So a member's mail stays with its beam's orch when the liveness probe reads that orch as down.
// Creel delivers it once the orch is live.
// A start whose orch never started or was stopped passes the notice to the nearest live orch above it, else the prime's.
//
// ParentOf is the one rule of a post to the caller's parent.
// It asks Asker for the orch, refuses a worktree that records none, and applies RunPostReceiver to the run.
// Creel's daemon applies it for a tented post, so the tented client reads no reed.
//
// Live reads reed's status outside a tent.
// Inside a tent it reads no reed server and answers from files:
// live when the orch state records a strand that the worktree's reed state still holds, and down otherwise.
// So a walk from a tent may stop at a held orch where the host would pass a down one.
//
// RunPostReceiver is the one rule over the receiver of a run's post, applied to the orch a walk resolved.
// It reroutes the post to the autonomy module of the dobby that drives the run.
// The reroute needs the conditions RunPostReceiver lists.
// Among them are that the run's autonomy settles posts at the module, that its dobby is live,
// and that the module's tick record is fresh.
// A beam's or the prime's own post leaves the post with the orch.
// So does a run whose parent is another run, a stale tick record or a dead dobby.
// The orch then takes the post as at autonomy off, and relays it to the operator.
package orchroute
