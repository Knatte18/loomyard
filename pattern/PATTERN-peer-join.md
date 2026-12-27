# PATTERN-peer-join

The `doc.go` of `lymnet/peerservice` and `lymnet/peerengine` say how discovery, links, relays and the record work.

## Discovery and learning

Rule: Finding a peer on the tailnet that links by itself:
only on this machine's tailnet addresses,
answering and dialling only untagged machines of the operator's own tailnet user;
a peer found so is added only for a key a connection proved, from an address this machine's tailnet status lists,
and Linking through a relay below holds the rule for an introduced peer. (test)

- The tailnet status is read through `lymnet/tailnet` alone.
- A tagged machine, one with no tailnet address and one with no `tailscale` run no discovery on the tailnet.
- The test-only flags of the `lym farm peer-service` mode bind and dial loopback addresses alone.
- A blocked key, node or name is refused before anything else.
- A proven name stays with its key: a new key under it is refused,
  and a peer that proves its key keeps its entry under a new name.
- A record holds at most 64 peers, and a full one learns no other.
- What a peer says of itself writes only its own entry, never this machine's role.

`TestDiscoveryBindsOnlyTheTailnetAddressesItReadAndAnswersOnlyItsOwnUser` in `lymnet/peerservice`
and `TestTailnetStatusHoldsDiscoveryToItsOwnUsersUntaggedPeers` in `lymnet/tailnet` hold the bind and the user check.
`TestLearningAPeerFollowsItsProvenKey` in `lymnet/peerengine` holds the learning rules,
and `TestJoinedMachinesLinkAndNoOtherDoes` in `lymnet/peerservice` holds the link between joined machines alone.

### The WSL bound

In a WSL distribution with no `tailscale` of its own,
the Windows host's port proxy hands every connection from the host's address,
so the user check on the connecting address does not hold there.
These rules hold there instead,
the first by `TestDiscoveryBindsOnlyTheTailnetAddressesItReadAndAnswersOnlyItsOwnUser`
and the others by `TestJoinedMachinesLinkAndNoOtherDoes`:

- Discovery listens on the distribution's own address, which the port proxy reaches, and on no other.
- Over the tailnet a peer is learned only by dialling it: an accepted connection never vouches for its caller.
  A connection through a relay is learned on either side, on the relay's introduction.
- On an accepted connection a proven key the record holds is served, and a blocked key is told of its block.
  Any other caller is told what the answering hello holds and that it is unlearned,
  and nothing but the key made for its name is recorded of it.
- The keys made for callers this machine has not learned are bounded in number,
  apart for those a connection proved and those none did, and past a bound the oldest of that kind goes.
  A key for a machine the record holds never goes to make room.
  `TestLearningAPeerFollowsItsProvenKey` in `lymnet/peerengine` holds both bounds.
- With a host status older than three minutes no discovery round dials a peer of that status,
  no link ends and every entry stays;
  a peer with an SSH destination and no direct link is still dialled,
  and a farm or relay connection beside a held link still opens.

Review alone holds these bounds:

- A link and a release push go to whoever proves a linked peer's key.
- Behind the port proxy any process that reaches the port can push out the key made for a machine not yet learned.
  A machine that recorded that key then refuses this one, until its operator forgets this machine there.
- Key files that callers which proved a key left before the bound existed carry no mark,
  so they stay and are not counted.
- A received release still installs only once it was verified against the trusted key, newer and probed.

## Finding on the local network

Rule: Announcing a machine on a local network:
only once it joined, with its name, SSH port and host key fingerprint alone;
hearing an announcement links nothing and changes no peer record. (test)

- Announcements go out and are taken on interfaces with a private address alone, never on the tailnet's.
- A machine that has not joined may ask who is there, in a join by name alone.
  The question holds a protocol label and nothing of the asking machine.
- A joined machine answers a question with its announcement alone, to a sender on the network it was asked on,
  and a bounded number a second.
  An answer counts as an announcement does: it links nothing.
- A join by name logs in only to a machine that shows the announced host key, once the operator confirmed that key.
  A name that two host keys claim is refused.
- An announcement of a recorded host key gives only the address to log in at, also for a peer joined with `--ssh`.
  The login takes the recorded host key and no other, and the connection proves the peer key as any does.
- In a WSL distribution what the Windows host heard is stored, and an announcement handed out,
  only on a machine that joined, and a host never starts a stopped distribution for either.

Held by `TestMachinesOnALocalNetworkFindEachOtherAndLinkByOneJoin` in `lymnet/peerservice`
and by `TestPeerJoin` in `internal/peercli`;
packets on a real network and the host scripts' sockets are held by review alone.

## Linking over SSH

Rule: Linking a machine over SSH:
only by the operator's `lym peer join` that names it or its `--ssh` destination, whose yes records both sides;
the session proves the same keys as any connection, and nothing is learned over it. (test)

- The join shows the host key and asks the operator to confirm it, also when their own SSH files hold it,
  and later logins take that key and no other.
- The far machine records nothing before the yes,
  and admits only when what it receives names the machine the login asked for.
- The key line it writes is restricted to one forced command.
- That command reaches the peer service through a socket only the operator's user reaches,
  and the service serves it only for a proven key of an entry admitted over SSH.

Held by `TestPeerJoin` and `TestPeerVerbs` in `internal/peercli`,
by `TestJoinedMachinesLinkAndNoOtherDoes` in `lymnet/peerservice`,
and by `TestFarmConnectionsCrossBothWaysOverOneLogin` in `cmd/lym`.

## Linking through a relay

Rule: Relaying between two peers:
only a machine the operator joined with `--relay`, between peers it is linked with directly;
the two ends prove their keys and encrypt end to end. (test)

- An introduction holds a name, a key and a role, and passes over a proven link alone.
  One that comes over a relayed link is refused, so no connection passes two relays.
- The far end must prove the very name and key the relay introduced.
- An introduced key counts as recorded only once a connection has proved it.
- An introduction never replaces a recorded key or name, and a block holds whichever relay introduces the machine.
- A block or a forget of a relay drops the peers known through it alone.

Bound: both ends take the relay's word for who the other one is.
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
  It never raises the pool or the farm's thread count.
- The farm's thread count changes only through `lym peer gaming` and the keys of the farm window,
  which takes none under a strand; no exchange, run or host report changes it.
  Review alone holds the window's refusal.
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
