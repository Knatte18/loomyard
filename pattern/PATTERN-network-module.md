# PATTERN-network-module

What machines that work together need lives in the module `lymnet`,
which stands apart from the CLI so that a consumer of the links changes none of the code that carries them.

## The module and its layers

Rule: Writing network or farm code: in the `lymnet` module, importing no lym package, its network layer never its farm layer; lym reaches it through its API and its interfaces; each owner a lym rule names has one module counterpart; tests use the module's test main. (test)

Each clause below names what holds it.

- No lym package: `TestNetworkModule_ImportsKeepTheModuleAndItsLayersApart` in `cmd/lym` holds every file's imports,
  and `TestNetworkModule_GoModKeepsItsBounds` there holds the module's requirements.
- The network layer is `farmwire`, `farmlisten`, `peerengine`, `peerservice`, `lymrelease`, `sshdest`, `tailnet`, `netdirs`, `netlog` and `spawn`.
  The farm layer is `farmserve`, `farmcaller`, `farmcore`, `farmlang` and `farmjob`.
  No production file of the network layer, or of a package under `lymnet/internal/`, imports the farm layer,
  and every package is listed in a layer.
  `TestNetworkModule_ImportsKeepTheModuleAndItsLayersApart` holds both, and its two lists are where a new package is placed.

## Channels of a link

A link carries consumer channels by name.
A consumer adds a `farmlisten.Channel` with a name and frame types numbered from 64 up, and changes no listener code.
`farmlisten.Run` refuses two channels of one name, a frame type claimed twice and one the listener reads itself;
held by review alone.
Leases, runs and releases are the listener's own and are no channel.

A new consumer reads this list before it picks its frame types, and adds itself to it.

- `farm-provision`, the farm's provisioning, in `farmcaller`: it takes no frame type.
  It sends the provision and toolchain frames, numbered 13 to 15, and the listener reads the farm's state report, 16.

## What crosses into the module

- Its API.
- The job interface `farmjob.Jobs`, which lym implements.
  `TestFarmJobs_TheStandInAnswersAsTheGateDoes` in `cmd/lym` holds the module's stand-in to lym's implementation.
- Plain data handed in at start, such as the farm's language facts.
  `TestFarmLanguageFacts_MatchTheShippedTable` in `cmd/lym` holds the module's named sets to lym's table.

- The hub facts interface `peerservice.HubFacts`, which lym implements, and which the peer service asks at each exchange with a peer.
  `TestHubFacts_TheStandInAnswersAsTheReaderDoes` in `cmd/lym` holds the module's stand-in to lym's reader.
- The farm end interface `peerservice.FarmEnd`, through which the peer service hands a farm connection on.
  `farmlisten.FarmSocket` and `farmserve.FarmServer` implement it, `HubFacts` names the first per hub
  and `farmserve` hands discovery the second.
- The machine mail interface `peerservice.MachineMail`, which lym implements over creel, and whose letters the links carry.
  `TestMachineMail_TheStandInAnswersAsTheCarrierDoes` in `cmd/lym` holds the module's stand-in to lym's carrier.

## Owners and their counterparts

| Concern | Owner in lym | Counterpart in the module | What holds it |
| --- | --- | --- | --- |
| Logging | `logger` | `netlog` | review alone |
| File, directory and lock names | `lymdirs` | `netdirs` | review alone |
| File locks | `lock` | `internal/filelock` | `TestNetworkModule_EachConcernHasItsOwner` |
| JSON records | `state` | `internal/records` | `TestNetworkModule_EachConcernHasItsOwner` |
| Temp directories | `lymtemp` | `internal/tempdir` | `TestNetworkModule_EachConcernHasItsOwner` |
| File events | `fswatch` | `internal/watch` | `TestNetworkModule_EachConcernHasItsOwner` |
| Links | `fslink` | `internal/links` | `TestFslinkOnly_NoRawLinkCalls` |
| Processes | `proc` | `spawn` | `TestNetworkModule_EachConcernHasItsOwner` |
| Git | `gitexec` | `internal/gitstore` | `TestNetworkModule_EachConcernHasItsOwner` |
| Run slots | the slot pool | the farm server's scheduler and run slot | review alone |
| Test main | `testmain.Main` | `testmain.Main` | `TestTmuxIsolation_EveryTestPackageRunsThroughTestmainMain` |
| Test tiers | `tiergate` | `tiercheck` | `TestTierPurity_UntaggedTestsSpawnNothing` |
| Test binaries | `lymbin` | `farmstart` | `TestEnforcement_TestkitInvariant` |
