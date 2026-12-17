// doc.go carries the package-level doc comment for internal/farmlisten.

// Package farmlisten is the caller side of the gate farm: the listener that farm servers dial.
//
// A hub has one listener, held by a lock while it serves.
// It proves and checks the farm token on every connection, and a peer that fails the proof is closed.
// A farm then says Hello, is sent the caller's candidate addresses and stays connected until the connection ends.
// The listener holds one farm per peer Options.Peers names, each with its own runs, queue, toolchains and loss.
// It holds one farm of any machine when Options.Peers names none.
// A second farm of a peer whose farm is held is closed, as is a farm of a peer that Options.Peers lacks.
// A farm that names no peer counts as the first peer's.
// A farm that lost its connection is dropped once the connection fails, after which its redial is held.
// A connection fails when the peer sends no frame within the silence bound of farmwire.DefaultTiming.
// That bound spans tens of seconds, so a farm that load stalls stays held.
// A farm lost less than RedialGrace ago is expected to dial again, and State.Redialing reports so.
// A listener that started less than FirstDialGrace ago and has held no farm since expects its first dial.
// A farm server whose earlier listener ended dials the new one within its longest wait between dials.
// State.AwaitsFirstDial reports so.
//
// # SSH forward
//
// A machine that takes no inbound connection gives the listener a Forward for each peer reached over SSH.
// A Forward is an SSH session to that peer's farm machine.
// Its reverse forward carries a farm's dial of a port on the farm machine's loopback to the listener.
// The farm machine pins that port for the hub, and the listener asks for it before each session.
// The farm still dials out, to that port, so only the session's own outbound connection leaves this machine.
// The listener starts the sessions once it is bound and ends them when it returns.
// Each session first takes this machine's one claim on the port, which hubs of one origin share.
// It gives the claim back at its end.
// A session prints farmwire.ForwardReadyLine once its forward holds, and holds while its stdin stays open.
// A session that ends is followed by the next after a wait.
// The wait starts at a second and doubles to farmwire.RedialBackoffCeiling while no session's forward holds.
// A farm server's dial loop waits the same way.
// A failed ask or claim counts as a session whose forward held none.
// After a capped count of sessions in a row whose forward never held, the forward is marked given up.
// Its sessions go on.
// A session whose forward holds clears the mark.
// The listener drains for given-up forwards only while it holds no farm and every forward of its peers is given up.
// It does not drain while a link is redialing or awaiting its first dial.
// So one unreachable peer never cuts another's runs, and a peer that dials in by itself keeps the listener.
// A farm is told the loopback port of its own link's forward once that port is known.
// Until then it is told the addresses of Options.Candidates.
// The state record shows each forward's port, whether it holds and why its last session ended, with the way forward,
// and that cause is the link's down reason while no farm is held.
//
// # Provisioning
//
// Once a farm is held, the listener sends it a Provision.
// The Provision names this machine's toolchain of the hub's language and the hub's packages.
// CallerToolchain reads that toolchain.
// Go's comes from `go env GOVERSION GOROOT`.
// Every go run of the hub side sets `GOTOOLCHAIN=local`, so a go.mod's `go` or `toolchain` line starts no other release,
// and the toolchain read names the go on PATH.
// .NET's comes from `dotnet --version` and the directory `dotnet --list-sdks` names for that SDK.
// It resolves in a directory the caller names, so a worktree's global.json decides the SDK it reports.
// Python's is a uv-managed CPython install, below the directory `uv python dir` prints.
// It is the install the interpreter `uv python find` prints resolves into.
// Its version is the interpreter's, `+uv` and uv's, so a change of either provisions again.
// An interpreter outside that directory, such as a system Python, is no toolchain a farm can be sent.
// A node-dist toolchain is the official Node.js distribution two levels above the node program on PATH, resolved.
// Its version is what `node --version` prints.
// A root of /usr or /usr/local, a root not laid out as the official tarball, or a version manager's shim is none.
// A rustup toolchain is the sysroot `rustc --print sysroot` prints in the directory, resolved.
// Its version is rustc's release, a pre-release's commit date after it, `+nextest` and cargo-nextest's version.
// A sysroot of /usr or /usr/local, or one that lacks bin/rustc, bin/cargo or lib/rustlib, is none.
// UnreadToolchainCause names a failed read and the way forward of the toolchain's kind:
// go or dotnet on PATH, an official Node tarball, nvm or fnm, rustup and cargo-nextest,
// or a worktree's .venv made by the hub's build step, whose command it names.
// When the farm's Hello lacks that toolchain, this machine's distribution of it follows as a tar stream.
// A .NET distribution travels with that one SDK of its sdk directory's SDKs.
// A CPython install travels with the uv on this machine's PATH in its bin directory.
// A Node distribution travels with bin/node and npm's package alone.
// Its bin/npm and bin/npx travel as scripts that run npm's own files with that node.
// A rustup toolchain travels without share and lib/rustlib/src, with the cargo-nextest on this machine's PATH in its bin.
// Every symbolic link in it is resolved, so a link's target content travels under the link's name.
// The farm's answer goes to the state record.
// A farm that failed to provision is held but given no lease, and its failure is the record's down reason.
// The Provision also names this machine's toolchains of the other languages the hub's runs need on PATH,
// and the distribution of each one the Hello lacks follows in turn.
// Each run the listener relays asks for that toolchain, and for those extra toolchains.
// A run whose request names another version of it is refused, unless the farm's Hello reports holding that version.
// Its call then runs the tier on its own machine.
// State.ToolchainCause tells a call that before it sends anything.
//
// # Update
//
// At each connection the listener reads the SHA-256 of this hub's own lym binary.
// It compares that hash with the Hello's build id.
// It never sends a farm that binary for being another build.
// A farm that takes no releases, of another build, is sent the lym of the verified release this machine holds.
// That lym is sent in place of a Provision, and only when the farm does not already run it.
// Such a farm takes the binary once its active runs end, restarts as it and connects again.
// A farm that refuses the update says why, and that cause is the record's down reason.
// With no such release, or from a dev build, the farm is sent nothing, and its build down cause names both builds.
// A farm of another build that is sent nothing takes no lease, so the gate call runs on its own machine.
// A binary that cannot be read keeps the farm down with the cause, and the farm is sent nothing.
// The down reason of a farm that is down names its cause even when the farm speaks another protocol version.
//
// # Release
//
// A farm that takes releases is told the key this machine trusts and the serial of the verified release it holds.
// A held release is one signed by the trusted key, whose lym and plugin this machine has installed.
// The listener pushes it, the plugin tar and then lym, when every check here passes.
// The lym is production-stamped.
// The release's serial is above those the farm runs and holds pending.
// The farm has not refused the release, and the farm pins no other key.
// A farm that already runs the release's lym is sent the release without it.
// A release the farm refused, and a farm that pins another key, keep the farm from taking runs, with the way forward.
// A farm of another build that is pushed nothing has a build down cause naming which side lacks a verified release.
// A mark in the farm directory asks for a repin of the first peer's farm:
// the listener sends it to that farm until a Hello names the key as pinned.
// An asked repin of a farm whose Hello named that key or no key is sent once, and removes the mark.
//
// The state record keeps the SHA-256 of the lym binary the listener runs, from Options.BinarySHA256.
// The connected farm's record holds the release serials its Hello names as running, pending and refused.
// A listener with Options.Release set takes the releases a farm offers, and one without it ignores them.
// lymrelease.Decide says what an offered release is to this machine.
// For one to install, the listener asks for its parts and spools their chunks into temporary files, one per part.
// The connection keeps being read meanwhile.
// A chunk that does not fit or a lost connection abandons the fetch and removes the spool.
// So does a last chunk that has not arrived within the fetch bound.
// The farm's offer at its next connection fetches again.
// lymrelease.Install then installs the parts, under a context that the listener's end does not cancel.
// An offer made while another is being taken waits for it, so a peer that stalls never costs another peer's offer.
// One farm has at most its latest offer waiting, and a farm that is lost has none.
//
// A farm's release down cause keeps the farm from taking runs, ahead of the cause the farm itself gave.
// A dev build that trusts another machine's releases sets it.
// A release this machine refused sets it too, and a failed probe of a release's lym refuses that release.
// A refusal is recorded as a hub event through Options.RecordEvent.
// The cause is made anew for each connection from the machine's release records, and each offer's verdict renews it.
//
// The listener does not end while an install is under way, whether it drains or its context ends.
// A fetch never holds it up.
//
// # Bootstrap request
//
// The listener's address also answers the bootstrap request.
// A start script of an earlier build fetches the server through it.
// A connection whose opening bytes are the request's is answered with the kept binary of the digest it names,
// and any other connection goes on to the handshake.
// The listener so reads a peer's opening bytes before it sends its own challenge;
// a farm sends its challenge without waiting for the listener's, as the handshake has each end do.
// The request carries no token, so the listener serves only the binaries a pairing of the hub named.
// They are kept in the hub's farm directory under their SHA-256.
// The listener answers nothing for another digest.
// That script checks the binary's digest before it runs it.
//
// # Runs
//
// A run is leased from the held farm, sent to it with its tree, and its output relayed back to the gate client.
// The relay carries the run's results chunks with the output, in the order they came.
// A client that takes no results chunks drops them.
// WorktreeDependencies reads the dependencies a worktree names, which a lease request carries.
// A Go worktree names the module versions of the go.sum of each module of the worktree.
// A .NET worktree names the NuGet packages of its projects' packages.lock.json files.
// It also names those of the project.assets.json files a restore wrote into their obj directories.
// A targeting pack an assets file names for download is among them.
// So is the lowest version each package dependency of an assets file admits, if no lock file is beside its project.
// A restore with no lock file reads that version while it resolves, even when a higher one wins.
// A .NET project with no lock file beside it and no assets file as new as itself makes the read fail.
// The packages it needs are unknown.
// A Python worktree names the registry packages of its uv.lock, of version 1, that an install on the farm reaches.
// The install starts from the lock's projects and follows each dependency edge whose marker holds on the farm.
// It follows every extra's and development group's edges of a lock's own project.
// Of any other package it follows the edges of the extras a followed edge asks for.
// A package's wheels travel under a marker per CPython.
// A farm that holds a package for one CPython is sent it again for another.
// A marker is judged for Linux, this machine's architecture and the worktree toolchain's CPython.
// A reached package from git or a URL makes the read fail, as does one with no wheel whose tags fit the farm.
// A TypeScript worktree names the registry tarballs of its package-lock.json, of lockfileVersion 2 or 3.
// Those are the entries of its packages map installed below a node_modules directory, at any depth.
// The root, the workspace packages, the links and the bundled packages are no such tarball.
// Nor is an entry whose os, cpu or libc excludes the farm: Linux with glibc, on this machine's architecture.
// An npm dependency's version carries its tarball's SHA-512, by which the farm's npm cache keeps it.
// An entry with no https source, such as one from git or a file, makes the read fail.
// So does an entry with no SHA-512 integrity.
// A Rust worktree names the crates.io crates of its Cargo.lock, whose source is crates.io's git or sparse index.
// A package with no source, a workspace member or a path dependency, is none.
// A package from git or another registry, or a crates.io package with no SHA-256 checksum, makes the read fail.
// LocalCause names why, and the call keeps the run on its own machine.
// DependencySource writes the files of the dependencies a grant names as missing, from this machine's dependency cache.
// They form the stream that opens the run's data, one stream per language.
// For Go it runs `go mod download` first for those the module cache lacks.
// It fails for a module that download does not fetch.
// For .NET it reads the global packages folder `dotnet nuget locals global-packages --list` names,
// and fails for a package that folder lacks, naming `dotnet restore` as the way forward.
// For Python it fetches each fitting wheel this machine's wheel root lacks from the URL the lock names.
// The wheel root is the uv-lock kind's directory of the fetch root the source names.
// It checks each against the lock's SHA-256, and it writes the package's marker after its wheels.
// For TypeScript it fetches each tarball the npm-lock kind's directory lacks from the URL the lock names.
// It checks each against the lock's SHA-512.
// A registry that refuses the fetch as unauthorized or forbidden fails it with an error naming the entry and the host.
// For Rust it fetches each crate the cargo-lock kind's directory lacks from crates.io's download URL.
// It checks the archive against the lock's SHA-256 and unpacks it there as a cargo directory source keeps a crate.
// The unpacked crate holds a checksum file naming the lock's checksum.
// A package travels whole, the files that mark it whole last, so a farm never fetches one from a feed.
// A farm that speaks another protocol version is held but given no lease.
// The output and results chunks a client has not yet taken are buffered per run, each under its own bound.
// The results chunks' bound holds a whole results file, which a finished run sends at once.
// A run whose buffer passes its bound is cancelled, so one stalled client never stalls the connection.
// A lost connection ends every run on it with no result.
// A run whose tree was still being sent is refused instead, since the farm had started nothing of it.
// A lease outlives a run that ended with a result.
// The gate call may send a follow-up run under it, which the farm runs on the same slots.
//
// # Gate calls
//
// Gate calls reach the farm only through the listener's unix socket, in the farm directory.
// The socket carries farmwire.SocketMessage values as JSON, one lease per connection and its runs one after another.
// A lease request names the peer whose farm it asks for, and the request the farm gets names none.
// A call whose protocol version differs is refused, as is one with no farm that can take it.
// A connection whose first message is of kind farmwire.FrameRepin asks for a repin in place of a lease.
// The listener sends the held farm a repin when the farm directory holds the mark.
// It answers the request with a message of the same kind, whose refusal is empty once the request is taken.
// A tented process is refused it.
// A connection whose first message is neither a lease request nor a repin request is closed with no answer.
// So is one whose message after its grant is no run request.
// A tented session reaches the socket like any other process of the user.
// The listener reads the connecting process with SO_PEERCRED and holds it by its SO_PEERPIDFD.
// Where the kernel hands out that pidfd, a lease request of a process that has exited is refused.
// A process in another network namespace than the listener's is tented, as is one it cannot read.
// A tented call's lease request must name the worktree of the strand whose pane holds the process.
// Options.PeerWorktree places the process by records no tent writes, and a call it places nowhere is refused.
// Any other call's worktree goes unchecked.
// A process of the user outside every tent can already do what a lease does.
// The listener relays a run's commands as the call sent them, checking only the toolchain they name.
// Rendering them in the listener would bound nothing:
// the call's own tree's tests run any code on the farm, and the farm's sandbox is what bounds that code.
// A call that closes its connection cancels its lease or run.
// A socket path past the system's limit leaves the listener holding its farm with no socket.
//
// # Drain
//
// A listener told to drain refuses new leases and ends once no run is active and no release install is under way.
// It reads whether to drain from one second, doubling to eight, and sooner once a drain file changes.
// `Options.DrainWait` replaces the first period and the ceiling alike.
// `TestWait` reads a replacement from the environment value `TestWaitEnv` names.
// `lym gate farm pair`'s wait for a replaced listener's drain takes the same replacement.
// A positive replacement below one second counts as one second,
// and a changed drain file never brings a read within a second of the previous one.
// A lease not yet granted, a grant with no run under way and a run whose tree has not ended are refused at once.
// So is a follow-up run asked for once the drain began.
// None of them loses a started run, since the farm starts nothing before the tree ends.
// A run whose tree has ended goes on until the farm or its call ends it.
//
// # State record
//
// The listener keeps a state record of its pid, its address, a digest of its token and when it started.
// The record also says why the listener could not bind, and holds the connected farm and its last queue report.
// A refusal the farm's queue report names is kept with the time it was first reported,
// and it is the record's down reason while the farm stays connected.
// The connected farm carries the build id, protocol version, slot count and thread count its Hello names.
// Its fields of one farm are those of the first peer, and State.Others holds them for each further peer.
// State.For returns the record of one peer, and State.HeldFarms every connected farm.
// It names the first peer, and the last farm closed for being the farm of none of the listener's peers.
// A farm that names no peer, as one of an earlier build does, is held all the same.
// It names the last farm refused while another was held,
// and the last farm lost with the time it was lost, until a farm is held again.
// It counts the runs being relayed, and says why there is no socket and why the listener drains.
// It holds the toolchains the listener provisions, and those the connected farm's Hello reports holding.
// A listener that keeps an SSH forward records its destination and its port.
// It also records whether the forward holds and why its last session ended.
// The record stays after the listener ends, so only the held lock says that one runs.
// The record, the lock and the log sit in the farm directory of the hub's never-tracked directory,
// and the record is readable by its owner alone.
package farmlisten
