# Code cuts: board, messages, view and reports

```yaml
date: 2026-12-27
commit: 30636220d
by: cuts-board-messages, darn writer on claude-opus-5-6
status: open
outcome: >-
  open; finding 2 is made, by `cuts-json-keep-watch`,
  and so is finding 11, by `cuts-old-dobby-records`, with the hint of the new key kept;
  findings 1, 3 and 7 are made, by `cuts-mail-and-slack`;
  finding 4, one function that turns a model spec into a model choice, is made, by `cuts-launch-wiring`;
  finding 8 is made, by `cuts-dobby-orch`;
  the step of finding 9 on the board `lym retro` opens is made, by `retro-board-lacks-checks`;
  the rest of finding 9 and findings 10 and 12 are made, by `cuts-board-and-reports`,
  with `upsertForRaddle`, `entryForRaddle` and `sha256Hex` left as they are;
  no other finding is recorded here yet;
  of the operator's choices, `lym creel hold`, `release` and `forward` are removed, by `cuts-creel-verbs`,
  and the `delivered_to` field stays, since older versions still send it.
```

What can go from the code of the board, the mail between agents, Slack, the hub view and the reports, with the same behaviour left.
The area, all under `internal/`: `boardengine`, `boardcli`, `hubboard`, `hubissues`, `triageagent`, `intakeagent`,
the `action`, `creel`, `slack`, `view`, `report` and `retro` packages, `hubview`, `hubevents`, `heddlecli`, `heddleengine`,
`friction`, `frictionengine`, `selfreportcli` and `selfreportengine`.

## Result

The area is about 58,000 production and 69,000 test lines, and it holds no large part that can simply go.
Unreachable functions are already refused by the test in `cmd/lym/testonlycode_linux_test.go`.
What is left is the same job written in several places.

| # | Finding | Production lines | Test lines | Risk | Size of the change |
| --- | --- | --- | --- | --- | --- |
| 1 | Two copies of mail sent out of the hub | about 100 | none | medium | medium |
| 2 | Keeping unknown JSON keys, written three times | 60 to 130 | none | low to medium | small |
| 3 | The Slack relay's mailbox wrapper | about 63 | none | low | small |
| 4 | Resolving a model spec, written nine times | about 60 | none | low | small, over many packages |
| 5 | The opening steps of each `report` verb | about 60 | none | low | small |
| 6 | Call, decode and page loops in the Slack client | about 55 | none | low | small |
| 7 | Changing one entry of a Slack channel map | about 50 | few | low | small |
| 8 | The longest run of backticks, written six times | about 50 | none | low | small |
| 9 | Second copies that can drift | about 115 | none | low | four small ones |
| 10 | A hold writer only tests call | 50 | 53 or more | medium | medium, all in tests |
| 11 | The retired beam keys of a board entry | about 120 | 72 | low, after one check | small |
| 12 | Repeated test code | none | about 370 | low | small, in two steps |

Together that is about 780 to 850 production lines and 500 test lines.
Start with 3, 5 and 6, which stay inside one package or two and change no stored format.

Line counts leave out blank lines and comments.
"Counted" means the lines of the named functions were counted;
"estimated" means the replacement was not written, so the net figure is a judgement.
No finding was tried out: no code was changed and no test was run.

## Findings that keep behaviour

### 1. Mail to another hub and mail to another machine

**Where.** In `internal/creelengine`, each of these stands twice, once per kind of receiver:

- `fold.go`: the types `outboundEntry` and `machineOutboundEntry` with their `message` methods,
  `applyOutbound` and `applyMachineOutbound`, the two cases in `applyCarried`, two branches in each half of `logEntryFor`,
  and a loop each in `carryRecords`, `moveOrigins` and `prune`.
- `pool.go`, `settledOutcomeLocked`: two equal blocks, and the search for the oldest reply a third time below them.
- `verbs.go`, `WaitReply`: two lookups.

