// Package hubgeom is the hub-mode adapter that tells engines their geometry:
// it converts a resolved *lymcwd.Location into the geometry struct each engine holds.
// No engine therefore derives its own coordinates from a Location itself.
// The engines it serves never import it, so the told direction stays one-way:
// hubgeom depends on the engines, never the reverse.
// New teller functions belong here, not in per-engine packages or inline at each call site.
//
// Each teller converts a Location, or a hub path or worktree name, into one engine's geometry:
// reed, burler, webster, weaver, hub reconcile, pause, dobby and slack.
// UsageHistoryPath names the hub's session history, the spans a launch's expected session time is read from.
// ReconcileGeometry reports false for a repository with no hub-level board lym dir, which never reconciles.
// GateSlots is the one constructor of a hub's gate-slot pool, over the Bolt checkout's slot directory.
// Its limits are read from the Bolt checkout's gate.yaml and this machine's override at each acquire.
// CodeRunConfiner tells an engine the reader of the tenter a worktree's code runs inside;
// that reader starts tenter once for a check each time it is called.
// TentAccounts tells a start inside tenter the reader of the account it runs on, through the engine that keeps accounts.
//
// ReedGeometry also tells reed the hub's spawn order (spawnorder.go), a lazy closure over the Location.
// The closure skips prunable and unresolvable worktrees.
// It orders the prime first, then each pair by its run's start time, then pairs without one by name.
// A pair's start time is the `started_at` stamp of its own run seed, which shedrun.WriteSeed writes once.
// The file's modification time is never read, so a checkout, rebase or re-materialized worktree cannot move it.
// A pair whose seed is absent, has no stamp or has one that does not parse is undated.
//
// ReedGeometry tells reed a server boot of its own for a hub that runs in a closed area.
// Inside that area the boot asks the area's supervisor for the server alone.
// Outside it the boot refuses, since a server started there would run outside the area.
// A hub runs in its area while its area file exists and its area.enabled is on.
// The boot also refuses for a hub whose switch is on while it has no area file, naming `lym area init`.
// A hub whose switch is off while it has an area file runs with no area, and ReedGeometry logs a warning naming the file.
// The start of such a hub's dobby or creel daemon from outside the area is refused for the same reason:
// DobbyStart's spawn refuses it, and RefuseSpawnOutsideArea is the check a daemon spawn runs.
// A session inside an area may narrow below the hub's domain to its own pair, and NarrowedSession tells whether it did.
// A hub-wide daemon started from it would serve the whole hub from that narrow domain.
// RefuseHubDaemonFromNarrowedSession refuses such a start, and RefuseSpawnOutsideArea runs that check first.
// A process inside a tent starts no hub daemon either, since the daemon would end with the tent's session.
// RefuseHubDaemonInTent refuses that start, and RefuseHubDaemonFromSession runs both checks.
// A worktree's revival in the spawn order refuses inside a tent too, naming the host shell as the way forward.
//
// The Slack tellers place the files of a hub that runs in a closed area in its area state directory.
// The forwarding file is the one exception, and stays in the hub.
// SlackGeometry takes that hub's shortname from its area-registry entry, never from its Bolt record.
//
// The tellers do I/O only for Board, run and area state that no Location carries, and spawn nothing.
// ReconcileBeforeLoad is no teller: it serves a verb about to load a reconciled config.
// It runs the hub reconcile over ReconcileGeometry, and that reconcile writes, commits and spawns.
// BurlerGeometry tells the shortname and slug as ReedGeometry does, from the same prime test.
// The agent names burler forms therefore match the names reed gives the strands.
// ResolveParent reads the pair's origin record alone.
// An origin that names no parent worktree, or no origin record, yields no parent.
// An origin record whose sibling worktree lacks its lock directory is an error naming `lym fabric reconcile`.
// It is never a silent "no parent".
// A missing or unreadable .git entry is an error of ReedGeometry and of BurlerGeometry.
// ReedGeometry also fails when it cannot tell whether the hub runs in an area.
// An unresolvable parent leaves ParentName empty with a warning in all three.
// hubgeom is the only reader of the parent: no engine resolves one, per the Told-Geometry Invariant.
//
// ParentOf is the one parent resolver every owner reader is handed.
// It returns the slug of the pair an entry was forked from, "" for the prime.
// It reads the slug's origin record over the prime's location.
// Only when no record is found does it read the nearest open beam above the entry on the local board.
// A found record with no parent worktree reads as the prime and never falls through to the board.
// A found record's parent is its ParentWorktree.
// It reads as the prime when the record names the prime's checked-out branch or the prime's worktree.
// It is never derived by matching the recorded branch against the pairs present here.
// So a member whose beam pair is absent on this machine still reads the beam as its parent.
// DriverOf answers the pair whose dobby and orch drive the entry.
// It walks up from that parent past each beam the local board marks root-driven, since such a beam runs neither.
// ParentOrchName names the orch of that driver, for a run driven from the prime, whose own worktree tells no parent.
// ResolveParent answers the parent pair's orch name for a reader that needs the pair itself:
// the parent names the driver's prompts carry.
//
// NearestLiveOrch is the walk behind the destination of a notice to an orch.
// It tries the worktree it is told, then walks upward through the origin records' parent worktrees.
// It answers the nearest worktree whose orch a told predicate reports live.
// When none is live it answers the prime, whatever its state.
// The predicate is told because the orch's state paths and reed belong to a package that imports hubgeom.
// A worktree with no origin record ends the walk at the prime.
// So does an empty parent worktree, a parent worktree that is gone, and a cycle.
// An error from the predicate is returned.
//
// OrchChain lists every orch on that walk, nearest first and the prime's last, and asks none whether it is live.
// An orch keeps its place on the chain whether or not it reads as live.
// OrchChainAbove is that list without the told worktree's own orch.
//
// Autonomy is the reader of `beam.autonomy` for runs and orchs.
// It answers the level for the worktree it is named, through TaskSettingChain and the per-task lookup.
// The level is off, halts or full, read at the moment of the call.
// A failed read answers off and warns once per episode.
// AutonomyWithRefusal hands back the reading: the level, whether it read, and the cell overrides of the chain.
// It also hands back a refused value's refusal, for a caller that tells the orch of it.
// AutonomyTableKeys names the config keys the settlement table's rows cite, for every renderer of the resolved table.
//
// TaskSettingChain builds the chain the per-task lookup reads, from one read of the board:
// up the board's project links from the entry to the root, then the prime.
// A task, note or plain project is a place of its entry's values and of its worktree on this machine;
// a beam is a place of its worktree's own files, marked absent when that worktree is not on this machine.
// A slug the board lacks keeps the walk through ParentOf, and a loop among the project links ends at the prime.
// TaskSettingChainFromBoard builds it from entries a caller already read.
//
// BeamModes is the board's settings reader.
// For the root and each beam it reads beam.autonomy, beam.triage_cadence and beam.triage_types.
// It reads beam.pull_request and beam.window_placement for them too.
// It reads beam.account and beam.task_account for them too.
// It also holds the prime's autonomy reading and AutonomyTableKeys, from which the board renders AUTONOMY.md.
// It also reads the account each open task runs on, through ListedAccounts:
// the account number its worktree's row on this machine names, with the hub letter that maps to it now.
// It reads them the way their runs do.
// That read goes through TaskSettingChain and the per-task lookup, and each value carries the place that set it.
// A window placement of "" reads as this machine's desktop.window_placement.
// beam.max_runs is read through each worktree's own config stack.
// It adds a beam's parent branch from its origin record and its pull request from its landing record.
// It reads the hub's gate.slots, gate.farm, beam.hub_max_runs and default run profiles once, through the prime's stack,
// and this machine's name.
// The farm reads as off while the farm is disabled, set by the layer that sets gate.farm.enabled.
// Otherwise it reads as the root's beam.gate_host with the place that set it.
// It holds no listener address, since the board files may be pushed to a public remote.
// BeamModes also reads when the login of each of the hub's accounts on this machine runs out.
// It reads that through ReadAccountOverview.
// ReadAccountOverview reads the hub's accounts on this machine through the engine registry's account keeper.
// Its result feeds the accounts block of a beam's window and status.
// While the hub sets `claude.account_letters`, those are only the registered accounts its letters map to.
// Otherwise they are every registered account.
// The keeper is told the prime's worktree.
// A setting that does not read is marked unread, so it costs only its own cell.
// The one wider cost is beam.max_runs, read by loading the worktree's whole beam.yaml as its runs do:
// a value that load refuses marks it unread too.
// A parent branch or pull request whose record does not read stays empty.
// A beam is left out only when its worktree is not on this machine or cannot be looked up,
// so the board files never show its parent's values as its own runs' values.
// BoardSettingKeys names the config keys those settings come from, `beam.autonomy_cells` among them,
// so a write of an override in the prime re-renders the board.
// HubConfigChecks names, by module, the check a hub-wide config write runs over the hub's places.
// The account letter list's check refuses a list that lacks a letter a board entry's account field names,
// or that the prime's or a beam's own beam.yaml on this machine names; it reads the list through the account keeper.
// It finds the prime from the board directory alone:
// the Bolt checkout is a worktree of the records repository, whose main worktree is the prime's records sibling.
//
// A pair reads as a beam when its origin record carries the beam mark or its board entry is a project with the beam flag.
// So a beam reads as one before its pawl run marks the pair.
// A failed prime read is taken as the prime and a failed beam read as a task, each logged at Warn.
//
// EngineWorktree tells an engine its worktree.
// Its closure resolves the worktree's account through the per-task lookup.
// A task's account is its pin, else the one its chain up the board's project links gives it.
// The prime's or a beam's orch account is its own beam.account, else the nearest place above's.
// A task's entry sets it through its account field, and a task's own worktree files never do.
//
// Standalone CLIs do not call hubgeom:
// they have no Location to convert, and resolve their own geometry from CLI flags and local paths instead.
package hubgeom
