# PATTERN-peer-join

Joining a peer: discovery runs only on tailnet addresses and grants nothing; only the operator's yes to the pairing code approves, per hub;
the farm user's keys reach sshd only through its `AuthorizedKeysCommand`; a root step never runs a file the farm user can write.

## Discovery

Rule: Finding a peer: only on this machine's tailnet addresses, answering and dialling only untagged machines of the operator's own tailnet user; an exchange records the peer's offer as pending and grants nothing. (test)

- The peer service reads `tailscale status --json` through `lymnet/tailnet` alone and binds its discovery port on the tailnet addresses it read, on no other address.
- The test-only flags of the `lym farm peer-service` mode bind and dial loopback addresses alone.
- A tagged node, a machine with no tailnet address and a machine with no `tailscale` run no discovery and keep the token flow.
  A machine of another user is neither dialled nor answered.
- An exchange never approves a peer and never writes the peer record or the policy.

The bind and the user check are held by `TestDiscoveryBindsOnlyTheTailnetAddressesItReadAndAnswersOnlyItsOwnUser` in `lymnet/peerservice`
and `TestTailnetStatusHoldsDiscoveryToItsOwnUsersUntaggedPeers` in `lymnet/tailnet`.
The pending offers and the grant of nothing are held by `TestTwoPeerServicesMeetAndEachRecordsTheOthersOfferAsPending` in `lymnet/peerservice`.

### The WSL bound

In a WSL distribution the Windows host's port proxy hands every connection to the service from the host's address,
so the user check on the connecting address does not hold there.
The service listens on the distribution's address and dials no one, so the other machine dials it, and discovery pairs the two.
Only a pairing between two distributions takes the token flow:
`lym peer offer <peer> --ssh …` on one machine and `lym peer approve <machine> --offer <token>` on the other.
A link and a release push go to whoever claims an approved peer's name and public key.
In WSL that is the reach this bound already concedes.
A received release still installs only once it was verified against the trusted key, newer and probed.
Held by review alone.

## The operator's yes

Rule: Approving a peer: only the operator's yes to `lym peer approve`, after the pairing code both machines show matches, per hub; no strand and no tent approves. (test)

- Both machines derive the one code from both offers, and the operator checks that the two codes match before the yes.
- Every approval shows the code and takes the yes at a terminal: of a pending offer, of a token and a change of an approved peer alike.
  With no terminal it refuses.
- An approval names the hubs it takes by origin, and a hub not named gets no grant.
  With no `--hubs` the operator picks them from a list; an approval that would leave a peer with no hub is refused.
- The verb refuses a strand and a tent.
- A change of an approved peer's slot cap alone goes through `lym peer slots`, which changes no key and no hub and so shows no code.
  It takes the yes at a terminal, or `--yes` in its place, and refuses a strand and a tent, `--yes` or not.

Held by `TestPeerVerbs`' approve and slots rows, `TestBothMachinesDeriveTheSamePairingCode` in `lymnet/peerengine` and the strand and tent refusals the rows cover.

## Farm keys

Rule: A peer's key reaches sshd on a farm-user machine only through `AuthorizedKeysCommand`, which a root-owned wrapper runs as the farm user for the farm user alone; the farm user's `authorized_keys` stays empty and root-owned. (test)

Held by `TestAPeersLoginIsHeldToItsForcedCommandAndPorts` in `lymnet/farmserve`.

## Root steps

Rule: A root step the operator runs never runs a file the farm user can write, and a script carries no peer data. (test)

Held by `TestRootStepScriptsCarryNoPeerDataAndRunNoFarmUserFileAsRoot` in `lymnet/peerengine`.
