// doc.go carries the package-level doc comment for lymnet/peerservice.

// Package peerservice is the network side of the peer service.
// It finds a machine's peers on the tailnet, learns them and carries the link between them.
// It also finds joined machines on the local network, which link once the operator joins them by name.
// It asks its host for the hubs this machine serves through the HubFacts interface, and imports no lym package.
// It carries its host's mail between the orchs of two machines through the MachineMail interface.
//
// # Discovery
//
// A machine that has not joined runs no discovery: Run returns ErrNotJoined there.
// Discovery reads `tailscale status --json`.
// It listens on its port on this machine's tailnet addresses and on no other address.
// It dials that port on each online, untagged peer of the same tailnet user.
// It answers a connection only from an address the status lists for such a peer.
// It closes any other before a byte moves.
// A tagged machine, a machine with no tailnet address and a machine with no tailscale run no discovery.
// A WSL distribution with no tailscale of its own reads its Windows host's status, and sets HiddenSource.
// It listens on the address the Windows host's port proxy reaches and dials its peers as any machine does.
// It answers every connection there, since the proxy hands it each one from the host's address.
// Such a connection never vouches for its caller.
// A proven key the record holds is served, and a blocked key is told of its block.
// Any other caller is told that it is unlearned, and nothing but the key made for its name is recorded of it.
// While the feed of the status is stale no discovery round dials its peers, no link ends and every entry stays.
// FeedWayForward words how to get the feed, and the host's part on the local network, back.
// Kick has each online peer of the current status dialled at once.
// A change of the peer record calls for a Kick.
//
// # Asking
//
// AskRound dials every peer of one status read at once, within ten seconds, and asks each who it is.
// The answer holds its name, its key for the asker and the release key it trusts.
// The answering side records nothing but the key it made for the asker's name, and no link opens.
// It answers under the admission of any connection.
//
// # Exchange
//
// Two services that meet speak over one connection, in frames bounded in size and time.
// Each side names its machine and proves its key for the other,
// and every later frame is encrypted and authenticated, so a process that relays it can neither read nor change it.
// A side refuses a peer that names this machine's own name.
// Each side takes the proven machine into its peer record under the record's rules of blocks, keys, names and nodes,
// and admits or refuses the other.
// Only a proven blocked key is told of its block, and every other refusal is one fixed word.
// A side told it is blocked records that, and the next link clears it.
// Once both admit, each records what the other says of itself under the machine name and key it proved:
// its mode, destination, hubs and role halves.
//
// # Link
//
// Each side of a link says which releases it runs, refused and installs.
// Each records the meeting, which ReadMeetings reads, with a cause when no link stands.
// Run records every meeting as not linked at its start, since a killed service leaves its links recorded as open.
// The connection stays open as a link, at most one per peer name.
// A link and a release push go to whoever proves a linked peer's key.
// Of two connections of one kind both sides keep the one dialled by the machine whose name sorts first,
// and a service dials no peer it holds a link of its own to.
// At each recheck and each Kick a side ends the link when its machine left.
// It also ends the link when its record no longer holds the peer under the link's key.
// It tells a peer it blocked of the block first.
// At each read of the tailnet status it also ends every link to an address the status no longer admits,
// and every link when this machine runs no discovery.
// A hub or package added later reaches the other side over the open link.
//
// A side pushes the verified release it holds when the peer installs releases of the key the side trusts,
// and the release's serial is above those the peer runs and refused.
// It sends a serial once on a link.
// A side whose install broke off says it runs no release, so the next link brings it that release again.
// A received release installs only once it is verified against the trusted key, newer and probed.
//
// # Another build
//
// A Discovery with a Build watches for the installed lym to differ from it, at each recheck and each Kick.
// Once the two differ, whatever replaced the file, Run takes no new farm connection and has HoldFarmRuns stop new grants.
// It has Hub.HoldRuns stop the new runs of each of its own hubs too.
// It waits until no run is active: neither one its own hubs sent nor one the farm server holds.
// It ends a hub's farm connections once that hub has none.
// It then ends every link and returns ErrInstalled, on which its host starts the installed lym.
//
// # Farm connections
//
// The runs of a hub travel over a farm connection between the hub's farm listener and a peer's farm server.
// The two peer services carry it over a connection of its own, beside the link.
// Such a connection opens with the key proof of a link, and then names the hub instead of admitting a link.
// It is encrypted as a link is, and neither service reads the bytes it carries.
// Each service reaches its own end through a FarmEnd.
// That is Hub.Listener on the hub's machine and Discovery.FarmServer on the other.
//
// The hub's machine keeps one farm connection per hub and peer while a link to the peer stands.
// The hub must name the peer, hold a token and have a listener that answers, and the peer must farm for this machine.
// It first hands the peer the hub's pairing over the link, which carries the hub's token.
// The receiving side names the pairing's peer itself, by the key the link proved, and holds the pairing in memory alone.
// It holds a bounded count per peer, and drops them all when the link to the peer ends.
// Over the tailnet the hub's machine then dials the peer's discovery port.
// Over SSH the side that holds the login opens a session through DialSSH, for the runs of either machine.
// The hub's machine asks the peer over the link to open it when it holds no login itself.
//
// A connection that does not open or does not last is tried again after a growing wait with a ceiling.
// SignalFarmListener, which any process of the user may call, ends that wait and has the hubs read anew.
// A farm connection ends when the record no longer holds its peer under the key it proved.
// One over the tailnet also ends when the status no longer admits its address.
// A service that ends cuts the connections it carries, and the runs still going on them end with no result.
//
// # Mail
//
// A Discovery with Mail carries its host's letters between the orchs of two machines over each link.
// Each side says over the link whether it takes mail.
// A side sends letters only to a peer that does, since a side that does not ends the link at the first one.
// A link looks for its host's letters on a timer that backs off while it is idle.
// SignalMail, which any process of the user may call, has every open link look at once.
// A service that cannot watch for signals warns of it at its start and goes on with its timers alone.
// No letter falls between the parts of a release.
// A letter is sent again while it stays unanswered.
// The receiving side hands each letter to its host.
// It says with each answer whether its record trusts the orch of the machine that proved the link's key.
// A link alone never earns that trust.
// It answers with the host's refusal, or with none when the host took it.
// A host that gives no answer has no answer sent, so the sender sends the letter again.
// The sending side settles each answered letter with its host, and forgets a letter its host settled by another route.
// A peer that sends letters and answers past a burst and a rate per second ends the link.
// The meeting of a link records whether it carries mail.
// So another route of the host can leave those letters to the link.
//
// # Over SSH
//
// Two machines also link over the operator's SSH login, with or without a tailnet.
// Run listens on the socket at LinkSocketPath, in the peers directory, which only the operator's user reaches.
// A connection there is served only for a proven key that an entry admitted over SSH holds.
// Run opens a session through DialSSH to each entry with an SSH destination and no link.
// Its login takes this machine's key for that peer and the host key the operator confirmed, and asks for nothing.
// Nothing is learned over SSH: both sides link only the entry the record already holds.
// A connection over the tailnet to the same machine replaces the one over SSH,
// and a tailnet status that admits no address ends no SSH link.
// A refused login or host key is the meeting's cause.
// A host key refused at an address of a local network is not, for a peer whose host key is recorded:
// another machine may hold that address by then.
//
// # On the local network
//
// A machine with a Local announces itself on its local networks and listens there.
// It does so by multicast on each interface with a private IPv4 address, which the tailnet's lacks.
// An announcement holds a protocol label, the machine's name, its SSH port and the fingerprint of its host key.
// It names no user, hub, role or repository.
// A machine that has not joined neither announces nor listens.
//
// A LocalAsk looks for a machine by name at once, also on a machine that has not joined.
// Its question holds a protocol label alone, and goes to the multicast group and to each known neighbour directly.
// A joined machine answers it at once with its announcement, to the address and port the question came from.
// It answers only a sender on the network of the interface asked, and a bounded number a second.
// A machine whose firewall lets in only answers to what it sent so finds others too.
//
// In a WSL distribution the Local is a HostNetwork, whose Windows host sends and hears the packets for it.
// ExchangeWithHost is the host's half: it stores what the host heard and returns the packet to announce.
// It returns one only for the port of the host that leads to the distribution's SSH server.
// A host that points none has the distribution hear others and announce nothing.
// The host answers questions itself, with the packet it announces, and a distribution asks none.
// Nothing proves an announcement or an answer, so hearing one links nothing and changes no peer record.
// ReadLocalFinding returns the machines heard within the last minutes, and why this one cannot announce or listen.
// ReadHostKey returns the host key such a machine shows, once it matches the announced fingerprint.
//
// A peer whose SSH link names a host key was found so, or joined at an SSH destination that showed an ed25519 key.
// It is dialled at addresses where that host key was announced, and at the recorded one.
// A recorded destination that names a host name and no user is dialled alone.
// Such a name may be an alias of the ssh configuration, whose user, port or jump host an announced address would lose.
// Its login takes the recorded host key alone, so no other machine at such an address is taken for it.
// The address that links is recorded in place of an earlier address of a local network.
// A recorded host name or public address stays, since it also leads there from elsewhere.
// A new announced address of a peer that follows one is tried at once while no direct link is open.
// Where so many machines are heard that the table is full, it waits for the next read.
//
// # Through a relay
//
// A machine whose record has it relay introduces its peers to each other over their links.
// It introduces only peers it is linked with directly, so no connection passes two relays.
// An introduction holds a machine's name, its key toward the machine that reads it, and its role.
// Keys differ per pair of machines, so each end first says over its link which key it uses toward the other.
// The relay passes the keys on once it holds both.
// A connection it opens to the far end can still arrive before the key does;
// the far end then refuses it, and the opener tries again.
// Each list replaces the one before it, and it is empty once the machine relays no more.
//
// Of two introduced machines the one whose name sorts first opens the link.
// The relay opens a connection of its own to the far end and joins it to the opener's, each of the two called a leg.
// A leg opens with the key proof of a link, and then names the machine at the far end.
// The side that holds no login over SSH asks the other over the link to open the leg.
// Over the joined legs the two ends run an exchange of their own, whose keys the relay does not hold.
// So the relay can neither read nor change what passes.
// The relay's word is taken for who the other machine is, and the far end must prove the introduced name and key.
//
// An introduced machine enters the record once a connection has proved its key, with the relay noted in its entry.
// An introduction never replaces a recorded key or name, and a block holds whichever relay introduces the machine.
// A link through a relay carries all another link does, except introductions.
// A tailnet link replaces an SSH link, and either replaces a relayed one.
// A farm connection through the relay then ends once no gate call of its hub uses it, and the next one is direct.
// A leg ends when the record no longer holds the machine at its far end, or no longer has this machine relay.
// When the relay goes away, what it carries ends as any lost connection does, and AwayRelays names it.
package peerservice
