# PATTERN-lym-release

A `lym` built on one machine reaches another, the farm or a linked machine, as a signed release,
and the receiver verifies it, orders it by serial and probes it before it runs.
A farm user's server takes it from its own machine, whose peer service puts it in through a login that runs no `lym`
when the server does not take it itself.

## Release install

Rule: Another machine's lym installs only as a verified, newer release, probed before it runs.

Each clause below names what holds it.

- Only a release `lymrelease` verifies against the key the machine trusts, which a farm server never takes from a caller:
  `lymrelease`'s install tests
  and `TestFarmReleaseRecords` in `lymnet/farmserve` hold it.
- Newer than the one held: `TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn` in `internal/farmlive`
  holds it on the farm, and `lymrelease`'s decide tests hold it on the receiver.
- Between machines only over `farmwire`:
  `TestAListenerReportsItsReleaseAndPushesOnlyAVerifiedNewerOne` in `lymnet/farmlisten`
  and `TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn` hold it.
- Through the farm user's login, from its own machine's peer service alone:
  the login, owned by root, installs only a release the key the machine trusts signed, and runs no `lym` for it.
  The login does not check the plugin;
  the farm server checks the stored release's plugin tar against the manifest's tree hash at its start,
  and reports no running release when they differ.
  A server that holds a run or refused the release is never ended for it.
  A release whose server fails to start is recorded as failed and never put in again
  while the record stands, and nothing is swapped back.
  The operator's `lym peer start` lifts the record, as does a server that serves that release or a newer one after all.
  `TestAFarmUsersServerFollowsTheReleaseItsOwnMachineHolds` in `internal/farmlive`
  and `TestTheFarmServersNextStepNeverEndsARunAndNeverRepeatsAFailedRelease` in `lymnet/farmserve` hold this,
  and `TestAProbedReleaseIsInstalled` holds the login's refusal of a release the trusted key did not sign.
- A new `lym` is probed before it replaces the old: `TestAProbedReleaseIsInstalled`
  and `TestUpdate` in `internal/farmlive` hold it.
- A farm holding a release swaps only to such a release:
  `TestACallerOfAnotherBuildIsGrantedNoRun` in `lymnet/farmserve`
  and `TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn` hold it.
- Both ways over every peer link: a caller pushes the release it holds, and a farm offers the one it runs.
  A caller takes the offers of several peers one after another, so a stalled peer costs no other peer's offer;
  `TestAReleaseOfferShortOfTheProbeInstallsNothing` in `lymnet/farmlisten` holds that.
  An own-user server restarts as a release its machine installed by another way, and then offers it;
  `TestAReleaseOfTheServersMachineInstallsOnTheMachineItServes` in `internal/farmlive` holds that.
- From its own machine to a farm user's server: the operator's peer service shares only a release the machine holds verified,
  and the server takes it by a caller's push's checks, the trusted key, a newer serial, no refusal and the plugin's tree hash,
  then probes and swaps to it as to a push.
  `TestShareCopiesOnlyAHeldVerifiedReleaseForEveryUser` in `lymnet/lymrelease`
  and `TestAFarmUserServerTakesOnlyAVerifiedNewerSharedRelease` in `lymnet/farmserve` hold it.
- Both ways over the link between two peer services, which carries a release only to a peer that names the sender's key:
  `TestAPeerServiceInstallsOnlyAVerifiedNewerProbedReleaseAndPushesTheOneItHolds` in `internal/farmlive` holds it.

## Outside the rule

- A hub on a build from before this rule keeps its own start script on a farm machine whose peer setup script has not run,
  since the forced command refuses that hub's bash program afterwards.
- Each run of the peer setup script installs the operator's own `lym`, over a signed release too.
- A farm of a build from before this rule installs the release's `lym` from the old update frames without verifying it.
- The login probes no `lym`: the start of the server on it stands in for the probe.
