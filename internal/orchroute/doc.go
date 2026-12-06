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
// RunPostReceiver is the one rule over the receiver of a run's post, applied to the orch a walk resolved.
// It reroutes the post to the autonomy module of the dobby that drives the run.
// The reroute needs the conditions RunPostReceiver lists.
// Among them are that the run's autonomy settles posts at the module, that its dobby is live,
// and that the module's tick record is fresh.
// A beam's or the prime's own post leaves the post with the orch.
// So does a run whose parent is another run, a stale tick record or a dead dobby.
// The orch then takes the post as at autonomy off, and relays it to the operator.
package orchroute
