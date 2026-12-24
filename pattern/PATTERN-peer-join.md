# PATTERN-peer-join

Joining a peer: only the operator's `lym peer join` at a terminal opts a machine in;
two opted-in machines of one tailnet user then link with no further step, on keys each connection proves;
two machines also link over the operator's own SSH login, by one join that names the other;
the farm user's keys reach sshd only through its `AuthorizedKeysCommand`; a root step never runs a file the farm user can write.

## Discovery and learning

Rule: Finding a peer: only on this machine's tailnet addresses, answering and dialling only untagged machines of the operator's own tailnet user; a peer is added only for a key a connection proved, from an address this machine's tailnet status lists. (test)

- The peer service reads `tailscale status --json` through `lymnet/tailnet` alone and binds its discovery port on the tailnet addresses it read, on no other address.
- The test-only flags of the `lym farm peer-service` mode bind and dial loopback addresses alone.
- A tagged node, a machine with no tailnet address and a machine with no `tailscale` run no discovery and link with no one.
  A machine of another user is neither dialled nor answered.
- A blocked key, node or name is refused before anything else.
- A proven name stays with its key: a new key under it is refused, and a peer that proves its key keeps its entry under a new name.
- A record holds at most 64 peers.
- What a peer says of itself writes its hubs and its role halves, and never this machine's role.

The bind and the user check are held by `TestDiscoveryBindsOnlyTheTailnetAddressesItReadAndAnswersOnlyItsOwnUser` in `lymnet/peerservice`
and `TestTailnetStatusHoldsDiscoveryToItsOwnUsersUntaggedPeers` in `lymnet/tailnet`.
The learning rules are held by `TestLearningAPeerFollowsItsProvenKey` in `lymnet/peerengine`,
and the link between joined machines alone by `TestJoinedMachinesLinkAndNoOtherDoes` in `lymnet/peerservice`.

### The WSL bound

In a WSL distribution with no `tailscale` of its own the Windows host's port proxy hands every connection
to the service from the host's address, so the user check on the connecting address does not hold there.
The service listens on the distribution's address and reads its host's status from a file a scheduled task writes each minute.
It learns a peer only by dialling it: a connection it accepts never vouches for its caller.
There a proven key the record holds is served, a blocked key is told of its block,
and any other caller is told what the answering hello holds and that it is unlearned, and nothing else is recorded of it.
With a status older than three minutes it dials no one, ends no link and keeps every entry.
`TestJoinedMachinesLinkAndNoOtherDoes` holds those rules; the rest of this section is held by review alone.
A link and a release push go to whoever proves a linked peer's key.
A caller that completes a proof leaves one key file per name it gives, past the peer cap,
and behind the port proxy any process that reaches the port can, with nothing bounding the number of files.
A received release still installs only once it was verified against the trusted key, newer and probed.

## Linking over SSH

Rule: Linking a machine over SSH: only by the operator's `lym peer join --ssh`, whose one yes records both sides;
the session proves the same keys as any connection, and nothing is learned over it. (test)

- The join shows the host key and asks the operator to confirm it, also when their own SSH files hold it,
  and later logins take that key and no other.
- The far machine records nothing before the yes, and admits only when what it receives names the machine the login asked for.
- The key line it writes is restricted to one forced command, which serves the session of a peer admitted over SSH
  through a socket only the operator's user reaches.
- The peer service serves that socket only for a proven key of an entry admitted over SSH.
- Gate runs go either way between two machines linked over SSH alone, over sessions the machine with the login opens.

Held by `TestPeerJoin` and `TestPeerVerbs` in `internal/peercli`,
by `TestJoinedMachinesLinkAndNoOtherDoes` in `lymnet/peerservice`,
and by `TestFarmConnectionsCrossBothWaysOverOneLogin` in `cmd/lym`.

## The operator's opt-in

Rule: Opting a machine in: only the operator's `lym peer join` at a terminal; no strand joins, and no exchange opts a machine in or widens its role. (test)

- A join takes one yes at a terminal and refuses with none.
- The verb refuses a strand.
- A run needs `--farm-for` on the farm and `--send` on the sender.
- A change of the pool of run slots alone goes through `lym peer slots`, which changes no key and no hub.
  It takes the yes at a terminal, or `--yes` in its place, and refuses a strand, `--yes` or not.
- Before its question a join asks the machines of the tailnet who they are.
  The answering side records nothing but the key it made for the asker's name.
- A machine a join's flag names that was only asked takes an entry that is not proven,
  bound to the key and node it answered with, under the blocks and the cap of a learned one.

Held by `TestPeerVerbs`' slots rows and the strand refusals the rows cover,
and by `TestPeerJoin` in `internal/peercli`.

## Release key

Rule: A release key is pinned only while the operator watches: by the yes of a join that shows it,
or by the operator's `lym machine release trust`; no exchange pins one. (test)

- A join pins only on a machine that trusts no key, and only when the machines found name one key.

Held by `TestPeerJoin` in `internal/peercli`.

## Farm keys

Rule: The farm user takes the machine's own login key alone, from a loopback address, and never a peer's; it reaches sshd only through `AuthorizedKeysCommand`, which a root-owned wrapper runs as the farm user for the farm user alone; the farm user's `authorized_keys` stays empty and root-owned. (test)

Held by `TestTheFarmUsersLoginTakesTheMachinesOwnKeyAlone` in `lymnet/farmserve`.

## Root steps

Rule: A root step the operator runs never runs a file the farm user can write, and a script carries no peer data. (test)

Held by `TestRootStepScriptsCarryNoPeerDataAndRunNoFarmUserFileAsRoot` in `lymnet/peerengine`.
