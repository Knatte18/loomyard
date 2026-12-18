# PATTERN-lym-release

A `lym` built on one machine reaches another, the farm or a linked machine, as a signed release,
and the receiver verifies it, orders it by serial and probes it before it runs.
To a farm-user machine the caller deploys it over SSH instead, through a login there that runs no `lym`,
checks that the server started on it serves, and swaps back to the release that served before when it does not.

## Release install

Rule: Another machine's lym installs only as a verified, newer release, probed before it runs.

Each clause below names what holds it.

- Only a release `lymrelease` verifies against the pinned key: `lymrelease`'s install tests
  and `TestFarmReleaseRecords` in `lymnet/farmserve` hold it.
- Newer than the one held: `TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn` in `internal/farmlive`
  holds it on the farm, and `lymrelease`'s decide tests hold it on the receiver.
- Over `farmwire`, or over SSH through a farm-user machine's login:
  `TestAListenerReportsItsReleaseAndPushesOnlyAVerifiedNewerOne` in `lymnet/farmlisten`
  and `TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn` hold it.
- A deploy over SSH: the farm user's login, owned by root, installs only a release the key the machine trusts signed,
  and runs no `lym` for it.
  The login does not check the plugin;
  the farm server checks the stored release's plugin tar against the manifest's tree hash at its start,
  and reports no running release when they differ.
  The caller then checks that the server started on the release connects and reports it within a bound.
  A failed check puts the kept release that served before back, is posted to the hub's orch,
  and no release up to the failed one goes to that machine again.
  `TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn` holds the check and the swap back,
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
  and the server takes it by a caller's push's checks, its pin, a newer serial, no refusal and the plugin's tree hash,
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
- A deploy's swap back installs a release older than the one whose check failed, and the login probes no `lym`:
  the caller's check of the started server stands in for the probe.