**Replacement.** One entry type in one map, with both `ReceivingHub` and `ReceivingMachine`, of which one is empty.
Add one helper that finds the oldest reply to a message.
The journal keeps its event names, chosen by which of the two fields is set, so no stored format changes.

**Proof.** The bodies were compared line by line. They differ only in this:

- Only the hub kind has `RemoteID`; only the machine kind has `HoldReason` and `SlackTS`.
- `applyOutbound` and its carried case call `knowProgramMailbox`; the machine ones do not, since the sender there is an orch.
- The carried machine record also stores the hold reason.
- `eventMachineReturned` acts only on a pending entry, and `eventOutboundReturned` on any. Keep that difference.

**Lines.** About 100 production, estimated: about 125 lines go and the filters below come back. No test lines.

**What could break.** Code that today reads one map would see both kinds:

- the scans in `outbound.go` must skip an entry with no `ReceivingHub`, or a worker starts for a hub with an empty path;
- `machineEntryLocked` and `pendingMachineLocked` in `machinemail.go` must require `ReceivingMachine`;
- `Confirm` in `receive.go` must require `ReceivingHub`, since another process calls it.

`TestStore_MachineOutbound`, `TestScheduler_Outbound`, `TestDaemon_CrossHubDeliver`, `TestJournal_Fold`
and `TestJournal_Retention` cover these paths; the fold tests read the two maps by name and need a small rewrite.

**Behaviour.** The same with the filters in place.

### 2. Keeping the JSON keys a build does not know

**Where.** Three separate implementations of one job:

- `internal/boardengine/task.go`: `unknownMembers`, `eachMember`, `eachElement`, `skipSpace` and `skipValue`,
  a hand-written JSON scanner of 100 lines, and `appendUnknown`, 21 lines, both counted.
  `store.go` and `registry.go` use them too.
- `internal/heddleengine/store.go`: `unknownKeys` and `appendUnknown`, 41 lines, counted. `condition.go` uses them too.
- `internal/state/keep.go`: `objectMembers` and `arrayElements`, 43 lines, counted, which split objects and arrays with `encoding/json`.

**Replacement.** Export from `internal/state` one function that returns the unknown members of an object and one that appends them.
There are two ways, and the first is worth trying first:

- Build them on the splitter `state` already has, and delete the scanner: about 130 lines, estimated.
- Move the scanner into `state` and delete the splitter there: about 60 lines, estimated, with no cost in speed.

**Proof.** A search for each function name over `internal` and `cmd` finds only the users named above.
The two `appendUnknown` bodies give the same bytes.
`unknownKeys` differs from `unknownMembers` in two ways: it matches keys by exact case, and it returns an error for a value that is no object.

**What could break.** Load time, and only in the first way.
The comment on `loadedStoreFile.UnmarshalJSON` says a load stays as cheap as one decode, and commit `1019b334c` brought the scanner in.
Every board verb loads the whole file, 138 KB on this hub.
Run `BenchmarkGet` and `BenchmarkGetDuringUpsert` in `internal/boardengine/boardtest` before and after, and take the second way if they slow down.
`store_test.go` in both packages covers the kept keys.

**Behaviour.** The same for the board.
In heddle it removes a small fault: a hand-written key such as `"Text"` fills the known field and is also kept as unknown,
so the old value is written after the edited one and wins at the next load.

**See also.** `cuts-base.md` lists `keep.go` itself as a choice for the operator. This finding assumes it stays.

### 3. The relay's mailbox wrapper

**Where.** `internal/slackcli/wiring.go`: `programMailbox`, `newProgramMailbox`, `resolve` and eight methods that only pass on, 71 lines, counted.

**Replacement.** Use the `*creelcli.GoClient` from `creelcli.NewProgramClient` directly, in `runRelay` and in `NoticePoster`.

**Proof.** `GoClient` in `internal/creelcli/goclient.go` has all eight methods with the same signatures.
A search for `programMailbox` over `internal`, `cmd`, `lymnet`, `contracts` and `docs` finds `wiring.go` alone, tests included.

**Lines.** About 63 production, estimated from the 71 counted. No test lines.

