// Package hardenshed holds the Hardener campaign's engine.
// The campaign is the autonomous behaviour review that drives a live-substrate module on the substrate its config names.
// The package takes absolute paths and told seams.
// It must import neither `internal/fabriccli`, `internal/configreg` nor `internal/lymcwd`,
// so that `configreg` can register its config unit without a cycle.
//
// # Config
//
// The hub-wide `hardener` config module is `hardener.yaml`, with its defaults in template.yaml.
// LoadConfig loads it strictly and checks its values.
// The guard keys are `hardener.auto_accept`, `hardener.reviewer_fan`, `hardener.fixer_fan` and `hardener.tree_scope`.
// Only the hub file sets a guard key.
// Every other key is open to a task's `run_settings`.
// By default every review and fix round runs on one model, with no rotation;
// a rotation over several models is the operator's choice per run, set as lists in `run_settings` under `hardener`.
// A per-round model list repeats cyclically over the rounds.
// `hardener.tree_scope` is an open map, and its keys follow the same tree-key rule as `darn.tree_scope`.
//
// # Substrate
//
// `hardener.substrate` names how a round drives a finding.
// `lym-hub` drives the modules on throwaway lym hubs, the substrate of lym's own modules, and is the template's value;
// `live-tier` drives them through the repository's own live tests;
// and `harness` drives them through the command `hardener.harness` names.
// The charter's `## Substrate` section gives every round and judge the substrate's setups, deploy step and rules.
// Keep lym's sandbox verbs out of the shared seed and rubric stencils:
// a campaign hardens a repository that is not lym on that repository's own harness or tests.
// The sandbox hubs and the tier-test check serve the `lym-hub` substrate;
// on another, the sandbox root stays empty and each reap finds nothing.
//
// # Campaign check
//
// CheckCampaign checks a campaign before it starts.
// A campaign needs no config of the hub's: a config naming no package passes, and so does the template's live gate key.
//
// # Charter
//
// The campaign's charter starts in round 1's focus file, and each judge carries it forward into the next round's.
// Each judge so reads the charter and the operator's focus.
// The modules to read are the config's packages,
// or are found from the board entry's title and labels when the config names none.
//
// # Live gate
//
// NewLiveGate is Go's independent check of each fix round.
// It runs the `harden-live` key over the config's packages, or over the key's own scope when the config names none.
// The gate names keys only, never a tier.
// Copies run when the live tests drive no LLM session, the concurrency is above 1 and the config names packages.
// They run through the `harden-live` key, so a hub that points the key at its live tier runs the copies there too,
// and the key then names one tier.
// Each round's live report is `harden-live-<round>.json` in the run directory; read it with ReadLiveReport.
//
// # Sandbox hubs
//
// NewSandbox makes a throwaway hub for a `lym-hub` campaign, writing only under the run's sandbox root.
// SandboxRoot returns that root, the same directory for every process of a run.
// The package names a hub's bares by role, never by side name:
// the code bare, and the records bare a two-repository hub has beside it.
// A one-repository hub's code bare is its one origin.
// The root's hub list, `hubs.json`, records every hub made, and ListSandbox returns the hubs it records.
// A reap also removes a hub that is still being made.
// When the hub is gone as the call that makes it is about to list it, that call fails and lists nothing.
//
// # Sandbox reaper
//
// Reap ends what the sandbox hubs left running, then empties the sandbox root, at each ReapPoint a campaign names.
// It leaves no bare repository under the root for a cleanup to refuse.
// Off Linux the process scan is skipped and only the servers are stopped.
//
// # Round rows
//
// WrapRow decorates a Harden round row, a RowReview or a RowFix, with a reap at its start and at its end.
// A resumed row keeps the round it began.
// A fix row records the head it first started at in the round's head file,
// so its commits file lists every commit the round's calls made, also after a resume from a crash.
// A fix row that succeeds writes the commits file and then archives the round.
// Archiving a round again replaces its archive directory.
//
// # Method
//
// A campaign hardens a live-substrate module before it merges, by running it rather than reading it.
// Such a module drives real processes, sockets or a tmux server,
// and its defects hide in composed, stateful, timing-sensitive behaviour that a green hermetic test does not prove.
// Text review reads an artifact and judges it; behaviour review drives the substrate and judges what it does.
// The tell that a module needs a campaign is that its unit tests pass but nobody trusts it under load.
// A crash or a concurrency defect is the usual cause.
//
// Each round is independent.
// A fresh reviewer forms its own findings, then a fixer works them, and neither grades its own work.
// A fixer that has just fixed something is motivated to declare it fixed.
// So a round's own "merge-ready" verdict never gates the campaign.
// Go gates each round instead, with the live gate on the committed tree.
// What a round finds rests on its seeded focus more than on its model, so a campaign runs one model by default.
// The operator may set a rotation of models per round for a run.
// Agreement across models is stronger evidence than repeated passes by one.
// A round's assignment follows from the previous round's residue, never from "review it again".
// When findings repeat a shape, the round enumerates that shape.
// When the countable classes are closed, it drives the regions no round has reached.
//
// The merge bar is one green live run with zero stray state.
// A concurrent run of the suite is a diagnostic amplifier that drives out teardown races and leaked state.
// It is never a merge gate, because a timeout under an artificial load is not a defect.
//
// A clean run proves only that its scenario reached the code.
// A green scenario that never entered the mechanism it claims to exercise is indistinguishable from a fix,
// so a regression test is proven by sabotaging the mechanism and watching the test fail.
//
// A converged campaign proves what its rounds covered and no more.
// A round with no finding in an enumerated class shows that class clean, not the module.
// A scenario that cannot be driven on the host, such as another platform's path behaviour, stays an unproven gap.
// A convergence verdict names those limits, so the next campaign does not learn to claim more than it proved.
package hardenshed
