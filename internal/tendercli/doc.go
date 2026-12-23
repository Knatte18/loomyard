// Package tendercli builds the `lym tender` group over internal/tenderengine.
// It also installs the network gate that every lym process in a hub runs under.
// The verbs are `lym tender pause [<slug>]`, `lym tender resume [<slug>]` and `lym tender revive [<slug>]`.
// Its other verbs are `lym tender status`, `lym tender held` and `lym tender reap`.
// `lym p` and `lym r` are shortcuts for the first two, so the operator spelling stays short.
//
// Every verb runs from any worktree of the hub and resolves it with lymcwd.Resolve.
// The hub's fixed dependency set bars cliwire from serving them, since it admits neither lymcwd nor fabricengine.
//
// # Callers
//
// The caller is read from the strand-name variable reed injects:
// empty is an external caller, the prime's orch name is the orch, and a beam's orch name is that beam's orch.
// A piecer's name is a piecer, and any other name is an agent of the slug it carries.
// The orch and an external caller may run `pause`, `resume` and `revive` with or without a slug.
// An agent may pause, resume or revive only its own pair.
// A piecer may pause, hold, resume or revive only the one run it was started for.
// That run is read from the state record of the dobby that started it, by the piecer's strand name.
// The slug the call names never decides it.
// A piecer the record does not name, or no longer names as at work, reaches no run.
// A beam's orch may pause, resume or revive its beam and every pair whose beam chain holds the beam.
// That reach exists because the beam's orch settles those runs' halts.
// The chain is read from the origin records with no regard to which orch is live.
// A hub-wide call, or one naming another slug, is refused with the way forward of asking its parent session.
// A piecer's refusal names writing an escalate verdict instead, which hands its stop on to the orch.
// The exception is a run session of another hub that owns this hub as a sandbox, as `sandboxhub` decides.
// It does not cover a piecer.
// Such a session may pause, resume or revive any pair, or the whole hub,
// so a run driving trials on its sandbox hubs acts itself.
// A failure to settle whether this hub is such a sandbox refuses the call, naming the cause.
// When the call's beam-chain read failed too, the refusal names that failure instead.
// `status` takes no caller check, since it writes nothing; `reap` takes it with no slug, and refuses a beam's orch.
// The check guards against a mistaken call:
// the agents' settings deny any command naming the variable, so an agent cannot clear it to read as external.
//
// # Run pause intent
//
// `pause <slug>` and `resume <slug>` also write and clear the run's pause intent in its batten record on the prime.
// Each commits the record and pushes the prime's records side, and waits for the push.
// Both verbs refuse a run another machine owns, naming that machine.
// `resume <slug>` of a parked run that a pause intent or a covering pause holds lifts the pause.
// It leaves the run parked, so its dobby resumes it once its dependencies land.
// A parked run no pause holds is refused as parked.
// Offline, the pause entry still stops the run's processes here, and the intent is committed with its push owed.
// An owed push writes one line to stderr and the verb succeeds;
// until it lands another machine reads the run unpaused.
// Any other failed push fails the verb.
// `PausePair` and every hub-wide pause record no intent.
//
// # Hold
//
// `pause <slug> --hold <reason>` pauses the run as a hold: its entry carries the reason.
// A hub-wide `resume` leaves a hold standing, and only `resume <slug>` lifts it.
// `--hold` with no slug is refused.
// A hold and the `resume <slug>` that lifts one each record an event in the hub's event record.
// The event carries the reason given in the verb's optional `--why` flag.
// `HoldRun` places the same hold for lym itself, with the pause intent recorded, and records no event:
// its caller records its own.
//
// # Held
//
// `held` prints the entry that covers its worktree, with the reason and the resume that lifts it.
// It prints a new line when that entry changes, and ends once no entry covers the worktree.
// It is the command of the window a paused run gets back at a hub start, and it takes no caller check.
//
// # Bolt hold
//
// While a hold stands, `lym tender resume <slug>` of a slug held only by a `bolt-hold` entry is refused,
// and a hub-wide resume leaves every `bolt-hold` entry standing.
//
// # Plain pair pause
//
// `PausePair` pauses a run with a plain pair entry, for a run lym stopped because origin moved what it works on;
// it ends nothing.
// The entry carries the stop's reason as its lym reason, since no one chose the pause,
// so the dobby's stall watch chases a run that stands under it.
//
// # Revive
//
// `revive` types a fixed carry-on line only into a session that reads stalled on an API error,
// and gives the orch a checked creel inject.
// It sends no key and kills nothing.
// A session it leaves stopped is listed with the reason and the way out,
// and the orch above the session's run gets both as creel mail.
// A mail that fails is named in the report and fails no revive.
// `ReviveStalled` tells the orch the same way.
// See the tenderengine documentation for the sequence and its bound.
//
// # Network gate
//
// InstallNetworkGate installs the process gate that holds network git and GitHub calls while a pause covers the process.
// A pause stops runs, so the gate holds only a run's own process:
// a run command, a lym process a run command started, a detached child, or an agent of a strand.
// A run command is one whose cobra command carries `clihelp.RunProcessAnnotation`;
// it sets `pauserecord.RunProcessEnv`, which every process it starts inherits.
// An orch's strand is the operator's delegate and is not held.
// Any other process runs an operator's verb from a terminal or a script, and its gate lets every live entry pass.
// Its network calls are still marked in flight, so a pause's grace still waits for them.
// The gate installs nothing outside a hub.
// A `Deferrable` child that is not `ParentLocked` installs a deferring gate.
// That gate exits the child under a pause instead of parking it.
// A `HubScope` child is held under the empty slug,
// so only a hub entry holds it, whichever worktree spawned it.
//
// PassGate builds the gate a pass carries on its context when a host runs the pass inside the host's own process.
// It holds the pass's calls under its run's slug, as a run's own process is held, and leaves the host's own calls alone.
//
// The verbs that wire the hub's pairs through `HubDeps` are `status`, `pause`, `resume`, `revive` and `reap`.
// Each builds the in-process reed engine for every pair and the prime.
package tendercli