**Behaviour.** The same, but for one failure.
When the client cannot be built, the wrapper keeps the first error for good, and every later call of that relay fails with it.
Without the wrapper the relay ends at its start with that error.

### 4. Resolving a model spec

**Where.** Nine functions parse a spec, resolve it in the registry and call `shuttleengine.NewModelChoice`, 111 lines together, counted:

- with the registry handed in: `resolveModelChoice` in `landingshed/fixer.go` and in `loomengine/discussiontable.go`,
  `resolveModel` in `driftengine/seats.go`, `resolveKeyedModelChoice` and `resolveModelEntry` in `loomengine/review.go`,
  and `resolveSeatModel` in `shedrecipe/entries_multillm.go`;
- loading the registry first: `resolveModel` in `boardcli/intakestart.go` and in `beamcli/dobbyagents.go`,
  and `resolveModelSpec` in `shuttlecli/open.go`.

`ResolveDriver` in `loomengine/driver.go`, `resolveHardenModel` in `loomcli/hardenwiring.go`, `agentChoice` in `rewritecli/cli.go`,
`SessionSpec` in `samplerengine/spec.go` and `entries_aheadcheck.go` in `shedrecipe` hold the same steps inside a longer body.

**Replacement.** Two functions beside `NewModelChoice` in `shuttleengine`: one that takes a registry, and one that loads it.
Each caller that names its key in the error keeps that wrap.

**Proof.** The nine bodies were compared. The `boardcli` and `beamcli` ones are equal, as are the `landingshed` and `discussiontable.go` ones, names aside.
The others differ only in the text wrapped round the error, always the same text for both steps.

**Lines.** About 60 production, estimated, with the longer bodies left alone. No test lines.

**What could break.** An error text. The tests of each package that check a bad spec show it.

**Behaviour.** The same. Most of these files lie outside this area, so another study may name them too.

### 5. The opening steps of a report verb

**Where.** `internal/reportcli`: `cli.go`, `cost.go`, `digest.go`, `fixers.go` and `raddle.go` each call `resolvePrime`,
`PrimeGeometry` and `reportengine.Open`, with a check of the error after each.
`parseOptions`, `parseCostOptions` and `parseTimingOptions` hold the same block that reads `--since`,
and five places hold the same check of `--format`.

**Replacement.** One function that opens the prime's sources for a verb, one that reads a date window with its default, and one that checks the format.
`digest` reads `--since` in another form and keeps its own reader.

**Lines.** About 60 production, estimated. No test lines.

**What could break.** The order in which a bad flag and a wrong directory are reported: flags are checked first today, and must stay first.
`TestReportVerbs_RefuseBadFlags`, `TestParseTimingOptions` and `TestReportVerbs_RefuseOutsideThePrimeThenReportTheSeededRun` show it.

**Behaviour.** The same.

### 6. Call, decode and page loops in the Slack client

**Where.** `internal/slackengine/api.go`.
Eleven methods call `a.call`, check the error, call `decodeAnswer` and check again.
`FindChannel`, `messagePages`, `BotUsersNamed` and `MemberChannels` each hold a loop over pages.

**Replacement.** One generic function that calls and decodes, and one page loop that takes a function per page, which may stop it.

**Differences to keep.** `messagePages` also stops when `has_more` is false, and sorts at the end.
`FindChannel` stops at a match.
`PostAs` and the other calls that ignore the answer must not start to decode it:
its comment says a post Slack accepted must never read as a failure.

**Proof.** `go.mod` holds no Slack library, so there is nothing ready to take instead.

**Lines.** About 55 production, estimated. `TestAPI` covers the methods and stays as it is.

**Behaviour.** The same.

### 7. Changing one entry of a Slack channel map

