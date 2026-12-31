// doc.go carries the package-level doc comment for farmlisten.

// Package farmlisten is the caller side of the gate farm: the listener that holds a hub's farms.
//
// A hub has one listener, held by a lock while it serves.
// It opens no TCP port, and takes farms on the unix socket of Paths.Farms, which only its owner may connect to.
// FarmSocket connects to that socket.
// Options.Listening tells the host once it does, so that the host can have farms connect at once.
// The listener proves and checks the farm token on every connection, and a farm that fails the proof is closed.
// A farm then says Hello and stays connected until the connection ends.
// The listener holds one farm per peer Options.Peers names, each with its own runs, queue, toolchains and loss.
// It holds one farm of any machine when Options.Peers names none.
// A second farm of a peer whose farm is held is closed, as is a farm of a peer that Options.Peers lacks.
// A farm that names no peer counts as the first peer's.
// A farm that lost its connection is dropped once the connection fails, after which its next connection is held.
// A connection fails when the peer sends no frame for tens of seconds, so a farm that load stalls stays held.
// A farm lost less than RedialGrace ago is expected to connect again, and State.Redialing reports so.
// A listener that started less than FirstDialGrace ago and has held no farm since expects its first farm.
// State.AwaitsFirstDial reports so.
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
// Options.Toolchain names this machine's toolchain of the hub's first farm language.
// Options.ExtraToolchains names those of its tiers' other languages and of those its runs need on PATH.
// The listener sends no farm a provision itself: a channel does.
// The farm's answer to its provision goes to the state record.
// A farm that failed to provision is held but given no lease, and its failure is the record's down reason.
// Each run the listener relays asks for the provisioned toolchain of the language its request names.
// A request that names none gets the first one.
// The run gets the others beside it.
// A run whose request names a version of that language that is neither provisioned nor in the farm's Hello is refused.
// So is a run of a language the listener provisions no toolchain of, while it provisions another.
// A toolchain a channel withholds from the farm is asked for beside no run,
// and a run of its language that names that version, or none, is refused.
//
// # Update
//
// A farm is of this build when its Hello's build id is the SHA-256 of this hub's own lym binary,
// as that binary is at each connection.
// It never sends a farm that binary for being another build.
// A farm of another build changes its own binary only by a release, as the next section says.
// A release is pushed in place of a Provision.
// The farm takes it once its active runs end, restarts as its lym and connects again.
// A farm that refuses the release says why, and that cause is the record's down reason.
// A farm of another build that is pushed nothing takes no lease.
// A binary that cannot be read keeps the farm down with the cause, and the farm is sent nothing.
// The down reason of a farm that is down names its cause even when the farm speaks another protocol version.
//
// # Release
//
// A farm is told the key this machine trusts and the serial of the verified release it holds.
// A held release is one signed by the trusted key, whose lym and plugin this machine has installed.
// HeldRelease reads it and SendRelease pushes it.
// The listener pushes it, the plugin tar and then lym, when every check here passes.
// The lym is production-stamped.
// The release's serial is above those the farm runs and holds pending.
// The farm has not refused the release, and the farm's machine trusts no other key.
// A farm that already runs the release's lym is sent the release without it.
// A release the farm refused keeps the farm from taking runs, with the way forward.
// So does a farm whose machine trusts another key.
// A farm of another build that is pushed nothing has a build down cause naming which side lacks a verified release.
// That cause names both builds.
// The record marks that farm as awaiting this machine's own release while its production lym is no release it holds.
// That holds on a machine that signs releases, whose next deploy signs the release the farm lacks.
//
// The state record keeps the SHA-256 of the lym binary the listener runs, from Options.BinarySHA256.
// The connected farm's record holds the release serials its Hello names as running, pending and refused.
// A listener with Options.Release set takes the releases a farm offers, and one without it ignores them.
// A release to install is fetched from the farm while its connection carries on, and then installed.
// A chunk that does not fit, a lost connection or a last chunk that has not arrived within the fetch bound
// abandons the fetch, and the farm's offer at its next connection fetches again.
// An offer made while another is being taken waits for it, so a peer that stalls never costs another peer's offer.
// One farm has at most its latest offer waiting, and a farm that is lost has none.
//
// A farm's release down cause keeps the farm from taking runs, ahead of the cause the farm itself gave.
// A dev build that trusts another machine's releases sets it.
// A release this machine refused sets it too, and a failed probe of a release's lym refuses that release.
// A refusal is recorded as a hub event through Options.RecordEvent.
// The cause follows the machine's release records at each connection, and each offer's verdict renews it.
//
// The listener does not end while an install is under way, whether it drains or its context ends.
// A fetch never holds it up.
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
// A lost connection ends every run still going on it with no result.
// A run the farm had already ended keeps its result, which reaches the client after the whole output.
// A run whose tree was still being sent is refused instead, since the farm had started nothing of it.
// A lease outlives a run that ended with a result.
// The gate call may send a follow-up run under it, which the farm runs on the same slots.
//
// # Gate calls
//
// Gate calls reach the farm only through a unix socket of their own, in the farm directory.
// RequestFarmLease is the socket's client.
// The socket carries JSON messages, one lease per connection and its runs one after another.
// A lease request names the peer whose farm it asks for, and the request the farm gets names none.
// A call whose protocol version differs is refused, as is one with no farm that can take it.
// A connection whose first message is neither a lease request nor a hold is closed with no answer.
// So is one whose message after its grant is no run request.
// Where the kernel hands out an SO_PEERPIDFD for the connecting process,
// a lease request of a process that has exited is refused.
// So is one of a caller that cannot be read.
// A call's worktree goes unchecked, since a process of the user can already do what a lease does.
// The listener relays a run's commands as the call sent them, checking only the toolchain they name.
// Rendering them in the listener would bound nothing:
// the call's own tree's tests run any code on the farm, and the farm's sandbox is what bounds that code.
// A call that closes its connection cancels its lease or run.
// A gate call socket that cannot be listened on leaves the listener holding its farms with no such socket.
// An accept that fails on it is tried again after a growing pause, until the listener ends.
//
// # Drain
//
// A listener told to drain refuses new leases and ends once no run is active and no release install is under way.
// It notices that it is to drain within eight seconds, and sooner once a drain file changes.
// `Options.DrainWait` replaces those eight seconds.
// `TestWait` reads a replacement from the environment value `TestWaitEnv` names.
// A positive replacement below one second counts as one second.
// A lease not yet granted, a grant with no run under way and a run whose tree has not ended are refused at once.
// So is a follow-up run asked for once the drain began.
// None of them loses a started run, since the farm starts nothing before the tree ends.
// A run whose tree has ended goes on until the farm or its call ends it.
//
// # Hold
//
// HoldRuns holds the listener's runs over a connection of its gate call socket.
// While a hold is open the listener refuses a new lease and a further run under a held lease, naming the restart or stop.
// A run already asked for goes on, and the hold answers once none is active.
// The hold ends with its connection.
// A listener that takes no hold closes the connection.
// Where a hold gets no first answer within the caller's bound, HoldRuns waits on the record's count of active runs.
//
// # State record
//
// The listener keeps a state record of its pid, a digest of its token and when it started.
// The record also says why the listener could not take farms, and holds the connected farm and its last queue report.
// A refusal the farm's queue report names is kept with the time it was first reported,
// and it is the record's down reason while the farm stays connected.
// The connected farm carries the build id, protocol version, slot count and thread count its Hello names.
// Its fields of one farm are those of the first peer, and State.Others holds them for each further peer.
// State.For returns the record of one peer, and State.HeldFarms every connected farm.
// It names the first peer, and the last farm closed for being the farm of none of the listener's peers.
// A farm that names no peer, as one of an earlier build does, is held all the same.
// It names the last farm refused while another was held,
// and the last farm lost with the time it was lost, until a farm is held again.
// It counts the gate calls that use each peer's farm and the runs being relayed.
// It says why there is no socket and why the listener drains.
// It holds the toolchains the listener provisions, and those the connected farm's Hello reports holding.
// The record stays after the listener ends, so only the held lock says that one runs.
// The record, the lock and the log sit in the farm directory of the hub's never-tracked directory,
// and the record is readable by its owner alone.
package farmlisten
