# Code cuts: the network between machines

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-network, darn writer on claude-opus-5-6
status: acted-on
outcome: >-
  cut 1 is made, by `cuts-json-keep-watch`, and cuts 2 to 8, by `cuts-farm-releases`, but for two parts:
  `HeldRelease` and `SendRelease` stay in `farmlisten`, without their unexported twins,
  and the release store of `farmserve` keeps its own steps to store a release;
  cut 9 is left out, since it buys the least and needs a changed rule;
  nothing has yet acted on the operator's choices.
```

What can go from the network and gate-farm code with the same behaviour left.
The area is everything under `lymnet/`, and `peercli`, `farmlive` and `netstate` under `internal/`.
It holds about 34,100 lines of production code and 25,400 of test code, test helpers among them,
counted without blank lines and comments.

**The area holds little that can go.**
Six cuts keep behaviour and save about 620 production and 230 test lines, and three more save about 330 test lines.
More than half of the production lines are one finding: two files that stand twice, word for word, one in each Go module.
The rest of the area is large because it does much: two ways to serve, five ways for machines to meet and five languages.
What would make it clearly smaller removes a feature or a rule, and stands in the operator's list.

| Cut | Production | Tests | Risk |
| --- | --- | --- | --- |
| 1. One copy of the key-keeping merge and of the file watcher | 335 | 100 | low |
| 2. The update frames no farm can ask for | 65 | 130 | low |
| 3. One set of steps for reading, sending and storing a release | 70 | 0 | medium |
| 4. Shared code for the farm's language kinds | 85 | 0 | low |
| 5. One update of the peer record and policy | 33 | 0 | low |
| 6. One reader of nested Go modules | 35 | 0 | low |
| 7. Farm-server helpers written twice in the tests | 0 | 165 | low |
| 8. Tests another test covers | 0 | 115 | low |
| 9. One starter of a farm server in the tests | 0 | 50 | low |

All figures in the table are estimates of the net effect.

## Method

Six readers split the production source and read it, one part each, and three more read the tests.
Each finding below was then checked in the code by the author of this report, by reading the places it names.
A linter for unused code, parameters and results ran over the whole of `lymnet`, `peercli` and `netstate`.
It found two unused results in production code and no unused function.

Line figures leave out blank lines and comments.
"Counted" means the lines of the named code were counted; the rest are estimates from reading.
No cut was tried, built or tested.

## Cuts that keep behaviour

### 1. Two files stand twice, one copy in each module

- **Where:**
  - `internal/state/keep.go` and `lymnet/internal/records/keep.go`, 252 lines each, counted:
    the merge that keeps the JSON keys a type does not declare.
  - `internal/fswatch/fswatch.go` and `lymnet/internal/watch/watch.go`, 95 lines each, counted: the file watcher.
- **How known:** a diff of each pair without comments shows the `package` line and nothing else.
- **Why there are two:** `7e9da9515` made `lymnet` a module of its own, which may import no lym package.
  The other direction is allowed, and `internal/lymdirs` already imports `lymnet/netdirs`.
  Only the `internal` directory keeps the main module from the `lymnet` copy.
- **Replacement:** move both out of `lymnet/internal` into two public packages of `lymnet`.
  `internal/state` calls the merge there and drops `keep.go`.
  `internal/fswatch` stays as a few lines of aliases, so the 17 files that import it do not change.
- **Why it matters more than its size:** both are subtle, and a fix must be made twice today.
  Nothing but review keeps the copies equal.
- **To change with it:**
  - `networkRecordsOwner`, `networkWatchOwner` and `networkLayerPackages` in `cmd/lym`, which name the owners and the layers;
  - the import lists of `internal/fswatch/leaf_enforcement_test.go`
    and of `testmainClosure` in `internal/testkit/enforcement_test.go`;
  - the owner table of `PATTERN-network-module`, and the `fswatch` lines of `PATTERN-leaf-packages` and `PATTERN-daemon-wakeups`.
- **Tests:** move the merge cases of `internal/state` and the watcher tests of `internal/fswatch` to the new packages,
  and drop `TestARewriteKeepsTheKeysItDoesNotKnow` and `TestWatchDeliversTheNamedEntriesUntilClosed` where a moved case covers them.
  Keep one case in `internal/state` that shows a write calls the merge.
- **Keep apart:** the rest of `internal/state` and `records` differs, in its locks, error values and file modes.
  So do `internal/lock`, `lymtemp` and `fslink` against their `lymnet` counterparts.

### 2. The update frames no farm can ask for

- **Where:**
  - `hub.update` in `lymnet/farmlisten/update.go`: all that follows the test of `hello.Releases` (35 lines, counted), and `sendBinary` (6);
  - `requestUpdate` in `lymnet/farmserve/connection.go` (21), its case in `control` and the field `updateSeen`;
  - `UpdateRequest`, `FrameUpdateRequest` and `Hello.Releases` in `lymnet/farmwire`, and the line that sets the last in `servedhub.go`.
- **What it did:** it sent a `lym` to a farm of a build that took no signed releases.
- **How known that nothing reaches it:**
  - The farm server sets `Releases` to true at every connection, and has since `13b212e45` of 2026-12-15.
  - Since `e23122cbe` of 2026-12-24 a farm takes connections only on a unix socket from its machine's peer service.
    That commit added the socket and is a descendant of the first.
    So a farm too old to set `Releases` has no way to connect.
  - `sendBinary` is the only sender of the frame, by a search for `FrameUpdateRequest`, `UpdateRequest`, `.Releases` and `Releases:`
    over `internal`, `cmd`, `lymnet`, `tools`, `contracts`, `pattern` and `docs`.
- **Keep:** `FrameUpdateChunk`, which also carries the `lym` of a pushed release.
  Leave the number 4 of the removed frame unused.
- **Tests:** the `AFarmThatTakesNoReleases…` cases and `receiveBinary` in `farmlisten/update_test.go`,
  the `requestUpdate` cases in `farmserve/update_test.go` and one in `serve_test.go` go.
  `socketmessages_test.go` and `farmwire/pairing_test.go` name the frame.
  `TestACallerOfAnotherBuildIsGrantedNoRun` stays with its other cases, since `PATTERN-lym-release` names it.
  Tests whose Hello leaves `Releases` out will now get a report of the held release.
- **Docs:** `farmwire/doc.go`, and the line "A farm of a build from before this rule installs …" in `PATTERN-lym-release`.

### 3. Steps of a release written more than once

A release reaches a machine by six paths, and `PATTERN-lym-release` asks for each of them.
The paths stay; the steps they repeat can be shared.

- **Check of the plugin tar:** `checkPluginTar` in `farmserve/push.go` (27 lines, counted) unpacks and hashes
  as `extractCheckedPlugin` in `lymrelease/install.go` does. Export the latter, and keep the temporary directory at the caller.
- **Sending a file in chunks:** `sendReleasePart` in `farmserve/offer.go` (31)
  has the same loop as `sendChunks` in `farmlisten/update.go`. Put the loop in `farmwire`.
- **Storing a release:** the end of `recordCurrentRelease` in `farmserve/ownrelease.go` (25) is `storeRelease` in `lymrelease/install.go`.
- **Reading and verifying a stored release:** `ReadRelease` and then `Verify` against the trusted key stand in
  `heldRelease` (`farmlisten/update.go`), `installedBuild` (`installedrelease.go`), `sharedOffer` (`sharedrelease.go`),
  `offered` (`serversteps.go`) and twice in `farmserve/release.go`.
  One function in `lymrelease` that does both serves them all.
- **Two wrappers:** `HeldRelease` and `SendRelease` in `farmlisten` only call their unexported twins.
  Moved down to `lymrelease` and `farmwire`, the twins serve `peerservice` directly,
  which then no longer imports `farmlisten` for this.
- **How known:** a search for `ReadRelease(` and `lymrelease.Verify(` over the repository, then a read of each body.
- **Differences to keep:** each caller logs or ignores errors in its own way.
  `sharedOffer` and `offered` treat a release that does not verify as none, and must go on doing so.
  Error texts change where a step moves.
- **Risk:** medium, since this code decides what a machine installs.
  The release tests of `lymrelease`, `farmlisten`, `farmserve` and `internal/farmlive` cover each path.

### 4. The farm's language kinds repeat the same small methods

All in `lymnet/farmserve`.

- **Toolchains with nothing to say:** `uvPythonToolchain`, `nodeDistToolchain` and `rustupToolchain`
  each return nothing from all five methods (15 lines each, counted).
  One empty toolchain type serves all three, and embedded in the Go and .NET types it takes four more empty methods.
- **Dependency kinds:** all five give `cacheDirNames` and `cache` from one directory name, and four return the name unchanged from `cachePath`.
  A small embedded type that holds the directory name replaces them.
- **Listing the cache:** `moduleCacheItems` in `golang.go` (27), and `cacheItems` of the NuGet kind (26) and the Cargo kind (33),
  walk a cache and take a directory as one item where it matches, and else each file.
  One walk takes the match as a function:
  `@` in the name outside the download directory for Go, the second level for NuGet, the first for Cargo.
- **One difference:** a directory that vanishes during the listing is skipped for Cargo, and fails the whole listing for Go and NuGet.
  The shared walk should skip it. That is the only change of behaviour, and it removes a fault.
- **What shows a break:** `TestCacheItemsOfEachLanguage`, `TestCargoLockCacheItemsAndMarking` and the registry test over every kind.
- **Limit:** the registry keeps one entry for each kind, as `PATTERN-language-table` asks.

### 5. The update of the peer record and its policy is written four times

- **Where:** `SetSlots` and `SetKeptOff` in `lymnet/peerengine/record.go` (20 and 29 lines, counted)
  and `SetDiskRoot` in `diskroot.go` (18).
- **Replacement:** `updateRecordAndPolicy` in `block.go`, which has the same body around a function that changes the record.
- **Keep:** the clone of `KeptOff` before it changes, and the replaced slot count, which `SetSlots` reads under the lock.
- **What shows a break:** `TestPolicyFileFollowsEveryChange`.
- **Why it is here below the size asked for:** the policy file is what the farm server obeys,
  and a copy that forgot to write it would leave the farm on the old policy.

### 6. The nested Go modules are read by two copies

- **Where:** `nestedModules` in `lymnet/farmcaller/modules.go` and `NestedModules` in `internal/impactset/modulepath.go` (38 lines, counted).
  They differ in the prefix of the error texts.
- **Replacement:** export the first and call it from `targets.go` and `dependents.go` of `impactset`.
- **How known:** a search for both names. `NestedModules` in `planparser` is another function.
- **Why it is here below the size asked for:** one picks the packages a gate tests and the other the `go.sum` files the farm gets.
  When they disagree, a farm run lacks a module.
- **Risk:** low. `impactset` gets a new import; no import rule against it was found.

### 7. Farm-server test helpers written twice

- **Inside `lymnet/farmserve`, about 115 lines:**
  - `outcomeOf` (`rig_linux_test.go`) and `awaited` (`rig_test.go`) do what `farmkit.OutcomeOf` does;
  - `loginMachine` (`sshd_integration_linux_test.go`) and `peerServiceMachine` (`peerservice_test.go`) have the same body;
  - `readMarker` and `awaitFile`, `awaitPath` and `waitUntil`, `grantedLease` and `leaseOn` overlap;
  - `distributionStream` (`toolchainstore_test.go`) and the tar code in `toolchainmode_linux_test.go` do what `dependencyStream` does.
- **Between `farmserve` and `internal/farmlive`, about 50 lines net:**
  `commandRequest`, `scriptRunner`, `leaseThrough`, `noTree`, `heldSleep`, `runOn` and `storeOnFarm` stand in both.
  Move them to `farmkit`, and `storeOnFarm` to `netkit`; both modules may use the two kits.
- **Checked:** the bodies of `outcomeOf`, `awaited`, `loginMachine`, `commandRequest`, `runOn`, `leaseThrough` and `storeOnFarm`.
  The others rest on the reader's comparison.

### 8. Tests that another test covers

- **The hostile client in `TestFarmListenAuthenticatesTheFarm`** (`internal/gatecli/farm_integration_linux_test.go`), about 70 lines:
  the reflected proof and the flipped byte, with `reflectingClient` and `flipConn` in `farmrun_integration_linux_test.go`.
  - `AReflectedProofSendsNoFrame` and `AFlippedMACByteClosesTheConnection` in `farmwire/conn_test.go` cover the handshake and the frame check.
  - `APeerThatFailsTheProofIsClosed` and `AFirstFrameThatIsNotHelloIsClosed` in `farmlisten/run_test.go`
    show that a real listener closes such a connection and holds no farm.
  - No one test then sends a flipped byte to a real listener; the two halves are covered apart.
  - The rest of the test stays: the wrong token, and that no token reaches the output.
- **Two Cargo cases** in `TestCargoLockCacheItemsAndMarking` (`farmserve/rust_test.go`), about 28 lines net:
  they become two rows of `TestCacheItemsOfEachLanguage`, which makes the same assertion and has no Rust row.
  The case that marks a crate used stays.
- **`AReleaseMidRunCancelsTheRunOnTheFarm`** (`farmserve/runsession_integration_linux_test.go`), 18 lines and one start of a farm:
  `checkHeldUnpackLetsACancelThrough` releases a lease during a run and finds the command ended and no result,
  and `checkLostClientsRunEndsBeforeTheNextGrant` finds the slot granted again.
- **Searched:** none of these cases is named in `PATTERN.md` or under `pattern/`.

### 9. Two starters of a farm server for tests

- **Where:** `internal/testkit/lymbin/farm_linux.go` (62 lines, counted) with `InstallFarm` and `CopyExecutable` in `lymbin.go` (35),
  against `start_linux.go` and `install.go` in `lymnet/testkit/farmstart`.
- **Difference:** `lymbin` counts each process through `costkit` and logs through lym's logger. The rest is the same.
- **Replacement:** `lymbin` keeps its function names as thin wrappers that count the process and call `farmstart`.
- **To change with it:** the two are apart by rule.
  `kitDeniedImports` in `internal/testkit/enforcement_test.go` and `PATTERN-test-isolation` let no test kit import `farmstart`,
  so `lymbin` needs an exemption of its own.
  `CopyExecutable` also runs on Windows and stands in a file built for unix only.
- **Order:** do this last, or leave it: it buys the least for a changed rule.

## For the operator: removes a feature, a setting or a rule

### A. Help for machines set up by earlier builds

About 125 production lines together, estimated.
Each part does nothing on a machine whose setup and records are current.

| What goes | Where | Lines |
| --- | --- | --- |
| A first join drops the peers, keys and key lines a record from before joining holds | `Joining` and `Join` in `peerengine/join.go`, `peercli/join.go`, `peercli/list.go` | 40 |
| The retired `gate.farm.slots` still sizes the pool at a join | `retiredFarmSlots` in `gateslot/config.go` (34, counted with its warning), `slotCapacity` in `peercli/join.go`, `peercli/link.go` | 40 |
| The Windows script removes the tasks, windows and root server of earlier scripts | `peerengine/windowssetup.go` | 22 |
| The SSH port is taken from an address an earlier build stored | `Record.SSH`, `destinationPort` in `peerengine` | 12 |
| `lym farm gaming` takes the short report of an earlier host script | `runGamingMode` in `farmserve/modes.go`, `peerengine/cpushare.go` | 8 |
| The setup script removes an old farm line from root's `authorized_keys` | `peerengine/setup.go`, `setuprecord.go` | 4 |

- **What is known:** on this machine the peer record has joined and holds no old address, and no hub config sets `gate.farm.slots`.
  This machine is linked to `septim` and `osl46`. Their setup records, peer records and configs were not seen.
- **Question:** has every machine run the current setup scripts and joined?
  The Windows script's record must show revision 12.
- **Keep:** the removal of the task `lym tailnet feed`, which a machine still needs when it becomes a farm,
  and the reset of the peer list at a first join.
- **Overlap:** `PATTERN-config-layers` names the read of `gate.farm.slots`, so that entry changes too.

### B. The channel layer of the listener

- **What it is:** a link to a farm carries named channels, so that a new use of the link needs no change in the listener.
- **Who uses it:** one channel, `ProvisionChannel` in `farmcaller`, and it sets only `Name` and `Open`.
  `Frames`, `Receive`, `listenerFrames` and `checkChannels` in `lymnet/farmlisten/channel.go` are used by a test alone.
  The search was for `Channels:`, `farmlisten.Channel`, `Frames:` and `Receive:` over both modules.
- **Two sizes:**
  - Drop the receiving half, which nothing uses: about 40 production lines and the `counting` channel of `relay_test.go`.
  - Replace the layer with one function in the listener's options: about 50 lines.
- **Why it is here:** `PATTERN-network-module` names the layer as the way for later consumers,
  so removing it drops a promise, not a behaviour.
- **Question:** is another use of the link planned?

### C. The relay between machines

- **What it is:** a machine that joins with `--relay` introduces its peers to each other and carries their encrypted traffic.
- **Size:** `peerservice/relay.go` is 651 lines, counted, and its parts in the other files bring it to about 850, estimated.
  `relay_integration_test.go` is 425 lines, counted. It is the largest single feature of the peer service.
- **Whether it is used:** it is on for this machine.
  `septim` is linked over the tailnet and `osl46` over SSH, so those two may reach each other only through here.
  Whether they do cannot be seen from this machine.
- **Question:** do `septim` and `osl46` need each other? If not, and no such pair is expected, the relay can go.

### D. Asking for a machine by name on the local network

- **What it is:** a first `lym peer join` finds a machine by its name through a question on the local network. About 250 lines, estimated.
- **Advice:** keep it. It came on 2026-12-27 with `2dc1f55ab`, to make the first join work by name.
  It is listed only so that it is not found again.

### E. Fewer paths for a release

- **What it is:** two linked peer services already carry a release both ways.
  Every farm connection now runs between two such machines, and carries releases both ways too.
  Dropping the farm connection's own push and offer would save 500 production lines or more, a rough estimate.
- **What is lost:** a farm on a machine whose own `lym` is a development build, or that signs its own releases,
  gets no release over the peer link, and so would no longer follow its callers.
- **Why it is here:** `PATTERN-lym-release` asks for both paths.
- **Question:** may a farm depend on its own machine for its release? This needs a design of its own before it is a cut.

## Looked at and left

- **The two detached starts of a farm server**, `startEntryServer` and `startOwnUserServer`:
  one polls the socket and the other reads a line from the server.
  Sharing them saves about 30 lines, but no test runs the second one for real. Do it when either changes.
- **The lock file readers of `farmcaller`** for Cargo, npm, uv and NuGet: no other package reads these formats,
  and no language tool was found that gives the same answer without installing or changing which projects count.
- **`DotNetCliToolReference` support** in `farmcaller`, about 75 lines: an old .NET form, but added on purpose on 2026-12-27 (`cd773dcbb`).
- **The kinds of `farmlang` and `internal/langtable`**, declared in both: a test holds them equal, and the leaf rule of `langtable` bars the import.
- **The ways to meet** share their dialling, proof, encryption and retry code already.
- **The own multicast code** uses the standard library, and `golang.org/x/net` is not in `lymnet/go.mod`.
- **`netstate`** looks small, but eight packages use it.
- **`farmlive`** holds only tests, on purpose: they need the built `lym`, which `lymnet` cannot build.
- **The verbs of `lym peer`** are each named by the docs or by code.
- **Small fields nothing reads**: `Peer.KeyFile`, `linkedHub.Origin` and `linkedHub.Packages`, and the results `Policy` of a start and a join.
  They come to about 20 lines. Take them along when the files change.
- **Test flags** `-test-handshake-version` and `-test-dpkg-status` of the farm server: no test passes them. About 14 lines.
- **Two scheduler cases** that a test with a real farm covers: they are cheaper and closer to the fault than that test.
- **Unused `lymdirs` names** that repeat `lymnet/netdirs` are in the report `cuts-base.md`.

## Bug met on the way

- A peer service that is killed leaves its links recorded as open.
  Nothing clears the record at the next start, so mail for a machine that stays away waits for a link that is gone.
  `RecordMeeting` in `lymnet/peerservice/meeting.go` and `Discovery.Run` in `discovery.go` are the places.
  This is confirmed by reading, not by running, and stands on the board as a note of its own, `dead-peer-link-reads-open`.

## What was not read

- **Some production code:** the Linux code of `farmstart` that runs an sshd, and parts of `peerengine/login.go`, `farmserve/peerroot.go`,
  `rootrules.go` and `storageroot.go`.
- **`internal/gatecli` and `internal/gateslot`:** only the farm files that call this area, some of them by their calls alone.
- **The main module's own tests of `lock`, `lymtemp` and `fslink`** were compared with their `lymnet` twins by name alone.
- **Other machines:** their hubs, configs, setup records and running services were not seen.
