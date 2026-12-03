# PATTERN-gate-farm

A gate tier run sent to a farm reaches it only through the farm's server and the hub's listener, over one protocol,
and the farm bounds what the run can reach.

## Farm run

Rule: Sending a gate tier run to a farm: only via `farmlisten` and `farmserve` over `farmwire`, dialling out; of the caller's files only the tree, excludes, builds, toolchain and dependencies travel, beside run settings; a run stays in RAM and loopback-only, `/run` masked, vsock refused. (test)

Each clause below names what holds it.

- Only via `farmlisten` and `farmserve` over `farmwire`: `TestFarmRunRoute` in `internal/farmwire` holds it.
  Besides the two ends and the farm's program, its allowed list admits the packages that take part in the route:
  `internal/gatecli` asks for a run, `internal/gateslot` holds the lease and talks to the listener,
  and `internal/testkit/farmkit` drives both ends in tests.
- `/run` masked: `TestFarmRunRoute` also holds that the runner's default mount steps mask `/run`.
- Vsock refused and a run's caches and environment kept in the run: `TestRunnerMode` in `internal/farmserve`,
  which runs in `tier1`, holds them.
- Loopback only: `TestRunnerNamespacesAndMounts` in `internal/farmserve` holds that a runner's network namespace has loopback alone.
- Dialling out, and which of the caller's files travel: held by review alone; no test enforces them.
