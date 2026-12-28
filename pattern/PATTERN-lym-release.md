# PATTERN-lym-release

Another machine's lym, the farm's or a linked machine's, installs only as a verified, newer release,
probed before it runs.

- Only a release `lymrelease` verifies against the key the machine trusts, which a farm server never takes from a caller:
  `lymrelease`'s install tests and `TestFarmReleaseRecords` in `lymnet/farmserve`.
- Newer than the one held, by serial:
  `TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn` in `internal/farmlive` on the farm,
  and `lymrelease`'s decide tests on the receiver.
- A new `lym` is probed before it replaces the old:
  `TestAProbedReleaseIsInstalled` and `TestUpdate` in `internal/farmlive`.
- A farm holding a release swaps only to such a release:
  `TestACallerOfAnotherBuildIsGrantedNoRun` in `lymnet/farmserve`
  and `TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn`.
- Between machines only over `farmwire`:
  `TestAListenerReportsItsReleaseAndPushesOnlyAVerifiedNewerOne` in `lymnet/farmlisten`
  and `TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn`.
- Both ways over every peer link: a caller pushes the release it holds, and a farm offers the one it runs.
  A caller takes the offers of several peers one after another, so a stalled peer costs no other peer's offer
  (`TestAReleaseOfferShortOfTheProbeInstallsNothing` in `lymnet/farmlisten`).
  An own-user server restarts as a release its machine installed by another way, and then offers it
  (`TestAReleaseOfTheServersMachineInstallsOnTheMachineItServes` in `internal/farmlive`).
- Both ways over the link between two peer services, which carries a release only to a peer that names the sender's key:
  `TestAPeerServiceInstallsOnlyAVerifiedNewerProbedReleaseAndPushesTheOneItHolds` in `internal/farmlive`.
- From its own machine to a farm user's server: the operator's peer service shares only a release the machine holds verified,
  and the server takes it by a caller's push's checks (the trusted key, a newer serial, no refusal, the plugin's tree hash),
  then probes and swaps to it as to a push:
  `TestShareCopiesOnlyAHeldVerifiedReleaseForEveryUser` in `lymnet/lymrelease`
  and `TestAFarmUserServerTakesOnlyAVerifiedNewerSharedRelease` in `lymnet/farmserve`.
- Through the farm user's login, from its own machine's peer service alone, when the server does not take it itself.
  The login, owned by root, installs only a release the trusted key signed, and runs no `lym` for it.
  It does not check the plugin:
  the farm server checks the stored release's plugin tar against the manifest's tree hash at its start,
  and reports no running release when they differ.
  A server that holds a run or refused the release is never ended for it.
  A release whose server fails to start is recorded as failed and never put in again while the record stands,
  and nothing is swapped back.
  The operator's `lym peer start` lifts the record, as does a server that serves that release or a newer one after all.
  A `lym peer start` during the failing start keeps that failure from being recorded, so the release is tried again.
  `TestAFarmUsersServerFollowsTheReleaseItsOwnMachineHolds` in `internal/farmlive`,
  `TestTheFarmServersNextStepNeverEndsARunAndNeverRepeatsAFailedRelease`
  and `TestServerKeeper_TriesAgainAfterARetryAskedForDuringTheFailingStart` in `lymnet/farmserve`
  and, for the login's refusal of a release the trusted key did not sign, `TestAProbedReleaseIsInstalled`.

## Outside the rule

- A hub on a build from before this rule keeps its own start script
  on a farm machine whose peer setup script has not run,
  since the forced command refuses that hub's bash program afterwards.
- Each run of the peer setup script installs the operator's own `lym`, over a signed release too.
- The login probes no `lym`: the start of the server on it stands in for the probe.
