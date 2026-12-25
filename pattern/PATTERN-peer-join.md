# PATTERN-peer-join

Joining a peer: only the operator's `lym peer join` at a terminal opts a machine in;
two opted-in machines of one tailnet user then link with no further step, on keys each connection proves;
two machines also link over the operator's own SSH login, by one join that names the other or its destination;
two peers of one relaying machine link through it;
the farm user's keys reach sshd only through its `AuthorizedKeysCommand`;
a root step never runs a file the farm user can write.

## Discovery and learning

Rule: Finding a peer on the tailnet that links by itself:
only on this machine's tailnet addresses,
answering and dialling only untagged machines of the operator's own tailnet user;
a peer found so is added only for a key a connection proved, from an address this machine's tailnet status lists,
and Linking through a relay below holds the rule for an introduced peer. (test)

- The peer service reads `tailscale status --json` through `lymnet/tailnet` alone.
  It binds its discovery port on the tailnet addresses it read, and on no other address.
- The test-only flags of the `lym farm peer-service` mode bind and dial loopback addresses alone.
- A tagged node, a machine with no tailnet address and a machine with no `tailscale` run no discovery on the tailnet.
  A machine of another user is neither dialled nor answered.
- A blocked key, node or name is refused before anything else.
- A proven name stays with its key: a new key under it is refused,
  and a peer that proves its key keeps its entry under a new name.
- A record holds at most 64 peers.
- What a peer says of itself writes its hubs and its role halves, and never this machine's role.

`TestDiscoveryBindsOnlyTheTailnetAddressesItReadAndAnswersOnlyItsOwnUser` in `lymnet/peerservice`
and `TestTailnetStatusHoldsDiscoveryToItsOwnUsersUntaggedPeers` in `lymnet/tailnet` hold the bind and the user check.
`TestLearningAPeerFollowsItsProvenKey` in `lymnet/peerengine` holds the learning rules,
and `TestJoinedMachinesLinkAndNoOtherDoes` in `lymnet/peerservice` holds the link between joined machines alone.

### The WSL bound

In a WSL distribution with no `tailscale` of its own,
the Windows host's port proxy hands every connection to the service from the host's address,
so the user check on the connecting address does not hold there.
The service listens on the distribution's address
and reads its host's status from a file that a script on the host writes each minute
while the distribution runs and, on a farm, while the farm window is open.
Over the tailnet it learns a peer only by dialling it: a connection it accepts there never vouches for its caller.
A connection through a relay is learned on either side, on the relay's introduction.
There a proven key the record holds is served, a blocked key is told of its block,
and any other caller is told what the answering hello holds and that it is unlearned,
and nothing else is recorded of it.
With a status older than three minutes it dials no one, ends no link and keeps every entry.
`TestJoinedMachinesLinkAndNoOtherDoes` holds those rules; the rest of this section is held by review alone.
A link and a release push go to whoever proves a linked peer's key.
A caller that completes a proof leaves one key file per name it gives, past the peer cap.
Behind the port proxy any process that reaches the port can do this, and nothing bounds the number of files.
A received release still installs only once it was verified against the trusted key, newer and probed.

## Finding on the local network

Rule: Announcing a machine on a local network:
only once it joined, with its name, SSH port and host key fingerprint alone;
hearing an announcement links nothing and changes no peer record. (test)

- Announcements go out and are taken on interfaces with a private address alone, and the tailnet's has none.
- A join by name logs in only to a machine that shows the announced host key, once the operator confirmed that key.
  A name that two host keys claim is refused.
- An announcement of a recorded host key gives only the address to log in at.
  The login takes the recorded host key and no other, and the connection proves the peer key as any does.
- In a WSL distribution the Windows host sends and hears the packets, in the scripts `lymnet/peerengine` renders.
  The packet is the one any machine announces, and it goes out only while a port of the host leads to the SSH server it names.
  What the host heard is stored and an announcement handed out only on a machine that joined,
  and a host never starts a stopped distribution for either.
- Packets on a real network are held by review alone, and so are the host scripts' sockets.

Held by `TestMachinesOnALocalNetworkFindEachOtherAndLinkByOneJoin` in `lymnet/peerservice`
and by `TestPeerJoin` in `internal/peercli`.

