// doc.go carries the package-level doc comment for lymnet/peerservice.

// Package peerservice is the network side of the peer service.
// It finds a machine's peers on the tailnet, exchanges offers with them and carries the link between them.
// It asks its host for the hubs this machine serves through the HubFacts interface, and imports no lym package.
// It carries its host's mail between the orchs of two machines through the MachineMail interface.
//
// # Discovery
//
// Discovery reads `tailscale status --json` through tailnet.
// It reads again every minute, and every ten seconds after a failed read.
// It listens on its port on this machine's tailnet addresses and on no other address.
// It dials that port on each online, untagged peer of the same tailnet user.
// It answers a connection only from an address the status lists for such a peer.
// It closes any other before a byte moves.
// A tagged machine, a machine with no tailnet address and a machine with no tailscale run no discovery.
// They keep the token flow.
// In a WSL distribution it listens on the address the Windows host's port proxy reaches and dials no one.
// It answers every connection there, since the proxy hands it each one from the host's address.
// InWSL tells such a distribution by WSL_DISTRO_NAME, by the WSLInterop file or by a kernel release that names Microsoft,
// and the address it listens on is the first IPv4 address of a non-loopback interface that is up.
// Kick wakes the loop for a pass that dials each online peer of the current status at once.
// The pass dials only when the peer record approves any peer; the peer service calls Kick at each change of the record.
//
// # Exchange
//
// Two services that meet speak farmwire frames over one connection, each frame bounded in size and time.
// Each side sends its machine name, and then its offer for the peer's name; the dialling side sends first.
// An offer that names another machine than the hello, or this machine, ends the connection and records nothing.
// Each side records the other's offer as pending when the peer record has not approved it,
// and the exchange never approves a peer and never writes the peer record or the policy.
//
// # Link
//
// After the offers each side says whether it approves the other, and which releases it runs, refused and installs.
// Each records the meeting, which ReadMeetings reads.
// Unless both approve, the connection ends there; otherwise it stays open as a link, at most one per peer name.
// A link and a release push go to whoever claims an approved peer's name and public key.
// Off WSL only the operator's own untagged tailnet machines reach that.
// A received release still installs only once lymrelease.Install verified it against the trusted key, newer and probed.
// Of two connections both sides keep the one dialled by the machine whose name sorts first,
// and a service dials no peer it holds a link to.
// At each recheck and each Kick a side ends the link when its record no longer approves the peer under the link's key.
// At each read of the tailnet status it also ends every link to an address the status no longer admits,
// and every link when this machine runs no discovery.
// A Kick during a round of dials makes that round run once more.
// Otherwise it sends a fresh offer and link frame, at most once a second,
// so a hub or package added later becomes a pending offer on the other side.
//
// A side pushes the verified release it holds when the peer installs releases of the key the side trusts,
// and the release's serial is above those the peer runs and refused.
// It sends a serial once on a link.
// The receiver installs it through lymrelease.Install, which verifies it, orders it and probes its lym.
// Once it installed one, Run ends every link and returns ErrInstalled.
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
// It answers with the host's refusal, or with none when the host took it.
// A host that gives no answer has no answer sent, so the sender sends the letter again.
// The sending side settles each answered letter with its host, and forgets a letter its host settled by another route.
// A peer that sends letters and answers past a burst and a rate per second ends the link.
// The meeting of a link records whether it carries mail.
// So another route of the host can leave those letters to the link.
package peerservice