**Where.** `internal/slackengine`. `advance` in `inbound.go` and `updateEntry` in `keeper.go` have the same body, and `inviteOperator` writes it out again.
`updateBridgeEntry` exists in `keeper.go`, yet `advanceCursor`, `moveOperatorCursor` and `readThread` in `bridgein.go`,
`invitePeerBot` in `bridgeout.go` and `inviteBridgeOperatorInto` in `bridgechannel.go` write its body out.
`bridgein.go` also builds a `ChannelEntry` in five places only to use its thread methods on a `BridgeEntry`.

**Replacement.** One function per map, and one struct for the two thread fields, embedded in both entry types.

**Differences to keep.** The channel map's change also requires that the entry still holds the same channel id.

**Lines.** About 50 production, estimated. A few test literals of `ChannelEntry` change shape.

**What could break.** The stored files keep their keys: `internal/state` counts the promoted fields of an embedded struct as declared, in `declaredFields`.
`TestChannelMap` and the bridge tests cover it.

**Behaviour.** The same.

### 8. The longest run of backticks

**Where.** `longestBacktickRun` stands in `heddleengine/overview.go`, `loomshed/recordwrite.go`, `relayengine/forward.go` and `selfreportcli/cli.go`.
`quote` in `autonomyengine/forward.go` and `codeSpan` in `boardengine/render.go` hold the same loop.
`quote` stands in `autonomyengine` and in `relayengine` with the same output, and `codeSpan` in `boardengine` and in `selfreportcli`.

**Replacement.** One small leaf package for quoting text in markdown, with the fence and the code span.

**Lines.** About 50 production, estimated. No test lines.

**What could break.** The import rules of `autonomyengine`, which lists the packages it may import, must admit the new package.

**Behaviour.** The same.

### 9. Second copies that can drift

Each is below 50 lines, and stands here because a change made in one copy must also be made in the other.

- **The board that `lym retro` opens.** `openBoard` in `retrocli/cli.go`, 27 lines, counted, builds a board configuration by hand
  beside `hubboard.Config` and the setup in `boardcli/cli.go`.
  Its comment says a task is judged as it is on `lym board`, and it is not:
  it leaves out `SandboxOwnerRun`, `ValidateSlug`, `ForeignHub`, `PairExists`, `ParentOf`, `RunUnfinished`, `GateCallRefused` and `RunPaths`.
  Use one function for both: about 20 lines, estimated.
  This changes behaviour on purpose, since retro then gets the checks it claims to have.
  `retrocli/fileretro_integration_test.go` covers it. Whether the shared function gives an import cycle was not checked.
- **The sources of an open run.** `selectPairRuns` in `reportengine/timing.go` reads the same sources as `readSources` in `runs.go`.
  Give `readSources` the end time as an argument, since one passes the tag's time and the other the snapshot's:
  about 25 lines, estimated. The order of the findings list in the output changes unless it is kept by hand.
- **The shuttles of the intake and triage agents.** `intakeagent/shuttle.go`, 33 lines, and `triageagent/shuttle.go`, 29 lines, both counted,
  with `IntakeShuttle` and `TriageShuttle` in `battencli/dobbywire.go`, wrap the same runner.
  They differ in the shape of two results, in the slug `StrandLive` takes, and in one method only intake has.
  One type and one builder save about 35 lines, estimated.
- **The commit and push of a board write.** `SetOwners` in `ownerset.go`, `commitBoardWriteAndPush` in `registrysetter.go`
  and `writePushed` in `board.go`, all in `boardengine`, hold the same steps: pull, commit, record the losses, judge a skip, push.
  They differ in the retry wait, the source of the skip flags, the actor of the losses, the refusal text and the claim flag.
  One function with those as arguments saves about 35 lines, estimated, less what the arguments cost.
  This is the riskiest of the four: `writerflow_test.go` covers it.

### 10. A hold writer only tests call

**Where.** `WriteHold`, `judgeHoldWrite` and `HoldWrite` in `boardengine/holdwrite.go`, 50 lines, counted.
`cmd/lym/testonlycode_linux_test.go` admits the two functions by name, so this is known and allowed.

**Replacement.** Tests set up a hold through `WriteAdopt` and `FixHold`, which production uses.