## Linking over SSH

Rule: Linking a machine over SSH:
only by the operator's `lym peer join` that names it or its `--ssh` destination, whose yes records both sides;
the session proves the same keys as any connection, and nothing is learned over it. (test)

- The join shows the host key and asks the operator to confirm it, also when their own SSH files hold it,
  and later logins take that key and no other.
- The far machine records nothing before the yes,
  and admits only when what it receives names the machine the login asked for.
- The key line it writes is restricted to one forced command.
  That command serves the session of a peer admitted over SSH through a socket only the operator's user reaches.
- The peer service serves that socket only for a proven key of an entry admitted over SSH.
- Gate runs go either way between two machines linked over SSH alone, over sessions the machine with the login opens.

Held by `TestPeerJoin` and `TestPeerVerbs` in `internal/peercli`,
by `TestJoinedMachinesLinkAndNoOtherDoes` in `lymnet/peerservice`,
and by `TestFarmConnectionsCrossBothWaysOverOneLogin` in `cmd/lym`.

## Linking through a relay

Rule: Relaying between two peers:
only a machine the operator joined with `--relay`, between peers it is linked with directly;
the two ends prove their keys and encrypt end to end. (test)

- An introduction holds a name, a key and a role, and passes over a proven link alone.
- An introduced key counts as recorded only once a connection has proved it.
- An introduction never replaces a recorded key or name, and a block holds whichever relay introduces the machine.
- A block or a forget of a relay drops the peers known through it alone.
- Bound: both ends take the relay's word for who the other one is.
  A farm that names its senders must name an introduced one too.

Held by `TestARelayConnectsTwoPeersThatReachOnlyIt` in `lymnet/peerservice`
and by `TestLearningAPeerFollowsItsProvenKey` in `lymnet/peerengine`.

## The operator's opt-in

Rule: Opting a machine in: only the operator's `lym peer join` at a terminal;
no strand joins, and no exchange opts a machine in or widens its role. (test)

- A join takes one yes at a terminal and refuses with none.
- That yes records the role also on a WSL machine whose setup scripts have not run;
  they bring it into effect with no second join.
  A name that such a machine cannot bind to a key yet is never recorded for a later exchange to fill.
- The verb refuses a strand.
- A run needs `--farm-for` on the farm and `--send` on the sender.
- A change of the pool of run slots alone goes through `lym peer slots`, which changes no key and no hub.
  It takes the yes at a terminal, or `--yes` in its place, and refuses a strand, `--yes` or not.
- What gaming mode does to the farm's CPUs and slots changes only through `lym peer gaming`, which refuses a strand.
  It never raises the pool.
- Before its question a join asks the machines of the tailnet who they are.
  The answering side records nothing but the key it made for the asker's name.
  A join on a WSL machine that reads the tailnet only once its Windows script has run asks no one,
  so it pins only a release key that a machine it links over SSH names.
- A machine a join's flag names that was only asked takes an entry that is not proven,
  bound to the key and node it answered with, under the blocks and the cap of a learned one.

Held by `TestPeerVerbs`' slots rows and the strand refusals the rows cover,
and by `TestPeerJoin` in `internal/peercli`.

## Release key

Rule: A release key is pinned only while the operator watches:
by the yes of a join that shows it, or by the operator's `lym machine release trust`;
no exchange pins one. (test)

- A join pins only on a machine that trusts no key, and only when the machines found name one key.

Held by `TestPeerJoin` in `internal/peercli`.

## Farm keys

Rule: The farm user takes the machine's own login key alone, from a loopback address, and never a peer's;
it reaches sshd only through `AuthorizedKeysCommand`,
which a root-owned wrapper runs as the farm user for the farm user alone;
the farm user's `authorized_keys` stays empty and root-owned. (test)

Held by `TestTheFarmUsersLoginTakesTheMachinesOwnKeyAlone` in `lymnet/farmserve`.

## Root steps

Rule: A root step the operator runs never runs a file the farm user can write, and a script carries no peer data. (test)

Held by `TestRootStepScriptsCarryNoPeerDataAndRunNoFarmUserFileAsRoot` in `lymnet/peerengine`.
