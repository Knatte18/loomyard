# PATTERN-lym-release

A `lym` built on one machine reaches another, the farm or a linked machine, as a signed release,
and the receiver verifies it, orders it by serial and probes it before it runs.

## Release install

Rule: Another machine's lym installs only as a verified, newer release, probed before it runs.

Each clause below names what holds it.

- Only a release `lymrelease` verifies against the pinned key: `lymrelease`'s install tests
  and `TestFarmReleaseRecords` in `internal/farmserve` hold it.
- Newer than the one held: `TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn` in `internal/farmserve` holds it on the farm,
  and `lymrelease`'s decide tests hold it on the receiver.
- Over `farmwire` alone: `TestAListenerReportsItsReleaseAndPushesOnlyAVerifiedNewerOne` in `internal/farmlisten`
  and `TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn` hold it.
- A new `lym` is probed before it replaces the old: `TestAProbedReleaseIsInstalled` in `internal/farmlisten`
  and `TestUpdate` in `internal/farmserve` hold it.
- A farm holding a release swaps only to such a release:
  `TestACallerOfAnotherBuildIsGrantedNoRun`
  and `TestAFarmSwapsOnlyToAVerifiedNewerReleaseAndCarriesItOn` in `internal/farmserve` hold it.

## Outside the rule

- A hub on a build from before this rule keeps its own start script on a farm machine whose peer setup script has not run,
  since the forced command refuses that hub's bash program afterwards.
- Each run of the peer setup script installs the operator's own `lym`, over a signed release too.
- A farm of a build from before this rule installs the release's `lym` from the old update frames without verifying it.
