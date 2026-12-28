// doc.go carries the package-level doc comment for lymnet/peerengine.

// Package peerengine keeps a machine's record of the peers it is linked with.
// A peer is a machine a connection has proved a key for;
// the roles of both sides decide which work moves between them.
//
// The record lives in one machine-wide file under the per-user lym state directory.
// The caller hands that directory in.
// Per peer it holds what the peer says of itself and the name of this machine's key for that peer.
// It also holds the hubs this machine accepts from the peer.
// It holds the peer's tailnet node, whether its key is proven, its role halves and whether it blocks this machine.
// It holds the machine's pool of run slots, which every peer's runs share and SetSlots changes alone.
// It also holds the serving mode.
// It also holds the language rows kept off this machine, whose gates never run here for its own hubs or its peers'.
// SetKeptOff keeps a row off or lets it run again,
// and the policy carries the same rows.
// It also holds the size the operator set for the farm's RAM root, which SetRAMRoot sets or drops.
// It also holds what the farm may keep on disk, which SetDiskRoot changes and the policy carries:
// whether it may at all, the bound, and when the operator last asked for the disk root to be emptied.
// DiskRootSettings.BoundMB gives the bound, DefaultDiskRootBoundMB or half the disk's free space while none is set.
//
// It also holds how many of the machine's threads the farm may use, which SetGaming changes and nothing else does.
// The count means whole cores, taken from one last-level cache after another, from the highest CPU number down.
// An order the operator set stands in place of that of the caches.
// The Windows host names its CPUs with their cores and caches in its report, which lies in a file beside the record.
//
// It also holds what gaming mode means on this machine, which SetGaming changes too.
// That is the programs that turn it on, the CPUs the farm then keeps to and the run slots it then offers.
// Gaming mode lowers the thread count while it is on and never raises it.
// A count set while a listed program runs stands in place of gaming mode's CPUs until that program ends.
// Gaming mode's slot limit stays.
// The Windows host sees the programs, and ReportGaming takes its report and returns what it is to do.
// A report that gaming mode is on counts for three minutes, and the policy carries it.
// Policy.Pool so lowers the pool while it is on, and the recorded pool stays as it is.
// ReadShareView gives what was chosen beside the CPUs the host read back.
//
// The record also holds whether the operator joined the machine, and the role the join gave it.
// The machine's own half is that its hubs may send tier runs, that it runs them for every sender, and its pool.
// Per peer it holds whether this machine runs that peer's tier runs and whether it trusts that peer's orch.
// Join records both in one update,
// and Joining says what a join would leave without storing it.
// A join that names a machine which only answered a round of asking adds an entry for it, not yet proven.
// The same blocks and the same cap hold for that entry as for a learned one.
// A machine whose key an entry holds is that entry.
// PinReleaseKey pins the release key such machines name,
// and no exchange pins one.
// A record that has not joined loses its peers, their keys and their relay key lines at its first join.
// Farms and FarmsFor read whom the machine runs tier runs for,
// and FarmForCommand names the join that adds a sender.
//
// Leave, BlockPeer and ForgetPeer drop peers,
// and each rewrites the policy and removes relay key lines.
// Leave clears the join, the roles and every peer.
// BlockPeer drops one entry and records the machine as blocked, which UnblockPeer lifts,
// and ForgetPeer records nothing.
// None removes a key of this machine, so a machine that comes back proves the key the other side still records.
// A block or a forget of a relay also drops the peers known through it alone.
// Dropped names them, and says what the removed entry had bound to it.
// The policy carries the blocked names.
//
// The farm's RAM root is sized from the machine's memory, which MachineMemoryMB reads from /proc/meminfo.
// The size is that memory less what the run slots' test processes and the machine's own processes take.
// It is never under FarmRAMRootLeastMB.
// A size the operator set stands in its place, never under that least size either.
// The slots are the recorded pool, or DefaultSlots of the machine's threads while none is set.
// SizeRAMRoot applies those rules to a record,
// and MemoryNeedMB names the memory a root of a size needs beside its slots.
//
// Two services that meet prove their keys to each other.
// PeerPrivateKey gives this machine's half to sign with,
// and PeerKeyText gives a proved key the form the record holds.
// LearnPeer takes what the connection showed into the record, under the rules of blocks, keys, names and nodes.
// A record holds at most 64 peers.
// A machine that a peer relayed and introduced is learned the same way,
// and Peer.Via names each peer that relays it.
// Such a sighting never renames an entry.
// Record.Relay says whether this machine relays between its own peers, which only a join turns on.
// RecordBlockedBy notes that a peer blocks this machine.
//
// Two machines also link over the operator's own SSH login.
// AdmitPeer records such a peer as proven at once, with its SSHLink: the destination this machine logs in to,
// or that the peer logs in to this machine.
// Admitting says what AdmitPeer would leave without storing it.
// The host key the operator confirmed lies at HostKeyPath, which a rename moves and a drop removes.
//
// What a machine says of itself on a link is an Offer.
// It holds the machine's name, its public key for that peer and its SSH destination.
// It also holds the release key it trusts and its serving mode.
// Its last parts are the machine's hubs whose farm is on and its role halves toward the peer.
// A machine that trusts no release key names none.
// A machine that cannot name its host, as a WSL distribution cannot, names no destination.
// It names its login user and port in its place.
// The machine that reaches it fills in the address it dialled.
// The login user is the farm user on a farm-user machine.
// Elsewhere it is the operator's user, named only while an sshd answers on the recorded port.
// It holds no secret.
// RecordPeerWord records it, each named hub with its OS packages.
// It grants no role of this machine, which the join alone does.
//
// A key that DiscoveryKey made is marked until the record takes its machine in, or a machine a block names proves it.
// A mark says whether a connection has proved the key.
// Past 256 marks of either kind the oldest marked key of that kind is removed.
// So callers this machine never learns leave a bounded number of keys and push out no peer's.
// The marks lie in a store beside the record, under a lock of its own.
//
// The policy file is what a serving process reads to decide which peer it takes work from.
// Every change to the record rewrites it in the same locked step, where the machine keeps one apart from the record.
// SyncPolicy rewrites it when it differs from the record, as after a change made before the policy directory existed.
// A machine that serves under its own user reads the record itself as the policy, through ReadRecordPolicy.
// The policy lists the peers the machine's farm role covers, and says serving is off while the machine has none.
// It lists each of them with the hubs its link names.
// The policy file of a farm-user machine also carries the machine's own key for its farm user.
// No run is taken under that key.
// KeyLines renders the farm user's one authorized-key line from it.
// It carries the release key the machine trusts too, which the farm user's server takes releases of.
//
// WriteRootSteps alone writes the root steps, two scripts that lie beside the record,
// and no change of the record does.
// A script holds no peer, no hub and no login key.
// Sshd reads the farm user's login key from the policy file through the farm user's lym.
// The operator runs each script once per machine, as root or from Windows.
// The peer setup script serves a machine with the farm user.
// It installs the OS packages the farm needs and the operator's lym as the farm user's server.
// It also installs the farm user's login and the keys wrapper.
// It checks as the farm user that the keys mode answers, and only then writes sshd's drop-in.
// The drop-in's Match User block has sshd run the keys wrapper as the farm user.
// So sshd never runs that user's lym as root.
// It also makes the directory the farm user's server keeps its status record in.
// It makes the release share too, owned by the operator's user, for a copy of the machine's release.
// The Windows script serves a WSL distribution.
// It has the host hand the distribution the host's tailnet status each minute and point the discovery port at WSL.
// The status goes through the farm mode TailnetFeedMode, into the file TailnetFeedPath names.
// It also has the host announce and listen on the local network in the distribution's place.
// Those announcements go through the farm mode LocalNetworkMode.
// Nothing it leaves on the host starts WSL at a logon, at a start of Windows or on a timer,
// and it removes the tasks by which an earlier revision did.
// It ends by running the start step in the distribution, which starts the peer service of a machine that has joined.
// Without RootSteps.Farm it only registers the task TailnetFeedTask for the status, the port and the local network.
// It points no SSH port there, so the host then listens and announces nothing.
// That task does nothing while the distribution is stopped.
// For a farm it registers no task, and makes the desktop shortcut FarmShortcutName, which turns the farm on and off.
// Turning it on starts WSL, points the SSH and discovery ports at it, and opens the farm window once the SSH port is set.
// It hands over the status, and keeps the discovery port pointed, for as long as that window is open.
// It announces the SSH port on the local network for as long too, and answers a question there within seconds.
// As long as the window is open it also holds the farm to its thread count and keeps gaming mode, through GamingMode:
// it looks for the listed programs every few seconds, and sets the farm's CPUs on the process that runs WSL.
// It reads them back as often and reports a change, and GamingFollowMode tells it at once of the operator's next choice.
// It then holds the farm user's processes to as many CPUs in Linux, which cannot see that preference.
// Setting that hold, and lifting it, is the one step the host runs as root in the distribution on its own.
// It also lifts it when it first reads settings that name no limit, since an earlier run may have left one.
// Turning it off shuts WSL down.
// For a farm it also creates the farm user and its directories, and installs no package.
// Where the operator set no memory for WSL, it raises that to the Windows host's memory less a reserve for Windows.
// That target is never under what the least RAM root, or the one the operator set, needs beside the slots.
// A memory the operator set stays,
// and the script names the target beside a smaller one.
// It sizes the RAM root from WSL's memory as it runs, writes its line in /etc/fstab and mounts it again at that size.
// It turns the farm on once itself, and its start step then takes up the farm user.
// The farm window runs a script of its own, which WriteRootSteps writes beside a farm's Windows script.
// That script holds WSL up for as long as the window is open, and draws the farm's state in it with the operator's lym.
// A failure to draw the state is tried again and never ends the hold.
// Neither a click in the window nor Ctrl-S stops it from drawing:
// its console opens with QuickEdit off, for that window alone, and its terminal does not heed Ctrl-S.
// MissingFarmStep words the step a machine whose farm does not run lacks: the join, the farm role or a root step.
// A script's last step writes its setup record under netdirs.FarmSetupRecordDir.
// The peer setup record holds the script's revision and the SSH port it set.
// It also holds the release key the script wrote into the farm user's login.
// The Windows script's record holds its revision and the SSH port it set.
// For a farm it also holds that the script set one up, and the size of the RAM root it mounted.
// FeedsStatus reports whether that record is of a script that sets up the status feed.
// The Windows script writes its record only when no step failed, and otherwise names the steps that did.
// PeerSetupRevision and WindowsSetupRevision name the revisions, which rise only when a script itself changes.
// The Windows script's stays when a machine the script has set up need not run it again.
//
// Start is a machine's start step.
// On a first run, one whose record holds no mode, it records the serving mode.
// The mode is farm-user with a farm user and own-user without.
// A WSL distribution with neither a farm user nor a recorded mode records none.
// While it has not joined, its start writes the Windows script alone and starts nothing.
// It never changes a recorded mode or role.
// It records the SSH port the machine names to its peers, the operator's, else the recorded one.
// Failing both it takes the port of a destination an earlier build stored.
// Failing that it takes 2222 in WSL with a farm user or with no mode, else 22.
// It then writes the root steps and syncs the policy, and names each root step the machine lacks.
// An own-user machine has no farm user, so Start writes it no Windows script.
// LackingRootSteps names the Windows script when its record is missing, below its revision or names another port.
// It names it on a machine that farms when the script set up no farm.
// It names it too when the RAM root it mounted differs in size from the one SizeRAMRoot gives now.
// While no size is set, a difference within a small tolerance does not count.
// It never names it in own-user mode.
// In farm-user mode it names the peer setup script on the same grounds.
// It names the peer setup script too when dpkg's status lacks a base package or one of a covered peer's hub.
// It also names that script when it last ran without the release key the machine trusts.
// The script installs both.
//
// A farm-user machine logs in to its own farm user over its loopback sshd, with a key made for that alone.
// FarmLoginCommand builds that login,
// and no other machine's key reaches the farm user.
// The key's line runs one forced command, the farm user's login that LoginScript renders.
// The setup script writes it owned by root, with the release key the machine trusts in it.
// A login that asks for ReleaseInstallWord installs the release WriteReleasePayload writes on its stdin, and runs no lym.
// Any other goes to `lym farm entry`, which serves the command asked for.
// FarmEntryMode, the command words and OriginalCommandEnv are declared here.
// FarmKeysMode is declared beside them, the mode sshd asks for the farm user's authorized keys.
//
// A release that was put in and whose farm server failed to start is recorded as failed, with its cause.
// RecordFailedRelease, ReadFailedRelease and LiftFailedRelease keep that record beside the peer record.
// Each lift changes the mark ReadLiftMark returns.
// A failure is recorded only while the mark from before the start stands.
// A lift during a failing start so has the release tried again.
//
// The key of a peer admitted over SSH runs `lym peer link <peer>`, which serves LinkPeer.
// The command and ConnectionEnv, which only a login sets, are declared here.
// SyncLinkLine keeps that key's line in the operator's own authorized keys file matching the record.
// Each admitted peer has one line there.
// It works under a lock of its own beside the record, and leaves every other line of the file as it is.
package peerengine