**Proof.** A search for `WriteHold(` finds only test files: one each in `actioncli`, `adoptcli`, `beamcli`, `orchcli`, `pairteardown` and `tendercli`,
and two in `boardengine`.

**Lines.** 50 production; `holdjudge_test.go`, 53 lines, counted, and some rows of `writerflow_test.go`.

**What could break.** Only tests.
`WriteAdopt` also sets the owner and the machine's registry entry, so a test that wants a bare hold may not get one.
Whether all six packages can take it was not checked, and that decides if the cut is worth making.

**Behaviour.** The same.

### 11. The retired beam keys of a board entry

**Where.** `boardengine/legacybeam.go`, 106 lines, counted, folds the entry keys `pull_request` and `notify_on_land` into the run settings.
Two loops in `store.go` call it, and `upsertpayload.go` names both keys in two refusals.

**Proof.** The keys were searched for in the `board.json` of the nine hubs on this machine: none holds either.
Nothing in `internal` or `cmd` writes them.
`BeamSettingsByEntry` has one caller, `CarryBeamTaskSettings` in `dobbyengine/reinterpret.go`.

**Order.** `cuts-base.md`, finding 1, removes `CarryBeamTaskSettings` and counts its lines. This file can go in the same change or after it.

**Check first.** The hubs of the other machines, as that finding says.
A board of a hub that is on no machine here was not seen.

**Lines.** About 120 production, 106 of them counted, and `legacybeam_test.go`, 72 lines, counted.

**What could break.** An entry that still held the keys would keep them as unknown keys with no effect.
A payload that names one is still refused, as an unknown field, but without the hint of the new key.

**Behaviour.** The same on every board seen, but for that hint.

### 12. Repeated test code

**`boardcli/cli_test.go`, about 240 lines, estimated.**
`stepContract`, `stepErrorAndEdgeCases`, `stepStrictPayloadShapes` and `stepLookupContract` are 684 lines, counted.
Each has its own loop that runs the verb, decodes the answer and checks `ok` and the error, which `runJSON` in `verbs_test.go` does in one call.
Many rows spell out three values that follow from whether an error is expected.
Give the four one table form, and drop the rows other steps prove more strongly:

- `TestCLIUpsertTask`, `TestCLIGetTask` and `TestCLISetPhase` only check that a field exists;
  `stepLookupContract` checks the values.
- `stepGetAndRemoveByID` in `verbs_test.go`, 19 lines, repeats `get_by_id` and `remove_by_id`, bar its check of the labels and recipe `get` prints.
- The get of a missing entry is also asserted after the removal in three steps of `verbs_test.go`.

Keep the row that checks `Home.md` after `rerender`, the one that checks `layer` and `has_proposal` in `list`,
and the exit code of removing a missing entry.

**`boardengine`, about 130 lines, estimated.**

- In `task_test.go`, the subtests of `TestNewTask` for the id, `short_name`, `recipe` and the absent recipe
  assert what the `..._allowed_and_persisted` subtests in `store_test.go` and the numbering rows in `verbfamilies_test.go` assert through the store.
- `sliceEqualStrings` and `stringContains` in `store_test.go`, 19 lines, counted, are `slices.Equal` and `strings.Contains`.
- `mustUpsert`, `mustUpsertEntry` and `upsertForRaddle` are one helper, as are `mustGetEntry` and `entryForRaddle`,
  `sha256Hex` and `bodyDigest`, and `strPtr` and `stringPtr`.
  Some copies stand in the internal test package and some in the external one, so not every pair can be joined.

**Behaviour.** No production code changes. `docs/benchmarks/test-redundancy.md` covers other tests of `boardengine`.

## For the operator: a feature, a check or old records go

None of these keeps behaviour, so none is counted above.

