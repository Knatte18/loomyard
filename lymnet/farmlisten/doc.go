// doc.go carries the package-level doc comment for farmlisten.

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
// # Channels
//
// A link to a held farm carries the channels of Options.Channels, each a consumer with a name and frame types of its own.
// A frame the listener does not read itself goes to the channel that claims its type, and is dropped when none does.
// Once a farm of this protocol version is held and is sent no update, every channel is opened with the farm's Hello.
// A channel sends over the link's connection, and reports through it whether the peer's farm is ready or why it is down.
//
// # Provisioning
//
// Options.Toolchain names this machine's toolchain of the hub's language.
// Options.ExtraToolchains names those of the other languages the hub's runs need on PATH.
// The listener sends no farm a provision itself: a channel does.
// The farm's answer to its provision goes to the state record.
// A farm that failed to provision is held but given no lease, and its failure is the record's down reason.
// Each run the listener relays asks for that toolchain, and for those extra toolchains.
// A run whose request names another version of it is refused, unless the farm's Hello reports holding that version.
// Its call then runs the tier on its own machine.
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
// HeldRelease reads it and SendRelease pushes it, so another sender of releases shares the listener's.
// The listener pushes it, the plugin tar and then lym, when every check here passes.
// The lym is production-stamped.
// The release's serial is above those the farm runs and holds pending.
// The farm has not refused the release, and the farm pins no other key.
// A farm that already runs the release's lym is sent the release without it.
// A release the farm refused, and a farm that pins another key, keep the farm from taking runs, with the way forward.
// A farm of another build that is pushed nothing has a build down cause naming which side lacks a verified release.
// The record marks that farm as awaiting this machine's own release while its production lym is no release it holds.
// That holds on a machine that signs releases, whose next deploy signs the release the farm lacks.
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
// One farm has at most its latest offer and one fetch of its running release waiting, and a farm that is lost has none.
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
// # Deploy
//
// Options.Deploys names the peers whose farm machines take this machine's release over SSH.
// It reaches the farm user's login there, which runs no lym.
// To such a peer the release goes that way instead of over the link, once a release is kept to swap back to.
// While none is kept, a listener whose release is newer than the one the peer's farm runs first fetches the farm's.
// That release must verify against the trusted key and its parts match its manifest, and the listener then keeps it.
// It closes the farm's connection either way, so the farm's next Hello deploys or, when nothing was kept, pushes.
// After a failed fetch, as from a farm of a build that sends no signed manifest, the listener pushes over the link.
// A deploy installs the release, starts the farm server and checks that the server connects and reports the release.
// Deploy.CheckBound bounds the start, which is tried again when it fails, and then the wait for the report.
// A server that does not fails the check: the release is recorded as failed.
// The kept release is then installed and started.
// Deploy.Report then gets one line naming the failure and the swap back, and Options.RecordEvent the failure.
// No release up to the failed one is pushed to that peer again, and the farm's build down cause names it.
// The kept release is the one the peer's farm last reported running while this machine held it, or fetched from it.
// Every hub on the machine shares the peer's deploy directory and its lock, so deploys there run one at a time.
// A deploy is pending from before its install, and the next listener takes up one left pending.
// Its failed check records no failed release while the install is not confirmed.
// An install that fails has the server started, and the kept release swapped back to when no server then connects.
// The farm's next connection deploys again.
// A login that does not serve the install sends this listener's later releases to that peer over the link.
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
// The relay carries the run's results and written chunks with the output, in the order they came.
// A client that takes no chunks of a kind drops them.
// A lease request carries the dependencies a run needs.
// The run's data opens with those the grant names as missing, one stream per language.
// A farm that speaks another protocol version is held but given no lease.
// The output and the chunks a client has not yet taken are buffered per run, each under its own bound.
// The chunks' bound holds a whole results file and the written files, which a finished run sends at once.
// A run whose buffer passes its bound is cancelled, so one stalled client never stalls the connection.
// A lost connection ends every run on it with no result.
// A run whose tree was still being sent is refused instead, since the farm had started nothing of it.
// A lease outlives a run that ended with a result.
// The gate call may send a follow-up run under it, which the farm runs on the same slots.
//
// # Gate calls
//
// Gate calls reach the farm only through the listener's unix socket, in the farm directory.
// RequestFarmLease is the socket's client.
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
