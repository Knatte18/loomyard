# PATTERN-network-module

## The module and its layers

Rule: Writing network or farm code: in the `lymnet` module, importing no lym package,
its network layer never its farm layer;
lym reaches it through its API and its interfaces;
each owner a lym rule names has one module counterpart;
tests use the module's test main. (test)

The module stands apart so that a consumer of the links changes none of the code that carries them.

- `TestNetworkModule_ImportsKeepTheModuleAndItsLayersApart` in `cmd/lym` holds that no file imports a lym package,
  and `TestNetworkModule_GoModKeepsItsBounds` there holds the module's requirements.
- No production file of the network layer, or under `lymnet/internal/`, imports the farm layer.
  A new package goes in `networkLayerPackages` or `farmLayerPackages`, the lists of the same import test.

## Channels of a link

A link carries consumer channels by name.
A consumer adds a `farmlisten.Channel` with a name and frame types numbered from 64 up, and changes no listener code.
`farmlisten.Run` refuses two channels of one name, a frame type claimed twice and one the listener reads itself;
held by review alone.
Leases, runs and releases are the listener's own and are no channel.

A new consumer reads this list before it picks its frame types, and adds itself to it.

- `farm-provision`, the farm's provisioning, in `farmcaller`: it takes no frame type.
  It sends `farmwire`'s provision and toolchain frames, and the listener reads the farm's provision state.

## What crosses into the module

Only these:

- Its API.
- The job interface `farmjob.Jobs`, which lym implements
  (`TestFarmJobs_TheStandInAnswersAsTheGateDoes` holds the module's stand-in to it).
- Plain data handed in at start, such as the farm's language facts
  (`TestFarmLanguageFacts_MatchTheShippedTable` holds the module's named sets to lym's table).
- The hub facts interface `peerservice.HubFacts`, which lym implements
  and the peer service asks at each exchange with a peer
  (`TestHubFacts_TheStandInAnswersAsTheReaderDoes`).
- The farm end interface `peerservice.FarmEnd`, through which the peer service hands a farm connection on:
  `farmlisten.FarmSocket` and `farmserve.FarmServer` implement it.
- The machine mail interface `peerservice.MachineMail`, which lym implements over creel
  and whose letters the links carry
  (`TestMachineMail_TheStandInAnswersAsTheCarrierDoes`).

The tests named here are in `cmd/lym`.

## Owners and their counterparts

| Concern | Owner in lym | Counterpart in the module | What holds it |
| --- | --- | --- | --- |
| Logging | `logger` | `netlog` | review alone |
| File, directory and lock names | `lymdirs` | `netdirs` | review alone |
| File locks | `lock` | `internal/filelock` | `TestNetworkModule_EachConcernHasItsOwner` |
| JSON records | `state` | `internal/records` | `TestNetworkModule_EachConcernHasItsOwner` |
| JSON keys a type does not declare | `jsonkeep` of the module | `jsonkeep` | review alone |
| Temp directories | `lymtemp` | `internal/tempdir` | `TestNetworkModule_EachConcernHasItsOwner` |
| File events | `fswatch`, which only names the counterpart's types | `filewatch` | `TestNetworkModule_EachConcernHasItsOwner` |
| Links | `fslink` | `internal/links` | `TestFslinkOnly_NoRawLinkCalls` |
| Processes | `proc` | `spawn` | `TestNetworkModule_EachConcernHasItsOwner` |
| Git | `gitexec` | `internal/gitstore` | `TestNetworkModule_EachConcernHasItsOwner` |
| Run slots | the slot pool | the farm server's scheduler and run slot | review alone |
| Test main | `testmain.Main` | `testmain.Main` | `TestTmuxIsolation_EveryTestPackageRunsThroughTestmainMain` |
| Test tiers | `tiergate` | `tiercheck` | `TestTierPurity_UntaggedTestsSpawnNothing` |
| Test binaries | `lymbin` | `farmstart` | `TestEnforcement_TestkitInvariant` |
