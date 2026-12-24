// doc.go carries the package-level doc comment for lymnet/peerservice.

// Package peerservice is the network side of the peer service.
// It finds a machine's peers on the tailnet, learns them and carries the link between them.
// It also finds joined machines on the local network, which link once the operator joins them by name.
// It asks its host for the hubs this machine serves through the HubFacts interface, and imports no lym package.
// It carries its host's mail between the orchs of two machines through the MachineMail interface.
//
// # Discovery
//
// A machine that has not joined runs none: Run reads the peer record at each round and returns ErrNotJoined there.
// Discovery reads `tailscale status --json` through tailnet.
// It reads again every minute, and every ten seconds after a failed read.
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
// Any other caller is told that it is unlearned, and nothing is recorded of it.
// While the feed of the status is stale it dials no one, ends no link and keeps every entry.
// FeedWayForward words how to get the feed back.
// InWSL tells such a distribution by WSL_DISTRO_NAME, by the WSLInterop file or by a kernel release that names Microsoft,
// and the address it listens on is the first IPv4 address of a non-loopback interface that is up.
// Kick wakes the loop for a pass that dials each online peer of the current status at once.
// The peer service calls Kick at each change of the peer record.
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
// Two services that meet speak farmwire frames over one connection, each frame bounded in size and time.
// The handshake comes first: each side names its machine and proves its key for the other,
// and every later frame is encrypted and authenticated, so a process that relays it can neither read nor change it.
// A side signs with the key of the entry or the block that holds the other's claimed key, else with the key of its name.
// A side refuses a peer that names this machine's own name.
// Each side then takes the proven machine into its peer record.
// The record's rules of blocks, keys, names and nodes apply.
// Each side sends a verdict that admits the other or refuses it;
// the dialling side sends first.
// Only a proven blocked key is told of its block, and every other refusal is one fixed word.
// A side told it is blocked records that, and the next link clears it.
// Once both admit, each sends what it says of itself, which must name the machine of the hello and the proved key.
// Each records the other's: its mode, destination, hubs and role halves.
//
// # Link
//
// After that each side says which releases it runs, refused and installs.
// Each records the meeting, which ReadMeetings reads, with a cause when no link stands.
// The connection stays open as a link, at most one per peer name.
// A link and a release push go to whoever proves a linked peer's key.
// A received release still installs only once lymrelease.Install verified it against the trusted key, newer and probed.
// Of two connections of one kind both sides keep the one dialled by the machine whose name sorts first,
// and a service dials no peer it holds a link of its own to.
// At each recheck and each Kick a side ends the link when its machine left.
// It also ends the link when its record no longer holds the peer under the link's key.
// It tells a peer it blocked of the block first.
// At each read of the tailnet status it also ends every link to an address the status no longer admits,
// and every link when this machine runs no discovery.
// A Kick during a round of dials makes that round run once more.
// Otherwise it sends what it says of itself and a fresh link frame, at most once a second,
// so a hub or package added later reaches the other side.
//
// A side pushes the verified release it holds when the peer installs releases of the key the side trusts,
// and the release's serial is above those the peer runs and refused.
// It sends a serial once on a link.
// The receiver installs it through lymrelease.Install, which verifies it, orders it and probes its lym.
//
// # Another build
//
// A Discovery with a Build compares the installed lym with it at each recheck and each Kick.
// Once the two differ, whatever replaced the file, Run takes no new farm connection and has HoldFarmRuns stop new grants.
// It has Hub.HoldRuns stop the new runs of each of its own hubs too.
// It waits until no run is active: neither one its own hubs sent nor one the farm server holds.
// It ends a hub's farm connections once that hub has none.
// It then ends every link and returns ErrInstalled, and its host starts the installed lym.
//
// # Farm connections
//
// The runs of a hub travel over a farm connection between the hub's farm listener and a peer's farm server.
// The two peer services carry it over a connection of its own, beside the link.
// Such a connection opens with the key proof of a link, and its verdict then names the hub instead of admitting a link.
// Its bytes travel as frames of the encrypted connection, and neither service reads them.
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
// A connection that does not open or does not last is tried again after a wait that doubles to a ceiling.
// A farm connection ends when the record no longer holds its peer under the key it proved.
// One over the tailnet also ends when the status no longer admits its address.
// A service that ends cuts the connections it carries, and the runs on them end with no result.
//
// # Mail
//
// A Discovery with Mail carries its host's letters between the orchs of two machines over each link.
// Each side's link frame says whether it takes mail.
// A side sends letters only to a peer that does, since a side that does not ends the link at the first one.
// A side's writer sends every frame of that side, so no letter falls between the parts of a release.
// A round of mail sends the answers the side owes.
// It then sends a few of the letters its host holds for the peer that are due.
// A letter is due once, and again each minute it stays unanswered.
// A round runs when the link opens and when an answer is owed, at most once a second.
// Otherwise it runs two seconds after a round that sent anything, a wait an idle link doubles up to thirty seconds.
// The receiving side hands each letter to its host.
// It says with each whether its record trusts the orch of the machine that proved the link's key.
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
// At each read Run opens a session to each entry with an SSH destination and no link, through DialSSH.
// Its login takes this machine's key for that peer and the host key the operator confirmed, and asks for nothing.
// Nothing is learned over SSH: both sides link only the entry the record already holds.
// A connection over the tailnet to the same machine replaces the one over SSH,
// and a tailnet status that admits no address ends no SSH link.
// A refused login or host key is the meeting's cause.
// A refused host key of a peer found on the local network is not, since another machine may hold its address by then.
//
// # On the local network
//
// At each read a machine with a Local announces itself on its local networks and listens there.
// Multicast sends and hears the announcements on each interface with a private IPv4 address, which the tailnet's lacks.
// An announcement holds a protocol label, the machine's name, its SSH port and the fingerprint of its host key.
// It names no user, hub, role or repository.
// A machine that has not joined neither announces nor listens, since Run ends there.
// Nothing proves an announcement, so hearing one links nothing and changes no peer record.
// ReadLocalFinding returns the machines heard within the last minutes, and why this one cannot announce or listen.
// ReadHostKey reads the host key such a machine shows and refuses one that differs from the announced fingerprint.
//
// A peer whose SSH link names a host key was found so.
// A round logs in to it at addresses where that host key was announced, those chosen longest ago first,
// and then at the recorded one.
// Its login takes the recorded host key alone, so no other machine at such an address is taken for it.
// The address that links is recorded.
// A new one heard while no direct link is open starts a round at once.
// One heard while the table of heard machines is full waits for the next read.
//
// # Through a relay
//
// A machine whose record has it relay introduces its peers to each other over their links.
// It introduces only peers it is linked with directly, so no connection passes two relays.
// An introduction holds a machine's name, its key toward the machine that reads it, and its role.
// Keys differ per pair of machines, so each end first says over its link which key it uses toward the other.
// Each list replaces the one before it, and it is empty once the machine relays no more.
//
// Of two introduced machines the one whose name sorts first opens the link.
// It has the relay open a connection of its own to the far end, called a leg, and the relay joins the two legs.
// A leg opens with the key proof of a link, and its verdict then names the machine at the far end.
// The side that holds no login over SSH asks the other over the link to open the leg.
// Over the joined legs the two ends run an exchange of their own, whose keys the relay does not hold.
// So the relay can neither read nor change what passes, and a changed byte ends the connection.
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