| What goes | What is lost | Production lines | What is known of its use |
| --- | --- | --- | --- |
| The `outsider_text` mark, in `boardengine`, `dobbyengine`, `autonomyengine`, `beamcli`, a spec and two prompts | A guard: a marked note is never triaged or made a task by an agent | about 70, estimated | No code sets it on a new entry; it is only copied from a marked one. No board of the nine hubs here holds it. Check the other machines' boards first |
| Reading the parent-review and alignment records of old runs, in `reportengine`: `archivedrecords.go`, two readers in `wakes.go`, parts of `rounds.go`, `timingwaits.go`, `timingstops.go` and `weeks.go` | `lym report` shows those figures for runs before 2026-10-25 no more | 155 in the first file and 109 in `wakes.go`, both counted; the other parts not sized | The code that wrote them went with `cb3cc8a39` on 2026-10-24. The default window of twelve weeks reaches them until the middle of January 2027 |
| `lym creel forward` | A strand can no longer pass an unread message on | 70 counted, about 40 more estimated for the `delivered_to` field in mail between hubs and machines | No `forwarded` event in the journals of the seven hubs here that keep one, which go back about a week. No prompt, spec or doc names it. The field is part of what machines send each other, so it goes last |
| `lym creel hold` and `lym creel release`, the verbs only | The operator can no longer hold a receiver by hand | 54, counted | No prompt, spec or doc names them. The hold itself stays: the orch's watcher takes it from Go |

The study in `docs/research/cleanup/unused-features-2026-11-18` already found no use of the three creel verbs.

## Faults found on the way

All four were found by reading and not reproduced. Each is filed as a bug.

- **An answered question can open again.** `carryRecords` in `creelengine/fold.go` carries an unread message past the seven-day clean-up
  without `Replied` or `Unanswered`.
  After a restart of the daemon, a question that was answered or settled but never read counts as open.
- **The Slack relay may never give up on a message.** `retryOrGiveUp` in `slackengine/inbound.go` keeps one failing message for all channels.
  When messages in two channels fail in turn, each restarts the other's five minutes. `givenUp` in `bridgein.go` has the same shape.
- **A second refused channel join is not reported.** `join` in `slackengine/keeper.go` opens a notice that only the adoption of a channel closes,
  so a later refusal for the same orch mails nothing until the relay restarts.
- **The wake mean of `lym report convergence` is empty for new runs.** `meanWakeSources` in `reportengine/weeks.go`
  asks for the parent-review and alignment sources, which no run has had since `cb3cc8a39`.

## Looked at and left

- **The replay of the board and of heddle:** the shared rules already stand in `entrymerge`.
- **The view against the run listings, the gate's records and the board verbs:** it already uses their packages; no copy was found.
- **`slackengine` in and out against the bridge in and out:** different jobs, apart from finding 7.
- **Starting an intake agent against starting a triage agent:** the owner check, the refusals and the handling of a standing record differ in substance.
- **`friction` against `frictionengine`, and the split of `retro` and `selfreport` into two packages each:** joining them only moves code.
- **Interfaces with one implementation in `creelengine` and `slackengine`:** tests hold the second one.
- **The starts of the creel daemon and the Slack relay:** they differ in how they wait, log and refuse, and a shared one saves under 50 lines.
- **Small dead names:** `StarterDobby` in `intakeagent`, `StartOutput` in `triageagent` and `alignmentAttempts` in `reportengine` are used by no production code. Take them along with a change nearby.

## What was not read

- Most test bodies. The tests of `creelengine`, `slackengine`, `reportengine`, `hubview` and `heddleengine` were read by name and in parts,
  so this study says nothing about repetition among them.
  The same holds in `boardengine` for the tests of replay, sync, origin reconciliation and the guards.
- The hubs of other machines, and Slack's own stored messages.
- The style sheet of the view in full, its bundled `htmx`, and the texts `heddleengine` ships.
- Most package docs.
- **Mail typed into a pane**, for strands without creel's hooks, in `creelengine/reminder.go` and `deliver.go`, about 160 lines.
  No journal here holds a `reminded` event, but whether any strand still depends on it was not settled.

The production code was read by six readers, one per part of the area.
Every finding and fault above was then checked in the code a second time, except where the text says otherwise;
what stands under "Looked at and left" was mostly judged by one reader.
