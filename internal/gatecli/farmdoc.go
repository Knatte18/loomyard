// farmdoc.go holds the package documentation's Farm section:
// the `lym gate farm` verbs, the farm's status, and how a tier run goes to the farm and falls back.

// # Farm
//
// `lym gate farm` is the group of the hub's gate farm, a second machine that dials this hub.
// A bare call prints help.
//
// `lym gate farm pair [--ssh <destination>]` pairs a farm machine with the hub over SSH.
// It refuses outside every hub and with `gate.farm.enabled` false.
// `--ssh` writes `gate.farm.ssh`, the farm machine's SSH destination, to the machine layer.
// It writes it only once the two checks below pass.
// A pairing holds for every hub on this machine, which reaches the farm machine at one destination with one key.
// Pairing a hub with a farm machine leaves its pairings with the others in place.
// So while `gate.farm.ssh` is empty and no `--ssh` is given, pair takes the chosen peer's destination first.
// A hub with no `gate.farm.peers` and no chosen peer takes the destination the farm machine's record names:
// the one it keeps, or for a record that keeps none, the one its directory name carries.
// It then refuses when no record, or more than one, names a destination, naming `--ssh` and `gate.farm.peers`.
// A hub that lists peers, chooses none and names no destination is refused with the peer cause.
// While the hub's peer choice is otherwise barred, pair still records the pairing with the farm machine.
// It prints the peer cause in place of the start line, and starts nothing.
// It starts nothing either when `--ssh` names another destination than the chosen peer's, and says so.
// A chosen peer that serves as its own user has no destination to log in to.
// With no `--ssh`, pair then readies this machine's side alone.
// That is the token, the kept farm server, the listen address and the listener.
// The address falls back to this machine's loopback, which that peer's relay reaches.
// It records no farm machine and logs in nowhere.
// It says that the peer connects by itself once `lym machine start` runs there.
// A record counts only while it lists a paired hub whose path still exists.
// It refuses when `ssh -G` resolves it to a user other than the farm user `lymfarm`, root above all.
// It refuses a package the hub names that has no Debian package name.
// It creates the hub's token once.
// It keeps the running `lym` in the hub's farm directory under its SHA-256, as the farm's server.
// It keeps the host `--listen` names, or else the host of a written `gate.farm.listen`.
// It uses the wildcard host only when neither names one.
// Under `gate.farm.transport` ssh it uses this machine's loopback instead, which the listener's SSH session forwards to.
// It keeps a written address on that host when its own listener holds it or its port is free.
// On a taken port it writes that host with a free port to the machine layer.
// It starts the listener detached, replacing a listener on another address or one serving another token.
// It ends that one at once when it records no active run, and otherwise first waits until it has drained.
// Concurrent starts leave one listener.
// It returns once that listener is bound.
// It refuses when the listener cannot bind, exits or records nothing within its start bound.
// It records the pairing in the farm machine's record.
// There is one record per farm machine, in a directory under the per-user lym state directory.
// That directory is named by the farm machine's SSH host and port.
// Every hub on this machine that pairs with that farm machine shares it.
// The record holds the farm machine's SSH destination and each such hub's packages under its path.
// A pairing drops from the record each hub whose path no longer exists.
// pair writes no script, no SSH key and no sshd setting.
// The farm machine's own `lym peer start` writes its root steps, which the operator runs there.
// Until both machines approve each other, the machine takes no login.
// pair then logs in to the farm machine over SSH as the farm user, with this machine's key for the hub's chosen peer.
// With the word `packages`, it asks which of the hub's packages that machine lacks.
// A pairing with no chosen peer, or whose `--ssh` names another machine than that peer's, holds no key to log in with.
// It asks nothing.
// It then names the peer cause or the other-peer line, asks for `lym peer start` to run there, and starts nothing.
// A farm machine that does not answer or refuses this machine's key is no refusal:
// pair asks for `lym peer start` to run there, starts nothing, and the hub's gate calls start the farm later.
// A machine that has not approved this one holds no line for the key, so it refuses the login.
// One that trusts the key needs no setup step for this hub, unless it lacks a package, which pair names.
// The farm machine's root step for it is the peer setup script that `lym peer start` writes and prints there.
// A package the hub added after that machine approved it is first recorded by approving the hub again there.
// pair records the lacking packages in the farm directory's lacking-package notice,
// and a pairing that finds none lacking clears it.
// While the notice names a package, a gate call that may send tier runs to the farm prints a line.
// The line names the packages and that root step.
// So the packages a detached pairing finds lacking reach the operator, though its output goes to the join log alone.
// Any other failure of that login is a refusal, which names its cause.
// A login whose installed lym there is older than the farm entry exits 2.
// Its refusal names a signed release or the peer setup script that `lym peer start` writes and prints there.
// Once the farm machine trusts the key, pair starts the farm over SSH as `lym gate farm start` does.
// While another start holds the start lock, pair waits for it.
// It hands a farm server already connected the pairing again.
// It then hands every other live farm-user peer of the hub the pairing too.
// So pairing again carries a changed `gate.scoper` to each of them.
// Such a peer whose hand-off fails gets a line naming it, and the pairing still succeeds.
// A farm machine that stops answering by then is no refusal either.
// A start that fails for any other cause is a refusal, which names its cause.
// The start logs in as the hub's chosen peer and sends the word `start` with a farmwire.Handoff on stdin.
// The farm machine's entry starts the farm's server in a session of its own, with its output in a log.
// The token, the digest and the candidate addresses travel only on the SSH connection's stdin.
// A farm that holds a release swaps to another only by update.
// The start fetches no build.
// The farm's lym changes by a signed release a connected caller pushes.
// It changes too by a run of the peer setup script that `lym peer start` writes and prints on the farm machine.
// That script installs the operator's own lym.
// A lym there that cannot run answers no login at all, and the peer setup script installs the operator's lym again.
// A farm server already running takes a handed pairing beside its others.
// It drains instead for a server of another handshake version.
// Its slots are the sum of the caps the farm machine approves its peers with, which no hub's config names.
// A gate call in a hub's own worktree with the farm on and `gate.farm.listen` empty runs pair detached, with no `--ssh`.
// It does so once the hub has a chosen peer.
// With no `gate.farm.peers` it also does so for a paired farm machine.
// That machine's record must name its SSH destination and list a paired hub.
// It starts none while a gate call started a pairing of the hub less than `farmcore.JoinRetry` ago.
// The farm directory's join stamp records the last such start.
// The detached pairing's output goes to the farm directory's join log; that call's tier runs stay on this machine.
// Bound: pair writes the machine layer's address and SSH destination, the token, the kept binary,
// and the farm machine's record.
// It starts only the listener on this machine.
//
// `lym gate farm start` starts the farm's server over SSH at the chosen peer's destination while no farm is connected.
// It refuses while the peer is barred, naming the cause and its way forward.
// A hub that names neither `gate.farm.ssh` nor `gate.farm.peers` has no peer cause to name, and is refused as empty.
// It refuses a chosen peer that serves as its own user ahead of that, since the peer dials this machine itself.
// The way forward is `lym machine start` on that peer, once each machine approves the other.
// A hub with several live peers starts the chosen peer's server alone.
// A gate call that may send tier runs to the farm starts nothing while its peer is barred.
// It refuses outside every hub, with `gate.farm.enabled` false and while `gate.farm.listen` or `gate.farm.ssh` is empty.
// It starts the hub's listener first when none runs.
// Under `gate.farm.transport` ssh it then waits, within a bound, for the listener's SSH forward to hold.
// The pairing names the loopback port that forward holds as its one candidate.
// A forward that does not hold is a refusal naming the cause its last session ended with.
// It holds the farm directory's start lock, registered as the hub's farm starter.
// It keeps the hub's farm server build and removes every other kept build but those the connected farms run.
// A start that finds the lock held answers that another start runs and starts nothing.
// `lym gate farm start --repin` also marks the listener to send the farm a repin.
// The repin replaces the release key the farm pins with the one this machine trusts, and nothing else replaces that pin.
// It refuses on a machine that trusts no release key.
// The farm takes the repin only on a connection whose hub's token passed the handshake.
// ssh runs in batch mode with a connect bound, and accepts a host key it has not seen before.
// A farm machine that does not answer over SSH is a refusal naming `lym peer start`.
// A changed host key and a refused key are refusals that each name their own way forward.
// A gate call that may send tier runs to the farm runs it detached.
// It does so while the live listener holds no farm, neither drains nor waits for a lost farm's redial,
// and no gate call started one within the last minute, which the farm directory's start stamp records.
// The detached start's output goes to the farm directory's start log, which is emptied once it grows past its cap.
//
// `lym gate farm listen` binds the `gate.farm.listen` address.
// It holds one farm for each live peer of the hub, the chosen peer's first, or one farm of any machine with none live.
// A peer is live when it logs in as the farm user, or serves as its own user and `gate.farm.peers` names it.
// A gate call weighs the farm of every connected live peer for its runs.
// Each farm must prove it holds the hub's token.
// It refuses a second farm of a peer while that peer's farm is connected.
// With live peers it closes a farm that names another peer.
// It holds a farm that names none, as one of an earlier build does, to update it, and gate calls give it no run.
// It refuses before it binds anything in each of these cases:
// it runs outside every hub;
// `gate.farm.enabled` is false;
// `gate.farm.listen` is empty, or the token file is missing or holds no farm token;
// `gate.farm.transport` is ssh and `gate.farm.ssh` is empty.
// It registers itself as the hub's farm listener process and runs until SIGINT or SIGTERM.
// It reads `go env GOVERSION GOROOT` once at start.
// It sends each held farm that lacks that Go version its Go distribution, and the packages of `gate.farm.packages`.
// A listener on the wildcard host has the farm dial this machine's host name.
// It also has the farm dial every non-loopback address of its up interfaces.
// A listener on one address gives the farm that address as its one candidate.
// Each address carries the port.
// Under `gate.farm.transport` ssh it keeps an SSH session to each live peer that logs in as the farm user instead.
// Each session goes to the destination the peer's record names.
// A peer that serves as its own user dials the listener itself and takes no session.
// Before each session it asks that farm machine for the loopback port it pins for the hub's origin.
// The ask uses the word `port`.
// It accepts only a number the peer record's port range holds.
// The session's reverse forward takes that port on the farm machine's loopback to the listener,
// and that loopback port is the farm's one candidate once it is known, so this machine takes no inbound connection.
// Until then the farm is told the addresses a direct dial takes.
// Hubs of this machine that name one origin share the port, so one of them at a time holds its forward,
// and the other's cause names that hub.
// The session runs ssh in batch mode with keepalive probes, and exits once its forward fails.
// A session that ends is followed by another, after a wait that doubles while none holds its forward.
// The hidden `--candidate` flag replaces that list.
// Bound: the flag only changes where a farm dials next, and each address still has to pass the token proof.
// Bound: every connection but a bootstrap request must pass that proof before it is told anything.
// Bound: a bootstrap request carries no token, and gets only a kept farm server binary of the digest it names.
// A wildcard address answers on every interface.
// It relays gate calls' runs over a unix socket in the hub's farm directory.
// It drains before it exits, and refuses new leases meanwhile.
// It ends once no run is active and no release install is under way.
// A replaced binary starts the drain, as does `gate.farm.enabled` turning false.
// So does `gate.farm.listen` naming another address, or a change of the hub's farm token.
// So does `gate.farm.transport` or `gate.farm.ssh` naming another SSH session than the one the listener keeps.
// So does a change of the hub's live peers, in names or order.
// So does a change of the destination of a session that carries a peer's connection.
// A hub with no live peer drains nothing for them.
// So do the forwards of every peer it holds, once all are given up.
// A forward is given up after a capped count of sessions in a row that held none.
// That drain needs that it holds no farm and no link redials or awaits its first dial.
// A peer that dials in by itself keeps the listener.
// So does the hub's anchor worktree's toolchain resolving to another version than the one the listener provisions.
// A gate config that is absent, empty, whitespace-only or does not load keeps the config the listener last read.
//
// `RelayFarmLink` serves `lym peer link`, through which an own-user runner reaches a hub of this machine.
// It refuses a hub with no `gate.farm.listen` or no readable token, naming `lym gate farm pair` from the hub's prime.
// It starts the hub's listener as a gate call does, with no start of its own for a live one.
// It writes the hub's pairing as one JSON line.
// The pairing's one candidate is the listener's address, on the loopback for a wildcard host.
// It then copies both ways between the session and the listener until either side ends, and closes the other.
//
// The `farm` object of `lym gate status` holds the listener's `address`, whether it is `live`, and its `farms`.
// Each farm has its `machine`, `slots` and `build_id`.
// A listener that could not bind adds `bind_cause`, which names `lym gate farm pair`.
// One that could not listen on its unix socket adds `socket_cause`, which names its way forward.
// A live listener that keeps an SSH forward adds `forward`, with its `destination`, whether it is `up`,
// and the `cause` its last session ended with while it does not hold.
// The object's `up` says whether the farm takes runs.
// A farm that is not up adds `reason`, which names the way forward.
// The reason is the bind or socket cause when there is one.
// Otherwise it is no live listener, a forward that does not hold, no connected farm, a farm of another protocol version,
// or a farm that takes no run of this hub, with the cause the farm gave or the release cause the listener set.
// A draining listener is a reason too, given with its cause.
// A live listener that turned a second farm away adds `refused`, with that farm's `machine`, `at` and `way_forward`.
// A farm that is up adds its `slots` and its `holders` from the farm's queue report.
// It also adds `queue`, the count of queued requests, and `hold` while the farm holds new runs back for a trim.
// Each holder has its `host`, the farm's machine, its `worktree`, `tier`, `started` and `expected_seconds`.
// The fields above but `farms` are the first peer's, and `farms` lists every connected farm.
// A listener of more than one peer adds `others`, one entry per further peer.
// Each entry has its `peer`, `up`, `reason` and `forward`.
//
// The farm is on when the hub sets `gate.farm.enabled` and the machine's `gate.farm.listen` is non-empty.
// With the farm on, a `lym gate test` call in a hub starts the listener unless one is live, draining or not.
// A start that fails prints its cause, and the call goes on.
// Such a call may send a tier run that takes its own slots, runs no `--copies` and holds no `-overlay` flag to the farm.
// Its tier must count with `go-json`, `vstest`, `pytest`, `vitest` or `nextest`.
// A `vstest` tier asks for no TRX file and runs one invocation at most.
// A `pytest`, `vitest` or `nextest` tier runs one invocation at most, and its JUnit XML file comes back from the farm.
// A `nextest` run's request carries the tool config file that names that JUnit file, which the farm writes.
// The files a farm run's commands write in its tree, new or changed and not ignored, come back to the worktree.
// A run on this machine leaves them there too, and a stderr line names those whose content or executable bits changed.
// A file the farm drops, such as one past `farmwire.MaxWrittenBytes`, goes in a stderr line that is a cause too.
// So is a path through a `.git` entry, and one where the worktree holds something other than a regular file.
// The line counts the files the run deleted and the entries it wrote that are no regular file.
// A run whose written files the farm could not list gets a line of its own.
// Each such line's way forward is tests that write outside the tree, or those files made in the worktree.
// Bound: a farm run's write to a git-ignored path neither comes back nor is named.
// That covers a tracked file that an ignore pattern matches.
// A run on this machine leaves such a write in the worktree.
// The tier must not set `gate.tiers.<tier>.memory_mb`, and a `shared_build` run of the build alone stays local.
// The hub's `gate.scoper` names the language of its farm runs through its row of the language table:
// Go, .NET, Python, TypeScript or Rust.
// A tier with `gate.tiers.<tier>.farm: false` stays on this machine unless the call's own `--host` names the farm,
// or the call runs the `gateslot.UpkeepGateKey` key with no `--host`.
// A run on a temp checkout stays local too, as does a call in a plain git worktree of the hub's repository.
// So red-first runs never go: the Go form's overlay file and the C# form's checkout are on this machine alone.
// Such a run waits on whichever slots `gateslot.ChooseMachine` expects to finish it first.
// Those are this machine's and each connected peer's.
// The peers weigh in `gate.farm.peers` order, which breaks a tie inside the move margin.
// `beam.gate_host`, read up the board's project chain from the call's worktree, or the call's `--host`, narrows that.
// auto weighs every candidate, and local never asks the farm nor starts its listener.
// farm waits on the connected peers alone.
// With none connected or expected, it fails, naming each peer's cause and the way forward.
// Its farm attempt that ran nothing, or that the farm failed, is placed on a connected peer again, never here.
// A call whose first runs need no peer waits for a peer before them, and fails before it queues for a slot.
// It does so when a later run needs a peer and none can take it.
// A `gateslot.ReleaseGateKey` call runs here instead while every listed peer lacks only a release of the installed lym.
// Its pass lets the deploy install and sign a newer lym, whose release the listeners it restarts carry to the peers.
// A call of any other key waits for that release instead while a production deploy installs and signs on this machine.
// It waits up to `farmcore.ReleaseWait` from when the peer's cause was set.
// Past that bound it fails, naming the deploy stuck short of signing.
// With no deploy installing and signing, the lack has only the redial grace, and the failure says so.
// farm-first sends a tier run, tier0 included, to the first peer with free slots for it, with no weighing.
// Its queue report then shows those slots free, no hold and no request queued ahead of the run.
// Otherwise farm-first weighs the candidates as auto does.
// A run it keeps here records as its cause that no peer had free slots, with the figures it compared.
// A farm-first run waiting here moves to a peer at the first weighing that finds such free slots.
// A farm-first run also waits for a peer expected to take it, as a farm call does.
// Its waits for peers add up to at most `farmcore.FarmFirstWait`, and time queued for slots does not count.
// So a listener's restart after a replaced lym binary, or a farm's update to a deployed build, sends no run here.
// The run starts the listener again once a drain has ended.
// One whose lease a draining listener withdrew is placed once more, and so waits for the new listener.
// A peer that cannot take a run, its request failing, leaves the run to the next connected peer before this machine.
// A call of the `gateslot.UpkeepGateKey` key with no `--host` places as farm does, whatever `beam.gate_host` says,
// so the upkeep checks leave this machine to the hub's working runs.
// A tier run of such a call still runs here while no farm is up, or when a bar or a failed farm attempt keeps it here.
//
// A call of the `gateslot.FinalizeGateKey` key with no `--host` never falls back to this machine.
// That holds while `beam.gate_host` is not local, and such a call places its tier runs as farm does.
// A farm attempt of it that ran nothing is placed on another connected peer, and fails with none left.
// So is one that ended with no verdict or a failure the farm caused.
// A budget re-run that cannot run on the farm leaves the budget unconfirmed.
// Some work of such a call still runs here.
// That is a run a bar keeps here, on a hub with the farm off or no peer too, and a run that cannot be sent to any farm.
// So are the skipped tests of a passing farm run, and the tests the farm is expected to skip.
//
// A hub whose language row this machine keeps off itself, as `lym peer keep-off` records, weighs its peers alone.
// Such a run waits for a connected peer, and for one the listener expects within its first-dial or redial grace.
// A listener that drains, or is not yet running, counts as such a peer.
// The run starts the listener again once the drain has ended.
// A peer whose refusal cause has stood longer than `farmlisten.RedialGrace` counts as unable to take it.
// An update's or a deploy's cause has `farmcore.ReleaseWait` instead.
// So has a lack of only the release of this machine's own lym while a deploy here installs and signs.
// In a release gate call the former has `farmcore.FarmFirstWait`, and the latter the redial grace.
// So a short stop of serving holds the run and fails none.
// A request that fails while its peer is expected to dial marks no peer failed.
// Nor does one that fails once the peer holds a newer connection or reports a refusal.
// With no peer left it fails, naming each peer's cause and the way forward.
// That is a wait until a listed peer takes runs, or the operator's step on a peer or `lym peer keep-off --remove` here.
// Once a peer has granted its lease, no step of the run takes local slots.
// A farm attempt that ran nothing, or that ended with no verdict, is placed on another connected peer.
// A budget re-run that cannot run on the farm leaves the budget unconfirmed.
// Two cases still run here, since their work cannot leave this machine.
// One is a run that cannot be sent to any farm.
// Its worktree toolchain or dependencies cannot be sent, or its request is over the frame cap.
// The other is the tests of a passing farm run that skipped for a program or host capability the farm lacks.
// The tests the farm is expected to skip run here too.
// A tier a bar keeps here, `beam.gate_host: local`, and a hub with the farm off or no peer still run here.
// A setting that does not read prints its cause, and the call weighs the two machines as auto does.
// It reads this machine's run records once, and weighs the two machines before it waits and once a second while it waits.
// Each weighing reads the pool's holders and queue tickets and the farm's last queue report from the listener's state.
// When the other machine's expected finish gets a tenth ahead, the wait moves there:
// it cancels the request it leaves, prints one line naming both finishes, and keeps a grant that arrived meanwhile.
// A run that holds its slots never moves.
// A farm request carries the run time expected on the farm, which the farm's queue report shows other callers.
// A run the machine choice keeps here prints the figures it compared, or that the farm went down while it waited.
// A barred run prints why only under `--host farm`, a farm `beam.gate_host`, or an upkeep or finalize call.
// The last two count only with no `--host`.
// Each placement is traced and recorded.
// A farm the listener lost less than `farmlisten.RedialGrace` ago is expected to dial again, so it is not yet down.
// A connected farm may take no run of this hub for another build or a cause of its own, such as an update it takes.
// It then reads as a refusal dated from when that cause was set.
// So however old the connection is, a run that waits for peers waits out a young cause.
// Such a run is a farm-first run or one with no local candidate.
// A cause is young up to `farmlisten.RedialGrace`, and an update's or a deploy's up to `farmcore.FarmFirstWait`.
// To a run with no local candidate an update's or a deploy's is young up to `farmcore.ReleaseWait`.
// So is a lack of only the release of this machine's own lym while a deploy here installs and signs.
// Neither longer bound holds for a release gate call.
// A call that expects the farm also expects a dial in two more cases.
// A `--host` of farm expects it, and so does a `beam.gate_host` of farm or farm-first.
// An upkeep or finalize key expects it too.
// One is a listener that started less than `farmlisten.FirstDialGrace` ago and has held no farm since:
// a farm server whose earlier listener ended, as a replaced lym binary ends it, dials the new one within its backoff.
// The other is a start of the farm's server over SSH that a gate call began less than a minute ago.
// A call that does not expect the farm finds no farm in both cases, and its tier runs here at once.
// So does an upkeep call with no `--host`, which asks for the farm yet leaves this machine a candidate.
// A run with no local candidate, or a farm-first run, that finds a dial expected before it waits prints one line.
// So does one whose farm request fails while a dial is expected.
// It then reads the farm once a second until the farm is up or no dial is expected any more.
// Only then does it weigh the machines.
// A farm request that fails once the farm holds a newer connection than the request was made on is made again as well.
// While the farm is so, a run waiting on it keeps its weighing and one waiting on this machine stays here.
// A farm-first run waiting on a peer whose listener drains keeps that wait too.
// A run sent to the farm carries the environment the call builds for its tier.
// Each variable the gate sets goes by name, whatever the session holds, and the last entry of a name wins:
// the env module's, the tier's, the build-server switches, the run marker and the rewritten `GOFLAGS`.
// Any other entry goes only when the session does not hold it unchanged.
// The tier runs on the farm with the farm's parallel.
// It is the tier's `gate.farm.tier_parallel` entry for the farm's machine, else the farm's own thread count.
// That count renders the tier's `{parallel}` for the commands and the prebuild alike.
// It also replaces a `GOMAXPROCS` the tier's env sets, and a tier that sets none keeps Go's default on the farm.
// A farm that names no thread count runs the tier with this machine's settings, and a rerun here always does.
// A farm request names the dependencies of the hub's language that the worktree names:
// Go's module versions of the go.sum of each module of the worktree, .NET's NuGet packages of its lock and assets files,
// or the registry packages of a Python hub's uv.lock that an install reaches.
// This machine fetches a Python package's wheels and checks them against the lock's SHA-256.
// It keeps them in the uv-lock kind's directory of the hub's fetch root, `fetched` in the farm directory.
// Before it fetches it removes the fetch root's old place, `wheels` there, whose wheels it so fetches again once.
// A TypeScript hub's request names the registry tarballs of its package-lock.json that an install on the farm takes.
// This machine fetches a tarball the farm lacks into the npm-lock kind's directory of the fetch root.
// It checks the tarball against the lock's SHA-512.
// A Rust hub's request names the crates.io crates of its Cargo.lock.
// This machine fetches a crate the farm lacks from crates.io and checks it against the lock's SHA-256.
// It unpacks the crate in the cargo-lock kind's directory of the fetch root.
// It also names those the worktree names in each other language of `gate.farm.toolchains`.
// When this machine cannot read or send such a language's, the run goes without all of that language's, with a warning.
// The grant names those the farm lacks, which the run sends from this machine's dependency cache before the tree.
// For Go it first runs `go mod download` for the modules the cache lacks.
// Gathering them, fetches and toolchain programs included, has a deadline of its own,
// so a registry that stalls never holds the farm's slots; an attempt that passes it runs the tier here.
// A .NET hub's package that the farm needs and the global packages folder lacks refuses the call, naming the package.
// The refusal's way forward is `dotnet restore`.
// For a package that a restore does not fetch, it is removing the `obj` directory that still names the package.
// A .NET project with no lock file and no assets file as new as itself keeps the tier local.
// So does a Python hub's uv.lock that cannot be read, that is of a lock version other than 1,
// or that reaches a package from git or a URL, or one with no wheel that fits the farm.
// So does a TypeScript hub's package-lock.json that cannot be read or is of version 1,
// or that takes an entry with no https registry source or no SHA-512 integrity.
// So does a Rust hub's Cargo.lock that cannot be read or that names a package from git or another registry.
// So does one that names a crates.io package with no checksum.
// A registry that refuses a tarball's fetch as unauthorized or forbidden runs the tier here.
// Its line names the lock entry and the registry's host.
// An attempt whose worktree toolchain the farm neither holds nor is provisioned with runs here before it sends.
// A request whose dependency list passes the farm's frame cap stays local.
// Any other failure to send the run to the farm prints one line naming the cause and runs the tier on local slots.
// A Go module that this machine can neither find nor download is such a failure.
// A farm attempt judges no code when a Go toolchain program, such as the compiler, crashed in it with no failing test.
// Its line names the farm machine, and its record carries `toolchain_crash`.
// It judges none either when a build step of it read a damaged file of the farm's build cache.
// The farm tries to drop the damaged entries before the attempt ends.
// A farm attempt with no verdict keeps its own record and is rerun once on local slots.
// So is one that failed on a shortage, a runner crash or slice pressure.
// The rerun of a call that never falls back to this machine goes to a connected peer.
// A rerun is a farm fault when it ends with no farm verdict either, as a slice-pressure stop on the farm,
// or on a farm's shortage with no failed test and no failed build the shortage leaves unexplained.
// It is none when its command failed of its own on the farm and sent back no whole results file:
// a crash signal, a resource shortage and a guard or cap stop are no such failure.
// A run that no peer could take is a farm fault too.
// A call in which no failed run judged the code closes with `gateslot.FarmFaultLine` when one was a farm fault.
// A site reads that line as a call that judged no code, and spawns no fixer for it.
// A passing one in which tests skipped for a program or host capability the farm lacks stands for its other tests.
// The skipped tests alone run on local slots, narrowed to their packages and selected by name, a subtest alone.
// Those the farm machine is expected to skip start beside the farm attempt, once the worktree has been sent.
// A budget re-run on the farm sends the worktree again, which may be while they still run.
// They are the tests it skipped, per package, in its newest passing run of the tier.
// A top-level test that run held back with the gate's own skip comes from the newest such run that did not.
// Such a run's record lists the skipped tests in `farm_skips`, and the held ones in `held_tests`.
// A call with a test filter after `--`, a guard step and a tier whose shared build has not run here start none so.
// A farm attempt that does not pass ends that local run, and a wait for its slots never holds up the farm.
// A skipped test it did not run runs once the farm attempt has passed and released its slots.
// A test both machines ran fails the tier when it failed on either, and counts the runs of one machine alone.
// A line names every test so moved.
// The tier fails when one of them fails, cannot run on this machine or never runs here.
// The tier's record counts the moved tests in its test counts.
// Its `skipped_rerun` holds the tests and test binaries those local runs started, so their cost reads apart.
// It also holds when the first of them started.
// A tier whose counter kind cannot select tests is rerun whole instead.
// So is one whose command takes no targets or no `{args}`.
// On a machine that keeps the run's row off, that whole rerun goes to a connected peer,
// and the tier fails when tests skip there too.
// The pass of an upkeep call with no `--host` that holds such skips stands on the farm, the skips named.
// A call whose farm attempts skipped tests so closes with a line of its own counting them.
// The line also counts those that did not run on this machine either, which the call's verdict does not cover.
// It fails when a test skipped for a program the farm run had on PATH:
// the program of the hub's language, or of another language whose toolchain the farm's run result names the run got.
// A language `gate.farm.toolchains` names counts only when the listener gave the run its toolchain.
// A test skips so when its skip reason, such as a lookup error it prints, says the program is not on PATH.
// A host capability is missing when the reason names Landlock or the user bus.
// It is missing too when the reason says the host has no systemd user manager to cap a scope's memory.
// So it is when the reason says the host has no uv-managed CPython, or that a host name does not resolve there.
// So it is when the reason says the host refuses an unprivileged PID namespace.
// So it is when the reason says the user manager does not hand the cpu controller to a scope.
// So it is when the reason says the host lists no memory.events or no cgroup v2 path for a process.
// So it is when the reason says the kernel does not list a process's children in /proc,
// or that the host keeps no dpkg status.
// So it is when the reason says the host's git is below a version a test needs or cannot create a reftable repository.
// So it is when the reason says npm's local cache lacks what a test installs, or that cargo-nextest is not installed.
// So it is when the reason says the test was skipped inside a farm run.
// That rerun is the tier's one rerun in the call.
package gatecli
